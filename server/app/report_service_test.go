// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"gopkg.in/guregu/null.v4"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin/plugintest"
	"github.com/mattermost/mattermost/server/public/pluginapi"

	"github.com/mattermost/mattermost-plugin-playbooks/server/report"
)

func newTestReportService(api *plugintest.API) *ReportService {
	client := pluginapi.NewClient(api, &plugintest.Driver{})
	return &ReportService{pluginAPI: client}
}

func TestReportServiceRenderUserFromModel(t *testing.T) {
	t.Run("uses first+last when present", func(t *testing.T) {
		u := &model.User{Id: "uid", Username: "alice", FirstName: "Al", LastName: "Ice"}
		got := renderUserFromModel(u)
		require.Equal(t, "uid", got.UserID)
		require.Equal(t, "alice", got.Username)
		require.Equal(t, "Al Ice", got.DisplayName)
	})

	t.Run("falls back to username when names empty", func(t *testing.T) {
		u := &model.User{Id: "uid", Username: "alice"}
		got := renderUserFromModel(u)
		require.Equal(t, "alice", got.DisplayName)
	})
}

func TestReportServiceCollectRunUserIDs(t *testing.T) {
	run := &PlaybookRun{
		OwnerUserID:    "owner",
		ReporterUserID: "reporter",
		ParticipantIDs: []string{"p1", "p2", "owner"},
		TimelineEvents: []TimelineEvent{
			{SubjectUserID: "subj", CreatorUserID: "creator"},
		},
		Checklists: []Checklist{
			{Items: []ChecklistItem{{AssigneeID: "assignee"}}},
		},
	}
	require.ElementsMatch(t,
		[]string{"owner", "p1", "p2", "owner", "subj", "creator", "assignee"},
		collectRunUserIDs(run))
}

func TestReportServiceTaskStateUsers(t *testing.T) {
	event := func(at int64, userID, details string) TimelineEvent {
		return TimelineEvent{EventType: TaskStateModified, CreateAt: at, SubjectUserID: userID, Details: details}
	}
	events := []TimelineEvent{
		// Out of order on purpose: the later uncheck wins over the earlier check.
		event(30, "u2", `{"action":"uncheck","task":"Reopened","item_id":"i2"}`),
		event(10, "u1", `{"action":"check","task":"Page on-call","item_id":"i1"}`),
		event(20, "u1", `{"action":"check","task":"Reopened","item_id":"i2"}`),
		event(40, "u3", `{"action":"skip","task":"War room","item_id":"i3"}`),
		event(50, "u2", `{"action":"check","task":"Page on-call","item_id":"i1"}`),
		// No item ID, as recorded before item IDs were stored.
		event(60, "u4", `{"action":"check","task":"Old"}`),
		// Not a task event.
		{EventType: OwnerChanged, CreateAt: 70, SubjectUserID: "u5", Details: `{"item_id":"i4","action":"check"}`},
		// Deleted.
		{EventType: TaskStateModified, CreateAt: 80, DeleteAt: 90, SubjectUserID: "u6", Details: `{"action":"check","item_id":"i5"}`},
	}

	require.Equal(t, map[string]string{"i1": "u2", "i3": "u3"}, taskStateUsers(events))

	checklists := buildChecklists([]Checklist{{Items: []ChecklistItem{
		{ID: "i1", Title: "Page on-call", State: ChecklistItemStateClosed, StateModified: 50},
		{ID: "i3", Title: "War room", State: ChecklistItemStateSkipped, StateModified: 40},
		// Open again, though an old entry names who closed it.
		{ID: "i1", Title: "Copy", State: ChecklistItemStateOpen},
	}}}, taskStateUsers(events))
	items := checklists[0].Items
	require.Equal(t, "u2", items[0].StateUserID)
	require.Equal(t, int64(50), items[0].StateMs)
	require.Equal(t, "u3", items[1].StateUserID)
	require.Empty(t, items[2].StateUserID)

	t.Run("leaves out tasks a condition hides", func(t *testing.T) {
		checklists := buildChecklists([]Checklist{{Items: []ChecklistItem{
			{ID: "shown", Title: "Shown"},
			{ID: "hidden", Title: "Hidden", ConditionAction: ConditionActionHidden},
		}}}, nil)
		require.Len(t, checklists[0].Items, 1)
		require.Equal(t, "Shown", checklists[0].Items[0].Title)
	})
}

func TestReportServiceBuildStatusUpdates(t *testing.T) {
	api := &plugintest.API{}
	defer api.AssertExpectations(t)
	botID, aliceID, bobID := model.NewId(), model.NewId(), model.NewId()

	// The playbooks bot posts every update; the author is in the timeline
	// event or, failing that, the authorUsername prop.
	api.On("GetPost", "p1").Return(&model.Post{Id: "p1", UserId: botID, Message: "first", Props: model.StringInterface{"authorUsername": "bob"}}, nil)
	api.On("GetPost", "p2").Return(&model.Post{Id: "p2", UserId: botID, Message: "second", Props: model.StringInterface{"authorUsername": "bob"}}, nil)
	api.On("GetPost", "p3").Return(nil, model.NewAppError("GetPost", "not_found", nil, "", 404))
	api.On("GetUserByUsername", "bob").Return(&model.User{Id: bobID, Username: "bob"}, nil)

	run := &PlaybookRun{
		StatusPosts: []StatusPost{
			{ID: "p1", CreateAt: 10},
			{ID: "p2", CreateAt: 20},
			{ID: "p3", CreateAt: 30},
			{ID: "deleted", CreateAt: 40, DeleteAt: 50},
		},
		TimelineEvents: []TimelineEvent{
			{EventType: StatusUpdated, PostID: "p1", SubjectUserID: aliceID},
			{EventType: StatusUpdated, PostID: "p3", SubjectUserID: aliceID},
		},
	}

	updates, unreadable := newTestReportService(api).buildStatusUpdates(run)
	require.Equal(t, []report.RenderStatusUpdate{
		{AuthorID: aliceID, CreateAt: 10, Message: "first"},
		{AuthorID: bobID, CreateAt: 20, Message: "second"},
		{AuthorID: aliceID, CreateAt: 30},
	}, updates)
	require.Equal(t, 1, unreadable)
}

func TestReportServiceBuildRetrospective(t *testing.T) {
	run := &PlaybookRun{
		Retrospective: "done",
		MetricsData: []RunMetricData{
			{MetricConfigID: "m1", Value: null.IntFrom(0)},
			{MetricConfigID: "m2", Value: null.Int{}},
			{MetricConfigID: "gone", Value: null.IntFrom(5)},
		},
	}
	cfg := []PlaybookMetricConfig{
		{ID: "m1", Title: "Time to detect", Type: MetricTypeDuration, Target: null.IntFrom(60)},
		{ID: "m2", Title: "Spend", Type: MetricTypeCurrency},
		{ID: "m3", Title: "Customers affected", Type: MetricTypeInteger},
	}

	t.Run("configs join the run's values and keep zero apart from unset", func(t *testing.T) {
		retro := buildRetrospective(run, cfg)
		require.Equal(t, "done", retro.Body)
		require.Equal(t, []report.RenderMetric{
			{Title: "Time to detect", Type: "duration", Value: 0, HasValue: true},
			{Title: "Spend", Type: "currency"},
			{Title: "Customers affected", Type: "integer"},
		}, retro.Metrics)
	})

	t.Run("no metrics without the playbook's configs", func(t *testing.T) {
		require.Empty(t, buildRetrospective(run, nil).Metrics)
	})

	t.Run("published, draft and canceled", func(t *testing.T) {
		published := &PlaybookRun{RetrospectivePublishedAt: 100}
		retro := buildRetrospective(published, nil)
		require.True(t, retro.Published)
		require.False(t, retro.Canceled)

		require.False(t, buildRetrospective(&PlaybookRun{}, nil).Published, "an unpublished retrospective is a draft")

		canceled := &PlaybookRun{
			RetrospectivePublishedAt: 300,
			RetrospectiveWasCanceled: true,
			TimelineEvents: []TimelineEvent{
				{EventType: CanceledRetrospective, CreateAt: 200, SubjectUserID: "u2"},
				{EventType: CanceledRetrospective, CreateAt: 300, SubjectUserID: "u3"},
				{EventType: CanceledRetrospective, CreateAt: 400, DeleteAt: 500, SubjectUserID: "u4"},
				{EventType: PublishedRetrospective, CreateAt: 600, SubjectUserID: "u5"},
			},
		}
		retro = buildRetrospective(canceled, nil)
		require.False(t, retro.Published)
		require.True(t, retro.Canceled)
		require.Equal(t, int64(300), retro.CanceledAt)
		require.Equal(t, "u3", retro.CanceledByID)
	})
}

func TestReportServiceChannelLink(t *testing.T) {
	siteURL := "https://chat.example.com/"
	run := &PlaybookRun{ChannelID: "c1"}

	t.Run("named and linked for a requester who can read the channel", func(t *testing.T) {
		api := &plugintest.API{}
		defer api.AssertExpectations(t)
		api.On("GetConfig").Return(&model.Config{ServiceSettings: model.ServiceSettings{SiteURL: &siteURL}})
		api.On("HasPermissionToChannel", "u1", "c1", model.PermissionReadChannel).Return(true)
		api.On("GetChannel", "c1").Return(&model.Channel{Id: "c1", TeamId: "t1", Name: "db-outage", DisplayName: "DB outage", Type: model.ChannelTypePrivate}, nil)
		api.On("GetTeam", "t1").Return(&model.Team{Id: "t1", Name: "ops"}, nil)

		rc, err := newTestReportService(api).AssembleRunReportContext(context.Background(), run, "u1", report.SectionFlags{}, true)
		require.NoError(t, err)
		require.Equal(t, "DB outage", rc.Run.ChannelName)
		require.Equal(t, "https://chat.example.com/ops/channels/db-outage", rc.Run.ChannelURL)
	})

	t.Run("left out for a requester who cannot read it", func(t *testing.T) {
		api := &plugintest.API{}
		defer api.AssertExpectations(t)
		api.On("GetConfig").Return(&model.Config{ServiceSettings: model.ServiceSettings{SiteURL: &siteURL}})
		api.On("HasPermissionToChannel", "u2", "c1", model.PermissionReadChannel).Return(false)

		rc, err := newTestReportService(api).AssembleRunReportContext(context.Background(), run, "u2", report.SectionFlags{}, true)
		require.NoError(t, err)
		require.Empty(t, rc.Run.ChannelName)
		require.Empty(t, rc.Run.ChannelURL)
	})
}

// fakeAttributes serves a run's attributes.
type fakeAttributes struct {
	PropertyService
	fields []PropertyField
	values []PropertyValue
}

func (f fakeAttributes) GetRunPropertyFields(string) ([]PropertyField, error) { return f.fields, nil }
func (f fakeAttributes) GetRunPropertyValues(string) ([]PropertyValue, error) { return f.values, nil }

func TestReportServiceBuildAttributes(t *testing.T) {
	field := func(id, name string, typ model.PropertyFieldType, visibility string, order float64, options ...*model.PluginPropertyOption) PropertyField {
		return PropertyField{
			PropertyField: model.PropertyField{ID: id, Name: name, Type: typ},
			Attrs:         Attrs{Visibility: visibility, SortOrder: order, Options: options},
		}
	}
	value := func(fieldID, raw string) PropertyValue {
		return PropertyValue{FieldID: fieldID, Value: json.RawMessage(raw)}
	}
	gone := field("gone", "Deleted", model.PropertyFieldTypeText, "", 0)
	gone.DeleteAt = 1
	svc := &ReportService{propertyService: fakeAttributes{
		fields: []PropertyField{
			field("date", "Detected", model.PropertyFieldTypeDate, PropertyFieldVisibilityAlways, 6),
			field("sev", "Severity", model.PropertyFieldTypeSelect, "", 1,
				model.NewPluginPropertyOption("o1", "Sev 1"), model.NewPluginPropertyOption("o2", "Sev 2")),
			field("tags", "Tags", model.PropertyFieldTypeMultiselect, PropertyFieldVisibilityWhenSet, 2,
				model.NewPluginPropertyOption("t1", "db"), model.NewPluginPropertyOption("t2", "network")),
			field("secret", "Secret", model.PropertyFieldTypeText, PropertyFieldVisibilityHidden, 3),
			field("note", "Note", model.PropertyFieldTypeText, PropertyFieldVisibilityWhenSet, 4),
			field("lead", "Lead", model.PropertyFieldTypeUser, "", 5),
			field("crew", "Crew", model.PropertyFieldTypeMultiuser, "", 7),
			field("ticket", "Ticket", model.PropertyFieldTypeText, PropertyFieldVisibilityAlways, 8),
			gone,
		},
		values: []PropertyValue{
			value("sev", `"o2"`),
			value("tags", `["t2","removed","t1"]`),
			value("secret", `"hide me"`),
			value("note", `"  "`),
			value("lead", `"u1"`),
			value("crew", `["u2","","u3"]`),
			value("date", `"2023-11-14T00:00:00Z"`),
			value("gone", `"x"`),
		},
	}}

	attrs, hidden, err := svc.buildAttributes("run1")
	require.NoError(t, err)
	require.Equal(t, 1, hidden)
	require.Equal(t, []report.RenderAttribute{
		{Name: "Severity", Text: []string{"Sev 2"}},
		{Name: "Tags", Text: []string{"network", "db"}},
		{Name: "Lead", UserIDs: []string{"u1"}},
		{Name: "Detected", DateMs: 1699920000000},
		{Name: "Crew", UserIDs: []string{"u2", "u3"}},
		{Name: "Ticket"},
	}, attrs, "hidden, deleted and blank when_set attributes are left out; always ones stay")
}

func TestReportServiceCountsTasksWithoutTheTaskOutline(t *testing.T) {
	api := &plugintest.API{}
	api.On("GetConfig").Return(&model.Config{})
	run := &PlaybookRun{Checklists: []Checklist{{Title: "Triage", Items: []ChecklistItem{
		{Title: "a", State: ChecklistItemStateClosed},
		{Title: "b"},
	}}}}

	rc, err := newTestReportService(api).AssembleRunReportContext(context.Background(), run, "u1", report.SectionFlags{ExecutiveSummary: true}, true)
	require.NoError(t, err)
	require.False(t, rc.Sections.Checklists)
	require.Len(t, rc.Checklists, 1, "the summary counts the tasks")
}

func TestReportServiceLeavesOutDisabledRetrospective(t *testing.T) {
	api := &plugintest.API{}
	api.On("GetConfig").Return(&model.Config{})
	svc := newTestReportService(api)
	sections := report.SectionFlags{ExecutiveSummary: true, Retrospective: true}

	rc, err := svc.AssembleRunReportContext(context.Background(), &PlaybookRun{RetrospectiveEnabled: false}, "u1", sections, true)
	require.NoError(t, err)
	require.False(t, rc.Sections.Retrospective)

	rc, err = svc.AssembleRunReportContext(context.Background(), &PlaybookRun{RetrospectiveEnabled: true}, "u1", sections, true)
	require.NoError(t, err)
	require.True(t, rc.Sections.Retrospective)
}

// TestReportServiceContextSanitizationInvariant walks the assembled context
// via reflection and asserts that no raw model.User / model.Post /
// model.Channel value can sneak through. This is the security backstop for
// the renderer's trust boundary.
func TestReportServiceContextSanitizationInvariant(t *testing.T) {
	rc := report.RenderContext{
		Owner:        report.RenderUser{UserID: "u1"},
		Participants: []report.RenderUser{{UserID: "u2"}},
		StatusUpdates: []report.RenderStatusUpdate{
			{AuthorID: "u1", Message: "hi"},
		},
		TimelineEvents: []report.RenderTimelineEvent{{EventType: "incident_created"}},
		Checklists: []report.RenderChecklist{
			{Title: "ck", Items: []report.RenderChecklistItem{{Title: "task"}}},
		},
		Retrospective: report.RenderRetrospective{Body: "done"},
		Transcript: []report.RenderPost{
			{PostID: "p2"},
		},
		Users: map[string]report.RenderUser{"u1": {UserID: "u1"}},
	}
	requireNoRawModelTypes(t, reflect.ValueOf(rc))
}

func requireNoRawModelTypes(t *testing.T, v reflect.Value) {
	t.Helper()
	forbidden := map[string]bool{
		"model.User":     true,
		"model.Post":     true,
		"model.Channel":  true,
		"model.Team":     true,
		"model.FileInfo": true,
	}
	var visit func(reflect.Value)
	visit = func(v reflect.Value) {
		if !v.IsValid() {
			return
		}
		typeName := v.Type().String()
		require.Falsef(t, forbidden[typeName], "forbidden raw model type %q found in render context", typeName)
		switch v.Kind() {
		case reflect.Pointer, reflect.Interface:
			if !v.IsNil() {
				visit(v.Elem())
			}
		case reflect.Struct:
			for _, field := range v.Fields() {
				visit(field)
			}
		case reflect.Slice, reflect.Array:
			for i := 0; i < v.Len(); i++ {
				visit(v.Index(i))
			}
		case reflect.Map:
			iter := v.MapRange()
			for iter.Next() {
				visit(iter.Key())
				visit(iter.Value())
			}
		}
	}
	visit(v)
}

func TestReportServiceBatchResolveUsers(t *testing.T) {
	api := &plugintest.API{}
	defer api.AssertExpectations(t)

	svc := newTestReportService(api)
	uid1 := model.NewId()
	uid2 := model.NewId()

	api.On("GetUsersByIds", []string{uid1, uid2}).Return(
		[]*model.User{
			{Id: uid1, Username: "alice", FirstName: "A", LastName: "L"},
			{Id: uid2, Username: "bob"},
		},
		nil,
	)

	out := svc.batchResolveUsers([]string{uid1, uid2, uid1, ""})
	require.Equal(t, "A L", out[uid1].DisplayName)
	require.Equal(t, "bob", out[uid2].DisplayName)
}

func TestReportServiceFetchTranscript(t *testing.T) {
	channelID := model.NewId()
	userID := model.NewId()

	t.Run("filters and dedups", func(t *testing.T) {
		api := &plugintest.API{}
		defer api.AssertExpectations(t)
		api.On("GetPostsForChannel", channelID, 0, transcriptPageSize).Return(&model.PostList{
			Order: []string{"keep", "edit", "system", "after", "before", "dup1", "dup2"},
			Posts: map[string]*model.Post{
				"keep":   {Id: "keep", UserId: userID, Message: "hello", CreateAt: 50},
				"edit":   {Id: "edit", UserId: userID, Message: "edited", OriginalId: "old", CreateAt: 50},
				"system": {Id: "system", UserId: userID, Message: "joined", Type: "system_join_channel", CreateAt: 50},
				"after":  {Id: "after", UserId: userID, Message: "future", CreateAt: 200},
				"before": {Id: "before", UserId: userID, Message: "past", CreateAt: 5},
				"dup1":   {Id: "dupshared", UserId: userID, Message: "dup", CreateAt: 50},
				"dup2":   {Id: "dupshared", UserId: userID, Message: "dup", CreateAt: 50},
			},
		}, nil)

		posts, truncation, err := newTestReportService(api).fetchTranscript(context.Background(), channelID, 10, 100, &report.RenderCoverage{})
		require.NoError(t, err)
		require.False(t, truncation.Hit)
		require.Len(t, posts, 2)
		require.Equal(t, "keep", posts[0].PostID)
		require.Equal(t, "dupshared", posts[1].PostID)
	})

	t.Run("lists files and integration cards and counts what it leaves out", func(t *testing.T) {
		api := &plugintest.API{}
		defer api.AssertExpectations(t)
		card := &model.Post{Id: "card", UserId: userID, CreateAt: 40}
		card.AddProp(model.PostPropsAttachments, []*model.MessageAttachment{{
			Title:  "JIRA-1 created",
			Text:   "Login fails",
			Fields: []*model.MessageAttachmentField{{Title: "Priority", Value: "High"}},
		}})
		api.On("GetPostsForChannel", channelID, 0, transcriptPageSize).Return(&model.PostList{
			Order: []string{"files", "card", "system"},
			Posts: map[string]*model.Post{
				"files": {
					Id: "files", UserId: userID, Message: "logs", CreateAt: 50, EditAt: 60,
					FileIds:  []string{"f1", "f2", "f3"},
					Metadata: &model.PostMetadata{Files: []*model.FileInfo{{Id: "f1", Name: "app.log", Size: 2048}}},
				},
				"card":   card,
				"system": {Id: "system", UserId: userID, Type: model.PostTypeJoinChannel, CreateAt: 30},
			},
		}, nil)
		api.On("GetPostsForChannel", channelID, 1, transcriptPageSize).Return(&model.PostList{}, nil)
		api.On("GetFileInfo", "f2").Return(&model.FileInfo{Id: "f2", Name: "shot.png", Size: 10}, nil)
		api.On("GetFileInfo", "f3").Return(nil, model.NewAppError("GetFileInfo", "not_found", nil, "", 404))

		var cov report.RenderCoverage
		posts, _, err := newTestReportService(api).fetchTranscript(context.Background(), channelID, 10, 100, &cov)
		require.NoError(t, err)
		require.Len(t, posts, 2)
		require.Equal(t, []report.RenderFile{{Name: "app.log", Size: 2048}, {Name: "shot.png", Size: 10}, {Unreadable: true}}, posts[0].Files)
		require.Equal(t, "> JIRA-1 created\n> \n> Login fails\n> \n> **Priority**: High", posts[1].Message)
		require.Equal(t, report.RenderCoverage{SystemMessages: 1, EditedMessages: 1}, cov)
	})

	t.Run("keeps custom integration posts and leaves out status update posts", func(t *testing.T) {
		api := &plugintest.API{}
		defer api.AssertExpectations(t)
		bot := &model.Post{Id: "bot", UserId: userID, Type: "custom_alert", CreateAt: 50}
		bot.AddProp(model.PostPropsAttachments, []*model.MessageAttachment{{Title: "CPU high"}})
		api.On("GetPostsForChannel", channelID, 0, transcriptPageSize).Return(&model.PostList{
			Order: []string{"bot", "update"},
			Posts: map[string]*model.Post{
				"bot":    bot,
				"update": {Id: "update", UserId: userID, Message: "All clear", Type: runUpdatePostType, CreateAt: 40},
			},
		}, nil)
		api.On("GetPostsForChannel", channelID, 1, transcriptPageSize).Return(&model.PostList{}, nil)

		var cov report.RenderCoverage
		posts, _, err := newTestReportService(api).fetchTranscript(context.Background(), channelID, 10, 100, &cov)
		require.NoError(t, err)
		require.Len(t, posts, 1)
		require.Equal(t, "> CPU high", posts[0].Message)
		require.Equal(t, report.RenderCoverage{}, cov)
	})

	t.Run("reads past pages from after the run", func(t *testing.T) {
		api := &plugintest.API{}
		defer api.AssertExpectations(t)
		// The newest page holds only posts from after the run ended.
		api.On("GetPostsForChannel", channelID, 0, transcriptPageSize).Return(&model.PostList{
			Order: []string{"later1", "later2"},
			Posts: map[string]*model.Post{
				"later1": {Id: "later1", UserId: userID, CreateAt: 300},
				"later2": {Id: "later2", UserId: userID, CreateAt: 200},
			},
		}, nil)
		api.On("GetPostsForChannel", channelID, 1, transcriptPageSize).Return(&model.PostList{
			Order: []string{"during", "before"},
			Posts: map[string]*model.Post{
				"during": {Id: "during", UserId: userID, CreateAt: 50},
				"before": {Id: "before", UserId: userID, CreateAt: 5},
			},
		}, nil)

		posts, _, err := newTestReportService(api).fetchTranscript(context.Background(), channelID, 10, 100, &report.RenderCoverage{})
		require.NoError(t, err)
		require.Len(t, posts, 1)
		require.Equal(t, "during", posts[0].PostID)
	})

	t.Run("an empty page ends the transcript", func(t *testing.T) {
		api := &plugintest.API{}
		defer api.AssertExpectations(t)
		api.On("GetPostsForChannel", channelID, 0, transcriptPageSize).Return(&model.PostList{}, nil)

		posts, truncation, err := newTestReportService(api).fetchTranscript(context.Background(), channelID, 0, 0, &report.RenderCoverage{})
		require.NoError(t, err)
		require.False(t, truncation.Hit)
		require.Empty(t, posts)
	})

	// pages returns full pages of posts with messages of size bytes, newest
	// first, all inside the run.
	pages := func(size int) func(string, int, int) (*model.PostList, *model.AppError) {
		message := strings.Repeat("x", size)
		return func(_ string, page, perPage int) (*model.PostList, *model.AppError) {
			list := model.NewPostList()
			for i := range perPage {
				id := fmt.Sprintf("p%d-%d", page, i)
				list.AddPost(&model.Post{Id: id, UserId: userID, Message: message, CreateAt: int64(1_000_000 - page*perPage - i)})
				list.AddOrder(id)
			}
			return list, nil
		}
	}

	t.Run("stops at the post cap", func(t *testing.T) {
		api := &plugintest.API{}
		api.On("GetPostsForChannel", channelID, mock.Anything, transcriptPageSize).Return(pages(1))

		posts, truncation, err := newTestReportService(api).fetchTranscript(context.Background(), channelID, 0, 0, &report.RenderCoverage{})
		require.NoError(t, err)
		require.Equal(t, report.Truncation{Hit: true, Reason: "posts"}, truncation)
		require.Len(t, posts, maxTranscriptPosts)
	})

	t.Run("stops at the byte cap", func(t *testing.T) {
		api := &plugintest.API{}
		api.On("GetPostsForChannel", channelID, mock.Anything, transcriptPageSize).Return(pages(1024 * 1024))

		posts, truncation, err := newTestReportService(api).fetchTranscript(context.Background(), channelID, 0, 0, &report.RenderCoverage{})
		require.NoError(t, err)
		require.Equal(t, report.Truncation{Hit: true, Reason: "bytes"}, truncation)
		require.Len(t, posts, int(maxTranscriptBytes/(1024*1024)))
	})

	t.Run("a fetch that fails after the context ended is a timeout", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		api := &plugintest.API{}
		api.On("GetPostsForChannel", channelID, 0, transcriptPageSize).Return(pages(1)).Once()
		api.On("GetPostsForChannel", channelID, 1, transcriptPageSize).Run(func(mock.Arguments) { cancel() }).
			Return(nil, model.NewAppError("GetPostsForChannel", "canceled", nil, "", 500))

		posts, truncation, err := newTestReportService(api).fetchTranscript(ctx, channelID, 0, 0, &report.RenderCoverage{})
		require.ErrorIs(t, err, context.Canceled)
		require.Equal(t, report.Truncation{Hit: true, Reason: "timeout"}, truncation)
		require.Len(t, posts, transcriptPageSize)
	})

	t.Run("stops when the context ends", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, truncation, err := newTestReportService(&plugintest.API{}).fetchTranscript(ctx, channelID, 0, 0, &report.RenderCoverage{})
		require.ErrorIs(t, err, context.Canceled)
		require.Equal(t, report.Truncation{Hit: true, Reason: "timeout"}, truncation)
	})
}

func encodeImage(t *testing.T, encode func(io.Writer, image.Image) error) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(1, 1, color.RGBA{R: 28, G: 88, B: 217, A: 255})
	var buf bytes.Buffer
	require.NoError(t, encode(&buf, img))
	return buf.Bytes()
}

func TestReportServiceAttachAvatars(t *testing.T) {
	pngData := encodeImage(t, png.Encode)
	jpegData := encodeImage(t, func(w io.Writer, img image.Image) error { return jpeg.Encode(w, img, nil) })
	gifData := encodeImage(t, func(w io.Writer, img image.Image) error { return gif.Encode(w, img, nil) })

	t.Run("embeds PNG and JPEG pictures and nothing else", func(t *testing.T) {
		api := &plugintest.API{}
		defer api.AssertExpectations(t)
		api.On("GetProfileImage", "png").Return(pngData, nil)
		api.On("GetProfileImage", "jpeg").Return(jpegData, nil)
		api.On("GetProfileImage", "gif").Return(gifData, nil)
		api.On("GetProfileImage", "svg").Return([]byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="steal()"/>`), nil)
		api.On("GetProfileImage", "huge").Return(append(slices.Clone(pngData), make([]byte, maxAvatarBytes)...), nil)
		api.On("GetProfileImage", "deleted").Return(nil, model.NewAppError("GetUser", "app.user.missing_account.const", nil, "", http.StatusNotFound))

		users := map[string]report.RenderUser{}
		ids := []string{"png", "jpeg", "gif", "svg", "huge", "deleted", "unresolved"}
		for _, id := range ids {
			users[id] = report.RenderUser{UserID: id, Username: id}
		}
		users["unresolved"] = report.RenderUser{}

		newTestReportService(api).attachAvatars(context.Background(), users, ids)

		require.Equal(t, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(pngData), users["png"].Avatar)
		require.Equal(t, "data:image/jpeg;base64,"+base64.StdEncoding.EncodeToString(jpegData), users["jpeg"].Avatar)
		for _, id := range []string{"gif", "svg", "huge", "deleted", "unresolved"} {
			require.Empty(t, users[id].Avatar, id)
		}
		api.AssertNotCalled(t, "GetProfileImage", "unresolved")
	})

	t.Run("fetches the first users the report names, up to the cap", func(t *testing.T) {
		api := &plugintest.API{}
		api.On("GetProfileImage", mock.Anything).Return(pngData, nil)

		users := map[string]report.RenderUser{}
		var ids []string
		for i := range maxReportAvatars + 5 {
			id := fmt.Sprintf("u%03d", i)
			users[id] = report.RenderUser{UserID: id, Username: id}
			// Repeats count once.
			ids = append(ids, id, id)
		}

		newTestReportService(api).attachAvatars(context.Background(), users, ids)

		api.AssertNumberOfCalls(t, "GetProfileImage", maxReportAvatars)
		require.NotEmpty(t, users[fmt.Sprintf("u%03d", maxReportAvatars-1)].Avatar)
		for i := maxReportAvatars; i < maxReportAvatars+5; i++ {
			require.Empty(t, users[fmt.Sprintf("u%03d", i)].Avatar)
		}
	})

	t.Run("fetches nothing once the export has timed out", func(t *testing.T) {
		api := &plugintest.API{}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		users := map[string]report.RenderUser{"u1": {UserID: "u1", Username: "alice"}}

		newTestReportService(api).attachAvatars(ctx, users, []string{"u1"})

		api.AssertNotCalled(t, "GetProfileImage", mock.Anything)
		require.Empty(t, users["u1"].Avatar)
	})
}

func TestReportServiceResolvesParticipantLists(t *testing.T) {
	pngData := encodeImage(t, png.Encode)
	api := &plugintest.API{}
	defer api.AssertExpectations(t)
	api.On("GetConfig").Return(&model.Config{})
	api.On("GetUsersByIds", []string{"alice-id", "bob-id"}).Return([]*model.User{
		{Id: "alice-id", Username: "alice", FirstName: "Alice", LastName: "Admin"},
		{Id: "bob-id", Username: "bob"},
	}, nil)
	// bob is already known by ID; "renamed" no longer exists.
	api.On("GetUsersByUsernames", []string{"frank", "renamed"}).Return([]*model.User{
		{Id: "frank-id", Username: "frank", FirstName: "Frank", LastName: "Fox"},
	}, nil)
	api.On("GetProfileImage", mock.Anything).Return(pngData, nil)

	run := &PlaybookRun{
		OwnerUserID: "alice-id",
		TimelineEvents: []TimelineEvent{
			{EventType: ParticipantsChanged, CreatorUserID: "alice-id", SubjectUserID: "alice-id", Details: `{"action":"joined","requester":"alice","users":["bob","frank","renamed"]}`},
			// One user changed: the subject is that user, so no lookup is needed.
			{EventType: ParticipantsChanged, CreatorUserID: "alice-id", SubjectUserID: "bob-id", Details: `{"action":"joined","requester":"alice","users":["bob"]}`},
		},
	}

	rc, err := newTestReportService(api).AssembleRunReportContext(context.Background(), run, "alice-id", report.SectionFlags{Timeline: true}, true)
	require.NoError(t, err)

	require.Equal(t, "Frank Fox", rc.Users["frank-id"].DisplayName)
	for _, id := range []string{"alice-id", "bob-id", "frank-id"} {
		require.NotEmpty(t, rc.Users[id].Avatar, id)
	}
	api.AssertNumberOfCalls(t, "GetUsersByUsernames", 1)
}

func TestReportServiceSkipsUsernameLookupWithoutTimeline(t *testing.T) {
	api := &plugintest.API{}
	api.On("GetConfig").Return(&model.Config{})
	run := &PlaybookRun{TimelineEvents: []TimelineEvent{
		{EventType: ParticipantsChanged, Details: `{"action":"joined","users":["bob","frank"]}`},
	}}

	_, err := newTestReportService(api).AssembleRunReportContext(context.Background(), run, "u1", report.SectionFlags{ExecutiveSummary: true}, true)
	require.NoError(t, err)
	api.AssertNotCalled(t, "GetUsersByUsernames", mock.Anything)
}

func TestReportServiceShownUserIDs(t *testing.T) {
	run := &PlaybookRun{OwnerUserID: "owner", ParticipantIDs: []string{"participant"}}
	rc := report.RenderContext{
		Sections:      report.SectionFlags{ExecutiveSummary: true, StatusUpdates: true, Transcript: true},
		Attributes:    []report.RenderAttribute{{Name: "Responders", UserIDs: []string{"responder"}}},
		StatusUpdates: []report.RenderStatusUpdate{{AuthorID: "author"}},
		Checklists:    []report.RenderChecklist{{Items: []report.RenderChecklistItem{{AssigneeID: "assignee", StateUserID: "checker"}}}},
		Retrospective: report.RenderRetrospective{CanceledByID: "canceler"},
		// Fetched newest first.
		Transcript: []report.RenderPost{{AuthorID: "later-poster"}, {AuthorID: "poster"}},
	}

	require.Equal(t, []string{"owner", "participant", "responder", "author", "poster", "later-poster"}, shownUserIDs(run, rc, nil),
		"users only named in left-out sections get no picture")

	rc.Sections.Checklists, rc.Sections.Retrospective = true, true
	rc.TimelineEvents = []report.RenderTimelineEvent{
		{EventType: "owner_changed", SubjectID: "old-owner", CreatorID: "unnamed"},
		{EventType: "run_finished", SubjectID: "subject", CreatorID: "creator"},
	}
	require.Equal(t, []string{"owner", "participant", "responder", "author", "subject", "listed", "canceler", "assignee", "checker", "poster", "later-poster"},
		shownUserIDs(run, rc, []string{"listed"}),
		"events worded without a user name none")
}

func TestReportServiceUnnamedTimelineUsersDoNotUseUpPictures(t *testing.T) {
	pngData := encodeImage(t, png.Encode)
	api := &plugintest.API{}
	api.On("GetConfig").Return(&model.Config{})
	api.On("GetUsersByIds", mock.Anything).Return(func(ids []string) []*model.User {
		users := make([]*model.User, 0, len(ids))
		for _, id := range ids {
			users = append(users, &model.User{Id: id, Username: id})
		}
		return users
	}, nil)
	api.On("GetProfileImage", mock.Anything).Return(pngData, nil)

	run := &PlaybookRun{
		OwnerUserID: "owner-id",
		Checklists:  []Checklist{{Items: []ChecklistItem{{Title: "a", AssigneeID: "assignee-id"}}}},
	}
	for i := range maxReportAvatars {
		run.TimelineEvents = append(run.TimelineEvents, TimelineEvent{
			EventType: OwnerChanged, SubjectUserID: fmt.Sprintf("old-%03d", i), CreatorUserID: fmt.Sprintf("by-%03d", i),
		})
	}

	rc, err := newTestReportService(api).AssembleRunReportContext(context.Background(), run, "owner-id", report.SectionFlags{Timeline: true, Checklists: true}, true)
	require.NoError(t, err)

	require.NotEmpty(t, rc.Users["assignee-id"].Avatar)
	require.Empty(t, rc.Users["old-000"].Avatar)
	require.Empty(t, rc.Users["by-000"].Avatar)
}

func TestReportServiceResolveUsernames(t *testing.T) {
	t.Run("returns the IDs of users it already holds and looks up only the others", func(t *testing.T) {
		api := &plugintest.API{}
		defer api.AssertExpectations(t)
		api.On("GetUsersByUsernames", []string{"frank", "gone"}).Return([]*model.User{{Id: "frank-id", Username: "frank"}}, nil)
		users := map[string]report.RenderUser{"bob-id": {UserID: "bob-id", Username: "bob"}}

		ids := newTestReportService(api).resolveUsernames(users, []string{"bob", "frank", "bob", "gone", ""})

		require.Equal(t, []string{"bob-id", "frank-id", "bob-id"}, ids)
		require.Equal(t, "frank", users["frank-id"].Username)
	})

	t.Run("still returns held users when the lookup fails", func(t *testing.T) {
		api := &plugintest.API{}
		api.On("GetUsersByUsernames", []string{"frank"}).Return(nil, model.NewAppError("GetUsersByUsernames", "x", nil, "", http.StatusInternalServerError))
		users := map[string]report.RenderUser{"bob-id": {UserID: "bob-id", Username: "bob"}}

		ids := newTestReportService(api).resolveUsernames(users, []string{"bob", "frank"})

		require.Equal(t, []string{"bob-id"}, ids)
	})
}

func TestReportServiceParticipantListPicturesForUsersKnownOnlyElsewhere(t *testing.T) {
	api := &plugintest.API{}
	api.On("GetConfig").Return(&model.Config{})
	api.On("GetUsersByIds", []string{"alice-id", "bob-id"}).Return([]*model.User{
		{Id: "alice-id", Username: "alice"},
		{Id: "bob-id", Username: "bob"},
	}, nil)
	api.On("GetProfileImage", mock.Anything).Return(encodeImage(t, png.Encode), nil)

	// bob is known only as the assignee of a left-out checklist, and no
	// event names him by ID.
	run := &PlaybookRun{
		OwnerUserID: "alice-id",
		Checklists:  []Checklist{{Items: []ChecklistItem{{Title: "a", AssigneeID: "bob-id"}}}},
		TimelineEvents: []TimelineEvent{
			{EventType: ParticipantsChanged, CreatorUserID: "alice-id", Details: `{"action":"joined","requester":"alice","users":["bob","carol"]}`},
		},
	}
	api.On("GetUsersByUsernames", []string{"carol"}).Return([]*model.User{{Id: "carol-id", Username: "carol"}}, nil)

	rc, err := newTestReportService(api).AssembleRunReportContext(context.Background(), run, "alice-id", report.SectionFlags{Timeline: true}, true)
	require.NoError(t, err)

	require.NotEmpty(t, rc.Users["bob-id"].Avatar)
}

func TestReportServiceFetchesNoPictureForLeftOutSections(t *testing.T) {
	api := &plugintest.API{}
	defer api.AssertExpectations(t)
	api.On("GetConfig").Return(&model.Config{})
	api.On("GetUsersByIds", []string{"owner-id", "assignee-id"}).Return([]*model.User{
		{Id: "owner-id", Username: "owner"},
		{Id: "assignee-id", Username: "assignee"},
	}, nil)
	api.On("GetProfileImage", "owner-id").Return(encodeImage(t, png.Encode), nil)
	run := &PlaybookRun{
		OwnerUserID: "owner-id",
		Checklists:  []Checklist{{Items: []ChecklistItem{{Title: "a", AssigneeID: "assignee-id"}}}},
	}

	rc, err := newTestReportService(api).AssembleRunReportContext(context.Background(), run, "owner-id", report.SectionFlags{ExecutiveSummary: true}, true)
	require.NoError(t, err)

	require.NotEmpty(t, rc.Users["owner-id"].Avatar)
	require.Empty(t, rc.Users["assignee-id"].Avatar, "the assignee is only named in the left-out task outline")
	api.AssertNotCalled(t, "GetProfileImage", "assignee-id")
}

func TestReportServiceFetchesPicturesOnlyWhenAsked(t *testing.T) {
	api := &plugintest.API{}
	api.On("GetConfig").Return(&model.Config{})
	api.On("GetUsersByIds", []string{"owner-id"}).Return([]*model.User{{Id: "owner-id", Username: "owner"}}, nil)

	rc, err := newTestReportService(api).AssembleRunReportContext(context.Background(), &PlaybookRun{OwnerUserID: "owner-id"}, "owner-id", report.SectionFlags{ExecutiveSummary: true}, false)
	require.NoError(t, err)

	require.Equal(t, "owner", rc.Users["owner-id"].Username)
	require.Empty(t, rc.Users["owner-id"].Avatar)
	api.AssertNotCalled(t, "GetProfileImage", mock.Anything)
}

func TestReportServiceStopsWaitingForPicturesAtTheDeadline(t *testing.T) {
	pngData := encodeImage(t, png.Encode)
	stalled := make(chan struct{})
	defer close(stalled)
	api := &plugintest.API{}
	api.On("GetProfileImage", "fast").Return(pngData, nil)
	api.On("GetProfileImage", mock.Anything).Run(func(mock.Arguments) { <-stalled }).Return(pngData, nil)

	users := map[string]report.RenderUser{"fast": {UserID: "fast", Username: "fast"}}
	ids := []string{"fast"}
	for i := range 2 * avatarFetchConcurrency {
		id := fmt.Sprintf("slow-%d", i)
		users[id] = report.RenderUser{UserID: id, Username: id}
		ids = append(ids, id)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	done := make(chan struct{})
	go func() {
		newTestReportService(api).attachAvatars(ctx, users, ids)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		require.FailNow(t, "attachAvatars kept waiting for stalled fetches after the deadline")
	}

	require.NotEmpty(t, users["fast"].Avatar, "pictures fetched before the deadline are kept")
	require.Empty(t, users["slow-0"].Avatar)
	api.AssertNotCalled(t, "GetProfileImage", fmt.Sprintf("slow-%d", 2*avatarFetchConcurrency-1))
}

func TestWithAttachmentText(t *testing.T) {
	card := []*model.MessageAttachment{{Title: "Alert", Text: "CPU high"}}

	t.Run("keeps the message's code indentation", func(t *testing.T) {
		post := &model.Post{Message: "    curl example.test\n"}
		post.AddProp(model.PostPropsAttachments, card)
		require.Equal(t, "    curl example.test\n\n> Alert\n> \n> CPU high", withAttachmentText(post))
	})

	t.Run("leaves out an empty message", func(t *testing.T) {
		post := &model.Post{Message: "  "}
		post.AddProp(model.PostPropsAttachments, card)
		require.Equal(t, "> Alert\n> \n> CPU high", withAttachmentText(post))
	})

	t.Run("quotes every line of the card", func(t *testing.T) {
		post := &model.Post{Message: "see card"}
		post.AddProp(model.PostPropsAttachments, []*model.MessageAttachment{{Text: "CPU high\n\n# Recovery"}})
		require.Equal(t, "see card\n\n> CPU high\n> \n> # Recovery", withAttachmentText(post))
	})
}
