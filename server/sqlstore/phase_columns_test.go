// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package sqlstore

import (
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mattermost/mattermost-plugin-playbooks/server/app"
)

func TestPlaybookPhaseColumns(t *testing.T) {
	db := setupTestDB(t)
	store := setupPlaybookStore(t, db)

	phases := []app.CustomPhase{{ID: model.NewId(), Title: "Draft"}, {ID: model.NewId(), Title: "Review"}}

	t.Run("a new playbook keeps its phase settings", func(t *testing.T) {
		playbook := NewPBBuilder().ToPlaybook()
		playbook.PhasesEnabled = true
		playbook.UseChecklistsAsPhases = false
		playbook.CustomPhases = phases

		id, err := store.Create(playbook)
		require.NoError(t, err)

		stored, err := store.Get(id)
		require.NoError(t, err)
		assert.True(t, stored.PhasesEnabled)
		assert.False(t, stored.UseChecklistsAsPhases)
		assert.Equal(t, phases, stored.CustomPhases)
	})

	t.Run("a playbook without phases has none", func(t *testing.T) {
		id, err := store.Create(NewPBBuilder().ToPlaybook())
		require.NoError(t, err)

		stored, err := store.Get(id)
		require.NoError(t, err)
		assert.False(t, stored.PhasesEnabled)
		assert.False(t, stored.UseChecklistsAsPhases)
		assert.Empty(t, stored.CustomPhases)
	})

	t.Run("updating a playbook changes its phase settings", func(t *testing.T) {
		playbook := NewPBBuilder().ToPlaybook()
		playbook.CustomPhases = phases
		id, err := store.Create(playbook)
		require.NoError(t, err)

		stored, err := store.Get(id)
		require.NoError(t, err)
		stored.PhasesEnabled = true
		stored.UseChecklistsAsPhases = true
		stored.CustomPhases = []app.CustomPhase{phases[1], phases[0]}
		require.NoError(t, store.Update(stored))

		updated, err := store.Get(id)
		require.NoError(t, err)
		assert.True(t, updated.PhasesEnabled)
		assert.True(t, updated.UseChecklistsAsPhases)
		assert.Equal(t, []app.CustomPhase{phases[1], phases[0]}, updated.CustomPhases, "the order is kept")

		updated.CustomPhases = nil
		require.NoError(t, store.Update(updated))
		cleared, err := store.Get(id)
		require.NoError(t, err)
		assert.Empty(t, cleared.CustomPhases)
	})
}

func TestPlaybookRunPhaseColumns(t *testing.T) {
	db := setupTestDB(t)
	store := setupPlaybookRunStore(t, db)

	phases := []app.CustomPhase{{ID: model.NewId(), Title: "Draft"}, {ID: model.NewId(), Title: "Review"}}

	createRun := func(t *testing.T, change func(run *app.PlaybookRun)) *app.PlaybookRun {
		t.Helper()
		run := NewBuilder(t).WithChecklists([]int{1, 1}).ToPlaybookRun()
		change(run)
		created, err := store.CreatePlaybookRun(run)
		require.NoError(t, err)
		stored, err := store.GetPlaybookRun(created.ID)
		require.NoError(t, err)
		return stored
	}

	t.Run("a run keeps whether it uses its task lists as phases, and its own phases", func(t *testing.T) {
		taskLists := createRun(t, func(run *app.PlaybookRun) { run.UseChecklistsAsPhases = true })
		custom := createRun(t, func(run *app.PlaybookRun) { run.CustomPhases = phases })
		none := createRun(t, func(*app.PlaybookRun) {})

		assert.True(t, taskLists.UseChecklistsAsPhases)
		assert.Empty(t, taskLists.CustomPhases)
		assert.False(t, custom.UseChecklistsAsPhases)
		assert.Equal(t, phases, custom.CustomPhases)
		assert.False(t, none.UsesPhases())
	})

	t.Run("a new run has no phase override and no ledger token", func(t *testing.T) {
		run := createRun(t, func(run *app.PlaybookRun) { run.UseChecklistsAsPhases = true })

		assert.Empty(t, run.PhaseOverrideChecklistID)
		assert.Empty(t, run.PhaseOverrideSetBy)
		assert.Zero(t, run.PhaseOverrideSetAt)
		assert.Empty(t, run.PhaseLedgerToken)
	})

	t.Run("updating a run leaves its phases, phase override and ledger token alone", func(t *testing.T) {
		run := createRun(t, func(run *app.PlaybookRun) { run.CustomPhases = phases })
		_, err := store.CommitPhaseChange(app.PhaseChange{
			PlaybookRunID: run.ID,
			NextToken:     "token",
			Override:      &app.PhaseOverride{ChecklistID: run.Checklists[1].ID, SetBy: "user1", SetAt: 42},
		})
		require.NoError(t, err)

		loaded, err := store.GetPlaybookRun(run.ID)
		require.NoError(t, err)
		loaded.Name = "renamed"
		loaded.CustomPhases = nil
		loaded.PhaseOverrideChecklistID = ""
		loaded.PhaseLedgerToken = "stale"
		_, err = store.UpdatePlaybookRun(loaded)
		require.NoError(t, err)

		updated, err := store.GetPlaybookRun(run.ID)
		require.NoError(t, err)
		assert.Equal(t, "renamed", updated.Name)
		assert.Equal(t, phases, updated.CustomPhases, "a run's phases are copied once, when it starts")
		assert.Equal(t, run.Checklists[1].ID, updated.PhaseOverrideChecklistID)
		assert.Equal(t, "user1", updated.PhaseOverrideSetBy)
		assert.Equal(t, int64(42), updated.PhaseOverrideSetAt)
		assert.Equal(t, "token", updated.PhaseLedgerToken)
	})

	t.Run("runs listed carry their phase columns", func(t *testing.T) {
		teamID := model.NewId()
		run := createRun(t, func(run *app.PlaybookRun) {
			run.TeamID = teamID
			run.UseChecklistsAsPhases = true
		})
		_, err := store.CommitPhaseChange(app.PhaseChange{
			PlaybookRunID: run.ID,
			NextToken:     "token",
			Override:      &app.PhaseOverride{ChecklistID: run.Checklists[0].ID, SetBy: "user1", SetAt: 7},
		})
		require.NoError(t, err)

		results, err := store.GetPlaybookRuns(app.RequesterInfo{UserID: "admin", IsAdmin: true}, app.PlaybookRunFilterOptions{TeamID: teamID, Page: 0, PerPage: 10})
		require.NoError(t, err)
		require.Len(t, results.Items, 1)
		listed := results.Items[0]
		assert.True(t, listed.UseChecklistsAsPhases)
		assert.Equal(t, run.Checklists[0].ID, listed.PhaseOverrideChecklistID)
		assert.Equal(t, "user1", listed.PhaseOverrideSetBy)
		assert.Equal(t, int64(7), listed.PhaseOverrideSetAt)
	})
}
