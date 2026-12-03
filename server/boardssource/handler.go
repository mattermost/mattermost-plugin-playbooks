// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package boardssource

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
)

const (
	// PathPrefix is where Playbooks mounts the Boards data source protocol.
	PathPrefix = "/boards-source/v1/"

	maxRequestBodySize = 1 << 20

	pluginIDHeader = "Mattermost-Plugin-ID"

	opConfigOptions = "config_options"
	opValidate      = "validate"
	opFields        = "fields"
	opQuery         = "query"
	opChanges       = "changes"
	opUpdate        = "update"

	messageForbidden = "forbidden"
	messageInternal  = "Something went wrong."
)

type httpError struct {
	status int
	msg    string
	err    error
}

func (e *httpError) Error() string {
	if e.err != nil {
		return e.msg + ": " + e.err.Error()
	}
	return e.msg
}

func (e *httpError) Unwrap() error {
	return e.err
}

func newHTTPError(status int, msg string) *httpError {
	return &httpError{status: status, msg: msg}
}

func wrapHTTPError(status int, msg string, err error) *httpError {
	return &httpError{status: status, msg: msg, err: err}
}

type boardRef struct {
	ChannelID string `json:"channel_id"`
	TeamID    string `json:"team_id"`
}

type request struct {
	SourceID     string          `json:"source_id"`
	ActingUserID string          `json:"acting_user_id"`
	Board        boardRef        `json:"board"`
	Config       json.RawMessage `json:"config"`
	Before       string          `json:"before"`
	PerPage      int             `json:"per_page"`
	Since        int64           `json:"since"`
	RecordID     string          `json:"record_id"`
	FieldID      string          `json:"field_id"`
	Value        json.RawMessage `json:"value"`
}

// Handler serves the Boards data source protocol for playbook runs. Boards is the only
// accepted caller and always names the user it acts for, so every operation is authorized
// against that user rather than against the request's own user.
type Handler struct {
	provider *Provider
}

func NewHandler(provider *Provider) *Handler {
	return &Handler{provider: provider}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// The server strips this header from external requests, so it can't be forged.
	if r.Method != http.MethodPost || r.Header.Get(pluginIDHeader) != BoardsPluginID {
		writeError(w, http.StatusForbidden, messageForbidden)
		return
	}

	op := strings.TrimPrefix(r.URL.Path, PathPrefix)
	handle := h.operation(op)
	if handle == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}

	var req request
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodySize)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		logrus.WithError(err).WithField("op", op).Warn("Boards source request could not be decoded")
		writeError(w, http.StatusBadRequest, "Invalid request.")
		return
	}
	if req.SourceID != SourceID {
		writeError(w, http.StatusBadRequest, "Unknown data source.")
		return
	}

	logger := logrus.WithFields(logrus.Fields{
		"op":             op,
		"acting_user_id": req.ActingUserID,
		"board_team_id":  req.Board.TeamID,
	})

	if err := h.provider.checkActingUser(req.ActingUserID); err != nil {
		logger.WithError(err).Warn("Boards source request rejected: invalid acting user")
		writeError(w, http.StatusForbidden, messageForbidden)
		return
	}

	h.audit(r, op, req.ActingUserID)

	result, err := handle(&req)
	if err != nil {
		writeOperationError(w, logger, err)
		return
	}

	writeJSON(w, http.StatusOK, result)
}

func (h *Handler) operation(op string) func(*request) (any, error) {
	switch op {
	case opConfigOptions:
		return h.provider.ConfigOptions
	case opValidate:
		return h.provider.Validate
	case opFields:
		return h.provider.Fields
	case opQuery:
		return h.provider.Query
	case opChanges:
		return h.provider.Changes
	case opUpdate:
		return h.provider.Update
	}
	return nil
}

func (h *Handler) audit(r *http.Request, op, actingUserID string) {
	auditor := h.provider.deps.Auditor
	if auditor == nil {
		return
	}

	rec := auditor.MakeAuditRecord("interPluginActAsUser", model.AuditStatusSuccess)
	rec.Actor.UserId = actingUserID
	model.AddEventParameterToAuditRec(rec, "caller_plugin_id", r.Header.Get(pluginIDHeader))
	model.AddEventParameterToAuditRec(rec, "acting_user_id", actingUserID)
	model.AddEventParameterToAuditRec(rec, "method", r.Method)
	model.AddEventParameterToAuditRec(rec, "url", r.URL.EscapedPath())
	model.AddEventParameterToAuditRec(rec, "op", op)
	auditor.LogAuditRec(rec)
}

func writeOperationError(w http.ResponseWriter, logger logrus.FieldLogger, err error) {
	var httpErr *httpError
	if !errors.As(err, &httpErr) {
		httpErr = wrapHTTPError(http.StatusInternalServerError, messageInternal, err)
	}

	logger = logger.WithField("status", httpErr.status)
	if httpErr.err != nil {
		logger = logger.WithError(httpErr.err)
	}
	if httpErr.status >= http.StatusInternalServerError {
		logger.Error(httpErr.msg)
	} else {
		logger.Warn(httpErr.msg)
	}

	writeError(w, httpErr.status, httpErr.msg)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, struct {
		Error string `json:"error"`
	}{Error: msg})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	data, err := json.Marshal(body)
	if err != nil {
		logrus.WithError(err).Error("Failed to encode Boards source response")
		status = http.StatusInternalServerError
		data = []byte(`{"error":"` + messageInternal + `"}`)
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if _, err := w.Write(data); err != nil {
		logrus.WithError(err).Warn("Unable to write Boards source response")
	}
}
