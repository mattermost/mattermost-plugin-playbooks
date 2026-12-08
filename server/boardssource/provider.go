// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package boardssource

import (
	"bytes"
	"encoding/json"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"github.com/mattermost/mattermost-plugin-playbooks/server/app"
)

const (
	builtinStatus           = "run_status"
	builtinOwner            = "run_owner"
	builtinParticipants     = "run_participants"
	builtinStarted          = "run_started"
	builtinEnded            = "run_ended"
	builtinLastStatusUpdate = "run_last_status_update"

	builtinFieldPrefix = "run_"

	defaultPerPage   = 100
	maxPerPage       = 200
	maxChoices       = 500
	choicesPageSize  = 100
	maxChoicesPages  = 50
	maxCursorPage    = 1_000_000
	cursorSuffix     = "runspage"
	maxRecordTitle   = 256
	maxFields        = 200
	maxRecordValues  = 200
	valueChangesScan = 5000
	valueChangesRuns = 500

	messageChoosePlaybook = "Choose a playbook."
	messageCantUse        = "You can't use this playbook."
	messageOtherTeam      = "This playbook belongs to another team."
	messageBadCursor      = "Invalid page cursor."
	messageCantEditRun    = "You can't edit this run."
	messageFinishedRun    = "You can't edit a finished run."
	messageNotEditable    = "This value can't be edited."
	messageOptionMissing  = "That option isn't available on this run."
	messageBadValue       = "That value isn't valid for this attribute."
	messageUserNotOnRun   = "That user can't be added to this run."
	messageNoAttributes   = "Playbook attributes are not available on this license."
	messageNotFound       = "not found"
)

// Boards only accepts ids matching this pattern, and reserves the "__" prefix for itself.
var boardsIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

type PlaybookReader interface {
	Get(id string) (app.Playbook, error)
	GetPlaybooksForTeam(requesterInfo app.RequesterInfo, teamID string, opts app.PlaybookFilterOptions) (app.GetPlaybooksResults, error)
}

type RunService interface {
	GetPlaybookRun(id string) (*app.PlaybookRun, error)
	GetPlaybookRuns(requesterInfo app.RequesterInfo, options app.PlaybookRunFilterOptions) (*app.GetPlaybookRunsResults, error)
	SetRunPropertyValue(userID, runID, fieldID string, value json.RawMessage) (*app.PropertyValue, error)
}

type Permissions interface {
	PlaybookViewWithPlaybook(userID string, playbook app.Playbook) error
	RunViewWithRun(userID string, run *app.PlaybookRun) error
	RunManagePropertiesWithRun(userID string, run *app.PlaybookRun) error
}

type Properties interface {
	GetPropertyFields(playbookID string) ([]app.PropertyField, error)
	GetRunIDsWithValuesUpdatedSince(since int64, maxValues int) ([]string, error)
	SanitizePropertyValue(fieldType model.PropertyFieldType, raw json.RawMessage) (json.RawMessage, error)
}

type Users interface {
	GetUser(id string) (*model.User, error)
	RequesterInfo(userID string) (app.RequesterInfo, error)
}

// Deps are the collaborators the Boards data source needs.
type Deps struct {
	Playbooks         PlaybookReader
	Runs              RunService
	Permissions       Permissions
	Properties        Properties
	Users             Users
	AttributesAllowed func() bool
	SiteURL           func() string
	Auditor           app.Auditor
}

// Provider implements the operations of the Boards data source protocol.
type Provider struct {
	deps Deps
}

func NewProvider(deps Deps) *Provider {
	return &Provider{deps: deps}
}

type boardsOption struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color,omitempty"`
}

type boardsField struct {
	ID    string         `json:"id"`
	Name  string         `json:"name"`
	Type  string         `json:"type"`
	Attrs map[string]any `json:"attrs"`
}

type recordValue struct {
	FieldID    string          `json:"field_id"`
	TargetID   string          `json:"target_id"`
	TargetType string          `json:"target_type"`
	Value      json.RawMessage `json:"value"`
}

type record struct {
	ID          string        `json:"id"`
	Title       string        `json:"title"`
	Description string        `json:"description"`
	URL         string        `json:"url"`
	CreateAt    int64         `json:"create_at"`
	UpdateAt    int64         `json:"update_at"`
	Editable    bool          `json:"editable"`
	Values      []recordValue `json:"values"`
}

type queryResponse struct {
	Records []record `json:"records"`
	HasMore bool     `json:"has_more"`
	Next    string   `json:"next,omitempty"`
}

type changesResponse struct {
	queryResponse
	DeletedIDs []string `json:"deleted_ids"`
}

func (p *Provider) checkActingUser(userID string) error {
	if !model.IsValidId(userID) {
		return errors.New("acting user id is not valid")
	}

	user, err := p.deps.Users.GetUser(userID)
	if err != nil {
		return errors.Wrap(err, "failed to get acting user")
	}
	if user == nil || user.DeleteAt != 0 {
		return errors.New("acting user is not active")
	}

	return nil
}

// ConfigOptions lists the playbooks that can be picked as the source of a board.
func (p *Provider) ConfigOptions(req *request) (any, error) {
	teamID := req.Board.TeamID
	if !model.IsValidId(teamID) {
		return nil, newHTTPError(http.StatusBadRequest, "Choose a team.")
	}

	info, err := p.deps.Users.RequesterInfo(req.ActingUserID)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get requester info")
	}
	info.TeamID = teamID

	type choice struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	choices := []choice{}

	for page := 0; page < maxChoicesPages && len(choices) < maxChoices; page++ {
		results, err := p.deps.Playbooks.GetPlaybooksForTeam(info, teamID, app.PlaybookFilterOptions{
			Sort:         app.SortByTitle,
			Direction:    app.DirectionAsc,
			WithArchived: false,
			Page:         page,
			PerPage:      choicesPageSize,
		})
		if errors.Is(err, app.ErrNotFound) {
			break
		}
		if err != nil {
			return nil, errors.Wrap(err, "failed to list playbooks")
		}

		for _, pb := range results.Items {
			if pb.DeleteAt != 0 || pb.TeamID != teamID {
				continue
			}
			if p.deps.Permissions.PlaybookViewWithPlaybook(req.ActingUserID, pb) != nil {
				continue
			}
			choices = append(choices, choice{ID: pb.ID, Name: pb.Title})
			if len(choices) >= maxChoices {
				break
			}
		}

		if !results.HasMore || len(results.Items) == 0 {
			break
		}
	}

	sort.SliceStable(choices, func(i, j int) bool {
		return strings.ToLower(choices[i].Name) < strings.ToLower(choices[j].Name)
	})

	return map[string]any{
		"options": []map[string]any{{
			"key":      "playbook_id",
			"label":    "Playbook",
			"type":     "select",
			"required": true,
			"choices":  choices,
		}},
	}, nil
}

// Validate checks that a board may be backed by the configured playbook and returns the
// normalized config.
func (p *Provider) Validate(req *request) (any, error) {
	pb, err := p.viewablePlaybook(req)
	if err != nil {
		return nil, err
	}
	if pb.DeleteAt != 0 {
		return nil, newHTTPError(http.StatusForbidden, messageCantUse)
	}
	if pb.TeamID != req.Board.TeamID {
		return nil, newHTTPError(http.StatusBadRequest, messageOtherTeam)
	}

	return map[string]any{"config": map[string]string{"playbook_id": pb.ID}}, nil
}

// Fields describes the columns of the board: built-ins first, then the playbook attributes.
func (p *Provider) Fields(req *request) (any, error) {
	pb, err := p.precheck(req)
	if err != nil {
		return nil, err
	}

	visible, err := p.visibleFields(pb.ID)
	if err != nil {
		return nil, err
	}

	fields := builtinFields()
	for i := range visible {
		fields = append(fields, toBoardsField(&visible[i]))
	}

	return map[string]any{"fields": fields}, nil
}

// Query returns one page of the playbook's runs, newest first.
func (p *Provider) Query(req *request) (any, error) {
	pb, err := p.precheck(req)
	if err != nil {
		return nil, err
	}
	page, err := parseCursor(req.Before)
	if err != nil {
		return nil, err
	}
	perPage := clampPerPage(req.PerPage)

	results, err := p.listRuns(req, pb.ID, page, perPage, 0)
	if err != nil {
		return nil, err
	}
	visible, err := p.visibleFields(pb.ID)
	if err != nil {
		return nil, err
	}

	items := results.Items
	if len(items) > perPage {
		items = items[:perPage]
	}

	resp := queryResponse{
		Records: p.buildRecords(req.ActingUserID, items, visible),
		HasMore: results.HasMore,
	}
	if resp.HasMore {
		resp.Next = formatCursor(page + 1)
	}

	return resp, nil
}

// Changes returns the runs that changed since the given time. Runs whose only change is an
// attribute value are not matched by the run's own update time, so they are appended after
// the runs that are.
func (p *Provider) Changes(req *request) (any, error) {
	pb, err := p.precheck(req)
	if err != nil {
		return nil, err
	}
	if req.Since <= 0 {
		return nil, newHTTPError(http.StatusBadRequest, "Invalid change marker.")
	}
	page, err := parseCursor(req.Before)
	if err != nil {
		return nil, err
	}
	perPage := clampPerPage(req.PerPage)

	results, err := p.listRuns(req, pb.ID, page, perPage, req.Since)
	if err != nil {
		return nil, err
	}

	runs := results.Items
	if len(runs) > perPage {
		runs = runs[:perPage]
	}

	end := (page + 1) * perPage
	hasMore := results.HasMore
	if !hasMore || len(runs) < perPage {
		valueOnly, err := p.valueOnlyChanges(req, pb.ID)
		if err != nil {
			return nil, err
		}

		offset := page*perPage - results.TotalCount
		if offset < 0 {
			offset = 0
		}
		for i := offset; i < len(valueOnly) && len(runs) < perPage; i++ {
			runs = append(runs, valueOnly[i])
		}
		hasMore = end < results.TotalCount+len(valueOnly)
	}

	visible, err := p.visibleFields(pb.ID)
	if err != nil {
		return nil, err
	}

	resp := changesResponse{
		queryResponse: queryResponse{
			Records: p.buildRecords(req.ActingUserID, runs, visible),
			HasMore: hasMore,
		},
		DeletedIDs: []string{},
	}
	if hasMore {
		resp.Next = formatCursor(page + 1)
	}

	return resp, nil
}

// Update writes one attribute value of a run through the regular run service, so the timeline,
// conditions and websocket updates behave as if the value was edited in Playbooks.
func (p *Provider) Update(req *request) (any, error) {
	pb, err := p.precheck(req)
	if err != nil {
		return nil, err
	}
	if !p.deps.AttributesAllowed() {
		return nil, newHTTPError(http.StatusForbidden, messageNoAttributes)
	}

	if !model.IsValidId(req.RecordID) {
		return nil, newHTTPError(http.StatusNotFound, messageNotFound)
	}
	run, loadErr := p.deps.Runs.GetPlaybookRun(req.RecordID)
	if loadErr != nil || run == nil || run.PlaybookID != pb.ID {
		return nil, wrapHTTPError(http.StatusNotFound, messageNotFound, loadErr)
	}
	// A run the user can't see is reported like a missing one.
	if viewErr := p.deps.Permissions.RunViewWithRun(req.ActingUserID, run); viewErr != nil {
		return nil, wrapHTTPError(http.StatusNotFound, messageNotFound, viewErr)
	}
	if manageErr := p.deps.Permissions.RunManagePropertiesWithRun(req.ActingUserID, run); manageErr != nil {
		return nil, wrapHTTPError(http.StatusForbidden, messageCantEditRun, manageErr)
	}
	if app.EnsureRunIsActive(run) != nil {
		return nil, newHTTPError(http.StatusBadRequest, messageFinishedRun)
	}

	if strings.HasPrefix(req.FieldID, builtinFieldPrefix) {
		return nil, newHTTPError(http.StatusBadRequest, messageNotEditable)
	}

	visible, err := p.visibleFields(pb.ID)
	if err != nil {
		return nil, err
	}
	mapper := NewRunFieldMapper(visible, run.PropertyFields)

	runField, mapped, err := mapper.ToRunValue(req.FieldID, req.Value)
	if err != nil {
		return nil, p.mapValueError(mapper, req.FieldID, err)
	}

	value, err := p.clearableValue(runField.Type, mapped)
	if err != nil {
		return nil, err
	}

	if _, err := p.deps.Runs.SetRunPropertyValue(req.ActingUserID, run.ID, runField.ID, value); err != nil {
		switch {
		case errors.Is(err, app.ErrNoPermissions):
			return nil, wrapHTTPError(http.StatusBadRequest, messageUserNotOnRun, err)
		case errors.Is(err, app.ErrPropertyFieldNotOnRun):
			return nil, p.mapValueError(mapper, req.FieldID, errors.Wrap(ErrFieldNotOnRun, err.Error()))
		}
		return nil, errors.Wrap(err, "failed to set run property value")
	}

	updated, err := p.deps.Runs.GetPlaybookRun(run.ID)
	if err != nil {
		return nil, errors.Wrap(err, "failed to reload run")
	}

	records := p.buildRecords(req.ActingUserID, []app.PlaybookRun{*updated}, visible)
	return map[string]any{"record": records[0]}, nil
}

// clearableValue sanitizes a value for the run field. Empty values clear the attribute,
// which the rest of Playbooks does by writing null for every field type.
func (p *Provider) clearableValue(fieldType model.PropertyFieldType, value json.RawMessage) (json.RawMessage, error) {
	null := json.RawMessage("null")
	if isEmptyValue(value) {
		return null, nil
	}

	sanitized, err := p.deps.Properties.SanitizePropertyValue(fieldType, value)
	if err != nil {
		return nil, wrapHTTPError(http.StatusBadRequest, messageBadValue, err)
	}
	if isEmptyValue(sanitized) {
		return null, nil
	}

	return sanitized, nil
}

func (p *Provider) mapValueError(mapper *RunFieldMapper, fieldID string, err error) error {
	switch {
	case errors.Is(err, ErrFieldNotOnRun):
		name := "you selected"
		if pf, ok := mapper.PlaybookField(fieldID); ok {
			name = pf.Name
		}
		return wrapHTTPError(http.StatusBadRequest, "This run doesn't have the attribute "+name+".", err)
	case errors.Is(err, ErrOptionNotMapped):
		return wrapHTTPError(http.StatusBadRequest, messageOptionMissing, err)
	default:
		return wrapHTTPError(http.StatusBadRequest, messageNotEditable, err)
	}
}

func parsePlaybookID(config json.RawMessage) (string, error) {
	var cfg map[string]any
	if len(bytes.TrimSpace(config)) > 0 {
		if err := json.Unmarshal(config, &cfg); err != nil {
			return "", wrapHTTPError(http.StatusBadRequest, messageChoosePlaybook, err)
		}
	}

	id, _ := cfg["playbook_id"].(string)
	if !model.IsValidId(id) {
		return "", newHTTPError(http.StatusBadRequest, messageChoosePlaybook)
	}

	return id, nil
}

// viewablePlaybook loads the configured playbook. A missing playbook and one the user may
// not view are indistinguishable to the caller.
func (p *Provider) viewablePlaybook(req *request) (app.Playbook, error) {
	id, err := parsePlaybookID(req.Config)
	if err != nil {
		return app.Playbook{}, err
	}

	pb, err := p.deps.Playbooks.Get(id)
	if err != nil {
		return app.Playbook{}, wrapHTTPError(http.StatusForbidden, messageCantUse, err)
	}
	if err := p.deps.Permissions.PlaybookViewWithPlaybook(req.ActingUserID, pb); err != nil {
		return app.Playbook{}, wrapHTTPError(http.StatusForbidden, messageCantUse, err)
	}

	return pb, nil
}

// precheck is the access check shared by the operations that work on a board's runs.
// Archived playbooks stay readable so existing boards keep working.
func (p *Provider) precheck(req *request) (app.Playbook, error) {
	pb, err := p.viewablePlaybook(req)
	if err != nil {
		return app.Playbook{}, err
	}
	if pb.TeamID != req.Board.TeamID {
		return app.Playbook{}, newHTTPError(http.StatusBadRequest, messageOtherTeam)
	}

	return pb, nil
}

func (p *Provider) listRuns(req *request, playbookID string, page, perPage int, activitySince int64) (*app.GetPlaybookRunsResults, error) {
	info, err := p.deps.Users.RequesterInfo(req.ActingUserID)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get requester info")
	}
	info.TeamID = req.Board.TeamID

	results, err := p.deps.Runs.GetPlaybookRuns(info, app.PlaybookRunFilterOptions{
		PlaybookID:    playbookID,
		TeamID:        req.Board.TeamID,
		Sort:          app.SortByCreateAt,
		Direction:     app.DirectionDesc,
		Page:          page,
		PerPage:       perPage,
		ActivitySince: activitySince,
		SkipExtras:    true,
	})
	if err != nil {
		return nil, errors.Wrap(err, "failed to get playbook runs")
	}
	if results == nil {
		return &app.GetPlaybookRunsResults{}, nil
	}

	return results, nil
}

// valueOnlyChanges returns the visible runs of the playbook whose attribute values changed
// without the run itself being updated, newest first.
func (p *Provider) valueOnlyChanges(req *request, playbookID string) ([]app.PlaybookRun, error) {
	if !p.deps.AttributesAllowed() {
		return nil, nil
	}

	ids, err := p.deps.Properties.GetRunIDsWithValuesUpdatedSince(req.Since, valueChangesScan)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get runs with changed values")
	}
	if len(ids) > valueChangesRuns {
		ids = ids[:valueChangesRuns]
	}

	var runs []app.PlaybookRun
	for _, id := range ids {
		run, err := p.deps.Runs.GetPlaybookRun(id)
		if err != nil || run == nil {
			logrus.WithError(err).WithField("run_id", id).Debug("Skipping run with changed values")
			continue
		}
		if run.PlaybookID != playbookID || run.TeamID != req.Board.TeamID || run.UpdateAt >= req.Since {
			continue
		}
		if p.deps.Permissions.RunViewWithRun(req.ActingUserID, run) != nil {
			continue
		}
		runs = append(runs, *run)
	}

	sort.SliceStable(runs, func(i, j int) bool {
		if runs[i].CreateAt != runs[j].CreateAt {
			return runs[i].CreateAt > runs[j].CreateAt
		}
		return runs[i].ID < runs[j].ID
	})

	return runs, nil
}

// visibleFields returns the playbook attributes shown on the board, in display order. It is
// also the set of attributes that may be read or written.
func (p *Provider) visibleFields(playbookID string) ([]app.PropertyField, error) {
	if !p.deps.AttributesAllowed() {
		return nil, nil
	}

	all, err := p.deps.Properties.GetPropertyFields(playbookID)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get playbook property fields")
	}

	visible := make([]app.PropertyField, 0, len(all))
	for _, f := range all {
		if f.Attrs.Visibility == app.PropertyFieldVisibilityHidden {
			continue
		}
		if !boardsIDPattern.MatchString(f.ID) || strings.HasPrefix(f.ID, "__") {
			continue
		}
		visible = append(visible, f)
	}

	sort.SliceStable(visible, func(i, j int) bool {
		return visible[i].Attrs.SortOrder < visible[j].Attrs.SortOrder
	})

	if limit := maxFields - len(builtinFields()); len(visible) > limit {
		visible = visible[:limit]
	}

	return visible, nil
}

func builtinFields() []boardsField {
	readOnly := func() map[string]any { return map[string]any{"read_only": true} }

	statusAttrs := readOnly()
	statusAttrs["options"] = []boardsOption{
		{ID: app.StatusInProgress, Name: "In progress", Color: "blue"},
		{ID: app.StatusFinished, Name: "Finished", Color: "green"},
	}

	return []boardsField{
		{ID: builtinStatus, Name: "Status", Type: string(model.PropertyFieldTypeSelect), Attrs: statusAttrs},
		{ID: builtinOwner, Name: "Owner", Type: string(model.PropertyFieldTypeUser), Attrs: readOnly()},
		{ID: builtinParticipants, Name: "Participants", Type: string(model.PropertyFieldTypeMultiuser), Attrs: readOnly()},
		{ID: builtinStarted, Name: "Started", Type: string(model.PropertyFieldTypeDate), Attrs: readOnly()},
		{ID: builtinEnded, Name: "Ended", Type: string(model.PropertyFieldTypeDate), Attrs: readOnly()},
		{ID: builtinLastStatusUpdate, Name: "Last status update", Type: string(model.PropertyFieldTypeDate), Attrs: readOnly()},
	}
}

func toBoardsField(f *app.PropertyField) boardsField {
	attrs := map[string]any{}

	switch f.Type {
	case model.PropertyFieldTypeSelect, model.PropertyFieldTypeMultiselect:
		options := make([]boardsOption, 0, len(f.Attrs.Options))
		for _, opt := range f.Attrs.Options {
			if opt == nil {
				continue
			}
			options = append(options, boardsOption{ID: opt.GetID(), Name: opt.GetName(), Color: opt.GetValue("color")})
		}
		attrs["options"] = options
	case model.PropertyFieldTypeText:
		if f.Attrs.ValueType == "url" {
			attrs["value_type"] = "url"
		}
	}

	return boardsField{ID: f.ID, Name: f.Name, Type: string(f.Type), Attrs: attrs}
}

func (p *Provider) buildRecords(userID string, runs []app.PlaybookRun, visible []app.PropertyField) []record {
	attributesAllowed := p.deps.AttributesAllowed()
	siteURL := strings.TrimRight(p.deps.SiteURL(), "/")

	records := make([]record, 0, len(runs))
	for i := range runs {
		run := &runs[i]

		updateAt := run.UpdateAt
		for _, pv := range run.PropertyValues {
			if pv.UpdateAt > updateAt {
				updateAt = pv.UpdateAt
			}
		}

		values := builtinValues(run)
		if attributesAllowed {
			values = append(values, p.attributeValues(run, visible)...)
		}
		if len(values) > maxRecordValues {
			values = values[:maxRecordValues]
		}

		editable := attributesAllowed &&
			app.EnsureRunIsActive(run) == nil &&
			p.deps.Permissions.RunManagePropertiesWithRun(userID, run) == nil

		records = append(records, record{
			ID:          run.ID,
			Title:       truncateRunes(run.Name, maxRecordTitle),
			Description: run.Summary,
			URL:         siteURL + app.GetRunDetailsRelativeURL(run.ID),
			CreateAt:    run.CreateAt,
			UpdateAt:    updateAt,
			Editable:    editable,
			Values:      values,
		})
	}

	return records
}

func (p *Provider) attributeValues(run *app.PlaybookRun, visible []app.PropertyField) []recordValue {
	mapper := NewRunFieldMapper(visible, run.PropertyFields)

	values := []recordValue{}
	for _, pv := range run.PropertyValues {
		fieldID, mapped, ok := mapper.ToPlaybookValue(pv.FieldID, pv.Value)
		if !ok {
			continue
		}
		values = append(values, newRecordValue(fieldID, run.ID, mapped))
	}

	return values
}

func builtinValues(run *app.PlaybookRun) []recordValue {
	values := []recordValue{}
	add := func(fieldID string, value any) {
		data, err := json.Marshal(value)
		if err != nil {
			return
		}
		values = append(values, newRecordValue(fieldID, run.ID, data))
	}

	if run.CurrentStatus != "" {
		add(builtinStatus, run.CurrentStatus)
	}
	if run.OwnerUserID != "" {
		add(builtinOwner, run.OwnerUserID)
	}
	if len(run.ParticipantIDs) > 0 {
		add(builtinParticipants, run.ParticipantIDs)
	}
	for _, ts := range []struct {
		fieldID string
		millis  int64
	}{
		{builtinStarted, run.CreateAt},
		{builtinEnded, run.EndAt},
		{builtinLastStatusUpdate, run.LastStatusUpdateAt},
	} {
		if ts.millis > 0 {
			add(ts.fieldID, time.UnixMilli(ts.millis).UTC().Format(time.RFC3339))
		}
	}

	return values
}

func newRecordValue(fieldID, runID string, value json.RawMessage) recordValue {
	return recordValue{FieldID: fieldID, TargetID: runID, TargetType: app.PropertyTargetTypeRun, Value: value}
}

func truncateRunes(s string, limit int) string {
	if utf8.RuneCountInString(s) <= limit {
		return s
	}

	return string([]rune(s)[:limit])
}

func clampPerPage(perPage int) int {
	switch {
	case perPage <= 0:
		return defaultPerPage
	case perPage > maxPerPage:
		return maxPerPage
	}

	return perPage
}

func formatCursor(page int) string {
	return strconv.Itoa(page) + ":" + cursorSuffix
}

func parseCursor(cursor string) (int, error) {
	if cursor == "" {
		return 0, nil
	}

	pageStr, suffix, found := strings.Cut(cursor, ":")
	if !found || suffix != cursorSuffix {
		return 0, newHTTPError(http.StatusBadRequest, messageBadCursor)
	}
	page, err := strconv.Atoi(pageStr)
	if err != nil || page < 0 || page > maxCursorPage {
		return 0, newHTTPError(http.StatusBadRequest, messageBadCursor)
	}

	return page, nil
}
