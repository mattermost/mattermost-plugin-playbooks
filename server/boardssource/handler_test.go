// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package boardssource

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHandlerRejectsUntrustedCallers(t *testing.T) {
	for name, tc := range map[string]struct {
		method string
		plugin string
	}{
		"no plugin id":       {method: http.MethodPost},
		"another plugin":     {method: http.MethodPost, plugin: "com.example.other"},
		"wrong method":       {method: http.MethodGet, plugin: BoardsPluginID},
		"wrong method other": {method: http.MethodPut, plugin: BoardsPluginID},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake()

			rec := callRaw(f.handler(), tc.method, PathPrefix+opFields, []byte(`{}`), func(r *http.Request) {
				if tc.plugin != "" {
					r.Header.Set(pluginIDHeader, tc.plugin)
				}
				r.Header.Set("Mattermost-User-Id", f.userID)
			})

			require.Equal(t, http.StatusForbidden, rec.Code)
			assert.Equal(t, "forbidden", errorMessage(t, rec))
			assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
			assert.Empty(t, f.getUserCalls)
			assert.Empty(t, f.audits)
		})
	}
}

func TestHandlerActsAsTheUserInTheBody(t *testing.T) {
	f := newFake()

	rec := callHandler(t, f.handler(), opFields, f.body(nil), func(r *http.Request) {
		r.Header.Set("Mattermost-User-Id", model.NewId())
		r.Header.Set("Mattermost-Plugin-Acting-User-Id", model.NewId())
	})

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, []string{f.userID}, f.getUserCalls)
}

func TestHandlerRejectsActingUsers(t *testing.T) {
	deleted := model.NewId()

	for name, userID := range map[string]string{
		"invalid id":  "not-an-id",
		"empty id":    "",
		"unknown":     model.NewId(),
		"deactivated": deleted,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake()
			f.users[deleted] = &model.User{Id: deleted, DeleteAt: 1}

			rec := f.call(t, opFields, f.body(map[string]any{"acting_user_id": userID}))

			require.Equal(t, http.StatusForbidden, rec.Code)
			assert.Equal(t, "forbidden", errorMessage(t, rec))
			assert.Empty(t, f.audits)
		})
	}
}

func TestHandlerRequestValidation(t *testing.T) {
	t.Run("body over 1 MB", func(t *testing.T) {
		f := newFake()

		rec := f.call(t, opUpdate, f.body(map[string]any{"value": strings.Repeat("a", maxRequestBodySize)}))

		require.Equal(t, http.StatusBadRequest, rec.Code)
		assert.NotEmpty(t, errorMessage(t, rec))
		assert.Empty(t, f.getUserCalls)
	})

	t.Run("malformed JSON", func(t *testing.T) {
		f := newFake()

		rec := callRaw(f.handler(), http.MethodPost, PathPrefix+opQuery, []byte(`{"source_id":`), func(r *http.Request) {
			r.Header.Set(pluginIDHeader, BoardsPluginID)
		})

		require.Equal(t, http.StatusBadRequest, rec.Code)
		assert.NotEmpty(t, errorMessage(t, rec))
	})

	t.Run("other source", func(t *testing.T) {
		f := newFake()

		rec := f.call(t, opFields, f.body(map[string]any{"source_id": "tasks"}))

		require.Equal(t, http.StatusBadRequest, rec.Code)
		assert.Empty(t, f.getUserCalls)
	})

	t.Run("unknown operation", func(t *testing.T) {
		f := newFake()

		rec := f.call(t, "delete_everything", f.body(nil))

		require.Equal(t, http.StatusNotFound, rec.Code)
		assert.Empty(t, f.getUserCalls)
	})
}

func TestHandlerAudit(t *testing.T) {
	f := newFake()

	rec := f.call(t, opFields, f.body(nil))
	require.Equal(t, http.StatusOK, rec.Code)

	require.Len(t, f.audits, 1)
	audit := f.audits[0]
	assert.Equal(t, "interPluginActAsUser", audit.EventName)
	assert.Equal(t, model.AuditStatusSuccess, audit.Status)
	assert.Equal(t, f.userID, audit.Actor.UserId)
	assert.Equal(t, map[string]any{
		"caller_plugin_id": BoardsPluginID,
		"acting_user_id":   f.userID,
		"method":           http.MethodPost,
		"url":              PathPrefix + opFields,
		"op":               opFields,
	}, audit.EventData.Parameters)
}

func TestHandlerHidesInternalErrors(t *testing.T) {
	f := newFake()
	f.setErr = assert.AnError
	run := f.addRun(f.newRun(time.Now().UnixMilli()))

	rec := f.call(t, opUpdate, f.body(map[string]any{
		"record_id": run.ID,
		"field_id":  "f_notes",
		"value":     "hello",
	}))

	require.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Equal(t, messageInternal, errorMessage(t, rec))
	assert.NotContains(t, rec.Body.String(), assert.AnError.Error())
}
