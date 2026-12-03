// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package boardssource

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/require"

	"github.com/mattermost/mattermost-plugin-playbooks/server/app"
)

type listCall struct {
	info app.RequesterInfo
	opts app.PlaybookRunFilterOptions
}

type setCall struct {
	userID  string
	runID   string
	fieldID string
	value   json.RawMessage
}

// fake implements every dependency of the provider.
type fake struct {
	teamID      string
	otherTeamID string
	userID      string
	playbookID  string

	users           map[string]*model.User
	playbooks       map[string]app.Playbook
	deniedPlaybooks map[string]bool
	runs            map[string]*app.PlaybookRun
	runList         []app.PlaybookRun
	runViewDenied   map[string]bool
	valueRunIDs     []string
	fields          []app.PropertyField

	attributesAllowed bool
	siteURL           string

	getUserCalls []string
	listCalls    []listCall
	setCalls     []setCall
	setErr       error
	audits       []*model.AuditRecord
}

func newFake() *fake {
	f := &fake{
		teamID:            model.NewId(),
		otherTeamID:       model.NewId(),
		userID:            model.NewId(),
		playbookID:        model.NewId(),
		users:             map[string]*model.User{},
		playbooks:         map[string]app.Playbook{},
		deniedPlaybooks:   map[string]bool{},
		runs:              map[string]*app.PlaybookRun{},
		runViewDenied:     map[string]bool{},
		attributesAllowed: true,
		siteURL:           "https://mm.example.com",
	}

	f.users[f.userID] = &model.User{Id: f.userID}
	f.playbooks[f.playbookID] = app.Playbook{ID: f.playbookID, Title: "Incidents", TeamID: f.teamID}
	f.fields = []app.PropertyField{
		field("f_notes", "Notes", model.PropertyFieldTypeText, "", nil),
		field("f_status", "Stage", model.PropertyFieldTypeSelect, "", opts("pb_todo", "Todo", "pb_done", "Done")),
		field("f_hidden", "Secret", model.PropertyFieldTypeText, "", nil),
		field("f_owner", "Lead", model.PropertyFieldTypeUser, "", nil),
		field("f_link", "Link", model.PropertyFieldTypeText, "", nil),
		field("f_due", "Due", model.PropertyFieldTypeDate, "", nil),
	}
	f.fields[0].Attrs.SortOrder = 2
	f.fields[1].Attrs.SortOrder = 1
	f.fields[2].Attrs.Visibility = app.PropertyFieldVisibilityHidden
	f.fields[3].Attrs.SortOrder = 3
	f.fields[4].Attrs.SortOrder = 4
	f.fields[4].Attrs.ValueType = "url"
	f.fields[5].Attrs.SortOrder = 5

	return f
}

// newRun creates a run of the fake's playbook with run-level copies of its attributes, except
// for the due date. It is not registered anywhere.
func (f *fake) newRun(createAt int64) app.PlaybookRun {
	id := model.NewId()
	return app.PlaybookRun{
		ID:             id,
		Name:           "Run " + id[:4],
		Summary:        "A summary",
		OwnerUserID:    f.userID,
		ParticipantIDs: []string{f.userID},
		CreateAt:       createAt,
		UpdateAt:       createAt,
		CurrentStatus:  app.StatusInProgress,
		PlaybookID:     f.playbookID,
		TeamID:         f.teamID,
		PropertyFields: []app.PropertyField{
			field("rf_notes", "Notes", model.PropertyFieldTypeText, "f_notes", nil),
			field("rf_status", "Stage", model.PropertyFieldTypeSelect, "f_status", opts("r_todo", "Todo", "r_done", "Done")),
			field("rf_hidden", "Secret", model.PropertyFieldTypeText, "f_hidden", nil),
			field("rf_owner", "Lead", model.PropertyFieldTypeUser, "f_owner", nil),
			field("rf_link", "Link", model.PropertyFieldTypeText, "f_link", nil),
		},
		PropertyValues: []app.PropertyValue{},
	}
}

func (f *fake) addRun(run app.PlaybookRun) *app.PlaybookRun {
	stored := run
	f.runs[run.ID] = &stored
	f.runList = append(f.runList, run)
	return f.runs[run.ID]
}

func propValue(fieldID string, value string, updateAt int64) app.PropertyValue {
	return app.PropertyValue{FieldID: fieldID, Value: json.RawMessage(value), UpdateAt: updateAt}
}

func (f *fake) Get(id string) (app.Playbook, error) {
	pb, ok := f.playbooks[id]
	if !ok {
		return app.Playbook{}, errors.Wrap(app.ErrNotFound, "playbook")
	}
	return pb, nil
}

func (f *fake) GetPlaybooksForTeam(_ app.RequesterInfo, teamID string, opts app.PlaybookFilterOptions) (app.GetPlaybooksResults, error) {
	var all []app.Playbook
	for _, pb := range f.playbooks {
		if pb.TeamID != teamID || (!opts.WithArchived && pb.DeleteAt != 0) {
			continue
		}
		all = append(all, pb)
	}
	slices.SortFunc(all, func(a, b app.Playbook) int { return bytes.Compare([]byte(a.ID), []byte(b.ID)) })

	start := min(opts.Page*opts.PerPage, len(all))
	end := min(start+opts.PerPage, len(all))
	return app.GetPlaybooksResults{TotalCount: len(all), HasMore: end < len(all), Items: all[start:end]}, nil
}

func (f *fake) GetPlaybookRun(id string) (*app.PlaybookRun, error) {
	run, ok := f.runs[id]
	if !ok {
		return nil, errors.Wrap(app.ErrNotFound, "run")
	}
	clone := *run
	return &clone, nil
}

func (f *fake) GetPlaybookRuns(info app.RequesterInfo, opts app.PlaybookRunFilterOptions) (*app.GetPlaybookRunsResults, error) {
	f.listCalls = append(f.listCalls, listCall{info: info, opts: opts})

	var matching []app.PlaybookRun
	for _, run := range f.runList {
		stored := f.runs[run.ID]
		if opts.PlaybookID != "" && stored.PlaybookID != opts.PlaybookID {
			continue
		}
		if opts.ActivitySince > 0 && stored.UpdateAt < opts.ActivitySince {
			continue
		}
		matching = append(matching, *stored)
	}

	start := min(opts.Page*opts.PerPage, len(matching))
	end := min(start+opts.PerPage, len(matching))
	return &app.GetPlaybookRunsResults{
		TotalCount: len(matching),
		HasMore:    (opts.Page+1)*opts.PerPage < len(matching),
		Items:      matching[start:end],
	}, nil
}

func (f *fake) SetRunPropertyValue(userID, runID, fieldID string, value json.RawMessage) (*app.PropertyValue, error) {
	f.setCalls = append(f.setCalls, setCall{userID: userID, runID: runID, fieldID: fieldID, value: value})
	if f.setErr != nil {
		return nil, f.setErr
	}

	run := f.runs[runID]
	pv := app.PropertyValue{FieldID: fieldID, TargetID: runID, Value: value, UpdateAt: run.UpdateAt + 1000}
	for i := range run.PropertyValues {
		if run.PropertyValues[i].FieldID == fieldID {
			run.PropertyValues[i] = pv
			return &pv, nil
		}
	}
	run.PropertyValues = append(run.PropertyValues, pv)
	return &pv, nil
}

func (f *fake) PlaybookViewWithPlaybook(_ string, playbook app.Playbook) error {
	if f.deniedPlaybooks[playbook.ID] {
		return app.ErrNoPermissions
	}
	return nil
}

func (f *fake) RunViewWithRun(_ string, run *app.PlaybookRun) error {
	if f.runViewDenied[run.ID] {
		return app.ErrNoPermissions
	}
	return nil
}

func (f *fake) RunManagePropertiesWithRun(userID string, run *app.PlaybookRun) error {
	if run.OwnerUserID == userID || slices.Contains(run.ParticipantIDs, userID) {
		return nil
	}
	return app.ErrNoPermissions
}

func (f *fake) GetPropertyFields(string) ([]app.PropertyField, error) {
	return slices.Clone(f.fields), nil
}

func (f *fake) GetRunIDsWithValuesUpdatedSince(int64, int) ([]string, error) {
	return f.valueRunIDs, nil
}

func (f *fake) SanitizePropertyValue(fieldType model.PropertyFieldType, raw json.RawMessage) (json.RawMessage, error) {
	switch fieldType {
	case model.PropertyFieldTypeText, model.PropertyFieldTypeSelect, model.PropertyFieldTypeUser:
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, err
		}
		if fieldType == model.PropertyFieldTypeUser && s != "" && !model.IsValidId(s) {
			return nil, errors.New("invalid user id")
		}
	case model.PropertyFieldTypeMultiselect, model.PropertyFieldTypeMultiuser:
		var s []string
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, err
		}
	}
	return raw, nil
}

func (f *fake) GetUser(id string) (*model.User, error) {
	f.getUserCalls = append(f.getUserCalls, id)
	user, ok := f.users[id]
	if !ok {
		return nil, errors.New("user not found")
	}
	return user, nil
}

func (f *fake) RequesterInfo(userID string) (app.RequesterInfo, error) {
	return app.RequesterInfo{UserID: userID}, nil
}

func (f *fake) MakeAuditRecord(event string, status string) *model.AuditRecord {
	return &model.AuditRecord{EventName: event, Status: status}
}

func (f *fake) LogAuditRec(rec *model.AuditRecord) {
	f.audits = append(f.audits, rec)
}

func (f *fake) handler() *Handler {
	return NewHandler(NewProvider(Deps{
		Playbooks:         f,
		Runs:              f,
		Permissions:       f,
		Properties:        f,
		Users:             f,
		AttributesAllowed: func() bool { return f.attributesAllowed },
		SiteURL:           func() string { return f.siteURL },
		Auditor:           f,
	}))
}

// body returns a request body for the fake's board, with extra top-level keys merged in.
func (f *fake) body(extra map[string]any) map[string]any {
	body := map[string]any{
		"source_id":      SourceID,
		"acting_user_id": f.userID,
		"board":          map[string]any{"channel_id": model.NewId(), "team_id": f.teamID},
		"config":         map[string]any{"playbook_id": f.playbookID},
	}
	for k, v := range extra {
		body[k] = v
	}
	return body
}

func (f *fake) call(t *testing.T, op string, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	return callHandler(t, f.handler(), op, body, nil)
}

func callHandler(t *testing.T, h http.Handler, op string, body any, mutate func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()

	data, err := json.Marshal(body)
	require.NoError(t, err)

	return callRaw(h, http.MethodPost, PathPrefix+op, data, func(r *http.Request) {
		r.Header.Set(pluginIDHeader, BoardsPluginID)
		if mutate != nil {
			mutate(r)
		}
	})
}

func callRaw(h http.Handler, method, path string, body []byte, mutate func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if mutate != nil {
		mutate(req)
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decodeBody[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()

	var out T
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out), rec.Body.String())
	return out
}

func errorMessage(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	return decodeBody[struct {
		Error string `json:"error"`
	}](t, rec).Error
}
