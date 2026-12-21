// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin/plugintest"
	"github.com/mattermost/mattermost/server/public/pluginapi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/mattermost/mattermost-plugin-playbooks/server/app"
	mock_bot "github.com/mattermost/mattermost-plugin-playbooks/server/bot/mocks"
	"github.com/mattermost/mattermost-plugin-playbooks/server/config"
)

const (
	phaseRunID   = "run1"
	phaseTeamID  = "team1"
	phaseOwner   = "owner"
	phaseAdmin   = "sysadmin"
	phaseMember  = "member"
	phaseCreated = 1000
)

// phaseRunStore keeps one run, its state changes and its phase ledger, the way the SQL store does.
type phaseRunStore struct {
	app.PlaybookRunStore
	run      *app.PlaybookRun
	changes  []app.ChecklistItemStateChange
	finished bool
	commits  []app.PhaseChange

	// stale, when set, is the run every request loads: as it was before another write.
	stale *app.PlaybookRun
}

func (s *phaseRunStore) GetPlaybookRun(id string) (*app.PlaybookRun, error) {
	if id != s.run.ID {
		return nil, app.ErrNotFound
	}
	if s.stale != nil {
		return s.stale.Clone(), nil
	}
	return s.run.Clone(), nil
}

func (s *phaseRunStore) GetChecklistItemStateChanges(string) ([]app.ChecklistItemStateChange, error) {
	return s.changes, nil
}

func (s *phaseRunStore) CommitPhaseChange(change app.PhaseChange) ([]app.TimelineEvent, error) {
	if s.run.PhaseLedgerToken != change.ExpectedToken {
		return nil, app.ErrPlaybookRunChanged
	}
	if s.finished {
		return nil, app.ErrPlaybookRunNotActive
	}
	s.commits = append(s.commits, change)
	s.run.PhaseLedgerToken = change.NextToken
	if change.Override != nil {
		s.run.PhaseOverrideChecklistID = change.Override.ChecklistID
		s.run.PhaseOverrideSetBy = change.Override.SetBy
		s.run.PhaseOverrideSetAt = change.Override.SetAt
	}
	created := make([]app.TimelineEvent, 0, len(change.Events))
	for _, event := range change.Events {
		event.ID = model.NewId()
		created = append(created, event)
	}
	s.run.TimelineEvents = append(s.run.TimelineEvents, created...)
	return created, nil
}

// UpdatePlaybookRunWithStateChanges refuses a run that finished after it was loaded, as the SQL store does.
func (s *phaseRunStore) UpdatePlaybookRunIfUnchanged(run *app.PlaybookRun) (*app.PlaybookRun, error) {
	return s.UpdatePlaybookRun(run)
}

func (s *phaseRunStore) UpdatePlaybookRunWithStateChanges(run *app.PlaybookRun, _ []app.ChecklistItemStateChange) (*app.PlaybookRun, error) {
	if s.finished {
		return nil, app.ErrPlaybookRunNotActive
	}
	return run, nil
}

// events lists the events committed, in order.
func (s *phaseRunStore) events() []app.TimelineEvent {
	var events []app.TimelineEvent
	for _, commit := range s.commits {
		events = append(events, commit.Events...)
	}
	return events
}

func eventTypesOf(events []app.TimelineEvent) []string {
	types := make([]string, 0, len(events))
	for _, event := range events {
		types = append(types, string(event.EventType))
	}
	return types
}

type phasePlaybookService struct {
	app.PlaybookService
	playbook app.Playbook
}

func (s *phasePlaybookService) Get(string) (app.Playbook, error) {
	return s.playbook, nil
}

type phaseConfigService struct {
	config.Service
}

func (phaseConfigService) IsIncrementalUpdatesEnabled() bool { return false }

// noAttributesLicense leaves run attributes out, which these tests do not need.
type noAttributesLicense struct {
	allowAllLicense
}

func (noAttributesLicense) PlaybookAttributesAllowed() bool { return false }

// newPhaseRunHandler serves the run phase endpoints with the real run and permissions services on
// top of a store that keeps run.
func newPhaseRunHandler(t *testing.T, run *app.PlaybookRun) (*PlaybookRunHandler, *phaseRunStore) {
	t.Helper()

	mockAPI := &plugintest.API{}
	mockAPI.On("GetConfig").Return(&model.Config{}).Maybe()
	mockAPI.On("HasPermissionTo", phaseAdmin, model.PermissionManageSystem).Return(true).Maybe()
	mockAPI.On("HasPermissionTo", mock.AnythingOfType("string"), mock.Anything).Return(false).Maybe()
	mockAPI.On("HasPermissionToTeam", mock.AnythingOfType("string"), phaseTeamID, model.PermissionViewTeam).Return(true).Maybe()
	mockAPI.On("HasPermissionToTeam", mock.AnythingOfType("string"), mock.AnythingOfType("string"), mock.Anything).Return(false).Maybe()
	mockAPI.On("HasPermissionToChannel", mock.AnythingOfType("string"), mock.AnythingOfType("string"), mock.Anything).Return(false).Maybe()
	mockAPI.On("RolesGrantPermission", mock.Anything, mock.Anything).Return(false).Maybe()
	mockAPI.On("GetChannelMembers", mock.Anything, mock.Anything, mock.Anything).Return(model.ChannelMembers{}, nil).Maybe()
	mockAPI.On("GetChannelMembersByIds", mock.Anything, mock.Anything).Return(model.ChannelMembers{}, nil).Maybe()
	client := pluginapi.NewClient(mockAPI, nil)

	ctrl := gomock.NewController(t)
	poster := mock_bot.NewMockPoster(ctrl)
	poster.EXPECT().PublishWebsocketEventToUserReliable(gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
	poster.EXPECT().PublishWebsocketEventToChannelReliable(gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()

	store := &phaseRunStore{run: run}
	playbooks := &phasePlaybookService{playbook: app.Playbook{ID: "playbook1", TeamID: phaseTeamID}}
	runService := app.NewPlaybookRunService(client, store, poster, phaseConfigService{}, nil, mockAPI, playbooks, nil, noAttributesLicense{}, nil, nil, nil)

	return &PlaybookRunHandler{
		ErrorHandler:       &ErrorHandler{},
		playbookRunService: runService,
		playbookService:    playbooks,
		permissions:        app.NewPermissionsService(playbooks, runService, client, phaseConfigService{}, noAttributesLicense{}),
		licenseChecker:     noAttributesLicense{},
		pluginAPI:          client,
		poster:             poster,
	}, store
}

func taskListPhasesRun() *app.PlaybookRun {
	return &app.PlaybookRun{
		ID:                    phaseRunID,
		PlaybookID:            "playbook1",
		TeamID:                phaseTeamID,
		ChannelID:             "channel1",
		OwnerUserID:           phaseOwner,
		ParticipantIDs:        []string{phaseOwner, phaseMember},
		CreateAt:              phaseCreated,
		CurrentStatus:         app.StatusInProgress,
		Type:                  app.RunTypePlaybook,
		UseChecklistsAsPhases: true,
		Checklists: []app.Checklist{
			{ID: "c1", Title: "Triage", Items: []app.ChecklistItem{{ID: "a", Title: "a", State: app.ChecklistItemStateOpen}}},
			{ID: "c2", Title: "Containment", Items: []app.ChecklistItem{{ID: "b", Title: "b", State: app.ChecklistItemStateOpen}}},
		},
		TimelineEvents: []app.TimelineEvent{phaseStartedEvent("c1", "Triage")},
	}
}

func customPhasesRun() *app.PlaybookRun {
	run := taskListPhasesRun()
	run.UseChecklistsAsPhases = false
	run.CustomPhases = []app.CustomPhase{{ID: "p1", Title: "Draft"}, {ID: "p2", Title: "Review"}}
	run.TimelineEvents = []app.TimelineEvent{phaseStartedEvent("p1", "Draft")}
	return run
}

func phaseStartedEvent(id, title string) app.TimelineEvent {
	return app.TimelineEvent{
		ID: model.NewId(), PlaybookRunID: phaseRunID, EventType: app.PhaseStarted, EventAt: phaseCreated, CreateAt: phaseCreated,
		Details: `{"checklist_id":"` + id + `","title":"` + title + `","source":"automatic"}`,
	}
}

func finishedRun(run *app.PlaybookRun) *app.PlaybookRun {
	run.CurrentStatus = app.StatusFinished
	run.EndAt = 5000
	return run
}

func TestSetPhaseHandler(t *testing.T) {
	setPhase := func(t *testing.T, run *app.PlaybookRun, userID, body string) (*phaseRunStore, int) {
		t.Helper()
		handler, store := newPhaseRunHandler(t, run)
		rec := callHandler(t, handler.setPhase, http.MethodPut, "/runs/"+phaseRunID+"/phase", userID, body, map[string]string{"id": phaseRunID})
		return store, rec.Code
	}

	t.Run("200: the owner takes over the current phase", func(t *testing.T) {
		store, code := setPhase(t, taskListPhasesRun(), phaseOwner, `{"checklist_id": "c2"}`)

		require.Equal(t, http.StatusOK, code)
		require.Len(t, store.commits, 1)
		assert.Equal(t, "c2", store.commits[0].Override.ChecklistID)
		assert.Equal(t, phaseOwner, store.commits[0].Override.SetBy)
		assert.Equal(t, []string{"current_phase_changed", "phase_started"}, eventTypesOf(store.events()))
	})

	t.Run("200: a system admin who does not own the run can", func(t *testing.T) {
		store, code := setPhase(t, taskListPhasesRun(), phaseAdmin, `{"checklist_id": "c2"}`)

		require.Equal(t, http.StatusOK, code)
		assert.Len(t, store.commits, 1)
	})

	t.Run("200 without a write: the phase is already the one set", func(t *testing.T) {
		run := taskListPhasesRun()
		run.PhaseOverrideChecklistID = "c2"
		store, code := setPhase(t, run, phaseOwner, `{"checklist_id": "c2"}`)

		require.Equal(t, http.StatusOK, code)
		assert.Empty(t, store.commits)
	})

	for name, tc := range map[string]struct {
		run  *app.PlaybookRun
		body string
	}{
		"an unknown task list":                   {taskListPhasesRun(), `{"checklist_id": "nope"}`},
		"a run that does not use its task lists": {customPhasesRun(), `{"checklist_id": "c2"}`},
		"a finished run":                         {finishedRun(taskListPhasesRun()), `{"checklist_id": "c2"}`},
		"a body that is not JSON":                {taskListPhasesRun(), `{`},
	} {
		t.Run("400: "+name, func(t *testing.T) {
			store, code := setPhase(t, tc.run, phaseOwner, tc.body)

			assert.Equal(t, http.StatusBadRequest, code)
			assert.Empty(t, store.commits)
		})
	}

	t.Run("400: the run was finished after it was loaded", func(t *testing.T) {
		handler, store := newPhaseRunHandler(t, taskListPhasesRun())
		store.finished = true

		rec := callHandler(t, handler.setPhase, http.MethodPut, "/runs/"+phaseRunID+"/phase", phaseOwner, `{"checklist_id": "c2"}`, map[string]string{"id": phaseRunID})

		assert.Equal(t, http.StatusBadRequest, rec.Code)
		assert.Empty(t, store.commits)
	})

	t.Run("403: a participant who is neither owner nor admin", func(t *testing.T) {
		store, code := setPhase(t, taskListPhasesRun(), phaseMember, `{"checklist_id": "c2"}`)

		assert.Equal(t, http.StatusForbidden, code)
		assert.Empty(t, store.commits)
	})

	t.Run("409: someone else changed the phases at the same time", func(t *testing.T) {
		handler, store := newPhaseRunHandler(t, taskListPhasesRun())
		store.stale = store.run.Clone()
		store.run.PhaseLedgerToken = "moved meanwhile"

		rec := callHandler(t, handler.setPhase, http.MethodPut, "/runs/"+phaseRunID+"/phase", phaseOwner, `{"checklist_id": "c2"}`, map[string]string{"id": phaseRunID})

		assert.Equal(t, http.StatusConflict, rec.Code)
		assert.Empty(t, store.commits)
	})
}

func TestMoveToNextPhaseHandler(t *testing.T) {
	move := func(t *testing.T, run *app.PlaybookRun, userID, body string) (*phaseRunStore, int) {
		t.Helper()
		handler, store := newPhaseRunHandler(t, run)
		rec := callHandler(t, handler.moveToNextPhase, http.MethodPost, "/runs/"+phaseRunID+"/phases/move", userID, body, map[string]string{"id": phaseRunID})
		return store, rec.Code
	}

	t.Run("200: without a body the phase it leaves is finished", func(t *testing.T) {
		store, code := move(t, customPhasesRun(), phaseOwner, "")

		require.Equal(t, http.StatusOK, code)
		require.Len(t, store.commits, 1, "the move is written at once")
		assert.Equal(t, []string{"phase_done", "current_phase_changed", "phase_started"}, eventTypesOf(store.events()))
	})

	t.Run("200: close_current false keeps the phase it leaves open", func(t *testing.T) {
		store, code := move(t, customPhasesRun(), phaseOwner, `{"close_current": false}`)

		require.Equal(t, http.StatusOK, code)
		assert.Equal(t, []string{"current_phase_changed", "phase_started"}, eventTypesOf(store.events()))
	})

	t.Run("200: a system admin who does not own the run can", func(t *testing.T) {
		_, code := move(t, customPhasesRun(), phaseAdmin, "")

		assert.Equal(t, http.StatusOK, code)
	})

	lastPhase := customPhasesRun()
	lastPhase.TimelineEvents = append(lastPhase.TimelineEvents, phaseStartedEvent("p2", "Review"))

	for name, tc := range map[string]struct {
		run  *app.PlaybookRun
		body string
	}{
		"a run without custom phases": {taskListPhasesRun(), ""},
		"a finished run":              {finishedRun(customPhasesRun()), ""},
		"moving past the last phase":  {lastPhase, ""},
		"a body that is not JSON":     {customPhasesRun(), `{`},
	} {
		t.Run("400: "+name, func(t *testing.T) {
			store, code := move(t, tc.run, phaseOwner, tc.body)

			assert.Equal(t, http.StatusBadRequest, code)
			assert.Empty(t, store.commits)
		})
	}

	t.Run("403: a participant who is neither owner nor admin", func(t *testing.T) {
		store, code := move(t, customPhasesRun(), phaseMember, "")

		assert.Equal(t, http.StatusForbidden, code)
		assert.Empty(t, store.commits)
	})

	t.Run("409: a second click of the same move", func(t *testing.T) {
		handler, store := newPhaseRunHandler(t, customPhasesRun())
		// Both clicks load the run before either is written.
		store.stale = store.run.Clone()
		vars := map[string]string{"id": phaseRunID}

		first := callHandler(t, handler.moveToNextPhase, http.MethodPost, "/runs/"+phaseRunID+"/phases/move", phaseOwner, "", vars)
		second := callHandler(t, handler.moveToNextPhase, http.MethodPost, "/runs/"+phaseRunID+"/phases/move", phaseOwner, "", vars)

		assert.Equal(t, http.StatusOK, first.Code)
		assert.Equal(t, http.StatusConflict, second.Code)
		assert.Len(t, store.commits, 1)
	})

	t.Run("409: a second move from the same phase that loads the run after the first is written", func(t *testing.T) {
		handler, store := newPhaseRunHandler(t, customPhasesRun())
		vars := map[string]string{"id": phaseRunID}
		body := `{"expected_current_phase_id": "p1"}`

		first := callHandler(t, handler.moveToNextPhase, http.MethodPost, "/runs/"+phaseRunID+"/phases/move", phaseOwner, body, vars)
		second := callHandler(t, handler.moveToNextPhase, http.MethodPost, "/runs/"+phaseRunID+"/phases/move", phaseOwner, body, vars)

		assert.Equal(t, http.StatusOK, first.Code)
		assert.Equal(t, http.StatusConflict, second.Code)
		require.Len(t, store.commits, 1)
		assert.Equal(t, []string{"phase_done", "current_phase_changed", "phase_started"}, eventTypesOf(store.events()))
	})

	t.Run("200: moves twice when each move names the phase it leaves", func(t *testing.T) {
		run := customPhasesRun()
		run.CustomPhases = append(run.CustomPhases, app.CustomPhase{ID: "p3", Title: "Wrap up"})
		handler, store := newPhaseRunHandler(t, run)
		vars := map[string]string{"id": phaseRunID}

		first := callHandler(t, handler.moveToNextPhase, http.MethodPost, "/runs/"+phaseRunID+"/phases/move", phaseOwner, `{"expected_current_phase_id": "p1"}`, vars)
		second := callHandler(t, handler.moveToNextPhase, http.MethodPost, "/runs/"+phaseRunID+"/phases/move", phaseOwner, `{"expected_current_phase_id": "p2"}`, vars)

		assert.Equal(t, http.StatusOK, first.Code)
		assert.Equal(t, http.StatusOK, second.Code)
		assert.Len(t, store.commits, 2)
	})
}

func TestSetPhaseStateHandler(t *testing.T) {
	setState := func(t *testing.T, run *app.PlaybookRun, userID, phaseID, body string) (*phaseRunStore, int) {
		t.Helper()
		handler, store := newPhaseRunHandler(t, run)
		rec := callHandler(t, handler.setPhaseState, http.MethodPut, "/runs/"+phaseRunID+"/phases/"+phaseID+"/state", userID, body, map[string]string{"id": phaseRunID, "phaseID": phaseID})
		return store, rec.Code
	}

	t.Run("200: marks a started phase done", func(t *testing.T) {
		store, code := setState(t, customPhasesRun(), phaseOwner, "p1", `{"state": "done"}`)

		require.Equal(t, http.StatusOK, code)
		assert.Equal(t, []string{"phase_done"}, eventTypesOf(store.events()))
	})

	t.Run("200 without a write: reopening a phase that is going", func(t *testing.T) {
		store, code := setState(t, customPhasesRun(), phaseOwner, "p1", `{"state": "started"}`)

		require.Equal(t, http.StatusOK, code)
		assert.Empty(t, store.commits)
	})

	t.Run("200: a system admin who does not own the run can", func(t *testing.T) {
		_, code := setState(t, customPhasesRun(), phaseAdmin, "p1", `{"state": "done"}`)

		assert.Equal(t, http.StatusOK, code)
	})

	for name, tc := range map[string]struct {
		run     *app.PlaybookRun
		phaseID string
		body    string
	}{
		"finishing a phase that has not started": {customPhasesRun(), "p2", `{"state": "done"}`},
		"reopening a phase that has not started": {customPhasesRun(), "p2", `{"state": "started"}`},
		"an unknown phase":                       {customPhasesRun(), "nope", `{"state": "done"}`},
		"a state that is not done or started":    {customPhasesRun(), "p1", `{"state": "skipped"}`},
		"a body that is not JSON":                {customPhasesRun(), "p1", `{`},
		"a run without custom phases":            {taskListPhasesRun(), "c1", `{"state": "done"}`},
		"a finished run":                         {finishedRun(customPhasesRun()), "p1", `{"state": "done"}`},
	} {
		t.Run("400: "+name, func(t *testing.T) {
			store, code := setState(t, tc.run, phaseOwner, tc.phaseID, tc.body)

			assert.Equal(t, http.StatusBadRequest, code)
			assert.Empty(t, store.commits)
		})
	}

	t.Run("403: a participant who is neither owner nor admin", func(t *testing.T) {
		store, code := setState(t, customPhasesRun(), phaseMember, "p1", `{"state": "done"}`)

		assert.Equal(t, http.StatusForbidden, code)
		assert.Empty(t, store.commits)
	})

	t.Run("409: someone else changed the phases at the same time", func(t *testing.T) {
		handler, store := newPhaseRunHandler(t, customPhasesRun())
		store.stale = store.run.Clone()
		store.run.PhaseLedgerToken = "moved meanwhile"

		rec := callHandler(t, handler.setPhaseState, http.MethodPut, "/runs/"+phaseRunID+"/phases/p1/state", phaseOwner, `{"state": "done"}`, map[string]string{"id": phaseRunID, "phaseID": "p1"})

		assert.Equal(t, http.StatusConflict, rec.Code)
		assert.Empty(t, store.commits)
	})
}

func TestGetPlaybookRunPhases(t *testing.T) {
	get := func(t *testing.T, run *app.PlaybookRun, userID string) (*phaseRunStore, int, map[string]json.RawMessage) {
		t.Helper()
		handler, store := newPhaseRunHandler(t, run)
		rec := callHandler(t, handler.getPlaybookRun, http.MethodGet, "/runs/"+phaseRunID, userID, "", map[string]string{"id": phaseRunID})
		var body map[string]json.RawMessage
		if rec.Code == http.StatusOK {
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		}
		return store, rec.Code, body
	}

	t.Run("200: a run with phases is returned with them", func(t *testing.T) {
		run := customPhasesRun()
		run.TimelineEvents = nil
		store, code, body := get(t, run, phaseOwner)

		require.Equal(t, http.StatusOK, code)
		var phases []app.RunPhase
		require.NoError(t, json.Unmarshal(body["phases"], &phases))
		require.Len(t, phases, 2)
		assert.Equal(t, app.PhaseStatusStarted, phases[0].Status)
		assert.True(t, phases[0].Current)
		assert.Equal(t, app.PhaseStatusNotStarted, phases[1].Status)
		assert.Equal(t, []string{"phase_started"}, eventTypesOf(store.events()), "the run's start in its first phase was recorded on the way")
	})

	t.Run("200: a run without phases has none", func(t *testing.T) {
		run := taskListPhasesRun()
		run.UseChecklistsAsPhases = false
		_, code, body := get(t, run, phaseOwner)

		require.Equal(t, http.StatusOK, code)
		_, hasPhases := body["phases"]
		assert.False(t, hasPhases)
	})

	t.Run("200: the override of a task list run is shown", func(t *testing.T) {
		run := taskListPhasesRun()
		run.PhaseOverrideChecklistID = "c2"
		run.PhaseOverrideSetBy = phaseOwner
		run.PhaseOverrideSetAt = 2000
		_, code, body := get(t, run, phaseOwner)

		require.Equal(t, http.StatusOK, code)
		var override app.PhaseOverride
		require.NoError(t, json.Unmarshal(body["phase_override"], &override))
		assert.Equal(t, app.PhaseOverride{ChecklistID: "c2", SetBy: phaseOwner, SetAt: 2000}, override)
	})

	t.Run("403: someone who cannot see the run", func(t *testing.T) {
		store, code, _ := get(t, customPhasesRun(), "stranger")

		assert.Equal(t, http.StatusForbidden, code)
		assert.Empty(t, store.commits)
	})
}

func TestTaskWriteOnARunThatFinishedMeanwhile(t *testing.T) {
	handler, store := newPhaseRunHandler(t, taskListPhasesRun())
	store.finished = true

	rec := callHandler(t, handler.checklistSkip, http.MethodPut, "/runs/"+phaseRunID+"/checklists/0/skip", phaseOwner, "", map[string]string{"id": phaseRunID, "checklist": "0"})

	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), "cannot modify a finished run")
}
