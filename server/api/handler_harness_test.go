// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/mux"
	"github.com/sirupsen/logrus"
)

// allowAllLicense is a license that covers every feature.
type allowAllLicense struct{}

func (allowAllLicense) PlaybookAllowed(bool) bool         { return true }
func (allowAllLicense) RetrospectiveAllowed() bool        { return true }
func (allowAllLicense) TimelineAllowed() bool             { return true }
func (allowAllLicense) StatsAllowed() bool                { return true }
func (allowAllLicense) ChecklistItemDueDateAllowed() bool { return true }
func (allowAllLicense) PlaybookAttributesAllowed() bool   { return true }
func (allowAllLicense) ConditionalPlaybooksAllowed() bool { return true }

// callHandler calls a handler for userID as the router would, with the given path variables, and
// returns the response.
func callHandler(t *testing.T, handler func(*Context, http.ResponseWriter, *http.Request), method, target, userID, body string, vars map[string]string) *httptest.ResponseRecorder {
	t.Helper()

	var reader io.Reader = http.NoBody
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	req.Header.Set("Mattermost-User-ID", userID)
	req = mux.SetURLVars(req, vars)

	logger := logrus.New()
	logger.SetOutput(io.Discard)
	rec := httptest.NewRecorder()
	handler(&Context{logger: logger}, rec, req)
	return rec
}
