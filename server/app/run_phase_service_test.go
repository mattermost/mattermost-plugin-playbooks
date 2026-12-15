// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package app

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin/plugintest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	mock_bot "github.com/mattermost/mattermost-plugin-playbooks/server/bot/mocks"
)

// stubPhaseStore is the store behind the service-level phase tests.
type stubPhaseStore struct {
	stubRunStoreForCheckedState
	fakePhaseLedger

	changes []ChecklistItemStateChange
	reads   int
	stored  *TimelineEvent
	updated []*TimelineEvent
	// notified lists the users sent a run update directly rather than through the run's channel.
	notified []string
}

func (s *stubPhaseStore) GetChecklistItemStateChanges(string) ([]ChecklistItemStateChange, error) {
	s.reads++
	return s.changes, nil
}

// overrides lists the phases the committed changes pinned the run to.
func (s *stubPhaseStore) overrides() []PhaseOverride {
	var out []PhaseOverride
	for _, commit := range s.commits {
		if commit.Override != nil {
			out = append(out, *commit.Override)
		}
	}
	return out
}

func (s *stubPhaseStore) GetTimelineEvent(_, _ string) (*TimelineEvent, error) {
	return s.stored, nil
}

func (s *stubPhaseStore) UpdateTimelineEvent(event *TimelineEvent) error {
	s.updated = append(s.updated, event)
	return nil
}

func newPhaseServiceHarness(t *testing.T, run *PlaybookRun) (*PlaybookRunServiceImpl, *stubPhaseStore) {
	t.Helper()

	svc, base := newModifyCheckedStateHarness(t, run, false)
	store := &stubPhaseStore{stubRunStoreForCheckedState: *base}
	svc.store = store

	// Nobody is a member of the run's channel, and everyone can read it.
	svc.api.(*plugintest.API).On("HasPermissionToChannel", mock.Anything, mock.Anything, model.PermissionReadChannelContent).Return(true).Maybe()
	svc.permissions = NewPermissionsService(nil, svc, svc.pluginAPI, nil, nil)
	svc.poster.(*mock_bot.MockPoster).EXPECT().PublishWebsocketEventToUserReliable(playbookRunUpdatedWSEvent, gomock.Any(), gomock.Any()).
		Do(func(_ string, _ any, userID string) { store.notified = append(store.notified, userID) }).AnyTimes()
	return svc, store
}

func phasesServiceRun() *PlaybookRun {
	return &PlaybookRun{
		ID:                    "run1",
		ChannelID:             "channel1",
		CreateAt:              1000,
		CurrentStatus:         StatusInProgress,
		UseChecklistsAsPhases: true,
		Checklists: []Checklist{
			{ID: "c1", Title: "Triage", Items: []ChecklistItem{phaseItem("a", ChecklistItemStateOpen, 0)}},
			{ID: "c2", Title: "Containment", Items: []ChecklistItem{phaseItem("b", ChecklistItemStateOpen, 0)}},
			{ID: "c3", Title: "Recovery", Items: []ChecklistItem{phaseItem("c", ChecklistItemStateOpen, 0)}},
		},
	}
}

func eventTypes(events []TimelineEvent) []timelineEventType {
	out := make([]timelineEventType, len(events))
	for i, event := range events {
		out[i] = event.EventType
	}
	return out
}

func TestPhaseChangesReachThePersonWhoMadeThem(t *testing.T) {
	// A system admin can change the phases of a run whose channel they are not in.
	t.Run("setting the current phase", func(t *testing.T) {
		svc, store := newPhaseServiceHarness(t, phasesServiceRun())
		require.NoError(t, svc.SetRunPhase("run1", "admin1", "c3"))
		assert.Equal(t, []string{"admin1"}, store.notified)
	})

	t.Run("moving to the next phase", func(t *testing.T) {
		svc, store := newPhaseServiceHarness(t, customRun())
		require.NoError(t, svc.MoveRunPhase("run1", "admin1", true, ""))
		assert.Equal(t, []string{"admin1"}, store.notified)
	})

	t.Run("marking a phase done", func(t *testing.T) {
		svc, store := newPhaseServiceHarness(t, customRun())
		require.NoError(t, svc.SetRunPhaseDone("run1", "admin1", "p1", true))
		assert.Equal(t, []string{"admin1"}, store.notified)
	})
}

func TestSetRunPhase(t *testing.T) {
	t.Run("a person taking over writes who moved the current phase, and the phase they started", func(t *testing.T) {
		svc, store := newPhaseServiceHarness(t, phasesServiceRun())

		require.NoError(t, svc.SetRunPhase("run1", "user1", "c3"))

		overrides := store.overrides()
		require.Len(t, overrides, 1)
		assert.Equal(t, "c3", overrides[0].ChecklistID)
		assert.Equal(t, "user1", overrides[0].SetBy)
		require.Len(t, store.commits, 2, "the run's own start is recorded first, then the person's move")
		assert.Nil(t, store.commits[0].Override)
		assert.Equal(t, []timelineEventType{CurrentPhaseChanged, PhaseStarted}, eventTypes(store.commits[1].Events), "the move and the phase it started are written together")

		// The run's own start comes first; then the person's move.
		require.Equal(t, []timelineEventType{PhaseStarted, CurrentPhaseChanged, PhaseStarted}, eventTypes(store.events))
		moved := store.events[1]
		assert.Equal(t, "user1", moved.SubjectUserID)
		var details CurrentPhaseChangedDetails
		require.NoError(t, json.Unmarshal([]byte(moved.Details), &details))
		assert.Equal(t, CurrentPhaseChangedDetails{FromChecklistID: "c1", FromTitle: "Triage", ToChecklistID: "c3", ToTitle: "Recovery"}, details)

		started := store.events[2]
		assert.Equal(t, "user1", started.SubjectUserID)
		assert.JSONEq(t, `{"checklist_id":"c3","title":"Recovery","source":"manual"}`, started.Details)
	})

	t.Run("moving the phase to the one it is already on does nothing", func(t *testing.T) {
		run := phasesServiceRun()
		run.PhaseOverrideChecklistID = "c2"
		svc, store := newPhaseServiceHarness(t, run)

		require.NoError(t, svc.SetRunPhase("run1", "user1", "c2"))

		assert.Empty(t, store.commits)
		assert.Empty(t, store.events)
	})

	t.Run("a phase that was already started is not started again", func(t *testing.T) {
		run := phasesServiceRun()
		run.TimelineEvents = []TimelineEvent{phaseEvent(PhaseStarted, "c1", phaseSourceAutomatic, 1000), phaseEvent(PhaseStarted, "c2", phaseSourceManual, 1500)}
		run.PhaseOverrideChecklistID = "c2"
		svc, store := newPhaseServiceHarness(t, run)

		require.NoError(t, svc.SetRunPhase("run1", "user1", "c1"))

		assert.Equal(t, []timelineEventType{CurrentPhaseChanged}, eventTypes(store.events))
	})

	t.Run("it refuses what cannot be a phase move", func(t *testing.T) {
		disabled := phasesServiceRun()
		disabled.UseChecklistsAsPhases = false
		finished := phasesServiceRun()
		finished.CurrentStatus = StatusFinished

		cases := []struct {
			name        string
			run         *PlaybookRun
			checklistID string
			err         error
		}{
			{"a run that does not use phases", disabled, "c2", ErrPhasesNotEnabled},
			{"a finished run", finished, "c2", ErrPlaybookRunNotActive},
			{"a task list the run does not have", phasesServiceRun(), "nope", ErrPhaseNotFound},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				svc, store := newPhaseServiceHarness(t, tc.run)

				require.ErrorIs(t, svc.SetRunPhase("run1", "user1", tc.checklistID), tc.err)

				assert.Empty(t, store.commits)
				assert.Empty(t, store.events)
			})
		}
	})
}

func TestSetRunPhaseRace(t *testing.T) {
	// The run already has its timeline up to date, so the move is the only write.
	upToDate := func() *PlaybookRun {
		run := phasesServiceRun()
		run.TimelineEvents = []TimelineEvent{phaseEvent(PhaseStarted, "c1", phaseSourceAutomatic, 1000)}
		return run
	}

	t.Run("when someone else changed the phases since the run was loaded, nothing is written", func(t *testing.T) {
		svc, store := newPhaseServiceHarness(t, upToDate())
		store.token = "someone else"

		require.ErrorIs(t, svc.SetRunPhase("run1", "user1", "c3"), ErrPlaybookRunChanged)

		assert.Empty(t, store.commits)
		assert.Empty(t, store.events)
	})

	t.Run("two people taking over at the same moment: only the first one moves the phase", func(t *testing.T) {
		svc, store := newPhaseServiceHarness(t, upToDate())
		// Both requests loaded the run before either wrote.
		svc.store = newSameLoadStore(store)

		require.NoError(t, svc.SetRunPhase("run1", "user1", "c2"))
		require.ErrorIs(t, svc.SetRunPhase("run1", "user2", "c3"), ErrPlaybookRunChanged)

		require.Len(t, store.commits, 1)
		assert.Equal(t, "c2", store.commits[0].Override.ChecklistID)
		assert.Equal(t, []timelineEventType{CurrentPhaseChanged, PhaseStarted}, eventTypes(store.events))
	})

	t.Run("a run finished after it was loaded is not changed", func(t *testing.T) {
		svc, store := newPhaseServiceHarness(t, upToDate())
		store.finished = true

		require.ErrorIs(t, svc.SetRunPhase("run1", "user1", "c3"), ErrPlaybookRunNotActive)

		assert.Empty(t, store.commits)
	})

	t.Run("a failed write is returned, and nothing is written", func(t *testing.T) {
		svc, store := newPhaseServiceHarness(t, upToDate())
		store.commitErr = errors.New("db down")

		require.EqualError(t, svc.SetRunPhase("run1", "user1", "c3"), "db down")

		assert.Empty(t, store.events)
	})
}

// sameLoadStore hands out copies of the run as it was when the store was made, like requests that
// all read the run before any of them wrote.
type sameLoadStore struct {
	*stubPhaseStore
	loaded *PlaybookRun
}

func newSameLoadStore(store *stubPhaseStore) *sameLoadStore {
	return &sameLoadStore{stubPhaseStore: store, loaded: store.run.Clone()}
}

func (s *sameLoadStore) GetPlaybookRun(string) (*PlaybookRun, error) {
	return s.loaded.Clone(), nil
}

func TestPhaseEventsCannotBeDeleted(t *testing.T) {
	for _, eventType := range []timelineEventType{PhaseStarted, PhaseDone, PhaseReopened, CurrentPhaseChanged} {
		t.Run(string(eventType), func(t *testing.T) {
			svc, store := newPhaseServiceHarness(t, phasesServiceRun())
			store.stored = &TimelineEvent{ID: "e1", PlaybookRunID: "run1", EventType: eventType}

			require.ErrorIs(t, svc.RemoveTimelineEvent("run1", "user1", "e1"), ErrPhaseEventNotDeletable)

			assert.Empty(t, store.updated, "the event is left as it was")
		})
	}

	t.Run("other events still can be", func(t *testing.T) {
		svc, store := newPhaseServiceHarness(t, phasesServiceRun())
		store.stored = &TimelineEvent{ID: "e1", PlaybookRunID: "run1", EventType: StatusUpdated}

		require.NoError(t, svc.RemoveTimelineEvent("run1", "user1", "e1"))

		require.Len(t, store.updated, 1)
		assert.NotZero(t, store.updated[0].DeleteAt)
	})
}

func TestRemoveChecklistKeepsThePinnedPhase(t *testing.T) {
	t.Run("the task list a person set the phase to cannot be removed", func(t *testing.T) {
		run := phasesServiceRun()
		run.PhaseOverrideChecklistID = "c2"
		svc, store := newPhaseServiceHarness(t, run)

		require.ErrorIs(t, svc.RemoveChecklist("run1", "user1", 1), ErrPhasePinned)

		assert.Zero(t, store.updateCalls)
	})

	t.Run("another task list can", func(t *testing.T) {
		run := phasesServiceRun()
		run.PhaseOverrideChecklistID = "c2"
		svc, store := newPhaseServiceHarness(t, run)

		require.NoError(t, svc.RemoveChecklist("run1", "user1", 2))

		assert.Equal(t, 1, store.updateCalls)
	})
}

func TestPhasesReadTheStateChangesOnce(t *testing.T) {
	// The first phase was done and then reopened, which the timeline does not know yet.
	newRun := func() *PlaybookRun {
		run := phasesServiceRun()
		run.Checklists[0].Items[0] = phaseItem("a", ChecklistItemStateOpen, 1300)
		run.TimelineEvents = []TimelineEvent{
			phaseEvent(PhaseStarted, "c1", phaseSourceAutomatic, 1000),
			phaseEvent(PhaseDone, "c1", phaseSourceAutomatic, 1100),
			phaseEvent(PhaseStarted, "c2", phaseSourceAutomatic, 1100),
		}
		return run
	}
	changes := []ChecklistItemStateChange{phaseChange("a", ChecklistItemStateClosed, 1100), phaseChange("a", ChecklistItemStateOpen, 1300)}

	t.Run("populating the phases of a run whose timeline is behind", func(t *testing.T) {
		svc, store := newPhaseServiceHarness(t, newRun())
		store.changes = changes
		run := newRun()

		svc.PopulatePhases(run)

		assert.Equal(t, 1, store.reads)
		require.Equal(t, []timelineEventType{PhaseReopened}, eventTypes(store.events))

		// * The phases are the ones a later read of the run, with the events, gives
		reread := run.Clone()
		reread.Phases = nil
		svc.PopulatePhases(reread)
		assert.Equal(t, reread.Phases, run.Phases)
		assert.Equal(t, int64(1000), run.Phases[0].StartedAt, "the reopened phase keeps its first start")
		assert.Zero(t, run.Phases[0].EndedAt)
	})

	t.Run("a websocket update of a run whose timeline is behind", func(t *testing.T) {
		svc, store := newPhaseServiceHarness(t, newRun())
		svc.configService = &stubConfigService{incrementalUpdates: true}
		store.changes = changes
		previous := newRun()
		previous.Checklists[0].Items[0] = phaseItem("a", ChecklistItemStateClosed, 1100)

		svc.sendPlaybookRunObjectUpdatedWS("run1", previous, newRun())

		assert.Equal(t, 1, store.reads)
		assert.Equal(t, []timelineEventType{PhaseReopened}, eventTypes(store.events))
	})
}
