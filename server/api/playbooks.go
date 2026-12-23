// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package api

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/mux"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/pluginapi"

	"github.com/mattermost/mattermost-plugin-playbooks/server/app"
	"github.com/mattermost/mattermost-plugin-playbooks/server/config"
)

// PlaybookHandler is the API handler.
type PlaybookHandler struct {
	*ErrorHandler
	playbookService app.PlaybookService
	propertyService app.PropertyServiceReader
	categoryService app.CategoryService
	pluginAPI       *pluginapi.Client
	config          config.Service
	permissions     *app.PermissionsService
	licenseChecker  app.LicenseChecker
}

const SettingsKey = "global_settings"
const maxPlaybooksToAutocomplete = 15

type PropertyOptionInput struct {
	ID    *string `json:"id"`
	Name  string  `json:"name"`
	Color *string `json:"color"`
}

type PropertyFieldAttrsInput struct {
	Visibility string                `json:"visibility"`
	SortOrder  float64               `json:"sort_order"`
	Options    []PropertyOptionInput `json:"options"`
	ParentID   string                `json:"parent_id"`
	ValueType  string                `json:"value_type"`
}

type PropertyFieldRequest struct {
	Name  string                   `json:"name"`
	Type  string                   `json:"type"`
	Attrs *PropertyFieldAttrsInput `json:"attrs,omitempty"`
}

// PropertyFieldResponse is the body of a property field update.
// CommandsRewritten is true only when a rename stored a slash-command rewrite.
type PropertyFieldResponse struct {
	app.PropertyField
	CommandsRewritten bool `json:"commands_rewritten"`
}

// NewPlaybookHandler returns a new playbook api handler
func NewPlaybookHandler(router *mux.Router, playbookService app.PlaybookService, propertyService app.PropertyServiceReader, categoryService app.CategoryService, api *pluginapi.Client, configService config.Service, permissions *app.PermissionsService, licenseChecker app.LicenseChecker) *PlaybookHandler {
	handler := &PlaybookHandler{
		ErrorHandler:    &ErrorHandler{},
		playbookService: playbookService,
		propertyService: propertyService,
		categoryService: categoryService,
		pluginAPI:       api,
		config:          configService,
		permissions:     permissions,
		licenseChecker:  licenseChecker,
	}

	playbooksRouter := router.PathPrefix("/playbooks").Subrouter()

	playbooksRouter.HandleFunc("", withContext(handler.createPlaybook)).Methods(http.MethodPost)

	playbooksRouter.HandleFunc("", withContext(handler.getPlaybooks)).Methods(http.MethodGet)
	playbooksRouter.HandleFunc("/autocomplete", withContext(handler.getPlaybooksAutoComplete)).Methods(http.MethodGet)
	playbooksRouter.HandleFunc("/import", withContext(handler.importPlaybook)).Methods(http.MethodPost)

	playbookRouter := playbooksRouter.PathPrefix("/{id:[A-Za-z0-9]+}").Subrouter()
	playbookRouter.HandleFunc("", withContext(handler.getPlaybook)).Methods(http.MethodGet)
	playbookRouter.HandleFunc("", withContext(handler.updatePlaybook)).Methods(http.MethodPut)
	playbookRouter.HandleFunc("", withContext(handler.patchPlaybook)).Methods(http.MethodPatch)
	playbookRouter.HandleFunc("", withContext(handler.archivePlaybook)).Methods(http.MethodDelete)
	playbookRouter.HandleFunc("/restore", withContext(handler.restorePlaybook)).Methods(http.MethodPut)
	playbookRouter.HandleFunc("/export", withContext(handler.exportPlaybook)).Methods(http.MethodGet)
	playbookRouter.HandleFunc("/duplicate", withContext(handler.duplicatePlaybook)).Methods(http.MethodPost)
	playbookRouter.HandleFunc("/timing", withContext(handler.updatePlaybookTiming)).Methods(http.MethodPut)
	playbookRouter.HandleFunc("/checklist_items/{itemID:[A-Za-z0-9]+}/ai_prompt", withContext(handler.setChecklistItemAIPrompt)).Methods(http.MethodPut)

	// Favoriting only requires PlaybookView (same as GraphQL updatePlaybookFavorite).
	playbookRouter.HandleFunc("/favorite", withContext(handler.addPlaybookFavorite)).Methods(http.MethodPut)
	playbookRouter.HandleFunc("/favorite", withContext(handler.removePlaybookFavorite)).Methods(http.MethodDelete)

	propertyFieldsRouter := playbookRouter.PathPrefix("/property_fields").Subrouter()
	propertyFieldsRouter.HandleFunc("", withContext(handler.getPlaybookPropertyFields)).Methods(http.MethodGet)
	propertyFieldsRouter.HandleFunc("", withContext(handler.createPlaybookPropertyField)).Methods(http.MethodPost)
	propertyFieldsRouter.HandleFunc("/reorder", withContext(handler.reorderPlaybookPropertyFields)).Methods(http.MethodPost)
	propertyFieldRouter := propertyFieldsRouter.PathPrefix("/{fieldID:[A-Za-z0-9]+}").Subrouter()
	propertyFieldRouter.HandleFunc("", withContext(handler.updatePlaybookPropertyField)).Methods(http.MethodPut)
	propertyFieldRouter.HandleFunc("", withContext(handler.deletePlaybookPropertyField)).Methods(http.MethodDelete)

	autoFollowsRouter := playbookRouter.PathPrefix("/autofollows").Subrouter()
	autoFollowsRouter.HandleFunc("", withContext(handler.getAutoFollows)).Methods(http.MethodGet)
	autoFollowRouter := autoFollowsRouter.PathPrefix("/{userID:[A-Za-z0-9]+}").Subrouter()
	autoFollowRouter.HandleFunc("", withContext(handler.autoFollow)).Methods(http.MethodPut)
	autoFollowRouter.HandleFunc("", withContext(handler.autoUnfollow)).Methods(http.MethodDelete)

	// Membership mirrors GraphQL addPlaybookMember / removePlaybookMember.
	membersRouter := playbookRouter.PathPrefix("/members").Subrouter()
	memberRouter := membersRouter.PathPrefix("/{userID:[A-Za-z0-9]+}").Subrouter()
	memberRouter.HandleFunc("", withContext(handler.addPlaybookMember)).Methods(http.MethodPut)
	memberRouter.HandleFunc("", withContext(handler.removePlaybookMember)).Methods(http.MethodDelete)

	insightsRouter := playbooksRouter.PathPrefix("/insights").Subrouter()
	insightsRouter.HandleFunc("/user/me", withContext(handler.getTopPlaybooksForUser)).Methods(http.MethodGet)
	insightsRouter.HandleFunc("/teams/{teamID}", withContext(handler.getTopPlaybooksForTeam)).Methods(http.MethodGet)

	return handler
}

func (h *PlaybookHandler) validPlaybook(w http.ResponseWriter, logger logrus.FieldLogger, playbook *app.Playbook, previousTimingMetrics []app.TimingMetric, existingCommands map[string]struct{}, knownNames []string) bool {
	if err := app.ValidatePlaybookTitle(playbook.Title); err != nil {
		h.HandleErrorWithCode(w, logger, http.StatusBadRequest, err.Error(), err)
		return false
	}

	if err := app.ValidatePlaybookDescription(playbook.Description); err != nil {
		h.HandleErrorWithCode(w, logger, http.StatusBadRequest, err.Error(), err)
		return false
	}

	if playbook.WebhookOnCreationEnabled {
		if err := app.ValidateWebhookURLs(playbook.WebhookOnCreationURLs); err != nil {
			h.HandleErrorWithCode(w, logger, http.StatusBadRequest, err.Error(), err)
			return false
		}
	}

	if playbook.WebhookOnStatusUpdateEnabled {
		if err := app.ValidateWebhookURLs(playbook.WebhookOnStatusUpdateURLs); err != nil {
			h.HandleErrorWithCode(w, logger, http.StatusBadRequest, err.Error(), err)
			return false
		}
	}

	if playbook.CategorizeChannelEnabled {
		if err := app.ValidateCategoryName(playbook.CategoryName); err != nil {
			h.HandleErrorWithCode(w, logger, http.StatusBadRequest, "invalid category name", err)
			return false
		}
	}

	if err := app.ValidateNewChannelOnlyMode(playbook.NewChannelOnly, playbook.ChannelMode); err != nil {
		h.HandleErrorWithCode(w, logger, http.StatusBadRequest, err.Error(), err)
		return false
	}

	if err := validateTiming(playbook, previousTimingMetrics); err != nil {
		h.HandleErrorWithCode(w, logger, http.StatusBadRequest, "invalid timing metrics", err)
		return false
	}

	if len(playbook.SignalAnyKeywords) != 0 {
		playbook.SignalAnyKeywords = app.ProcessSignalAnyKeywords(playbook.SignalAnyKeywords)
	}

	if playbook.BroadcastEnabled { //nolint
		for _, channelID := range playbook.BroadcastChannelIDs {
			channel, err := h.pluginAPI.Channel.Get(channelID)
			if err != nil {
				h.HandleErrorWithCode(w, logger, http.StatusBadRequest, "broadcasting to invalid channel ID", err)
				return false
			}
			// check if channel is archived
			if channel.DeleteAt != 0 {
				h.HandleErrorWithCode(w, logger, http.StatusBadRequest, "broadcasting to archived channel", err)
				return false
			}
		}
	}
	playbook.RunNumberPrefix = app.NormalizeRunNumberPrefix(playbook.RunNumberPrefix)
	if err := app.ValidateRunNumberPrefix(playbook.RunNumberPrefix); err != nil {
		h.HandleErrorWithCode(w, logger, http.StatusBadRequest, err.Error(), err)
		return false
	}

	if err := app.ValidateChannelNameTemplate(playbook.ChannelNameTemplate); err != nil {
		h.HandleErrorWithCode(w, logger, http.StatusBadRequest, err.Error(), err)
		return false
	}

	for listIndex := range playbook.Checklists {
		for itemIndex := range playbook.Checklists[listIndex].Items {
			item := playbook.Checklists[listIndex].Items[itemIndex]
			if err := app.ValidateChecklistItemTitle(item.Title); err != nil {
				h.HandleErrorWithCode(w, logger, http.StatusBadRequest, err.Error(), err)
				return false
			}
			if err := validateTaskActions(item.TaskActions); err != nil {
				h.HandleErrorWithCode(w, logger, http.StatusBadRequest, "invalid task actions", err)
				return false
			}
			if err := app.ValidateTaskRequirements(item.Requirements); err != nil {
				h.HandleErrorWithCode(w, logger, http.StatusBadRequest, "invalid checklist item requirements", err)
				return false
			}
			if err := app.ValidateRequirementsExclusiveOfTaskActions(item.Requirements, item.TaskActions); err != nil {
				h.HandleErrorWithCode(w, logger, http.StatusBadRequest, "invalid checklist item", err)
				return false
			}
			if err := app.ValidateChecklistItemCommand(item.Command, existingCommands, knownNames); err != nil {
				h.HandleErrorWithCode(w, logger, http.StatusBadRequest, err.Error(), err)
				return false
			}
			if err := app.ValidateChecklistItemAIPrompt(item.AIPrompt); err != nil {
				h.HandleErrorWithCode(w, logger, http.StatusBadRequest, err.Error(), err)
				return false
			}
		}
	}

	return true
}

func (h *PlaybookHandler) setChecklistItemAIPrompt(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	playbookID := vars["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	playbook, err := h.playbookService.Get(playbookID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}
	if !h.PermissionsCheck(w, c.logger, h.permissions.PlaybookEdit(userID, playbook)) {
		return
	}

	var params struct {
		AIPrompt string `json:"ai_prompt"`
	}
	if err = json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&params); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "unable to decode request body", err)
		return
	}

	if err = h.playbookService.SetChecklistItemAIPrompt(playbookID, vars["itemID"], params.AIPrompt, userID); err != nil {
		handleAIPromptError(h.ErrorHandler, c.logger, w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func handleAIPromptError(h *ErrorHandler, logger logrus.FieldLogger, w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, app.ErrAIPromptTooLong):
		h.HandleErrorWithCode(w, logger, http.StatusBadRequest, err.Error(), err)
	case errors.Is(err, app.ErrNotFound):
		h.HandleErrorWithCode(w, logger, http.StatusNotFound, "Not found", err)
	default:
		h.HandleError(w, logger, err)
	}
}

func (h *PlaybookHandler) createPlaybook(c *Context, w http.ResponseWriter, r *http.Request) {
	userID := r.Header.Get("Mattermost-User-ID")
	var playbook app.Playbook
	if err := json.NewDecoder(r.Body).Decode(&playbook); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "unable to decode playbook", err)
		return
	}

	if playbook.ID != "" {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "Playbook given already has ID", nil)
		return
	}

	playbook.NextRunNumber = 0

	if playbook.ReminderTimerDefaultSeconds <= 0 {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "playbook ReminderTimerDefaultSeconds must be > 0", nil)
		return
	}

	if !h.PermissionsCheck(w, c.logger, h.permissions.PlaybookCreate(userID, playbook)) {
		return
	}

	// Authorize any client-supplied members list with the same rules the update path applies.
	// Must run before the default-membership assignment below, which it is diffed against.
	if !h.PermissionsCheck(w, c.logger, h.permissions.PlaybookCreateWithMembers(userID, playbook)) {
		return
	}

	// If not specified make the creator the sole admin
	if len(playbook.Members) == 0 {
		playbook.Members = []app.PlaybookMember{
			{
				UserID: userID,
				Roles:  []string{app.PlaybookRoleMember, app.PlaybookRoleAdmin},
			},
		}
	}

	// Phase IDs are normalized first so timing metrics are checked against the IDs that get stored.
	if err := playbook.NormalizePhases(); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, err.Error(), err)
		return
	}

	if !h.validPlaybook(w, c.logger, &playbook, nil, nil, app.SlashCommandKnownNames(nil)) {
		return
	}

	// At creation time no property fields exist, so only system tokens are allowed in the template.
	if !h.validateTemplateWithFields(w, c.logger, playbook.ChannelNameTemplate, nil) {
		return
	}

	if err := h.validateMetrics(playbook, nil); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "invalid metrics configs", err)
		return
	}

	disabledTaskStates, err := app.NormalizeDisabledTaskStates(playbook.DisabledTaskStates)
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, err.Error(), err)
		return
	}
	playbook.DisabledTaskStates = disabledTaskStates

	app.CleanUpChecklists(playbook.Checklists)

	if err := validatePreAssignment(playbook); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "Invalid pre-assignment", err)
		return
	}

	id, err := h.playbookService.Create(playbook, userID)
	if err != nil {
		h.handlePlaybookWriteError(w, c.logger, err)
		return
	}

	result := struct {
		ID string `json:"id"`
	}{
		ID: id,
	}
	w.Header().Add("Location", makeAPIURL(h.pluginAPI, "playbooks/%s", id))

	ReturnJSON(w, &result, http.StatusCreated)
}

func (h *PlaybookHandler) getPlaybook(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	playbookID := vars["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	if !h.PermissionsCheck(w, c.logger, h.permissions.PlaybookView(userID, playbookID)) {
		return
	}

	playbook, err := h.playbookService.Get(playbookID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	ReturnJSON(w, &playbook, http.StatusOK)
}

// playbookUpdateNeedsPropertyFields reports whether this update must load property fields.
// A non-empty channel-name template is validated against them. A new or changed checklist
// command that contains '{' may name a field; unchanged commands are not re-checked.
func playbookUpdateNeedsPropertyFields(playbook, oldPlaybook app.Playbook) bool {
	if playbook.ChannelNameTemplate != "" {
		return true
	}
	existing := app.ChecklistCommandSet(oldPlaybook.Checklists)
	for _, checklist := range playbook.Checklists {
		for _, item := range checklist.Items {
			if _, ok := existing[item.Command]; ok {
				continue
			}
			if strings.Contains(item.Command, "{") {
				return true
			}
		}
	}
	return false
}

// addPlaybookFavorite handles PUT /playbooks/{id}/favorite (mirrors GraphQL updatePlaybookFavorite with favorite=true).
func (h *PlaybookHandler) addPlaybookFavorite(c *Context, w http.ResponseWriter, r *http.Request) {
	h.setPlaybookFavorite(c, w, r, true)
}

// removePlaybookFavorite handles DELETE /playbooks/{id}/favorite (mirrors GraphQL updatePlaybookFavorite with favorite=false).
func (h *PlaybookHandler) removePlaybookFavorite(c *Context, w http.ResponseWriter, r *http.Request) {
	h.setPlaybookFavorite(c, w, r, false)
}

func (h *PlaybookHandler) setPlaybookFavorite(c *Context, w http.ResponseWriter, r *http.Request, favorite bool) {
	playbookID := mux.Vars(r)["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	if !h.PermissionsCheck(w, c.logger, h.permissions.PlaybookView(userID, playbookID)) {
		return
	}

	currentPlaybook, err := h.playbookService.Get(playbookID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	if currentPlaybook.DeleteAt != 0 {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "archived playbooks cannot be modified", errors.New("archived playbooks cannot be modified"))
		return
	}

	item := app.CategoryItem{ItemID: currentPlaybook.ID, Type: app.PlaybookItemType}

	// REST favorite endpoints are idempotent: skip when already in the target state.
	// (The shared category service errors in that case, which GraphQL relies on.)
	isFavorite, err := h.categoryService.IsItemFavorite(item, currentPlaybook.TeamID, userID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}
	if isFavorite != favorite {
		if favorite {
			err = h.categoryService.AddFavorite(item, currentPlaybook.TeamID, userID)
		} else {
			err = h.categoryService.DeleteFavorite(item, currentPlaybook.TeamID, userID)
		}
		if err != nil {
			h.HandleError(w, c.logger, err)
			return
		}
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *PlaybookHandler) updatePlaybook(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	userID := r.Header.Get("Mattermost-User-ID")

	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "unable to read request body", err)
		return
	}

	var playbook app.Playbook
	if err := json.Unmarshal(body, &playbook); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "unable to decode playbook", err)
		return
	}

	// Force parsed playbook id to be URL parameter id
	playbook.ID = vars["id"]
	oldPlaybook, err := h.playbookService.Get(playbook.ID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	// Preserve AdminOnlyEdit when the client didn't explicitly include the field, so
	// legacy clients or integrations that predate this field can't inadvertently disable the lock.
	var rawFields map[string]json.RawMessage
	_ = json.Unmarshal(body, &rawFields)
	if _, ok := rawFields["admin_only_edit"]; !ok {
		playbook.AdminOnlyEdit = oldPlaybook.AdminOnlyEdit
	}
	if _, ok := rawFields["channel_name_template_locked"]; !ok {
		playbook.ChannelNameTemplateLocked = oldPlaybook.ChannelNameTemplateLocked
	}
	if _, ok := rawFields["playbook_type"]; !ok {
		playbook.PlaybookType = oldPlaybook.PlaybookType
	}
	if _, ok := rawFields["timing_metrics"]; !ok {
		playbook.TimingMetrics = oldPlaybook.TimingMetrics
	}
	if _, ok := rawFields["use_checklists_as_phases"]; !ok {
		playbook.UseChecklistsAsPhases = oldPlaybook.UseChecklistsAsPhases
	}
	if _, ok := rawFields["phases_enabled"]; !ok {
		playbook.PhasesEnabled = oldPlaybook.PhasesEnabled
	}
	if _, ok := rawFields["custom_phases"]; !ok {
		playbook.CustomPhases = oldPlaybook.CustomPhases
	}
	if _, ok := rawFields["disabled_task_states"]; !ok {
		playbook.DisabledTaskStates = oldPlaybook.DisabledTaskStates
	}
	if err = playbook.NormalizePhases(); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, err.Error(), err)
		return
	}
	if playbook.DisabledTaskStates, err = app.NormalizeDisabledTaskStates(playbook.DisabledTaskStates); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, err.Error(), err)
		return
	}

	if err = h.validateMetrics(playbook, oldPlaybook.Metrics); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "invalid metrics configs", err)
		return
	}

	if !h.PermissionsCheck(w, c.logger, h.permissions.PlaybookModifyWithFixes(userID, &playbook, oldPlaybook)) {
		return
	}

	if oldPlaybook.DeleteAt != 0 {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "Playbook cannot be modified", fmt.Errorf("playbook with id '%s' cannot be modified because it is archived", playbook.ID))
		return
	}

	// Preserve server-managed counters that must not be set via REST PUT.
	playbook.NextRunNumber = oldPlaybook.NextRunNumber

	// Field names are only needed to validate a channel-name template or a new command that
	// contains a brace. System tokens are known without the read, and unchanged commands are not re-checked.
	var propertyFields []app.PropertyField
	if playbookUpdateNeedsPropertyFields(playbook, oldPlaybook) {
		propertyFields, err = h.propertyService.GetPropertyFields(playbook.ID)
		if err != nil {
			h.HandleError(w, c.logger, err)
			return
		}
	}
	if !h.validPlaybook(w, c.logger, &playbook, oldPlaybook.TimingMetrics, app.ChecklistCommandSet(oldPlaybook.Checklists), app.SlashCommandKnownNames(propertyFields)) {
		return
	}

	// Validate the template that will actually be stored after this PUT.
	// Only cross-validate when the user is keeping or updating a non-empty template.
	// Sending ChannelNameTemplate: "" (intent: clear it) skips validation so both
	// template and prefix can be cleared atomically in a single PUT.
	if playbook.ChannelNameTemplate != "" {
		if !h.validateTemplateWithFields(w, c.logger, playbook.ChannelNameTemplate, propertyFields) {
			return
		}
	}

	// Clean checklist IDs for incremental update compatibility
	if h.config.IsIncrementalUpdatesEnabled() {
		app.CleanChecklistIDs(playbook.Checklists, oldPlaybook.Checklists)
	}

	app.CleanUpChecklists(playbook.Checklists)

	if err = validatePreAssignment(playbook); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "Invalid user pre-assignment", err)
		return
	}

	err = h.playbookService.Update(playbook, userID)
	if err != nil {
		h.handlePlaybookWriteError(w, c.logger, err)
		return
	}

	w.WriteHeader(http.StatusOK)
}

func validatePreAssignment(pb app.Playbook) error {
	assignees := app.GetDistinctAssignees(pb.Checklists)
	return app.ValidatePreAssignment(assignees, pb.InvitedUserIDs, pb.InviteUsersEnabled)
}

// validateTaskActions validates the taskactions in the given checklist
// NOTE: Any changes to this function must be made to function 'validateUpdateTaskActions' for the GraphQL endpoint.
func validateTaskActions(taskActions []app.TaskAction) error {
	// Limit task actions to 10
	if len(taskActions) > 10 {
		return errors.Errorf("playbook cannot have more than 10 task actions")
	}

	for _, ta := range taskActions {
		if err := app.ValidateTrigger(ta.Trigger); err != nil {
			return err
		}
		for _, a := range ta.Actions {
			if err := app.ValidateAction(a); err != nil {
				return err
			}
		}
	}
	return nil
}

func (h *PlaybookHandler) archivePlaybook(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	playbookID := vars["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	playbookToArchive, err := h.playbookService.Get(playbookID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	if !h.PermissionsCheck(w, c.logger, h.permissions.DeletePlaybook(userID, playbookToArchive)) {
		return
	}

	err = h.playbookService.Archive(playbookToArchive, userID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *PlaybookHandler) restorePlaybook(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	playbookID := vars["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	playbookToRestore, err := h.playbookService.Get(playbookID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	if !h.PermissionsCheck(w, c.logger, h.permissions.DeletePlaybook(userID, playbookToRestore)) {
		return
	}

	err = h.playbookService.Restore(playbookToRestore, userID)
	if err != nil {
		h.handlePlaybookWriteError(w, c.logger, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *PlaybookHandler) getPlaybooks(c *Context, w http.ResponseWriter, r *http.Request) {
	params := r.URL.Query()
	teamID := params.Get("team_id")
	userID := r.Header.Get("Mattermost-User-ID")
	opts, err := parseGetPlaybooksOptions(r.URL)
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, fmt.Sprintf("failed to get playbooks: %s", err.Error()), nil)
		return
	}

	if teamID != "" && !h.PermissionsCheck(w, c.logger, h.permissions.PlaybookList(userID, teamID)) {
		return
	}

	requesterInfo := app.RequesterInfo{
		UserID:  userID,
		TeamID:  teamID,
		IsAdmin: app.IsSystemAdmin(userID, h.pluginAPI),
	}

	isGuest, err := app.IsGuest(userID, h.pluginAPI)
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusForbidden, "", err)
		return
	}

	if isGuest {
		opts.WithMembershipOnly = true
	}

	playbookResults, err := h.playbookService.GetPlaybooksForTeam(requesterInfo, teamID, opts)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	filteredItems := h.permissions.FilterPlaybooksByViewPermission(userID, playbookResults.Items)
	preFilterCount := len(playbookResults.Items)

	// Update results with filtered items
	playbookResults.Items = filteredItems
	// Note: TotalCount from DB represents total before permission filtering.
	// We keep it as an upper bound since recalculating would require re-querying.
	// HasMore is based on pre-filter count: if the DB returned a full page, there may be more
	// (client can request next page; worst case it's empty). Using post-filter count would
	// set HasMore = false as soon as one item is filtered out, stopping pagination too early.
	if opts.PerPage > 0 && preFilterCount < opts.PerPage {
		playbookResults.HasMore = false
	}

	if r.URL.Query().Get("include_favorite") == "true" {
		if err := h.enrichPlaybookFavorites(playbookResults.Items, teamID, userID); err != nil {
			h.HandleError(w, c.logger, err)
			return
		}
	}

	ReturnJSON(w, playbookResults, http.StatusOK)
}

func (h *PlaybookHandler) enrichPlaybookFavorites(playbooks []app.Playbook, teamID, userID string) error {
	if len(playbooks) == 0 {
		return nil
	}

	items := make([]app.CategoryItem, len(playbooks))
	for i, pb := range playbooks {
		items[i] = app.CategoryItem{ItemID: pb.ID, Type: app.PlaybookItemType}
	}

	// Favorites are scoped to a team. When team_id is omitted, group by each playbook's team.
	if teamID != "" {
		favorites, err := h.categoryService.AreItemsFavorites(items, teamID, userID)
		if err != nil {
			return errors.Wrap(err, "failed to load playbook favorites")
		}
		for i := range playbooks {
			playbooks[i].IsFavorite = favorites[i]
		}
		return nil
	}

	byTeam := map[string][]int{}
	for i, pb := range playbooks {
		byTeam[pb.TeamID] = append(byTeam[pb.TeamID], i)
	}
	for tid, indexes := range byTeam {
		teamItems := make([]app.CategoryItem, len(indexes))
		for j, idx := range indexes {
			teamItems[j] = items[idx]
		}
		favorites, err := h.categoryService.AreItemsFavorites(teamItems, tid, userID)
		if err != nil {
			return errors.Wrap(err, "failed to load playbook favorites")
		}
		for j, idx := range indexes {
			playbooks[idx].IsFavorite = favorites[j]
		}
	}
	return nil
}

func (h *PlaybookHandler) getPlaybooksAutoComplete(c *Context, w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	teamID := query.Get("team_id")
	userID := r.Header.Get("Mattermost-User-ID")

	if !h.PermissionsCheck(w, c.logger, h.permissions.PlaybookList(userID, teamID)) {
		return
	}

	requesterInfo := app.RequesterInfo{
		UserID:  userID,
		TeamID:  teamID,
		IsAdmin: app.IsSystemAdmin(userID, h.pluginAPI),
	}

	playbooksResult, err := h.playbookService.GetPlaybooksForTeam(requesterInfo, teamID, app.PlaybookFilterOptions{
		Page:         0,
		PerPage:      maxPlaybooksToAutocomplete,
		WithArchived: query.Get("with_archived") == "true",
	})
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	filteredItems := h.permissions.FilterPlaybooksByViewPermission(userID, playbooksResult.Items)

	list := make([]model.AutocompleteListItem, 0)

	for _, playbook := range filteredItems {
		list = append(list, model.AutocompleteListItem{
			Item:     playbook.ID,
			HelpText: playbook.Title,
		})
	}

	ReturnJSON(w, list, http.StatusOK)
}

func parseGetPlaybooksOptions(u *url.URL) (app.PlaybookFilterOptions, error) {
	params := u.Query()

	var sortField app.SortField
	param := strings.ToLower(params.Get("sort"))
	switch param {
	case "title", "":
		sortField = app.SortByTitle
	case "stages":
		sortField = app.SortByStages
	case "steps":
		sortField = app.SortBySteps
	case "runs":
		sortField = app.SortByRuns
	case "last_run_at":
		sortField = app.SortByLastRunAt
	case "active_runs":
		sortField = app.SortByActiveRuns
	default:
		return app.PlaybookFilterOptions{}, errors.Errorf("bad parameter 'sort' (%s): it should be empty or one of 'title', 'stages', 'steps', 'runs', 'last_run_at'", param)
	}

	var sortDirection app.SortDirection
	param = strings.ToLower(params.Get("direction"))
	switch param {
	case "asc", "":
		sortDirection = app.DirectionAsc
	case "desc":
		sortDirection = app.DirectionDesc
	default:
		return app.PlaybookFilterOptions{}, errors.Errorf("bad parameter 'direction' (%s): it should be empty or one of 'asc' or 'desc'", param)
	}

	pageParam := params.Get("page")
	if pageParam == "" {
		pageParam = "0"
	}
	page, err := strconv.Atoi(pageParam)
	if err != nil {
		return app.PlaybookFilterOptions{}, errors.Wrapf(err, "bad parameter 'page': it should be a number")
	}
	if page < 0 {
		return app.PlaybookFilterOptions{}, errors.Errorf("bad parameter 'page': it should be a positive number")
	}

	perPageParam := params.Get("per_page")
	if perPageParam == "" || perPageParam == "0" {
		perPageParam = "1000"
	}
	perPage, err := strconv.Atoi(perPageParam)
	if err != nil {
		return app.PlaybookFilterOptions{}, errors.Wrapf(err, "bad parameter 'per_page': it should be a number")
	}
	if perPage < 0 {
		return app.PlaybookFilterOptions{}, errors.Errorf("bad parameter 'per_page': it should be a positive number")
	}
	// Cap here. PlaybookFilterOptions.Validate also caps, but it rejects runs, last_run_at, and active_runs.
	if perPage > app.PerPageDefault {
		perPage = app.PerPageDefault
	}

	searchTerm := u.Query().Get("search_term")

	withArchived, _ := strconv.ParseBool(u.Query().Get("with_archived"))
	withMembershipOnly, _ := strconv.ParseBool(u.Query().Get("with_membership_only"))

	return app.PlaybookFilterOptions{
		Sort:               sortField,
		Direction:          sortDirection,
		Page:               page,
		PerPage:            perPage,
		SearchTerm:         searchTerm,
		WithArchived:       withArchived,
		WithMembershipOnly: withMembershipOnly,
	}, nil
}

// addPlaybookMember handles PUT /playbooks/{id}/members/{userID}.
func (h *PlaybookHandler) addPlaybookMember(c *Context, w http.ResponseWriter, r *http.Request) {
	playbookID := mux.Vars(r)["id"]
	memberUserID := mux.Vars(r)["userID"]
	userID := r.Header.Get("Mattermost-User-ID")

	currentPlaybook, err := h.playbookService.Get(playbookID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	if !h.PermissionsCheck(w, c.logger, h.permissions.PlaybookEditMembers(userID, currentPlaybook, memberUserID)) {
		return
	}

	if currentPlaybook.DeleteAt != 0 {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "archived playbooks cannot be modified", errors.New("archived playbooks cannot be modified"))
		return
	}

	// REST member add is idempotent: skip when the user is already a member.
	// The store rejects a duplicate (PlaybookID, MemberID), which GraphQL still surfaces.
	isMember := slices.ContainsFunc(currentPlaybook.Members, func(m app.PlaybookMember) bool {
		return m.UserID == memberUserID
	})
	if !isMember {
		if err := h.playbookService.AddPlaybookMember(playbookID, memberUserID, userID); err != nil {
			h.HandleError(w, c.logger, err)
			return
		}
	}

	w.WriteHeader(http.StatusNoContent)
}

// removePlaybookMember handles DELETE /playbooks/{id}/members/{userID}.
func (h *PlaybookHandler) removePlaybookMember(c *Context, w http.ResponseWriter, r *http.Request) {
	playbookID := mux.Vars(r)["id"]
	memberUserID := mux.Vars(r)["userID"]
	userID := r.Header.Get("Mattermost-User-ID")

	currentPlaybook, err := h.playbookService.Get(playbookID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	if currentPlaybook.DeleteAt != 0 {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "archived playbooks cannot be modified", errors.New("archived playbooks cannot be modified"))
		return
	}

	// Leaving yourself does not require manage-members (same as GraphQL).
	if userID != memberUserID {
		if !h.PermissionsCheck(w, c.logger, h.permissions.PlaybookEditMembers(userID, currentPlaybook, memberUserID)) {
			return
		}
	}

	if err := h.playbookService.RemovePlaybookMember(playbookID, memberUserID, userID); err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *PlaybookHandler) autoFollow(c *Context, w http.ResponseWriter, r *http.Request) {
	playbookID := mux.Vars(r)["id"]
	currentUserID := r.Header.Get("Mattermost-User-ID")
	userID := mux.Vars(r)["userID"]

	if currentUserID != userID && !app.IsSystemAdmin(currentUserID, h.pluginAPI) {
		h.HandleErrorWithCode(w, c.logger, http.StatusForbidden, "User doesn't have permissions to make another user autofollow the playbook.", nil)
		return
	}

	if !h.PermissionsCheck(w, c.logger, h.permissions.PlaybookView(userID, playbookID)) {
		return
	}

	if err := h.playbookService.AutoFollow(playbookID, userID); err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	w.WriteHeader(http.StatusOK)
}

func (h *PlaybookHandler) autoUnfollow(c *Context, w http.ResponseWriter, r *http.Request) {
	playbookID := mux.Vars(r)["id"]
	currentUserID := r.Header.Get("Mattermost-User-ID")
	userID := mux.Vars(r)["userID"]

	if currentUserID != userID && !app.IsSystemAdmin(currentUserID, h.pluginAPI) {
		h.HandleErrorWithCode(w, c.logger, http.StatusForbidden, "User doesn't have permissions to make another user autofollow the playbook.", nil)
		return
	}

	if !h.PermissionsCheck(w, c.logger, h.permissions.PlaybookView(userID, playbookID)) {
		return
	}

	if err := h.playbookService.AutoUnfollow(playbookID, userID); err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	w.WriteHeader(http.StatusOK)
}

// getAutoFollows returns the list of users that have marked this playbook for auto-following runs
func (h *PlaybookHandler) getAutoFollows(c *Context, w http.ResponseWriter, r *http.Request) {
	playbookID := mux.Vars(r)["id"]
	currentUserID := r.Header.Get("Mattermost-User-ID")

	if !h.PermissionsCheck(w, c.logger, h.permissions.PlaybookView(currentUserID, playbookID)) {
		return
	}

	autoFollowers, err := h.playbookService.GetAutoFollows(playbookID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}
	ReturnJSON(w, autoFollowers, http.StatusOK)
}

func (h *PlaybookHandler) exportPlaybook(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	playbookID := vars["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	playbook, err := h.playbookService.Get(playbookID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	if !h.PermissionsCheck(w, c.logger, h.permissions.PlaybookViewWithPlaybook(userID, playbook)) {
		return
	}

	properties, err := h.propertyService.GetPropertyFields(playbookID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	conditions, err := h.playbookService.GetPlaybookConditionsForExport(playbookID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	export, err := app.GeneratePlaybookExport(playbook, properties, conditions)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(export) // #nosec G705 -- export is JSON generated with json.MarshalIndent and served as application/json.
}

func (h *PlaybookHandler) duplicatePlaybook(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	playbookID := vars["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	playbook, err := h.playbookService.Get(playbookID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	if !h.PermissionsCheck(w, c.logger, h.permissions.PlaybookViewWithPlaybook(userID, playbook)) {
		return
	}

	if !h.PermissionsCheck(w, c.logger, h.permissions.PlaybookCreate(userID, playbook)) {
		return
	}

	if !h.PermissionsCheck(w, c.logger, h.permissions.PlaybookEdit(userID, playbook)) {
		return
	}

	newPlaybookID, err := h.playbookService.Duplicate(playbook, userID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	result := struct {
		ID string `json:"id"`
	}{
		ID: newPlaybookID,
	}
	ReturnJSON(w, &result, http.StatusCreated)
}

func (h *PlaybookHandler) importPlaybook(c *Context, w http.ResponseWriter, r *http.Request) {
	params := r.URL.Query()
	teamID := params.Get("team_id")
	userID := r.Header.Get("Mattermost-User-ID")
	var importBlock struct {
		app.Playbook
		Version    int                       `json:"version"`
		Properties []app.ExportPropertyField `json:"properties,omitempty"`
		Conditions []app.ExportCondition     `json:"conditions,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&importBlock); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "unable to decode playbook import", err)
		return
	}
	playbook := importBlock.Playbook

	playbook.NextRunNumber = 0

	if playbook.ID != "" {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "playbook import should not have ID field", nil)
		return
	}

	if importBlock.Version != app.CurrentPlaybookExportVersion {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "Unsupported import version", nil)
		return
	}

	// Make the importer the sole admin of the playbook.
	playbook.Members = []app.PlaybookMember{
		{
			UserID: userID,
			Roles:  []string{app.PlaybookRoleMember, app.PlaybookRoleAdmin},
		},
	}

	// Force the imported playbook to be public to avoid licencing issues
	playbook.Public = true

	if teamID != "" {
		playbook.TeamID = teamID
	}

	if !h.PermissionsCheck(w, c.logger, h.permissions.PlaybookCreate(userID, playbook)) {
		return
	}

	importFields := make([]app.PropertyField, 0, len(importBlock.Properties))
	for _, epf := range importBlock.Properties {
		var pf app.PropertyField
		pf.Name = epf.Name
		importFields = append(importFields, pf)
	}
	if err := playbook.NormalizePhases(); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, err.Error(), err)
		return
	}

	if !h.validPlaybook(w, c.logger, &playbook, nil, nil, app.SlashCommandKnownNames(importFields)) {
		return
	}

	if err := h.validateMetrics(playbook, nil); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "invalid metrics configs", err)
		return
	}

	if !h.validateTemplateWithFields(w, c.logger, playbook.ChannelNameTemplate, importFields) {
		return
	}

	id, err := h.playbookService.Import(app.PlaybookImportData{
		Playbook:   playbook,
		Version:    importBlock.Version,
		Properties: importBlock.Properties,
		Conditions: importBlock.Conditions,
	}, userID)
	if err != nil {
		h.handlePlaybookWriteError(w, c.logger, err)
		return
	}

	result := struct {
		ID string `json:"id"`
	}{
		ID: id,
	}
	w.Header().Add("Location", makeAPIURL(h.pluginAPI, "playbooks/%s", id))

	ReturnJSON(w, &result, http.StatusCreated)
}

// validateMetrics validates the metric configs of pb. existing holds the metrics already stored
// for the playbook being updated; the store keeps the stored type for those, so only metrics
// that are not among them need a valid type.
func (h *PlaybookHandler) validateMetrics(pb app.Playbook, existing []app.PlaybookMetricConfig) error {
	if len(pb.Metrics) > app.MaxMetricsPerPlaybook {
		return errors.Errorf("playbook cannot have more than %d key metrics", app.MaxMetricsPerPlaybook)
	}

	//check if titles are unique
	titles := make(map[string]bool)
	existingIDs := make(map[string]bool, len(existing))
	for _, m := range existing {
		existingIDs[m.ID] = true
	}
	for _, m := range pb.Metrics {
		if m.ID == "" || !existingIDs[m.ID] {
			if err := app.ValidateMetricType(m.Type); err != nil {
				return err
			}
		}
		if titles[m.Title] {
			return errors.Errorf("metrics names must be unique")
		}
		titles[m.Title] = true
	}
	return nil
}

// handlePlaybookWriteError maps known playbook write errors to HTTP status codes.
func (h *PlaybookHandler) handlePlaybookWriteError(w http.ResponseWriter, logger logrus.FieldLogger, err error) {
	if errors.Is(err, app.ErrDuplicateEntry) {
		h.HandleErrorWithCode(w, logger, http.StatusConflict, app.ErrDuplicateEntry.Error(), err)
	} else if errors.Is(err, app.ErrReservedPropertyFieldName) {
		h.HandleErrorWithCode(w, logger, http.StatusBadRequest, app.ErrReservedPropertyFieldName.Error(), err)
	} else if errors.Is(err, app.ErrMalformedPlaybookRun) {
		h.HandleErrorWithCode(w, logger, http.StatusBadRequest, err.Error(), err)
	} else {
		h.HandleError(w, logger, err)
	}
}

// validateTemplateWithFields validates a channel name template against a known field list.
// Empty template is always valid. Pass nil fields to allow system tokens only (new-playbook case).
func (h *PlaybookHandler) validateTemplateWithFields(w http.ResponseWriter, logger logrus.FieldLogger, template string, fields []app.PropertyField) bool {
	if template == "" {
		return true
	}
	if unknown := app.ValidateTemplate(template, app.ResolveOptions{Fields: fields}); len(unknown) > 0 {
		h.HandleErrorWithCode(w, logger, http.StatusBadRequest, fmt.Sprintf("channel name template references unknown field(s): %s", strings.Join(unknown, ", ")), nil)
		return false
	}
	return true
}

func (h *PlaybookHandler) getTopPlaybooksForUser(c *Context, w http.ResponseWriter, r *http.Request) {
	userID := r.Header.Get("Mattermost-User-ID")
	params := r.URL.Query()
	timeRange := params.Get("time_range")
	teamID := params.Get("team_id")
	if teamID == "" {
		h.HandleErrorWithCode(w, c.logger, http.StatusNotImplemented, "invalid team_id parameter", errors.New("teamID cannot be empty"))
		return
	}
	if !h.PermissionsCheck(w, c.logger, h.permissions.PlaybookList(userID, teamID)) {
		return
	}

	page, perPage, err := parseInsightsPaginationParams(params)
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, errInvalidInsightsPagination, err)
		return
	}

	// setting startTime as per user's location
	user, err := h.pluginAPI.User.Get(userID)
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "unable to get user", err)
		return
	}
	timezone := user.GetTimezoneLocation()

	// get unix time for duration
	startTime, err := GetStartOfDayForTimeRange(timeRange, timezone)
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "invalid time parameter", err)
		return
	}

	topPlaybooks, err := h.playbookService.GetTopPlaybooksForUser(teamID, userID, &app.InsightsOpts{
		StartUnixMilli: model.GetMillisForTime(*startTime),
		Page:           page,
		PerPage:        perPage,
	})
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}
	ReturnJSON(w, &topPlaybooks, http.StatusOK)
}

func (h *PlaybookHandler) getTopPlaybooksForTeam(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	teamID := vars["teamID"]
	userID := r.Header.Get("Mattermost-User-ID")
	params := r.URL.Query()
	timeRange := params.Get("time_range")
	if teamID == "" {
		h.HandleErrorWithCode(w, c.logger, http.StatusNotImplemented, "invalid team_id parameter", errors.New("teamID cannot be empty"))
		return
	}
	if !h.PermissionsCheck(w, c.logger, h.permissions.PlaybookList(userID, teamID)) {
		return
	}
	page, perPage, err := parseInsightsPaginationParams(params)
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, errInvalidInsightsPagination, err)
		return
	}

	// setting startTime as per user's location
	user, err := h.pluginAPI.User.Get(userID)
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "unable to get user", err)
		return
	}
	timezone := user.GetTimezoneLocation()

	// get unix time for duration
	startTime, err := GetStartOfDayForTimeRange(timeRange, timezone)
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "invalid time parameter", err)
		return
	}

	topPlaybooks, err := h.playbookService.GetTopPlaybooksForTeam(teamID, userID, &app.InsightsOpts{
		StartUnixMilli: model.GetMillisForTime(*startTime),
		Page:           page,
		PerPage:        perPage,
	})
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}
	ReturnJSON(w, &topPlaybooks, http.StatusOK)
}

// errInvalidInsightsPagination is the public message returned for bad insights pagination values.
const errInvalidInsightsPagination = "invalid page or per_page parameter"

// parseInsightsPaginationParams parses the page and per_page query parameters of the
// insights endpoints. Both are required and must be non-negative; per_page is capped at
// MaxPerPage and page is bounded so that page*per_page cannot overflow.
func parseInsightsPaginationParams(params url.Values) (page, perPage int, err error) {
	page, err = strconv.Atoi(params.Get("page"))
	if err != nil {
		return 0, 0, errors.Wrap(err, "error converting page parameter to integer")
	}
	if page < 0 {
		return 0, 0, errors.New("page parameter must be non-negative")
	}
	if page > math.MaxInt/MaxPerPage {
		return 0, 0, errors.New("page parameter is too large")
	}

	perPage, err = strconv.Atoi(params.Get("per_page"))
	if err != nil {
		return 0, 0, errors.Wrap(err, "error converting per_page parameter to integer")
	}
	if perPage < 0 {
		return 0, 0, errors.New("per_page parameter must be non-negative")
	}
	perPage = min(perPage, MaxPerPage)

	return page, perPage, nil
}

// Copied from https://github.com/mattermost/mattermost/blob/e37459cd000bbcea6f09675285e2fe080bd52605/server/public/model/insights.go
const (
	TimeRangeToday string = "today"
	TimeRange7Day  string = "7_day"
	TimeRange28Day string = "28_day"
)

// GetStartOfDayForTimeRange gets the unix start time in milliseconds from the given time range.
// Time range can be one of: "today", "7_day", or "28_day".
//
// Copied from https://github.com/mattermost/mattermost/blob/e37459cd000bbcea6f09675285e2fe080bd52605/server/public/model/insights.go
func GetStartOfDayForTimeRange(timeRange string, location *time.Location) (*time.Time, error) {
	now := time.Now().In(location)
	resultTime := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, location)
	switch timeRange {
	case TimeRangeToday:
	case TimeRange7Day:
		resultTime = resultTime.Add(time.Hour * time.Duration(-144))
	case TimeRange28Day:
		resultTime = resultTime.Add(time.Hour * time.Duration(-648))
	default:
		return nil, errors.New("Invalid time range")
	}
	return &resultTime, nil
}

func (h *PlaybookHandler) getPlaybookPropertyFields(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	playbookID := vars["id"]
	logger := c.logger.WithField("playbook_id", playbookID)

	if !h.licenseChecker.PlaybookAttributesAllowed() {
		h.HandleErrorWithCode(w, logger, http.StatusForbidden, "playbook attributes feature is not covered by current server license", app.ErrLicensedFeature)
		return
	}

	userID := r.Header.Get("Mattermost-User-ID")

	if err := h.permissions.PlaybookView(userID, playbookID); err != nil {
		h.HandleErrorWithCode(w, logger, http.StatusForbidden, "not authorized", err)
		return
	}

	// Parse optional updated_since query parameter
	var updatedSince int64 = 0
	if updatedSinceStr := r.URL.Query().Get("updated_since"); updatedSinceStr != "" {
		parsed, err := strconv.ParseInt(updatedSinceStr, 10, 64)
		if err != nil {
			h.HandleErrorWithCode(w, logger, http.StatusBadRequest, "invalid updated_since parameter", err)
			return
		}
		updatedSince = parsed
	}

	propertyFields, err := h.propertyService.GetPropertyFieldsSince(playbookID, updatedSince)
	if err != nil {
		h.HandleError(w, logger, err)
		return
	}

	ReturnJSON(w, propertyFields, http.StatusOK)
}

func (h *PlaybookHandler) createPlaybookPropertyField(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	playbookID := vars["id"]
	logger := c.logger.WithField("playbook_id", playbookID)

	if !h.licenseChecker.PlaybookAttributesAllowed() {
		h.HandleErrorWithCode(w, logger, http.StatusForbidden, "playbook attributes feature is not covered by current server license", app.ErrLicensedFeature)
		return
	}

	userID := r.Header.Get("Mattermost-User-ID")

	currentPlaybook, err := h.playbookService.Get(playbookID)
	if err != nil {
		h.HandleError(w, logger, err)
		return
	}

	if !h.PermissionsCheck(w, logger, h.permissions.PlaybookEdit(userID, currentPlaybook)) {
		return
	}

	if currentPlaybook.DeleteAt != 0 {
		h.HandleErrorWithCode(w, logger, http.StatusBadRequest, "archived playbooks cannot be modified", errors.New("archived playbooks cannot be modified"))
		return
	}

	var request PropertyFieldRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		h.HandleErrorWithCode(w, logger, http.StatusBadRequest, "unable to decode request body", err)
		return
	}

	propertyField := convertRequestToPropertyField(request)

	createdField, err := h.playbookService.CreatePropertyField(playbookID, *propertyField)
	if err != nil {
		h.handlePlaybookWriteError(w, logger, err)
		return
	}

	ReturnJSON(w, createdField, http.StatusCreated)
}

func (h *PlaybookHandler) updatePlaybookPropertyField(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	playbookID := vars["id"]
	fieldID := vars["fieldID"]
	logger := c.logger.WithFields(logrus.Fields{"playbook_id": playbookID, "field_id": fieldID})

	if !h.licenseChecker.PlaybookAttributesAllowed() {
		h.HandleErrorWithCode(w, logger, http.StatusForbidden, "playbook attributes feature is not covered by current server license", app.ErrLicensedFeature)
		return
	}

	userID := r.Header.Get("Mattermost-User-ID")

	currentPlaybook, err := h.playbookService.Get(playbookID)
	if err != nil {
		h.HandleError(w, logger, err)
		return
	}

	if !h.PermissionsCheck(w, logger, h.permissions.PlaybookEdit(userID, currentPlaybook)) {
		return
	}

	if currentPlaybook.DeleteAt != 0 {
		h.HandleErrorWithCode(w, logger, http.StatusBadRequest, "archived playbooks cannot be modified", errors.New("archived playbooks cannot be modified"))
		return
	}

	existingField, err := h.propertyService.GetPropertyField(fieldID)
	if err != nil {
		h.HandleError(w, logger, err)
		return
	}

	if existingField.TargetID != playbookID {
		h.HandleErrorWithCode(w, logger, http.StatusBadRequest, "property field does not belong to the specified playbook", errors.New("property field does not belong to the specified playbook"))
		return
	}

	var request PropertyFieldRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		h.HandleErrorWithCode(w, logger, http.StatusBadRequest, "unable to decode request body", err)
		return
	}

	propertyField := convertRequestToPropertyField(request)
	propertyField.ID = fieldID

	// Update the channel name template before renaming the field. If the rename then fails,
	// the template update can be reverted; the reverse order would leave ChannelNameTemplate
	// referencing a field name that no longer exists.
	var (
		templateWasUpdated bool
		oldTemplate        string
		newTemplate        string
	)
	if existingField.Name != propertyField.Name && currentPlaybook.ChannelNameTemplate != "" {
		newTemplate = app.ReplaceFieldInTemplate(currentPlaybook.ChannelNameTemplate, existingField.Name, propertyField.Name)
		if newTemplate != currentPlaybook.ChannelNameTemplate {
			oldTemplate = currentPlaybook.ChannelNameTemplate
			updated, err := h.playbookService.UpdateChannelNameTemplateIfUnchanged(playbookID, oldTemplate, newTemplate)
			if err != nil {
				h.HandleError(w, logger, err)
				return
			}
			templateWasUpdated = updated
		}
	}

	updatedField, commandsRewritten, err := h.playbookService.RenamePropertyField(playbookID, existingField.Name, *propertyField)
	if err != nil {
		// Best-effort revert: if the template was updated but the field rename failed, try to
		// roll the template back so we don't leave ChannelNameTemplate referencing a field name
		// that was never applied.
		if templateWasUpdated {
			if _, revertErr := h.playbookService.UpdateChannelNameTemplateIfUnchanged(playbookID, newTemplate, oldTemplate); revertErr != nil {
				logger.WithError(revertErr).Warn("failed to revert channel name template after failed field rename")
			}
		}
		if errors.Is(err, app.ErrPropertyOptionsInUse) {
			h.HandleErrorWithCode(w, logger, http.StatusConflict, err.Error(), err)
			return
		}
		if errors.Is(err, app.ErrPropertyFieldTypeChangeNotAllowed) {
			h.HandleErrorWithCode(w, logger, http.StatusConflict, err.Error(), err)
			return
		}
		h.handlePlaybookWriteError(w, logger, err)
		return
	}

	ReturnJSON(w, PropertyFieldResponse{
		PropertyField:     *updatedField,
		CommandsRewritten: commandsRewritten,
	}, http.StatusOK)
}

func (h *PlaybookHandler) deletePlaybookPropertyField(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	playbookID := vars["id"]
	fieldID := vars["fieldID"]
	logger := c.logger.WithFields(logrus.Fields{"playbook_id": playbookID, "field_id": fieldID})

	if !h.licenseChecker.PlaybookAttributesAllowed() {
		h.HandleErrorWithCode(w, logger, http.StatusForbidden, "playbook attributes feature is not covered by current server license", app.ErrLicensedFeature)
		return
	}

	userID := r.Header.Get("Mattermost-User-ID")

	currentPlaybook, err := h.playbookService.Get(playbookID)
	if err != nil {
		h.HandleError(w, logger, err)
		return
	}

	if !h.PermissionsCheck(w, logger, h.permissions.PlaybookEdit(userID, currentPlaybook)) {
		return
	}

	if currentPlaybook.DeleteAt != 0 {
		h.HandleErrorWithCode(w, logger, http.StatusBadRequest, "archived playbooks cannot be modified", errors.New("archived playbooks cannot be modified"))
		return
	}

	existingField, err := h.propertyService.GetPropertyField(fieldID)
	if err != nil {
		h.HandleError(w, logger, err)
		return
	}

	if existingField.TargetID != playbookID {
		h.HandleErrorWithCode(w, logger, http.StatusBadRequest, "property field does not belong to the specified playbook", errors.New("property field does not belong to the specified playbook"))
		return
	}

	allFields, err := h.propertyService.GetPropertyFields(playbookID)
	if err != nil {
		h.HandleError(w, logger, err)
		return
	}
	remaining := make([]app.PropertyField, 0, len(allFields))
	for _, f := range allFields {
		if f.ID != fieldID {
			remaining = append(remaining, f)
		}
	}
	if !h.validateTemplateWithFields(w, logger, currentPlaybook.ChannelNameTemplate, remaining) {
		return
	}

	if err := h.playbookService.DeletePropertyField(playbookID, fieldID); err != nil {
		if errors.Is(err, app.ErrPropertyFieldInUse) {
			h.HandleErrorWithCode(w, logger, http.StatusConflict, err.Error(), err)
			return
		}
		h.HandleError(w, logger, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

type ReorderPropertyFieldsRequest struct {
	FieldID        string `json:"field_id"`
	TargetPosition int    `json:"target_position"`
}

func (h *PlaybookHandler) reorderPlaybookPropertyFields(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	playbookID := vars["id"]
	logger := c.logger.WithFields(logrus.Fields{"playbook_id": playbookID})

	if !h.licenseChecker.PlaybookAttributesAllowed() {
		h.HandleErrorWithCode(w, logger, http.StatusForbidden, "playbook attributes feature is not covered by current server license", app.ErrLicensedFeature)
		return
	}

	userID := r.Header.Get("Mattermost-User-ID")

	currentPlaybook, err := h.playbookService.Get(playbookID)
	if err != nil {
		h.HandleError(w, logger, err)
		return
	}

	if !h.PermissionsCheck(w, logger, h.permissions.PlaybookEdit(userID, currentPlaybook)) {
		return
	}

	if currentPlaybook.DeleteAt != 0 {
		h.HandleErrorWithCode(w, logger, http.StatusBadRequest, "archived playbooks cannot be modified", errors.New("archived playbooks cannot be modified"))
		return
	}

	var request ReorderPropertyFieldsRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		h.HandleErrorWithCode(w, logger, http.StatusBadRequest, "unable to decode request", err)
		return
	}

	if request.FieldID == "" {
		h.HandleErrorWithCode(w, logger, http.StatusBadRequest, "field_id is required", errors.New("missing required field"))
		return
	}

	if request.TargetPosition < 0 {
		h.HandleErrorWithCode(w, logger, http.StatusBadRequest, "target_position must be non-negative", errors.New("invalid target position"))
		return
	}

	reorderedFields, err := h.playbookService.ReorderPropertyFields(playbookID, request.FieldID, request.TargetPosition)
	if err != nil {
		h.HandleError(w, logger, err)
		return
	}

	ReturnJSON(w, reorderedFields, http.StatusOK)
}

func convertRequestToPropertyField(request PropertyFieldRequest) *app.PropertyField {
	propertyField := &app.PropertyField{
		PropertyField: model.PropertyField{
			Name: request.Name,
			Type: model.PropertyFieldType(request.Type),
		},
	}

	if request.Attrs != nil {
		attrs := app.Attrs{
			Visibility: request.Attrs.Visibility,
			SortOrder:  request.Attrs.SortOrder,
			ParentID:   request.Attrs.ParentID,
			ValueType:  request.Attrs.ValueType,
		}

		if request.Attrs.Visibility == "" {
			attrs.Visibility = app.PropertyFieldVisibilityDefault
		}

		if request.Attrs.Options != nil {
			options := make(model.PropertyOptions[*model.PluginPropertyOption], 0, len(request.Attrs.Options))
			for _, opt := range request.Attrs.Options {
				var id string
				if opt.ID != nil {
					id = *opt.ID
				}
				option := model.NewPluginPropertyOption(id, opt.Name)
				if opt.Color != nil {
					option.SetValue("color", *opt.Color)
				}
				options = append(options, option)
			}
			attrs.Options = options
		}

		propertyField.Attrs = attrs
	} else {
		propertyField.Attrs = app.Attrs{
			Visibility: app.PropertyFieldVisibilityDefault,
		}
	}

	return propertyField
}
