// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package sqlstore

import (
	"sync"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mattermost/mattermost-plugin-playbooks/server/app"
)

func TestCommitPhaseChange(t *testing.T) {
	db := setupTestDB(t)
	store := setupPlaybookRunStore(t, db)

	createRun := func(t *testing.T) *app.PlaybookRun {
		t.Helper()
		run, err := store.CreatePlaybookRun(NewBuilder(t).WithChecklists([]int{1, 1}).ToPlaybookRun())
		require.NoError(t, err)
		run, err = store.GetPlaybookRun(run.ID)
		require.NoError(t, err)
		return run
	}

	phaseEvent := func(event app.TimelineEvent, at int64) app.TimelineEvent {
		event.EventAt = at
		event.CreateAt = at
		event.Summary = "Phase **x**"
		event.Details = `{"checklist_id":"c1","title":"x","source":"automatic"}`
		return event
	}
	started := app.TimelineEvent{EventType: app.PhaseStarted}
	done := app.TimelineEvent{EventType: app.PhaseDone, SubjectUserID: "user1"}

	countPhaseEvents := func(t *testing.T, runID string) int {
		t.Helper()
		run, err := store.GetPlaybookRun(runID)
		require.NoError(t, err)
		count := 0
		for _, event := range run.TimelineEvents {
			if event.EventType == app.PhaseStarted || event.EventType == app.PhaseDone || event.EventType == app.CurrentPhaseChanged {
				count++
			}
		}
		return count
	}

	t.Run("a new run has no token yet", func(t *testing.T) {
		run := createRun(t)
		assert.Empty(t, run.PhaseLedgerToken)
	})

	t.Run("writes the token and the events together, and returns the events as stored", func(t *testing.T) {
		run := createRun(t)
		token := model.NewId()

		created, err := store.CommitPhaseChange(app.PhaseChange{
			PlaybookRunID: run.ID,
			ExpectedToken: run.PhaseLedgerToken,
			NextToken:     token,
			Events:        []app.TimelineEvent{phaseEvent(started, 1000), phaseEvent(done, 1100)},
		})
		require.NoError(t, err)

		require.Len(t, created, 2)
		for _, event := range created {
			assert.NotEmpty(t, event.ID)
			assert.Equal(t, run.ID, event.PlaybookRunID)
		}

		reloaded, err := store.GetPlaybookRun(run.ID)
		require.NoError(t, err)
		assert.Equal(t, token, reloaded.PhaseLedgerToken)
		assert.Equal(t, run.UpdateAt, reloaded.UpdateAt, "a phase change does not tell task writers the run changed")

		var stored []app.TimelineEvent
		for _, event := range reloaded.TimelineEvents {
			if event.EventType == app.PhaseStarted || event.EventType == app.PhaseDone {
				stored = append(stored, event)
			}
		}
		require.Len(t, stored, 2)
		assert.Equal(t, created[0].ID, stored[0].ID)
		assert.Equal(t, int64(1000), stored[0].EventAt)
		assert.Equal(t, app.PhaseDone, stored[1].EventType)
		assert.Equal(t, "user1", stored[1].SubjectUserID)
		assert.JSONEq(t, `{"checklist_id":"c1","title":"x","source":"automatic"}`, stored[1].Details)

		chain, err := store.GetTimelineChain(run.ID)
		require.NoError(t, err)
		verification := app.VerifyTimelineChain(chain, nil, app.TimelineChainState{})
		assert.True(t, verification.Valid, verification.Reason)
		assert.Equal(t, len(chain), verification.ChainedEvents, "phase events are chained")
	})

	t.Run("a change planned on an old token writes nothing", func(t *testing.T) {
		run := createRun(t)
		_, err := store.CommitPhaseChange(app.PhaseChange{PlaybookRunID: run.ID, ExpectedToken: "", NextToken: "first", Events: []app.TimelineEvent{phaseEvent(started, 1000)}})
		require.NoError(t, err)

		_, err = store.CommitPhaseChange(app.PhaseChange{
			PlaybookRunID: run.ID,
			ExpectedToken: "",
			NextToken:     "second",
			Override:      &app.PhaseOverride{ChecklistID: run.Checklists[1].ID, SetBy: "user1", SetAt: 1},
			Events:        []app.TimelineEvent{phaseEvent(started, 1000)},
		})
		require.ErrorIs(t, err, app.ErrPlaybookRunChanged)

		reloaded, err := store.GetPlaybookRun(run.ID)
		require.NoError(t, err)
		assert.Equal(t, "first", reloaded.PhaseLedgerToken)
		assert.Empty(t, reloaded.PhaseOverrideChecklistID)
		assert.Equal(t, 1, countPhaseEvents(t, run.ID))
	})

	t.Run("pins the current phase with the change", func(t *testing.T) {
		run := createRun(t)
		target := run.Checklists[1].ID

		_, err := store.CommitPhaseChange(app.PhaseChange{
			PlaybookRunID: run.ID,
			NextToken:     "pinned",
			Override:      &app.PhaseOverride{ChecklistID: target, SetBy: "user1", SetAt: 4242},
		})
		require.NoError(t, err)

		reloaded, err := store.GetPlaybookRun(run.ID)
		require.NoError(t, err)
		assert.Equal(t, target, reloaded.PhaseOverrideChecklistID)
		assert.Equal(t, "user1", reloaded.PhaseOverrideSetBy)
		assert.Equal(t, int64(4242), reloaded.PhaseOverrideSetAt)
		assert.Equal(t, "pinned", reloaded.PhaseLedgerToken)
	})

	t.Run("a change without an override leaves the pin alone", func(t *testing.T) {
		run := createRun(t)
		target := run.Checklists[1].ID
		_, err := store.CommitPhaseChange(app.PhaseChange{PlaybookRunID: run.ID, NextToken: "pinned", Override: &app.PhaseOverride{ChecklistID: target, SetBy: "user1", SetAt: 1}})
		require.NoError(t, err)

		_, err = store.CommitPhaseChange(app.PhaseChange{PlaybookRunID: run.ID, ExpectedToken: "pinned", NextToken: "later", Events: []app.TimelineEvent{phaseEvent(started, 1000)}})
		require.NoError(t, err)

		reloaded, err := store.GetPlaybookRun(run.ID)
		require.NoError(t, err)
		assert.Equal(t, target, reloaded.PhaseOverrideChecklistID)
	})

	t.Run("a finished run is not changed", func(t *testing.T) {
		run := createRun(t)
		require.NoError(t, store.FinishPlaybookRun(run.ID, model.GetMillis()))

		_, err := store.CommitPhaseChange(app.PhaseChange{
			PlaybookRunID: run.ID,
			ExpectedToken: run.PhaseLedgerToken,
			NextToken:     "late",
			Override:      &app.PhaseOverride{ChecklistID: run.Checklists[1].ID, SetBy: "user1", SetAt: 1},
			Events:        []app.TimelineEvent{phaseEvent(started, 1000)},
		})
		require.ErrorIs(t, err, app.ErrPlaybookRunNotActive)

		reloaded, err := store.GetPlaybookRun(run.ID)
		require.NoError(t, err)
		assert.Empty(t, reloaded.PhaseLedgerToken)
		assert.Empty(t, reloaded.PhaseOverrideChecklistID)
		assert.Zero(t, countPhaseEvents(t, run.ID))
	})

	t.Run("an unknown run is not found", func(t *testing.T) {
		_, err := store.CommitPhaseChange(app.PhaseChange{PlaybookRunID: model.NewId(), NextToken: "x"})
		require.ErrorIs(t, err, app.ErrNotFound)
	})

	t.Run("an event that cannot be written rolls back the claim", func(t *testing.T) {
		run := createRun(t)

		_, err := store.CommitPhaseChange(app.PhaseChange{
			PlaybookRunID: run.ID,
			NextToken:     "claimed",
			Events:        []app.TimelineEvent{phaseEvent(started, 1000), {}},
		})
		require.Error(t, err)

		reloaded, err := store.GetPlaybookRun(run.ID)
		require.NoError(t, err)
		assert.Empty(t, reloaded.PhaseLedgerToken)
		assert.Zero(t, countPhaseEvents(t, run.ID))
	})

	t.Run("of writers that saw the same token, exactly one writes", func(t *testing.T) {
		run := createRun(t)

		const writers = 8
		var wg sync.WaitGroup
		results := make([]error, writers)
		for i := range writers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, results[i] = store.CommitPhaseChange(app.PhaseChange{
					PlaybookRunID: run.ID,
					ExpectedToken: run.PhaseLedgerToken,
					NextToken:     model.NewId(),
					Events:        []app.TimelineEvent{phaseEvent(started, 1000), phaseEvent(done, 1100)},
				})
			}()
		}
		wg.Wait()

		won := 0
		for _, err := range results {
			if err == nil {
				won++
			} else {
				require.ErrorIs(t, err, app.ErrPlaybookRunChanged)
			}
		}
		assert.Equal(t, 1, won)
		assert.Equal(t, 2, countPhaseEvents(t, run.ID), "the events were written once")
	})

	t.Run("a reader sees the new token only along with the events", func(t *testing.T) {
		run := createRun(t)

		// Loading the run while another writer commits never gives a token without its events.
		readerDone := make(chan struct{})
		var mismatches int
		go func() {
			defer close(readerDone)
			for range 200 {
				loaded, err := store.GetPlaybookRun(run.ID)
				if err != nil {
					continue
				}
				hasEvents := false
				for _, event := range loaded.TimelineEvents {
					if event.EventType == app.PhaseStarted {
						hasEvents = true
					}
				}
				if loaded.PhaseLedgerToken != "" && !hasEvents {
					mismatches++
				}
			}
		}()
		_, err := store.CommitPhaseChange(app.PhaseChange{PlaybookRunID: run.ID, NextToken: "claimed", Events: []app.TimelineEvent{phaseEvent(started, 1000)}})
		require.NoError(t, err)
		<-readerDone

		assert.Zero(t, mismatches)
	})
}
