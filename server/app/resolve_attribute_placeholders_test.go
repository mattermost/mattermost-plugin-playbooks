// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package app

import (
	"testing"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin/plugintest"
	"github.com/mattermost/mattermost/server/public/pluginapi"
	"github.com/stretchr/testify/assert"
)

func TestResolveAttributePlaceholders_SEQStripping(t *testing.T) {
	t.Run("SEQ token stripped when run has no sequential ID", func(t *testing.T) {
		svc := &PlaybookRunServiceImpl{}
		run := &PlaybookRun{SequentialID: ""}
		result := svc.resolveAttributePlaceholders("{SEQ} - Incident Report", run)
		assert.Equal(t, "Incident Report", result)
	})

	t.Run("SEQ token resolved when run has a sequential ID", func(t *testing.T) {
		svc := &PlaybookRunServiceImpl{}
		run := &PlaybookRun{SequentialID: "INC-00001"}
		result := svc.resolveAttributePlaceholders("{SEQ} - Incident Report", run)
		assert.Equal(t, "INC-00001 - Incident Report", result)
	})

	t.Run("empty message returned unchanged", func(t *testing.T) {
		svc := &PlaybookRunServiceImpl{}
		run := &PlaybookRun{SequentialID: "INC-00001"}
		result := svc.resolveAttributePlaceholders("", run)
		assert.Equal(t, "", result)
	})
}

// 2001-02-03 05:30 UTC is still 2001-02-02 in America/Los_Angeles, and far enough from
// today that resolving with the current time instead of CreateAt cannot match.
var runDateTestCreateAt = time.Date(2001, 2, 3, 5, 30, 0, 0, time.UTC).UnixMilli()

func manualTimezoneUser(id, tz string) *model.User {
	return &model.User{
		Id:       id,
		Username: id,
		Timezone: model.StringMap{"useAutomaticTimezone": "false", "manualTimezone": tz},
	}
}

func TestResolveAttributePlaceholders_RunDate(t *testing.T) {
	t.Run("resolves to the run's creation date in the creator's timezone", func(t *testing.T) {
		creator := manualTimezoneUser("creator", "America/Los_Angeles")
		svc := newResolveUserTestService(t, creator, model.NewPointer(true))
		run := &PlaybookRun{SequentialID: "INC-00042", ReporterUserID: creator.Id, CreateAt: runDateTestCreateAt}

		result := svc.resolveAttributePlaceholders("{SEQ} started on {run_date}", run)
		assert.Equal(t, "INC-00042 started on 2001-02-02", result)
	})

	t.Run("falls back to UTC when the creator cannot be loaded", func(t *testing.T) {
		mockAPI := &plugintest.API{}
		mockAPI.On("GetUser", "gone").Return(nil, model.NewAppError("GetUser", "not_found", nil, "", 404))
		t.Cleanup(func() { mockAPI.AssertExpectations(t) })
		svc := &PlaybookRunServiceImpl{pluginAPI: pluginapi.NewClient(mockAPI, nil)}
		run := &PlaybookRun{SequentialID: "INC-00042", ReporterUserID: "gone", CreateAt: runDateTestCreateAt}

		assert.Equal(t, "2001-02-03", svc.resolveAttributePlaceholders("{RUN_DATE}", run))
	})

	t.Run("a run property field with the same name wins over the token", func(t *testing.T) {
		svc := &PlaybookRunServiceImpl{}
		run := &PlaybookRun{
			SequentialID:   "INC-00042",
			CreateAt:       runDateTestCreateAt,
			PropertyFields: []PropertyField{textField("fld", "Run_Date")},
			PropertyValues: []PropertyValue{{FieldID: "fld", Value: mustJSON("Q4 freeze")}},
		}

		assert.Equal(t, "INC-00042 - Q4 freeze", svc.resolveAttributePlaceholders("{SEQ} - {RUN_DATE}", run))
	})
}

func newResolveUserTestService(t *testing.T, user *model.User, showFullName *bool) *PlaybookRunServiceImpl {
	t.Helper()
	mockAPI := &plugintest.API{}
	mockAPI.On("GetUser", user.Id).Return(user, nil)
	cfg := &model.Config{
		PrivacySettings: model.PrivacySettings{
			ShowFullName: showFullName,
		},
	}
	mockAPI.On("GetConfig").Return(cfg)
	t.Cleanup(func() { mockAPI.AssertExpectations(t) })
	return &PlaybookRunServiceImpl{pluginAPI: pluginapi.NewClient(mockAPI, nil)}
}

func TestResolveUserDisplayName(t *testing.T) {
	t.Run("returns full name when ShowFullName is true", func(t *testing.T) {
		user := &model.User{Id: "u1", Username: "jsmith", FirstName: "John", LastName: "Smith"}
		svc := newResolveUserTestService(t, user, model.NewPointer(true))
		assert.Equal(t, "John Smith", svc.resolveUserDisplayName("u1"))
	})

	t.Run("returns username when ShowFullName is false", func(t *testing.T) {
		user := &model.User{Id: "u1", Username: "jsmith", FirstName: "John", LastName: "Smith"}
		svc := newResolveUserTestService(t, user, model.NewPointer(false))
		assert.Equal(t, "jsmith", svc.resolveUserDisplayName("u1"))
	})

	t.Run("falls back to userID when user lookup fails", func(t *testing.T) {
		mockAPI := &plugintest.API{}
		mockAPI.On("GetUser", "missing-user").Return(nil, model.NewAppError("GetUser", "not_found", nil, "", 404))
		t.Cleanup(func() { mockAPI.AssertExpectations(t) })
		svc := &PlaybookRunServiceImpl{pluginAPI: pluginapi.NewClient(mockAPI, nil)}
		assert.Equal(t, "missing-user", svc.resolveUserDisplayName("missing-user"))
	})
}
