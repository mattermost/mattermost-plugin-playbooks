// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package app

import (
	"errors"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin/plugintest"
	"github.com/mattermost/mattermost/server/public/pluginapi"

	mock_bot "github.com/mattermost/mattermost-plugin-playbooks/server/bot/mocks"
)

// newGroupAssigneeHarness builds a PlaybookRunServiceImpl wired with stub store/config and a mock
// pluginAPI + poster, returning the pieces a test needs to set expectations and assert results.
// The run's TeamID is left empty by callers so the websocket fan-out stays on the channel-scoped
// path (only PublishWebsocketEventToChannelReliable, mocked below) and never touches viewer filtering.
func newGroupAssigneeHarness(t *testing.T, run *PlaybookRun) (*PlaybookRunServiceImpl, *stubRunStoreForCheckedState, *plugintest.API, *mock_bot.MockPoster) {
	t.Helper()

	store := &stubRunStoreForCheckedState{
		stubRunStoreGetOnly: stubRunStoreGetOnly{run: run},
	}
	mockAPI := &plugintest.API{}
	mockAPI.On("LogAuditRec", mock.Anything).Return().Maybe()
	mockAPI.On("GetChannelMembersByIds", mock.Anything, mock.Anything).Return(model.ChannelMembers{}, nil).Maybe()
	// Group members pass the run-view check that now gates the assignment DM (channel-scoped run).
	mockAPI.On("HasPermissionToChannel", mock.Anything, mock.Anything, mock.Anything).Return(true).Maybe()
	t.Cleanup(func() { mockAPI.AssertExpectations(t) })

	ctrl := gomock.NewController(t)
	poster := mock_bot.NewMockPoster(ctrl)
	poster.EXPECT().PublishWebsocketEventToChannelReliable(gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()

	svc := &PlaybookRunServiceImpl{
		store:          store,
		api:            mockAPI,
		pluginAPI:      pluginapi.NewClient(mockAPI, nil),
		configService:  &stubConfigService{},
		licenseChecker: &stubLicenseCheckerNoAttributes{},
		poster:         poster,
	}
	// svc is wired as the permissions runService so RunView (now gating the assignment DM) can
	// re-fetch the run through the stub store.
	svc.permissions = NewPermissionsService(nil, svc, svc.pluginAPI, svc.configService, svc.licenseChecker)

	return svc, store, mockAPI, poster
}

func groupAssigneeRun() *PlaybookRun {
	return &PlaybookRun{
		ID:             "run-1",
		ChannelID:      "channel-1",
		TeamID:         "",
		OwnerUserID:    "owner-1",
		ParticipantIDs: []string{"owner-1", "user-2", "user-3"},
		Checklists: []Checklist{{
			ID:    "cl-1",
			Title: "Tasks",
			Items: []ChecklistItem{{
				ID:    "item-1",
				Title: "Review deploy",
			}},
		}},
	}
}

func TestSetGroupAssignee(t *testing.T) {
	t.Run("assigns the group, DMs each member, and records a timeline event", func(t *testing.T) {
		run := groupAssigneeRun()
		svc, store, mockAPI, poster := newGroupAssigneeHarness(t, run)

		mockAPI.On("GetGroup", "group-1").Return(&model.Group{
			Id:             "group-1",
			DisplayName:    "Core Reviewers",
			AllowReference: true,
		}, nil)
		mockAPI.On("GetUser", "user-1").Return(&model.User{Id: "user-1", Username: "alice"}, nil)
		mockAPI.On("GetGroupMemberUsers", "group-1", 0, 1000).Return([]*model.User{
			{Id: "user-2"},
			{Id: "user-3"},
		}, nil)

		// Both members are already participants, so no AddParticipants call; each still gets a DM.
		poster.EXPECT().DM("user-2", gomock.Any()).Return(nil).Times(1)
		poster.EXPECT().DM("user-3", gomock.Any()).Return(nil).Times(1)

		err := svc.SetGroupAssignee(run.ID, "user-1", 0, 0, "group-1")
		require.NoError(t, err)

		require.Equal(t, 1, store.updateCalls)
		require.NotNil(t, store.updatedRun)
		item := store.updatedRun.Checklists[0].Items[0]
		assert.Equal(t, AssigneeTypeGroup, item.AssigneeType)
		assert.Equal(t, "group-1", item.AssigneeGroupID)
		assert.Empty(t, item.AssigneeID)
		assert.Empty(t, item.AssigneePropertyFieldID)
		assert.NotZero(t, item.AssigneeModified)

		require.Len(t, store.timelineEvents, 1)
		assert.Equal(t, AssigneeChanged, store.timelineEvents[0].EventType)
		assert.Contains(t, store.timelineEvents[0].Summary, "Core Reviewers")
	})

	t.Run("is a no-op without re-DMing members when already assigned to the same group", func(t *testing.T) {
		run := groupAssigneeRun() // members user-2 and user-3 are already participants
		run.Checklists[0].Items[0].AssigneeType = AssigneeTypeGroup
		run.Checklists[0].Items[0].AssigneeGroupID = "group-1"
		svc, store, mockAPI, _ := newGroupAssigneeHarness(t, run)

		mockAPI.On("GetGroup", "group-1").Return(&model.Group{
			Id:             "group-1",
			DisplayName:    "Core Reviewers",
			AllowReference: true,
		}, nil)
		// The retry reconciles members, but all are already participants, so nobody is
		// re-added or re-DMed (no poster.DM expectation is set, so any DM fails the test).
		mockAPI.On("GetGroupMemberUsers", "group-1", 0, 1000).Return([]*model.User{
			{Id: "user-2"},
			{Id: "user-3"},
		}, nil)

		err := svc.SetGroupAssignee(run.ID, "user-1", 0, 0, "group-1")
		require.NoError(t, err)
		assert.Equal(t, 0, store.updateCalls, "the assignment must not be re-committed")
		assert.Empty(t, store.timelineEvents, "a no-op retry must not record a timeline event")
	})

	t.Run("rejects an empty group ID", func(t *testing.T) {
		run := groupAssigneeRun()
		svc, store, _, _ := newGroupAssigneeHarness(t, run)

		err := svc.SetGroupAssignee(run.ID, "user-1", 0, 0, "")
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrMalformedPlaybookRun)
		assert.Equal(t, 0, store.updateCalls)
	})

	t.Run("rejects a group that cannot be resolved", func(t *testing.T) {
		run := groupAssigneeRun()
		svc, store, mockAPI, _ := newGroupAssigneeHarness(t, run)

		mockAPI.On("GetGroup", "group-1").Return(nil, model.NewAppError("GetGroup", "not_found", nil, "", 404))

		err := svc.SetGroupAssignee(run.ID, "user-1", 0, 0, "group-1")
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrMalformedPlaybookRun, "an unknown group is a client error (400), not a server error")
		assert.Equal(t, 0, store.updateCalls)
	})

	t.Run("rejects a non-referenceable group", func(t *testing.T) {
		run := groupAssigneeRun()
		svc, store, mockAPI, _ := newGroupAssigneeHarness(t, run)

		mockAPI.On("GetGroup", "group-1").Return(&model.Group{
			Id:             "group-1",
			DisplayName:    "Hidden",
			AllowReference: false,
		}, nil)

		err := svc.SetGroupAssignee(run.ID, "user-1", 0, 0, "group-1")
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrMalformedPlaybookRun)
		assert.Equal(t, 0, store.updateCalls)
	})

	t.Run("does not commit the assignment when member lookup fails", func(t *testing.T) {
		run := groupAssigneeRun()
		svc, store, mockAPI, _ := newGroupAssigneeHarness(t, run)

		mockAPI.On("GetGroup", "group-1").Return(&model.Group{
			Id:             "group-1",
			DisplayName:    "Core Reviewers",
			AllowReference: true,
		}, nil)
		mockAPI.On("GetGroupMemberUsers", "group-1", 0, 1000).Return([]*model.User(nil), model.NewAppError("GetGroupMemberUsers", "boom", nil, "", 500))

		err := svc.SetGroupAssignee(run.ID, "user-1", 0, 0, "group-1")
		require.Error(t, err)
		assert.Equal(t, 0, store.updateCalls, "a membership-lookup failure must leave the assignment uncommitted")
	})

	t.Run("still delivers the assignment update when the timeline event fails", func(t *testing.T) {
		run := groupAssigneeRun()
		svc, store, mockAPI, poster := newGroupAssigneeHarness(t, run)
		store.timelineErr = errors.New("timeline store down")

		mockAPI.On("GetGroup", "group-1").Return(&model.Group{
			Id:             "group-1",
			DisplayName:    "Core Reviewers",
			AllowReference: true,
		}, nil)
		mockAPI.On("GetUser", "user-1").Return(&model.User{Id: "user-1", Username: "alice"}, nil)
		mockAPI.On("GetGroupMemberUsers", "group-1", 0, 1000).Return([]*model.User{{Id: "user-2"}}, nil)
		poster.EXPECT().DM("user-2", gomock.Any()).Return(nil).Times(1)

		// The method sends the websocket update immediately before returning, so a nil error
		// here proves the committed assignment was still broadcast despite the timeline failure.
		err := svc.SetGroupAssignee(run.ID, "user-1", 0, 0, "group-1")
		require.NoError(t, err, "a timeline-event failure must not fail a committed assignment")
		require.Equal(t, 1, store.updateCalls)
		require.Len(t, store.timelineEvents, 1, "the timeline write must have been attempted")
		assert.Equal(t, AssigneeTypeGroup, store.updatedRun.Checklists[0].Items[0].AssigneeType)
	})

	t.Run("a same-group retry re-adds and DMs only members that are not yet participants", func(t *testing.T) {
		run := groupAssigneeRun()
		run.Checklists[0].Items[0].AssigneeType = AssigneeTypeGroup
		run.Checklists[0].Items[0].AssigneeGroupID = "group-1"
		// user-3 was dropped from the group earlier (a prior add failed): it is a member but not
		// yet a participant. user-2 is already a participant from the first assignment.
		run.ParticipantIDs = []string{"owner-1", "user-2"}
		svc, store, mockAPI, poster := newGroupAssigneeHarness(t, run)

		mockAPI.On("GetGroup", "group-1").Return(&model.Group{
			Id:             "group-1",
			DisplayName:    "Core Reviewers",
			AllowReference: true,
		}, nil)
		mockAPI.On("GetGroupMemberUsers", "group-1", 0, 1000).Return([]*model.User{
			{Id: "user-2"},
			{Id: "user-3"},
		}, nil)
		mockAPI.On("GetUser", "user-1").Return(&model.User{Id: "user-1", Username: "alice"}, nil)
		mockAPI.On("GetUser", "user-3").Return(&model.User{Id: "user-3", Username: "carol"}, nil)
		mockAPI.On("GetChannelMember", "channel-1", "user-3").Return(&model.ChannelMember{ChannelId: "channel-1", UserId: "user-3"}, nil)
		mockAPI.On("GetChannel", "channel-1").Return(&model.Channel{Id: "channel-1"}, nil)

		// Only the missing member is re-added and DMed; the existing participant is left alone.
		poster.EXPECT().DM("user-3", gomock.Any()).Return(nil).Times(1)
		poster.EXPECT().PublishWebsocketEventToUserReliable(gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()

		err := svc.SetGroupAssignee(run.ID, "user-1", 0, 0, "group-1")
		require.NoError(t, err)
		assert.Equal(t, 0, store.updateCalls, "a retry must not re-commit the assignment")
		assert.Equal(t, []string{"user-3"}, store.addedParticipants, "only the missing member is re-added")
		assert.Contains(t, store.run.ParticipantIDs, "user-3", "the repaired member is now a participant")
	})

	t.Run("clears a stale assignee-only-complete lock inherited from a prior assignee", func(t *testing.T) {
		run := groupAssigneeRun()
		run.Checklists[0].Items[0].AssigneeID = "user-9"
		run.Checklists[0].Items[0].AssigneeOnlyComplete = true
		svc, store, mockAPI, poster := newGroupAssigneeHarness(t, run)

		mockAPI.On("GetGroup", "group-1").Return(&model.Group{Id: "group-1", DisplayName: "Core Reviewers", AllowReference: true}, nil)
		mockAPI.On("GetUser", "owner-1").Return(&model.User{Id: "owner-1", Username: "owner"}, nil)
		mockAPI.On("GetGroupMemberUsers", "group-1", 0, 1000).Return([]*model.User{{Id: "user-2"}}, nil)
		poster.EXPECT().DM("user-2", gomock.Any()).Return(nil).AnyTimes()

		// The run owner is allowed to reassign a locked task.
		err := svc.SetGroupAssignee(run.ID, "owner-1", 0, 0, "group-1")
		require.NoError(t, err)
		require.Equal(t, 1, store.updateCalls)
		assert.False(t, store.updatedRun.Checklists[0].Items[0].AssigneeOnlyComplete, "an inherited lock must be cleared on group assignment")
	})
}

// TestSetGroupAssignee_DMGatedByRunView verifies the assignment DM is skipped for a group member
// who cannot view the run (e.g. still in ParticipantIDs but no longer on the team).
func TestSetGroupAssignee_DMGatedByRunView(t *testing.T) {
	run := groupAssigneeRun() // channel-scoped (empty TeamID) so RunView uses the channel-read check
	// Both members are already participants, so SetGroupAssignee only DMs them (no AddParticipants).
	run.ParticipantIDs = []string{"owner-1", "viewer", "blocked"}

	store := &stubRunStoreForCheckedState{stubRunStoreGetOnly: stubRunStoreGetOnly{run: run}}
	mockAPI := &plugintest.API{}
	mockAPI.On("LogAuditRec", mock.Anything).Return().Maybe()
	mockAPI.On("GetChannelMembersByIds", mock.Anything, mock.Anything).Return(model.ChannelMembers{}, nil).Maybe()
	mockAPI.On("GetGroup", "group-1").Return(&model.Group{Id: "group-1", DisplayName: "Core Reviewers", AllowReference: true}, nil)
	mockAPI.On("GetUser", "actor").Return(&model.User{Id: "actor", Username: "actor"}, nil)
	mockAPI.On("GetGroupMemberUsers", "group-1", 0, 1000).Return([]*model.User{{Id: "viewer"}, {Id: "blocked"}}, nil)
	// RunView (channel-scoped): "viewer" can read the channel, "blocked" cannot.
	mockAPI.On("HasPermissionToChannel", "viewer", "channel-1", mock.Anything).Return(true)
	mockAPI.On("HasPermissionToChannel", "blocked", "channel-1", mock.Anything).Return(false)
	t.Cleanup(func() { mockAPI.AssertExpectations(t) })

	ctrl := gomock.NewController(t)
	poster := mock_bot.NewMockPoster(ctrl)
	poster.EXPECT().PublishWebsocketEventToChannelReliable(gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
	poster.EXPECT().DM("viewer", gomock.Any()).Return(nil).Times(1)
	// "blocked" must receive NO DM — any call here fails the test.

	svc := &PlaybookRunServiceImpl{
		store:          store,
		api:            mockAPI,
		pluginAPI:      pluginapi.NewClient(mockAPI, nil),
		configService:  &stubConfigService{},
		licenseChecker: &stubLicenseCheckerNoAttributes{},
		poster:         poster,
	}
	svc.permissions = NewPermissionsService(nil, svc, svc.pluginAPI, svc.configService, svc.licenseChecker)

	require.NoError(t, svc.SetGroupAssignee(run.ID, "actor", 0, 0, "group-1"))
}

func TestResolveGroupMemberIDs(t *testing.T) {
	t.Run("returns all member IDs on a single page", func(t *testing.T) {
		mockAPI := &plugintest.API{}
		t.Cleanup(func() { mockAPI.AssertExpectations(t) })
		mockAPI.On("GetGroupMemberUsers", "group-1", 0, 1000).Return([]*model.User{
			{Id: "user-2"},
			{Id: "user-3"},
		}, nil)

		svc := &PlaybookRunServiceImpl{pluginAPI: pluginapi.NewClient(mockAPI, nil)}

		ids, err := svc.resolveGroupMemberIDs("group-1")
		require.NoError(t, err)
		assert.Equal(t, []string{"user-2", "user-3"}, ids)
	})

	t.Run("propagates the group membership lookup error", func(t *testing.T) {
		mockAPI := &plugintest.API{}
		t.Cleanup(func() { mockAPI.AssertExpectations(t) })
		mockAPI.On("GetGroupMemberUsers", "group-1", 0, 1000).Return([]*model.User(nil), model.NewAppError("GetGroupMemberUsers", "boom", nil, "", 500))

		svc := &PlaybookRunServiceImpl{pluginAPI: pluginapi.NewClient(mockAPI, nil)}

		_, err := svc.resolveGroupMemberIDs("group-1")
		require.Error(t, err)
	})
}

// stubRunStoreCapturingGroups records the arguments passed to GetRunsWithAssignedTasks so the
// service-level group resolution can be asserted.
type stubRunStoreCapturingGroups struct {
	stubRunStoreGetOnly
	gotUserID   string
	gotGroupIDs []string
}

func (s *stubRunStoreCapturingGroups) GetRunsWithAssignedTasks(userID string, groupIDs []string) ([]AssignedRun, error) {
	s.gotUserID = userID
	s.gotGroupIDs = groupIDs
	return nil, nil
}

func TestGetRunsWithAssignedTasks_ResolvesGroups(t *testing.T) {
	t.Run("passes the user's group IDs to the store", func(t *testing.T) {
		mockAPI := &plugintest.API{}
		t.Cleanup(func() { mockAPI.AssertExpectations(t) })
		mockAPI.On("GetGroupsForUser", "user-1").Return([]*model.Group{{Id: "g1"}, {Id: "g2"}}, nil)

		store := &stubRunStoreCapturingGroups{}
		svc := &PlaybookRunServiceImpl{store: store, pluginAPI: pluginapi.NewClient(mockAPI, nil)}

		_, err := svc.GetRunsWithAssignedTasks("user-1")
		require.NoError(t, err)
		assert.Equal(t, "user-1", store.gotUserID)
		assert.Equal(t, []string{"g1", "g2"}, store.gotGroupIDs)
	})

	t.Run("still queries direct assignments when the group lookup fails", func(t *testing.T) {
		mockAPI := &plugintest.API{}
		t.Cleanup(func() { mockAPI.AssertExpectations(t) })
		mockAPI.On("GetGroupsForUser", "user-1").Return([]*model.Group(nil), model.NewAppError("GetGroupsForUser", "boom", nil, "", 500))

		store := &stubRunStoreCapturingGroups{}
		svc := &PlaybookRunServiceImpl{store: store, pluginAPI: pluginapi.NewClient(mockAPI, nil)}

		_, err := svc.GetRunsWithAssignedTasks("user-1")
		require.NoError(t, err)
		assert.Equal(t, "user-1", store.gotUserID)
		assert.Empty(t, store.gotGroupIDs)
	})
}

// stubRunStoreForDigest returns a fixed set of assigned runs and serves the full run per ID so the
// permission filter in GetRunsWithAssignedTasks can resolve each run.
type stubRunStoreForDigest struct {
	stubRunStoreGetOnly
	assigned []AssignedRun
	runsByID map[string]*PlaybookRun
}

func (s *stubRunStoreForDigest) GetRunsWithAssignedTasks(_ string, _ []string) ([]AssignedRun, error) {
	return s.assigned, nil
}

func (s *stubRunStoreForDigest) GetPlaybookRun(id string) (*PlaybookRun, error) {
	return s.runsByID[id], nil
}

func TestGetRunsWithAssignedTasks_FiltersByViewPermission(t *testing.T) {
	// user-1 can view the team of run-allowed (owner) but not run-denied's team.
	store := &stubRunStoreForDigest{
		assigned: []AssignedRun{
			{PlaybookRunID: "run-allowed"},
			{PlaybookRunID: "run-denied"},
		},
		runsByID: map[string]*PlaybookRun{
			"run-allowed": {ID: "run-allowed", TeamID: "team-allowed", OwnerUserID: "user-1"},
			"run-denied":  {ID: "run-denied", TeamID: "team-denied", OwnerUserID: "someone-else"},
		},
	}

	mockAPI := &plugintest.API{}
	t.Cleanup(func() { mockAPI.AssertExpectations(t) })
	mockAPI.On("GetGroupsForUser", "user-1").Return([]*model.Group{}, nil)
	mockAPI.On("HasPermissionToTeam", "user-1", "team-allowed", mock.Anything).Return(true)
	mockAPI.On("HasPermissionToTeam", "user-1", "team-denied", mock.Anything).Return(false)

	svc := &PlaybookRunServiceImpl{
		store:          store,
		pluginAPI:      pluginapi.NewClient(mockAPI, nil),
		configService:  &stubConfigService{},
		licenseChecker: &stubLicenseCheckerNoAttributes{},
	}
	svc.permissions = NewPermissionsService(nil, svc, svc.pluginAPI, svc.configService, svc.licenseChecker)

	runs, err := svc.GetRunsWithAssignedTasks("user-1")
	require.NoError(t, err)
	require.Len(t, runs, 1, "the run the user cannot view must be filtered out")
	assert.Equal(t, "run-allowed", runs[0].PlaybookRunID)
}

func TestSetAssigneeOnlyComplete_RejectsGroupTask(t *testing.T) {
	run := groupAssigneeRun()
	run.Checklists[0].Items[0].AssigneeType = AssigneeTypeGroup
	run.Checklists[0].Items[0].AssigneeGroupID = "group-1"
	svc, store, _, _ := newGroupAssigneeHarness(t, run)

	err := svc.SetAssigneeOnlyComplete(run.ID, "user-1", 0, 0, true)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrMalformedPlaybookRun)
	assert.Equal(t, 0, store.updateCalls, "an inert lock must not be stored on a group task")
}

func TestValidateChecklistItemAssignee(t *testing.T) {
	newSvc := func(api *plugintest.API) *PlaybookRunServiceImpl {
		return &PlaybookRunServiceImpl{pluginAPI: pluginapi.NewClient(api, nil)}
	}

	t.Run("accepts a specific-user item without touching the group API", func(t *testing.T) {
		api := &plugintest.API{}
		t.Cleanup(func() { api.AssertExpectations(t) })
		err := newSvc(api).validateChecklistItemAssignee(ChecklistItem{AssigneeType: AssigneeTypeSpecificUser, AssigneeID: "u1"})
		require.NoError(t, err)
	})

	t.Run("rejects an unknown assignee type", func(t *testing.T) {
		api := &plugintest.API{}
		t.Cleanup(func() { api.AssertExpectations(t) })
		err := newSvc(api).validateChecklistItemAssignee(ChecklistItem{AssigneeType: "bogus"})
		assert.ErrorIs(t, err, ErrMalformedPlaybookRun)
	})

	t.Run("rejects a group assignee with no group id", func(t *testing.T) {
		api := &plugintest.API{}
		t.Cleanup(func() { api.AssertExpectations(t) })
		err := newSvc(api).validateChecklistItemAssignee(ChecklistItem{AssigneeType: AssigneeTypeGroup})
		assert.ErrorIs(t, err, ErrMalformedPlaybookRun)
	})

	t.Run("rejects a non-referenceable group", func(t *testing.T) {
		api := &plugintest.API{}
		t.Cleanup(func() { api.AssertExpectations(t) })
		api.On("GetGroup", "group-1").Return(&model.Group{Id: "group-1", AllowReference: false}, nil)
		err := newSvc(api).validateChecklistItemAssignee(ChecklistItem{AssigneeType: AssigneeTypeGroup, AssigneeGroupID: "group-1"})
		assert.ErrorIs(t, err, ErrMalformedPlaybookRun)
	})

	t.Run("accepts a referenceable group", func(t *testing.T) {
		api := &plugintest.API{}
		t.Cleanup(func() { api.AssertExpectations(t) })
		api.On("GetGroup", "group-1").Return(&model.Group{Id: "group-1", AllowReference: true}, nil)
		err := newSvc(api).validateChecklistItemAssignee(ChecklistItem{AssigneeType: AssigneeTypeGroup, AssigneeGroupID: "group-1"})
		require.NoError(t, err)
	})

	t.Run("rejects a group assignee with the assignee-only-complete lock set", func(t *testing.T) {
		api := &plugintest.API{}
		t.Cleanup(func() { api.AssertExpectations(t) })
		// Rejected before any group lookup — the lock is unenforceable for groups.
		err := newSvc(api).validateChecklistItemAssignee(ChecklistItem{
			AssigneeType:         AssigneeTypeGroup,
			AssigneeGroupID:      "group-1",
			AssigneeOnlyComplete: true,
		})
		assert.ErrorIs(t, err, ErrMalformedPlaybookRun)
	})

	t.Run("rejects a group assignee that also carries a user assignee ID", func(t *testing.T) {
		api := &plugintest.API{}
		t.Cleanup(func() { api.AssertExpectations(t) })
		// Rejected before any group lookup — a group task must not also name a user, or the
		// digest would list it for that user even though they aren't a member.
		err := newSvc(api).validateChecklistItemAssignee(ChecklistItem{
			AssigneeType:    AssigneeTypeGroup,
			AssigneeGroupID: "group-1",
			AssigneeID:      "user-9",
		})
		assert.ErrorIs(t, err, ErrMalformedPlaybookRun)
	})
}
