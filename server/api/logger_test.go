// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sirupsen/logrus"
	logrustest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLogRequest(t *testing.T) {
	oldLevel := logrus.GetLevel()
	oldHooks := logrus.StandardLogger().ReplaceHooks(make(logrus.LevelHooks))
	hook := logrustest.NewGlobal()
	logrus.SetLevel(logrus.DebugLevel)
	t.Cleanup(func() {
		logrus.StandardLogger().ReplaceHooks(oldHooks)
		logrus.SetLevel(oldLevel)
	})

	handler := LogRequest(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v0/runs?page=0", nil)
	req.Header.Set("Mattermost-User-Id", "user1")
	handler.ServeHTTP(httptest.NewRecorder(), req)

	entries := hook.AllEntries()
	require.Len(t, entries, 2)
	handled := entries[1]
	require.Equal(t, "Handled HTTP request", handled.Message)

	assert.Equal(t, http.StatusTeapot, handled.Data["status"])
	assert.Equal(t, "/api/v0/runs?page=0", handled.Data["url"])
	assert.Equal(t, "user1", handled.Data["user_id"])
	assert.IsType(t, int64(0), handled.Data["duration_ms"])
	assert.NotContains(t, handled.Data, "time", "time is reserved for timestamps by log shippers such as fluent-bit")
}
