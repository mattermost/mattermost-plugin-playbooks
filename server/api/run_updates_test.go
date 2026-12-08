// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"

	"github.com/mattermost/mattermost-plugin-playbooks/server/app"
)

func TestClassifyChannelLookupError(t *testing.T) {
	notFound := model.NewAppError("GetChannel", "app.channel.get.existing.app_error", nil, "", http.StatusNotFound)
	assert.ErrorIs(t, classifyChannelLookupError(notFound), errInvalidRunUpdate)

	internal := model.NewAppError("GetChannel", "app.channel.get.find.app_error", nil, "", http.StatusInternalServerError)
	assert.NotErrorIs(t, classifyChannelLookupError(internal), errInvalidRunUpdate)

	assert.NotErrorIs(t, classifyChannelLookupError(errors.New("connection reset")), errInvalidRunUpdate)
}

func TestHandleRunUpdateErrorHidesDetails(t *testing.T) {
	h := &ErrorHandler{}
	logger := logrus.New()

	for _, tc := range []struct {
		name string
		err  error
		code int
		body string
	}{
		{"permission", errors.Wrap(app.ErrNoPermissions, "user cannot view team team-secret"), http.StatusForbidden, "Not authorized"},
		{"invalid channel", errors.Wrap(errInvalidRunUpdate, "channel channel-secret not found"), http.StatusBadRequest, "Invalid run update"},
		{"malformed", errors.Wrap(app.ErrMalformedPlaybookRun, "channel channel-secret not in given team"), http.StatusBadRequest, "Invalid run update"},
		{"finished run", errors.Wrap(app.ErrPlaybookRunNotActive, "run run-secret"), http.StatusBadRequest, "cannot modify a finished run"},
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
