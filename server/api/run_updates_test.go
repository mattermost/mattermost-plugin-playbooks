// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/pluginapi"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"

	"github.com/mattermost/mattermost-plugin-playbooks/server/app"
)

func TestClassifyChannelLookupError(t *testing.T) {
	notFound := classifyChannelLookupError(pluginapi.ErrNotFound)
	assert.ErrorIs(t, notFound, errInvalidRunUpdate)
	assert.Equal(t, "invalid run update: channel not found", notFound.Error())

	badRequest := model.NewAppError("GetChannel", "app.channel.get.app_error", nil, "id=secret", http.StatusBadRequest)
	assert.ErrorIs(t, classifyChannelLookupError(badRequest), errInvalidRunUpdate)
	assert.NotContains(t, classifyChannelLookupError(badRequest).Error(), "secret")

	internal := model.NewAppError("GetChannel", "app.channel.get.find.app_error", nil, "", http.StatusInternalServerError)
	assert.NotErrorIs(t, classifyChannelLookupError(internal), errInvalidRunUpdate)

	assert.NotErrorIs(t, classifyChannelLookupError(errors.New("connection reset")), errInvalidRunUpdate)
}

func TestHandleRunUpdateErrorHidesPermissionDetails(t *testing.T) {
	h := &ErrorHandler{}
	logger := logrus.New()

	for _, tc := range []struct {
		name string
		err  error
		code int
		body string
	}{
		{"permission", errors.Wrap(app.ErrNoPermissions, "user cannot view team team-secret"), http.StatusForbidden, "Not authorized"},
		{"finished run", errors.Wrap(app.ErrPlaybookRunNotActive, "run run-secret"), http.StatusBadRequest, "cannot modify a finished run: already ended"},
		{"internal", errors.New("db down secret"), http.StatusInternalServerError, "internal error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			h.handleRunUpdateError(w, logger, tc.err)
			assert.Equal(t, tc.code, w.Code)
			assert.Contains(t, w.Body.String(), tc.body)
			assert.NotContains(t, w.Body.String(), "secret")
		})
	}
}
