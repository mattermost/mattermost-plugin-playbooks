// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package sqlstore

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/require"

	"github.com/mattermost/mattermost-plugin-playbooks/server/app"
	mock_sqlstore "github.com/mattermost/mattermost-plugin-playbooks/server/sqlstore/mocks"
	"github.com/mattermost/mattermost/server/public/model"
)

func TestPlaybookRunStore_CreateTimelineEvent(t *testing.T) {
	db := setupTestDB(t)
	iStore := setupPlaybookRunStore(t, db)
	store := setupSQLStore(t, db)
	setupChannelsTable(t, db)
	setupPostsTable(t, db)

	t.Run("Save and retrieve 4 timeline events", func(t *testing.T) {
		createAt := model.GetMillis()
		inc01 := NewBuilder(nil).
			WithName("playbook run 1").
			WithCreateAt(createAt).
			WithChecklists([]int{8}).
			ToPlaybookRun()

		playbookRun, err := iStore.CreatePlaybookRun(inc01)
		require.NoError(t, err)

		createPlaybookRunChannel(t, store, inc01)

		event1 := &app.TimelineEvent{
			PlaybookRunID: playbookRun.ID,
			CreateAt:      createAt,
			EventAt:       1234,
			EventType:     app.PlaybookRunCreated,
			Summary:       "this is a summary",
			Details:       "these are the details",
			PostID:        "testpostID",
			SubjectUserID: "testuserID",
			CreatorUserID: "testUserID2",
		}
		_, err = iStore.CreateTimelineEvent(event1)
		require.NoError(t, err)

		event2 := &app.TimelineEvent{
			PlaybookRunID: playbookRun.ID,
			CreateAt:      createAt + 1,
			EventAt:       1235,
			EventType:     app.AssigneeChanged,
			Summary:       "this is a summary",
			Details:       "these are the details",
			PostID:        "testpostID2",
			SubjectUserID: "testuserID",
			CreatorUserID: "testUserID2",
		}
		_, err = iStore.CreateTimelineEvent(event2)
		require.NoError(t, err)

		event3 := &app.TimelineEvent{
			PlaybookRunID: playbookRun.ID,
			CreateAt:      createAt + 2,
			EventAt:       1236,
			EventType:     app.StatusUpdated,
			Summary:       "this is a summary",
			Details:       "these are the details",
			PostID:        "testpostID3",
			SubjectUserID: "testuserID",
			CreatorUserID: "testUserID2",
		}
		_, err = iStore.CreateTimelineEvent(event3)
		require.NoError(t, err)

		event4 := &app.TimelineEvent{
			PlaybookRunID: playbookRun.ID,
			CreateAt:      createAt + 3,
			EventAt:       123734,
			EventType:     app.StatusUpdated,
			Summary:       "this is a summary",
			Details:       "these are the details",
			PostID:        "testpostID4",
			SubjectUserID: "testuserID",
			CreatorUserID: "testUserID2",
		}
		_, err = iStore.CreateTimelineEvent(event4)
		require.NoError(t, err)

		retPlaybookRun, err := iStore.GetPlaybookRun(playbookRun.ID)
		require.NoError(t, err)

		require.Len(t, retPlaybookRun.TimelineEvents, 4)
		require.Equal(t, *event1, retPlaybookRun.TimelineEvents[0])
		require.Equal(t, *event2, retPlaybookRun.TimelineEvents[1])
		require.Equal(t, *event3, retPlaybookRun.TimelineEvents[2])
		require.Equal(t, *event4, retPlaybookRun.TimelineEvents[3])
	})
}

func TestPlaybookRunStore_UpdateTimelineEvent(t *testing.T) {
	db := setupTestDB(t)
	iStore := setupPlaybookRunStore(t, db)
	store := setupSQLStore(t, db)
	setupChannelsTable(t, db)
	setupPostsTable(t, db)

	t.Run("Save 4 and delete 2 timeline events", func(t *testing.T) {
		createAt := model.GetMillis()
		inc01 := NewBuilder(nil).
			WithName("playbook run 1").
			WithCreateAt(createAt).
			WithChecklists([]int{8}).
			ToPlaybookRun()

		playbookRun, err := iStore.CreatePlaybookRun(inc01)
		require.NoError(t, err)

		createPlaybookRunChannel(t, store, inc01)

		event1 := &app.TimelineEvent{
			PlaybookRunID: playbookRun.ID,
			CreateAt:      createAt,
			EventAt:       createAt,
			EventType:     app.PlaybookRunCreated,
			PostID:        "testpostID",
			SubjectUserID: "testuserID",
		}
		_, err = iStore.CreateTimelineEvent(event1)
		require.NoError(t, err)

		event2 := &app.TimelineEvent{
			PlaybookRunID: playbookRun.ID,
			CreateAt:      createAt + 1,
			EventAt:       createAt + 1,
			EventType:     app.AssigneeChanged,
			PostID:        "testpostID2",
			SubjectUserID: "testuserID",
		}
		_, err = iStore.CreateTimelineEvent(event2)
		require.NoError(t, err)

		event3 := &app.TimelineEvent{
			PlaybookRunID: playbookRun.ID,
			CreateAt:      createAt + 2,
			EventAt:       createAt + 2,
			EventType:     app.StatusUpdated,
			Summary:       "this is a summary",
			Details:       "these are the details",
			PostID:        "testpostID3",
			SubjectUserID: "testuserID",
			CreatorUserID: "testUserID2",
		}
		_, err = iStore.CreateTimelineEvent(event3)
		require.NoError(t, err)

		event4 := &app.TimelineEvent{
			PlaybookRunID: playbookRun.ID,
			CreateAt:      createAt + 3,
			EventAt:       createAt + 3,
			EventType:     app.StatusUpdated,
			PostID:        "testpostID4",
			SubjectUserID: "testuserID",
		}
		_, err = iStore.CreateTimelineEvent(event4)
		require.NoError(t, err)

		retPlaybookRun, err := iStore.GetPlaybookRun(playbookRun.ID)
		require.NoError(t, err)

		require.Len(t, retPlaybookRun.TimelineEvents, 4)
		require.Equal(t, *event1, retPlaybookRun.TimelineEvents[0])
		require.Equal(t, *event2, retPlaybookRun.TimelineEvents[1])
		require.Equal(t, *event3, retPlaybookRun.TimelineEvents[2])
		require.Equal(t, *event4, retPlaybookRun.TimelineEvents[3])

		event3.DeleteAt = model.GetMillis()
		event3.EventType = app.AssigneeChanged
		event3.Summary = "new summary"
		event3.Details = "new details"
		event3.PostID = "23abc34"
		event3.SubjectUserID = "23409agbcef"
		event3.CreatorUserID = "someoneelse"
		err = iStore.UpdateTimelineEvent(event3)
		require.NoError(t, err)

		event4.DeleteAt = model.GetMillis()
		err = iStore.UpdateTimelineEvent(event4)
		require.NoError(t, err)

		retPlaybookRun, err = iStore.GetPlaybookRun(playbookRun.ID)
		require.NoError(t, err)

		require.Len(t, retPlaybookRun.TimelineEvents, 2)
		require.Equal(t, *event1, retPlaybookRun.TimelineEvents[0])
		require.Equal(t, *event2, retPlaybookRun.TimelineEvents[1])
	})
}

func TestPlaybookRunStore_TimelineChain(t *testing.T) {
	db := setupTestDB(t)
	iStore := setupPlaybookRunStore(t, db)
	store := setupSQLStore(t, db)
	setupChannelsTable(t, db)
	setupPostsTable(t, db)

	run := NewBuilder(nil).WithName("chained run").ToPlaybookRun()
	run, err := iStore.CreatePlaybookRun(run)
	require.NoError(t, err)
	createPlaybookRunChannel(t, store, run)

	addEvent := func(summary string) *app.TimelineEvent {
		event, err := iStore.CreateTimelineEvent(&app.TimelineEvent{PlaybookRunID: run.ID, EventAt: 1, EventType: app.ManualEvent, Summary: summary})
		require.NoError(t, err)
		return event
	}

	first := addEvent("first")
	_, err = iStore.CreateTimelineReceipt(app.TimelineReceipt{PlaybookRunID: run.ID, Kind: app.TimelineReceiptStatusUpdate, ActorUserID: "user1"})
	require.NoError(t, err)
	second := addEvent("second")
	require.Equal(t, int64(1), first.ChainSeq)
	require.Equal(t, first.Hash, second.PrevHash)

	second.DeleteAt = model.GetMillis()
	require.NoError(t, iStore.UpdateTimelineEvent(second))

	verify := func() app.TimelineVerification {
		events, err := iStore.GetTimelineChain(run.ID)
		require.NoError(t, err)
		receipts, err := iStore.GetTimelineReceipts(run.ID)
		require.NoError(t, err)
		require.Len(t, receipts, 1)
		state, err := iStore.GetTimelineChainState(run.ID)
		require.NoError(t, err)
		return app.VerifyTimelineChain(events, receipts, state)
	}

	result := verify()
	require.True(t, result.Valid, result.Reason)
	require.Equal(t, 2, result.ChainedEvents)
	require.Equal(t, 1, result.DeletedEvents)

	_, err = db.Exec("UPDATE IR_TimelineEvent SET Summary = 'rewritten' WHERE ID = $1", first.ID)
	require.NoError(t, err)

	result = verify()
	require.False(t, result.Valid)
	require.Equal(t, first.ID, result.BrokenAtEventID)

	_, err = db.Exec("UPDATE IR_TimelineEvent SET Hash = '', PrevHash = '', ChainSeq = 0 WHERE ID = $1", second.ID)
	require.NoError(t, err)
	_, err = db.Exec("UPDATE IR_TimelineEvent SET Summary = 'first' WHERE ID = $1", first.ID)
	require.NoError(t, err)

	result = verify()
	require.False(t, result.Valid)
	require.Equal(t, second.ID, result.BrokenAtEventID)
}

func TestPlaybookRunStore_TimelineChainTail(t *testing.T) {
	db := setupTestDB(t)
	iStore := setupPlaybookRunStore(t, db)
	store := setupSQLStore(t, db)
	setupChannelsTable(t, db)
	setupPostsTable(t, db)

	run := NewBuilder(nil).WithName("chained run").ToPlaybookRun()
	run, err := iStore.CreatePlaybookRun(run)
	require.NoError(t, err)
	createPlaybookRunChannel(t, store, run)

	addEvent := func(summary string) *app.TimelineEvent {
		event, err := iStore.CreateTimelineEvent(&app.TimelineEvent{PlaybookRunID: run.ID, EventAt: 1, EventType: app.ManualEvent, Summary: summary})
		require.NoError(t, err)
		return event
	}
	verify := func() app.TimelineVerification {
		events, err := iStore.GetTimelineChain(run.ID)
		require.NoError(t, err)
		receipts, err := iStore.GetTimelineReceipts(run.ID)
		require.NoError(t, err)
		state, err := iStore.GetTimelineChainState(run.ID)
		require.NoError(t, err)
		return app.VerifyTimelineChain(events, receipts, state)
	}

	addEvent("first")
	last := addEvent("second")
	state, err := iStore.GetTimelineChainState(run.ID)
	require.NoError(t, err)
	require.Equal(t, app.TimelineChainState{HeadSeq: last.ChainSeq, HeadHash: last.Hash}, state)
	require.True(t, verify().Valid)

	_, err = db.Exec("DELETE FROM IR_TimelineEvent WHERE ID = $1", last.ID)
	require.NoError(t, err)
	require.False(t, verify().Valid, "the newest event was removed")

	next := addEvent("third")
	require.Equal(t, last.ChainSeq+1, next.ChainSeq, "chaining continues from the recorded head")
	require.False(t, verify().Valid, "a new event does not hide the removal")
}

func TestMigration_0_77_0_TimelineEventSummaryText(t *testing.T) {
	db := setupTestDB(t)
	sqlStore := setupTables(t, db)

	target := slices.IndexFunc(migrations, func(m Migration) bool { return m.toVersion.String() == "0.77.0" })
	require.NotEqual(t, -1, target)
	summaryType := func() string {
		var dataType string
		require.NoError(t, sqlStore.db.Get(&dataType, `
			SELECT data_type FROM information_schema.columns
			WHERE table_schema = current_schema() AND table_name = 'ir_timelineevent' AND column_name = 'summary'`))
		return dataType
	}

	for i := range target {
		runLegacyMigration(t, sqlStore, i)
	}
	require.Equal(t, "character varying", summaryType())
	runLegacyMigration(t, sqlStore, target)
	require.Equal(t, "text", summaryType())
	for i := target + 1; i < len(migrations); i++ {
		runLegacyMigration(t, sqlStore, i)
	}

	mockCtrl := gomock.NewController(t)
	runStore := NewPlaybookRunStore(PluginAPIClient{
		KV:            mock_sqlstore.NewMockKVAPI(mockCtrl),
		Configuration: mock_sqlstore.NewMockConfigurationAPI(mockCtrl),
	}, sqlStore)

	run := NewBuilder(nil).WithName("long summaries").ToPlaybookRun()
	run, err := runStore.CreatePlaybookRun(run)
	require.NoError(t, err)
	createPlaybookRunChannel(t, sqlStore, run)

	newEvent := func(summary string) *app.TimelineEvent {
		now := model.GetMillis()
		return &app.TimelineEvent{
			PlaybookRunID: run.ID,
			CreateAt:      now,
			EventAt:       now,
			EventType:     app.TaskStateModified,
			Summary:       summary,
			SubjectUserID: model.NewId(),
			CreatorUserID: model.NewId(),
		}
	}
	longSummary := "checked off checklist item \"" + strings.Repeat("a", 1000) + "\""

	_, err = runStore.CreateTimelineEvent(newEvent("checked off checklist item \"short\""))
	require.NoError(t, err)
	_, err = runStore.CreateTimelineEvent(newEvent(longSummary))
	require.NoError(t, err)

	events, err := runStore.GetTimelineChain(run.ID)
	require.NoError(t, err)
	require.Len(t, events, 2)
	require.Equal(t, "checked off checklist item \"short\"", events[0].Summary)
	require.Equal(t, longSummary, events[1].Summary)

	state, err := runStore.GetTimelineChainState(run.ID)
	require.NoError(t, err)
	verification := app.VerifyTimelineChain(events, nil, state)
	require.True(t, verification.Valid, verification.Reason)
	require.Equal(t, 2, verification.ChainedEvents)
}

// migrateUpToVersion runs every legacy migration before the one that migrates to version and
// returns that migration's index.
func migrateUpToVersion(t *testing.T, sqlStore *SQLStore, version string) int {
	t.Helper()
	for i, migration := range migrations {
		if migration.toVersion.String() == version {
			return i
		}
		runLegacyMigration(t, sqlStore, i)
	}
	require.FailNow(t, "no migration to version "+version)
	return 0
}

func TestMigration_0_79_0_UserTextColumnsText(t *testing.T) {
	db := setupTestDB(t)
	sqlStore := setupTables(t, db)
	target := migrateUpToVersion(t, sqlStore, "0.79.0")

	mockCtrl := gomock.NewController(t)
	pluginAPIClient := PluginAPIClient{
		KV:            mock_sqlstore.NewMockKVAPI(mockCtrl),
		Configuration: mock_sqlstore.NewMockConfigurationAPI(mockCtrl),
	}
	runStore := NewPlaybookRunStore(pluginAPIClient, sqlStore)
	playbookStore := NewPlaybookStore(pluginAPIClient, sqlStore)

	run, err := runStore.CreatePlaybookRun(NewBuilder(nil).WithName("long details").ToPlaybookRun())
	require.NoError(t, err)
	createPlaybookRunChannel(t, sqlStore, run)

	newEvent := func(details string) *app.TimelineEvent {
		now := model.GetMillis()
		return &app.TimelineEvent{
			PlaybookRunID: run.ID,
			CreateAt:      now,
			EventAt:       now,
			EventType:     app.TaskStateModified,
			Summary:       "checked off checklist item",
			Details:       details,
			SubjectUserID: model.NewId(),
			CreatorUserID: model.NewId(),
		}
	}
	// json.Marshal escapes each & as \u0026, so a 1024-character title becomes over 6000 characters.
	escapedTitle, err := json.Marshal(map[string]string{"title": strings.Repeat("&", app.MaxChecklistItemTitleLength)})
	require.NoError(t, err)
	longDetails := string(escapedTitle)
	require.Greater(t, len(longDetails), 4096)
	longText := strings.Repeat("Notes on mitigation. ", 500)

	_, err = runStore.CreateTimelineEvent(newEvent(`{"title":"short"}`))
	require.NoError(t, err)
	_, err = runStore.CreateTimelineEvent(newEvent(longDetails))
	require.Error(t, err, "a 0.78.0 schema cannot store details over 4096 characters")
	_, err = runStore.CreatePlaybookRun(NewBuilder(nil).WithDescription(longText).ToPlaybookRun())
	require.Error(t, err, "a 0.78.0 schema cannot store a run summary over 4096 characters")
	_, err = playbookStore.Create(NewPBBuilder().WithDescription(longText).ToPlaybook())
	require.Error(t, err, "a 0.78.0 schema cannot store a playbook description over 4096 characters")

	runLegacyMigration(t, sqlStore, target)

	_, err = runStore.CreateTimelineEvent(newEvent(longDetails))
	require.NoError(t, err)

	longRun, err := runStore.CreatePlaybookRun(NewBuilder(nil).WithDescription(longText).ToPlaybookRun())
	require.NoError(t, err)
	longRun, err = runStore.GetPlaybookRun(longRun.ID)
	require.NoError(t, err)
	require.Equal(t, longText, longRun.Summary)

	playbookID, err := playbookStore.Create(NewPBBuilder().WithDescription(longText).ToPlaybook())
	require.NoError(t, err)
	playbook, err := playbookStore.Get(playbookID)
	require.NoError(t, err)
	require.Equal(t, longText, playbook.Description)

	events, err := runStore.GetTimelineChain(run.ID)
	require.NoError(t, err)
	require.Len(t, events, 2)
	require.Equal(t, `{"title":"short"}`, events[0].Details)
	require.Equal(t, longDetails, events[1].Details)

	state, err := runStore.GetTimelineChainState(run.ID)
	require.NoError(t, err)
	verification := app.VerifyTimelineChain(events, nil, state)
	require.True(t, verification.Valid, verification.Reason)
	require.Equal(t, 2, verification.ChainedEvents)
}
