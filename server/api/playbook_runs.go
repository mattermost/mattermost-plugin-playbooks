// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/mux"
	"github.com/pkg/errors"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/pluginapi"

	"github.com/mattermost/mattermost-plugin-playbooks/client"
	"github.com/mattermost/mattermost-plugin-playbooks/server/app"
	"github.com/mattermost/mattermost-plugin-playbooks/server/bot"
	"github.com/mattermost/mattermost-plugin-playbooks/server/config"
)

// PlaybookRunHandler is the API handler.
type PlaybookRunHandler struct {
	*ErrorHandler
	config             config.Service
	playbookRunService app.PlaybookRunService
	playbookService    app.PlaybookService
	propertyService    app.PropertyServiceReader
	categoryService    app.CategoryService
	permissions        *app.PermissionsService
	licenseChecker     app.LicenseChecker
	pluginAPI          *pluginapi.Client
	poster             bot.Poster
}

// NewPlaybookRunHandler Creates a new Plugin API handler.
func NewPlaybookRunHandler(
	router *mux.Router,
	playbookRunService app.PlaybookRunService,
	playbookService app.PlaybookService,
	propertyService app.PropertyServiceReader,
	categoryService app.CategoryService,
	permissions *app.PermissionsService,
	licenseChecker app.LicenseChecker,
	api *pluginapi.Client,
	poster bot.Poster,
	configService config.Service,
) *PlaybookRunHandler {
	handler := &PlaybookRunHandler{
		ErrorHandler:       &ErrorHandler{},
		playbookRunService: playbookRunService,
		playbookService:    playbookService,
		propertyService:    propertyService,
		categoryService:    categoryService,
		pluginAPI:          api,
		poster:             poster,
		config:             configService,
		permissions:        permissions,
		licenseChecker:     licenseChecker,
	}

	playbookRunsRouter := router.PathPrefix("/runs").Subrouter()
	playbookRunsRouter.HandleFunc("", withContext(handler.getPlaybookRuns)).Methods(http.MethodGet)
	playbookRunsRouter.HandleFunc("", withContext(handler.createPlaybookRunFromPost)).Methods(http.MethodPost)

	playbookRunsRouter.HandleFunc("/dialog", withContext(handler.createPlaybookRunFromDialog)).Methods(http.MethodPost)
	playbookRunsRouter.HandleFunc("/add-to-timeline-dialog", withContext(handler.addToTimelineDialog)).Methods(http.MethodPost)
	playbookRunsRouter.HandleFunc("/owners", withContext(handler.getOwners)).Methods(http.MethodGet)
	playbookRunsRouter.HandleFunc("/channels", withContext(handler.getChannels)).Methods(http.MethodGet)
	playbookRunsRouter.HandleFunc("/checklist-autocomplete", withContext(handler.getChecklistAutocomplete)).Methods(http.MethodGet)
	playbookRunsRouter.HandleFunc("/checklist-autocomplete-item", withContext(handler.getChecklistAutocompleteItem)).Methods(http.MethodGet)
	playbookRunsRouter.HandleFunc("/runs-autocomplete", withContext(handler.getChannelRunsAutocomplete)).Methods(http.MethodGet)
	playbookRunsRouter.HandleFunc("/timing-report", withContext(handler.getTimingReport)).Methods(http.MethodGet)

	playbookRunRouter := playbookRunsRouter.PathPrefix("/{id:[A-Za-z0-9]+}").Subrouter()
	playbookRunRouter.HandleFunc("", withContext(handler.getPlaybookRun)).Methods(http.MethodGet)
	playbookRunRouter.HandleFunc("/timeline/verify", withContext(handler.verifyTimeline)).Methods(http.MethodGet)
	playbookRunRouter.HandleFunc("/metadata", withContext(handler.getPlaybookRunMetadata)).Methods(http.MethodGet)
	playbookRunRouter.HandleFunc("/timing", withContext(handler.getRunTiming)).Methods(http.MethodGet)
	playbookRunRouter.HandleFunc("/status-updates", withContext(handler.getStatusUpdates)).Methods(http.MethodGet)
	playbookRunRouter.HandleFunc("/request-update", withContext(handler.requestUpdate)).Methods(http.MethodPost)
	playbookRunRouter.HandleFunc("/request-join-channel", withContext(handler.requestJoinChannel)).Methods(http.MethodPost)

	// These routes perform their own per-handler permission check (RunFinish / RunChangeOwner)
	// which is stricter than the checkEditPermissions middleware (RunManageProperties).
	playbookRunRouter.HandleFunc("/owner", withContext(handler.changeOwner)).Methods(http.MethodPost)
	playbookRunRouter.HandleFunc("/phase", withContext(handler.setPhase)).Methods(http.MethodPut)
	playbookRunRouter.HandleFunc("/phases/move", withContext(handler.moveToNextPhase)).Methods(http.MethodPost)
	playbookRunRouter.HandleFunc("/phases/{phaseID:[A-Za-z0-9]+}/state", withContext(handler.setPhaseState)).Methods(http.MethodPut)
	playbookRunRouter.HandleFunc("/finish", withContext(handler.finish)).Methods(http.MethodPut)
	playbookRunRouter.HandleFunc("/restore", withContext(handler.restore)).Methods(http.MethodPut)

	playbookRunRouter.HandleFunc("/finish-dialog", withContext(handler.finishDialog)).Methods(http.MethodPost)

	// Favoriting only requires RunView (same as GraphQL setRunFavorite).
	playbookRunRouter.HandleFunc("/favorite", withContext(handler.addRunFavorite)).Methods(http.MethodPut)
	playbookRunRouter.HandleFunc("/favorite", withContext(handler.removeRunFavorite)).Methods(http.MethodDelete)

	// Reading a prompt checks RunView itself, so it also works on finished runs.
	for _, itemSegment := range []string{"item", "items"} {
		playbookRunRouter.HandleFunc(
			"/checklists/{checklist:[0-9]+}/"+itemSegment+"/{item:[0-9]+}/ai_prompt",
			withContext(handler.itemGetAIPrompt),
		).Methods(http.MethodGet)
	}

	playbookRunRouterAuthorized := playbookRunRouter.PathPrefix("").Subrouter()
	playbookRunRouterAuthorized.Use(handler.checkEditPermissions)
	playbookRunRouterAuthorized.HandleFunc("/update-status-dialog", withContext(handler.updateStatusDialog)).Methods(http.MethodPost)
	playbookRunRouterAuthorized.HandleFunc("", withContext(handler.updatePlaybookRun)).Methods(http.MethodPatch)
	playbookRunRouterAuthorized.HandleFunc("/status", withContext(handler.status)).Methods(http.MethodPost)
	playbookRunRouterAuthorized.HandleFunc("/reminder/button-update", withContext(handler.reminderButtonUpdate)).Methods(http.MethodPost)
	playbookRunRouterAuthorized.HandleFunc("/reminder", withContext(handler.reminderReset)).Methods(http.MethodPost)
	playbookRunRouterAuthorized.HandleFunc("/no-retrospective-button", withContext(handler.noRetrospectiveButton)).Methods(http.MethodPost)
	playbookRunRouterAuthorized.HandleFunc("/timeline", withContext(handler.addManualTimelineEvent)).Methods(http.MethodPost)
	playbookRunRouterAuthorized.HandleFunc("/timeline/{eventID:[A-Za-z0-9]+}", withContext(handler.removeTimelineEvent)).Methods(http.MethodDelete)
	playbookRunRouterAuthorized.HandleFunc("/status-update-enabled", withContext(handler.toggleStatusUpdates)).Methods(http.MethodPut)
	playbookRunRouterAuthorized.HandleFunc("/retrospective-enabled", withContext(handler.toggleRetrospective)).Methods(http.MethodPut)

	channelRouter := playbookRunsRouter.PathPrefix("/channel/{channel_id:[A-Za-z0-9]+}").Subrouter()
	channelRouter.HandleFunc("", withContext(handler.getPlaybookRunByChannel)).Methods(http.MethodGet)
	channelRouter.HandleFunc("/runs", withContext(handler.getPlaybookRunsForChannelByUser)).Methods(http.MethodGet)

	checklistsRouter := playbookRunRouterAuthorized.PathPrefix("/checklists").Subrouter()
	checklistsRouter.HandleFunc("", withContext(handler.addChecklist)).Methods(http.MethodPost)
	checklistsRouter.HandleFunc("/move", withContext(handler.moveChecklist)).Methods(http.MethodPost)
	checklistsRouter.HandleFunc("/move-item", withContext(handler.moveChecklistItem)).Methods(http.MethodPost)

	checklistRouter := checklistsRouter.PathPrefix("/{checklist:[0-9]+}").Subrouter()
	checklistRouter.HandleFunc("", withContext(handler.removeChecklist)).Methods(http.MethodDelete)
	checklistRouter.HandleFunc("/add", withContext(handler.addChecklistItem)).Methods(http.MethodPost)
	checklistRouter.HandleFunc("/rename", withContext(handler.renameChecklist)).Methods(http.MethodPut)
	checklistRouter.HandleFunc("/add-dialog", withContext(handler.addChecklistItemDialog)).Methods(http.MethodPost)
	checklistRouter.HandleFunc("/skip", withContext(handler.checklistSkip)).Methods(http.MethodPut)
	checklistRouter.HandleFunc("/restore", withContext(handler.checklistRestore)).Methods(http.MethodPut)
	checklistRouter.HandleFunc("/duplicate", withContext(handler.duplicateChecklist)).Methods(http.MethodPost)

	registerChecklistItemRoutes := func(checklistItem *mux.Router) {
		checklistItem.HandleFunc("", withContext(handler.itemDelete)).Methods(http.MethodDelete)
		checklistItem.HandleFunc("", withContext(handler.itemEdit)).Methods(http.MethodPut)
		checklistItem.HandleFunc("/skip", withContext(handler.itemSkip)).Methods(http.MethodPut)
		checklistItem.HandleFunc("/restore", withContext(handler.itemRestore)).Methods(http.MethodPut)
		checklistItem.HandleFunc("/state", withContext(handler.itemSetState)).Methods(http.MethodPut)
		checklistItem.HandleFunc("/assignee", withContext(handler.itemSetAssignee)).Methods(http.MethodPut)
		checklistItem.HandleFunc("/assignee_only_complete", withContext(handler.itemSetAssigneeOnlyComplete)).Methods(http.MethodPut)
		checklistItem.HandleFunc("/command", withContext(handler.itemSetCommand)).Methods(http.MethodPut)
		checklistItem.HandleFunc("/task_actions", withContext(handler.itemSetTaskActions)).Methods(http.MethodPut)
		checklistItem.HandleFunc("/ai_prompt", withContext(handler.itemSetAIPrompt)).Methods(http.MethodPut)
		checklistItem.HandleFunc("/run", withContext(handler.itemRun)).Methods(http.MethodPost)
		checklistItem.HandleFunc("/duplicate", withContext(handler.itemDuplicate)).Methods(http.MethodPost)
		checklistItem.HandleFunc("/duedate", withContext(handler.itemSetDueDate)).Methods(http.MethodPut)
		checklistItem.HandleFunc("/fill-requirements-dialog", withContext(handler.fillRequirementsDialog)).Methods(http.MethodPost)
	}

	registerChecklistItemRoutes(checklistRouter.PathPrefix("/item/{item:[0-9]+}").Subrouter())
	registerChecklistItemRoutes(checklistRouter.PathPrefix("/items/{item:[0-9]+}").Subrouter())

	// [0-9]+ does not match a leading minus. Accept it here so itemSetTaskActions
	// can return 400 for a negative index.
	for _, itemSegment := range []string{"item", "items"} {
		playbookRunRouterAuthorized.HandleFunc(
			"/checklists/{checklist:-?[0-9]+}/"+itemSegment+"/{item:-?[0-9]+}/task_actions",
			withContext(handler.itemSetTaskActions),
		).Methods(http.MethodPut)
	}

	retrospectiveRouter := playbookRunRouterAuthorized.PathPrefix("/retrospective").Subrouter()
	retrospectiveRouter.HandleFunc("", withContext(handler.updateRetrospective)).Methods(http.MethodPost)
	retrospectiveRouter.HandleFunc("/publish", withContext(handler.publishRetrospective)).Methods(http.MethodPost)

	// Participants routes check permissions per request: joining or leaving only needs RunView.
	participantsRouter := playbookRunRouter.PathPrefix("/participants").Subrouter()
	participantsRouter.HandleFunc("", withContext(handler.addParticipants)).Methods(http.MethodPost)
	participantsRouter.HandleFunc("", withContext(handler.removeParticipants)).Methods(http.MethodDelete)

	followersRouter := playbookRunRouter.PathPrefix("/followers").Subrouter()
	followersRouter.HandleFunc("", withContext(handler.follow)).Methods(http.MethodPut)
	followersRouter.HandleFunc("", withContext(handler.unfollow)).Methods(http.MethodDelete)
	followersRouter.HandleFunc("", withContext(handler.getFollowers)).Methods(http.MethodGet)

	propertyFieldsRouter := playbookRunRouter.PathPrefix("/property_fields").Subrouter()
	propertyFieldsRouter.HandleFunc("", withContext(handler.getRunPropertyFields)).Methods(http.MethodGet)
	propertyFieldsRouter.HandleFunc("/{fieldID:[A-Za-z0-9]+}/value", withContext(handler.setRunPropertyValue)).Methods(http.MethodPut)

	propertyValuesRouter := playbookRunRouter.PathPrefix("/property_values").Subrouter()
	propertyValuesRouter.HandleFunc("", withContext(handler.getRunPropertyValues)).Methods(http.MethodGet)

	return handler
}

func isRunRestoreRequest(r *http.Request) bool {
	if r.Method != http.MethodPut {
		return false
	}
	vars := mux.Vars(r)
	_, hasChecklist := vars["checklist"]
	return !hasChecklist && strings.HasSuffix(r.URL.Path, "/restore")
}

func isRetrospectiveRequest(r *http.Request) bool {
	switch r.Method {
	case http.MethodPost:
		return strings.Contains(r.URL.Path, "/retrospective") || strings.HasSuffix(r.URL.Path, "/no-retrospective-button")
	case http.MethodPut:
		return strings.HasSuffix(r.URL.Path, "/retrospective-enabled")
	default:
		return false
	}
}

func isExemptFromActiveRunCheck(r *http.Request) bool {
	return isRunRestoreRequest(r) || isRetrospectiveRequest(r)
}

func (h *PlaybookRunHandler) checkEditPermissions(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		logger := getLogger(r)
		vars := mux.Vars(r)
		userID := r.Header.Get("Mattermost-User-ID")

		playbookRun, err := h.playbookRunService.GetPlaybookRun(vars["id"])
		if err != nil {
			h.HandleError(w, logger, err)
			return
		}

		if !h.PermissionsCheck(w, logger, h.permissions.RunManageProperties(userID, playbookRun.ID)) {
			return
		}

		if !isExemptFromActiveRunCheck(r) {
			if err := app.EnsureRunIsActive(playbookRun); err != nil {
				h.HandleErrorWithCode(w, logger, http.StatusBadRequest, "cannot modify a finished run", err)
				return
			}
		}

		next.ServeHTTP(w, r)
	})
}

// createPlaybookRunFromPost handles the POST /runs endpoint
func (h *PlaybookRunHandler) createPlaybookRunFromPost(c *Context, w http.ResponseWriter, r *http.Request) {
	userID := r.Header.Get("Mattermost-User-ID")

	var playbookRunCreateOptions client.PlaybookRunCreateOptions
	if err := json.NewDecoder(r.Body).Decode(&playbookRunCreateOptions); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "unable to decode playbook run create options", err)
		return
	}

	if err := app.ValidateRunSummary(playbookRunCreateOptions.Summary); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, err.Error(), err)
		return
	}

	// Set the run type based on whether a playbook ID is provided
	runType := app.RunTypeChannelChecklist
	if playbookRunCreateOptions.PlaybookID != "" {
		runType = app.RunTypePlaybook
	}

	playbookRun, err := h.createPlaybookRun(
		app.PlaybookRun{
			OwnerUserID: playbookRunCreateOptions.OwnerUserID,
			TeamID:      playbookRunCreateOptions.TeamID,
			ChannelID:   playbookRunCreateOptions.ChannelID,
			Name:        playbookRunCreateOptions.Name,
			Summary:     playbookRunCreateOptions.Summary,
			PostID:      playbookRunCreateOptions.PostID,
			PlaybookID:  playbookRunCreateOptions.PlaybookID,
			Type:        runType,
		},
		userID,
		playbookRunCreateOptions.CreatePublicRun,
		app.RunSourcePost,
		playbookRunCreateOptions.PropertyValues,
	)
	if errors.Is(err, app.ErrNoPermissions) {
		h.HandleErrorWithCode(w, c.logger, http.StatusForbidden, "unable to create playbook run", err)
		return
	}

	if errors.Is(err, app.ErrMalformedPlaybookRun) {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "unable to create playbook run", err)
		return
	}

	if err != nil {
		h.HandleError(w, c.logger, errors.Wrapf(err, "unable to create playbook run"))
		return
	}

	h.playbookRunService.PopulatePhases(playbookRun)
	h.playbookRunService.PublishRunEventToViewers(app.PlaybookRunCreatedWSEvent, map[string]any{"playbook_run": playbookRun}, playbookRun)

	w.Header().Add("Location", fmt.Sprintf("/api/v0/runs/%s", playbookRun.ID))
	ReturnJSON(w, &playbookRun, http.StatusCreated)
}

func (h *PlaybookRunHandler) updatePlaybookRun(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	playbookRunID := vars["id"]
	userID := r.Header.Get("Mattermost-User-ID")
	fieldsToUpdate := map[string]any{}

	if !h.PermissionsCheck(w, c.logger, h.permissions.RunManageProperties(userID, playbookRunID)) {
		return
	}

	var updates client.PlaybookRunUpdateOptions
	if err := json.NewDecoder(r.Body).Decode(&updates); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "unable to decode payload", err)
		return
	}

	// If name is being updated, validate and apply the change
	if updates.Name != nil {
		trimmedName := strings.TrimSpace(*updates.Name)
		if trimmedName == "" {
			h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "name must not be empty", errors.New("name field is empty"))
			return
		}
		if err := app.ValidateRunName(trimmedName); err != nil {
			h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, err.Error(), err)
			return
		}
		fieldsToUpdate["Name"] = trimmedName
	}

	// If summary is being updated, apply the change (empty is allowed)
	if updates.Summary != nil {
		trimmedSummary := strings.TrimSpace(*updates.Summary)
		if err := app.ValidateRunSummary(trimmedSummary); err != nil {
			h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, err.Error(), err)
			return
		}
		fieldsToUpdate["Description"] = trimmedSummary
		fieldsToUpdate["SummaryModifiedAt"] = model.GetMillis()
	}

	playbookRun, err := h.playbookRunService.GetPlaybookRun(playbookRunID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	if err := addRunSettingsToSetmap(h.pluginAPI, h.permissions, userID, playbookRun, runSettingsUpdate{
		ChannelID:                               updates.ChannelID,
		CreateChannelMemberOnNewParticipant:     updates.CreateChannelMemberOnNewParticipant,
		RemoveChannelMemberOnRemovedParticipant: updates.RemoveChannelMemberOnRemovedParticipant,
		StatusUpdateBroadcastChannelsEnabled:    updates.StatusUpdateBroadcastChannelsEnabled,
		StatusUpdateBroadcastWebhooksEnabled:    updates.StatusUpdateBroadcastWebhooksEnabled,
		BroadcastChannelIDs:                     updates.BroadcastChannelIDs,
		WebhookOnStatusUpdateURLs:               updates.WebhookOnStatusUpdateURLs,
	}, fieldsToUpdate); err != nil {
		h.handleRunUpdateError(w, c.logger, err)
		return
	}

	// Update using GraphqlUpdate
	if err := h.playbookRunService.GraphqlUpdate(playbookRunID, userID, fieldsToUpdate); err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	// Retrieve the updated playbook run
	updatedPlaybookRun, err := h.playbookRunService.GetPlaybookRun(playbookRunID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	ReturnJSON(w, updatedPlaybookRun, http.StatusOK)
}

// addParticipants handles POST /runs/{id}/participants.
func (h *PlaybookRunHandler) addParticipants(c *Context, w http.ResponseWriter, r *http.Request) {
	playbookRunID := mux.Vars(r)["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	opts, ok := h.decodeParticipantsOptions(c, w, r)
	if !ok {
		return
	}

	if err := checkChangeRunParticipantsPermissions(h.permissions, h.playbookRunService, userID, playbookRunID, opts.UserIDs); err != nil {
		h.handleRunUpdateError(w, c.logger, err)
		return
	}

	if _, err := h.playbookRunService.AddParticipants(playbookRunID, opts.UserIDs, userID, opts.ForceAddToChannel, true); err != nil {
		h.handleRunUpdateError(w, c.logger, errors.Wrap(err, "failed to add participants to run"))
		return
	}

	h.returnPlaybookRun(c, w, playbookRunID)
}

// removeParticipants handles DELETE /runs/{id}/participants.
func (h *PlaybookRunHandler) removeParticipants(c *Context, w http.ResponseWriter, r *http.Request) {
	playbookRunID := mux.Vars(r)["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	opts, ok := h.decodeParticipantsOptions(c, w, r)
	if !ok {
		return
	}

	if err := checkChangeRunParticipantsPermissions(h.permissions, h.playbookRunService, userID, playbookRunID, opts.UserIDs); err != nil {
		h.handleRunUpdateError(w, c.logger, err)
		return
	}

	if err := h.playbookRunService.RemoveParticipants(playbookRunID, opts.UserIDs, userID); err != nil {
		h.handleRunUpdateError(w, c.logger, errors.Wrap(err, "failed to remove participants from run"))
		return
	}

	for _, removedUserID := range opts.UserIDs {
		if err := h.playbookRunService.Unfollow(playbookRunID, removedUserID); err != nil {
			h.HandleError(w, c.logger, errors.Wrap(err, "failed to unfollow run for removed participant"))
			return
		}
	}

	h.returnPlaybookRun(c, w, playbookRunID)
}

func (h *PlaybookRunHandler) decodeParticipantsOptions(c *Context, w http.ResponseWriter, r *http.Request) (client.PlaybookRunParticipantsOptions, bool) {
	var opts client.PlaybookRunParticipantsOptions
	if err := json.NewDecoder(r.Body).Decode(&opts); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "unable to decode payload", err)
		return opts, false
	}
	if len(opts.UserIDs) == 0 {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "user_ids must not be empty", errors.New("user_ids is empty"))
		return opts, false
	}
	return opts, true
}

func (h *PlaybookRunHandler) returnPlaybookRun(c *Context, w http.ResponseWriter, playbookRunID string) {
	playbookRun, err := h.playbookRunService.GetPlaybookRun(playbookRunID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	ReturnJSON(w, playbookRun, http.StatusOK)
}

// createPlaybookRunFromDialog handles the interactive dialog submission when a user presses confirm on
// the create playbook run dialog.
func (h *PlaybookRunHandler) createPlaybookRunFromDialog(c *Context, w http.ResponseWriter, r *http.Request) {
	userID := r.Header.Get("Mattermost-User-ID")

	var request *model.SubmitDialogRequest
	err := json.NewDecoder(r.Body).Decode(&request)
	if err != nil || request == nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to decode SubmitDialogRequest", err)
		return
	}

	if userID != request.UserId {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "interactive dialog's userID must be the same as the requester's userID", nil)
		return
	}

	var state app.DialogState
	err = json.Unmarshal([]byte(request.State), &state)
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to unmarshal dialog state", err)
		return
	}

	var playbookID, name string
	if rawPlaybookID, ok := request.Submission[app.DialogFieldPlaybookIDKey].(string); ok {
		playbookID = rawPlaybookID
	}
	if rawName, ok := request.Submission[app.DialogFieldNameKey].(string); ok {
		name = rawName
	}

	channelID := ""
	runType := app.RunTypeChannelChecklist

	// if a playbook ID exists, link the run to the channel and set the right type
	if playbookID != "" {
		playbook, err := h.playbookService.Get(playbookID)
		if err != nil {
			h.HandleErrorWithCode(w, c.logger, http.StatusInternalServerError, "unable to get playbook", err)
			return
		}
		channelID = playbook.GetRunChannelID()
		runType = app.RunTypePlaybook
	}

	playbookRun, err := h.createPlaybookRun(
		app.PlaybookRun{
			TeamID:     request.TeamId,
			ChannelID:  channelID,
			Name:       name,
			PostID:     state.PostID,
			PlaybookID: playbookID,
			Type:       runType,
		},
		request.UserId,
		nil,
		app.RunSourceDialog,
		nil,
	)
	if err != nil {
		if errors.Is(err, app.ErrMalformedPlaybookRun) {
			h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "unable to create playbook run", err)
			return
		}

		if errors.Is(err, app.ErrNoPermissions) {
			h.HandleErrorWithCode(w, c.logger, http.StatusForbidden, "not authorized to make runs from this playbook", err)
			return
		}

		var msg string

		if errors.Is(err, app.ErrChannelDisplayNameInvalid) {
			msg = "The name is invalid or too long. Please use a valid name with fewer than 64 characters."
		}

		if msg != "" {
			resp := &model.SubmitDialogResponse{
				Errors: map[string]string{
					app.DialogFieldNameKey: msg,
				},
			}
			respBytes, _ := json.Marshal(resp)
			_, _ = w.Write(respBytes)
			return
		}

		h.HandleError(w, c.logger, err)
		return
	}

	channel, err := h.pluginAPI.Channel.Get(playbookRun.ChannelID)
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusInternalServerError, "unable to get new channel", err)
		return
	}

	// Delay sending the websocket message because the front end may try to change to the newly created
	// channel, and the server may respond with a "channel not found" error. This happens in e2e tests,
	// and possibly in the wild.
	h.playbookRunService.PopulatePhases(playbookRun)
	go func() {
		time.Sleep(1 * time.Second) // arbitrary 1 second magic number

		h.playbookRunService.PublishRunEventToViewers(app.PlaybookRunCreatedWSEvent, map[string]any{
			"client_id":    state.ClientID,
			"playbook_run": playbookRun,
			"channel_name": channel.Name,
		}, playbookRun)
	}()

	if err := h.postPlaybookRunCreatedMessage(playbookRun, request.ChannelId); err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	w.Header().Add("Location", fmt.Sprintf("/api/v0/runs/%s", playbookRun.ID))
	w.WriteHeader(http.StatusCreated)
}

// addToTimelineDialog handles the interactive dialog submission when a user clicks the
// corresponding post action.
func (h *PlaybookRunHandler) addToTimelineDialog(c *Context, w http.ResponseWriter, r *http.Request) {
	if !h.licenseChecker.TimelineAllowed() {
		h.HandleErrorWithCode(w, c.logger, http.StatusForbidden, "timeline feature is not covered by current server license", nil)
		return
	}

	userID := r.Header.Get("Mattermost-User-ID")

	var request *model.SubmitDialogRequest
	err := json.NewDecoder(r.Body).Decode(&request)
	if err != nil || request == nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to decode SubmitDialogRequest", err)
		return
	}

	if userID != request.UserId {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "interactive dialog's userID must be the same as the requester's userID", nil)
		return
	}

	var playbookRunID, summary string
	if rawPlaybookRunID, ok := request.Submission[app.DialogFieldPlaybookRunKey].(string); ok {
		playbookRunID = rawPlaybookRunID
	}
	if rawSummary, ok := request.Submission[app.DialogFieldSummary].(string); ok {
		summary = rawSummary
	}

	playbookRun, incErr := h.playbookRunService.GetPlaybookRun(playbookRunID)
	if incErr != nil {
		h.HandleError(w, c.logger, incErr)
		return
	}

	if !h.PermissionsCheck(w, c.logger, h.permissions.RunManageProperties(userID, playbookRun.ID)) {
		return
	}

	var state app.DialogStateAddToTimeline
	err = json.Unmarshal([]byte(request.State), &state)
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to unmarshal dialog state", err)
		return
	}

	post, err := h.pluginAPI.Post.GetPost(state.PostID)
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "couldn't get post ID", err)
		return
	}

	if !h.PermissionsCheck(w, c.logger, h.permissions.ChannelView(userID, post.ChannelId)) {
		return
	}

	if err = h.playbookRunService.AddPostToTimeline(playbookRun, userID, post, summary); err != nil {
		h.HandleError(w, c.logger, errors.Wrap(err, "failed to add post to timeline"))
		return
	}

	w.WriteHeader(http.StatusOK)
}

func (h *PlaybookRunHandler) createPlaybookRun(playbookRun app.PlaybookRun, userID string, createPublicRun *bool, source string, initialPropertyValues map[string]json.RawMessage) (*app.PlaybookRun, error) {
	// Validate initial data
	if playbookRun.ID != "" {
		return nil, errors.Wrap(app.ErrMalformedPlaybookRun, "playbook run already has an id")
	}

	if playbookRun.CreateAt != 0 {
		return nil, errors.Wrap(app.ErrMalformedPlaybookRun, "playbook run channel already has created at date")
	}

	if playbookRun.TeamID == "" && playbookRun.ChannelID == "" {
		return nil, errors.Wrap(app.ErrMalformedPlaybookRun, "must provide team or channel to create playbook run")
	}

	if strings.TrimSpace(playbookRun.Name) == "" && playbookRun.ChannelID == "" && playbookRun.PlaybookID == "" {
		return nil, errors.Wrap(app.ErrMalformedPlaybookRun, "missing name of playbook run")
	}

	// Retrieve channel if needed and validate it
	// If a channel is specified, ensure it's from the given team (if one provided), or
	// just grab the team for that channel.
	var channel *model.Channel
	var err error
	if playbookRun.ChannelID != "" {
		channel, err = h.pluginAPI.Channel.Get(playbookRun.ChannelID)
		if err != nil {
			return nil, errors.Wrapf(err, "failed to get channel")
		}

		// For DM/GM channels, TeamID is always empty - override any provided value
		if channel.IsGroupOrDirect() {
			playbookRun.TeamID = ""
		} else if playbookRun.TeamID == "" {
			playbookRun.TeamID = channel.TeamId
		} else if channel.TeamId != playbookRun.TeamID {
			return nil, errors.Wrap(app.ErrMalformedPlaybookRun, "channel not in given team")
		}

		// Only checklists (no playbook) are allowed in DM/GM channels.
		// Playbook runs in DM/GM will be supported in a future release.
		if channel.IsGroupOrDirect() && playbookRun.PlaybookID != "" {
			return nil, errors.Wrap(app.ErrMalformedPlaybookRun, "playbook runs are not supported in direct or group message channels")
		}
	}

	// Copy data from playbook if needed
	public := true
	if createPublicRun != nil {
		public = *createPublicRun
	}

	var playbook *app.Playbook
	// For runs off of a playbook, verify playbook as well as user having run_create
	// for this playbook (via playbook membership).
	if playbookRun.PlaybookID != "" {
		var pb app.Playbook
		pb, err = h.playbookService.Get(playbookRun.PlaybookID)
		if err != nil {
			return nil, errors.Wrapf(err, "failed to get playbook")
		}
		playbook = &pb

		if playbook.DeleteAt != 0 {
			return nil, errors.Wrap(app.ErrMalformedPlaybookRun, "playbook is archived, cannot create a new run using an archived playbook")
		}

		if err = h.permissions.RunCreate(userID, *playbook, playbookRun.TeamID); err != nil {
			return nil, err
		}

		if source == "dialog" && playbook.ChannelMode == app.PlaybookRunLinkExistingChannel && playbookRun.ChannelID == "" {
			return nil, errors.Wrap(app.ErrMalformedPlaybookRun, "playbook is configured to be linked to existing channel but no channel is configured. Run can not be created from dialog")
		}

		if createPublicRun == nil {
			public = pb.CreatePublicPlaybookRun
		}

		// Playbook is now loaded; reject an empty name unless the ChannelNameTemplate is locked
		// (so it will generate one), or an existing channel is being linked (ChannelID != ""
		// means no new channel is created).
		if strings.TrimSpace(playbookRun.Name) == "" && playbookRun.ChannelID == "" &&
			!app.TemplateLocked(&pb, pb.ChannelNameTemplate) {
			return nil, errors.Wrap(app.ErrMalformedPlaybookRun, "missing name of playbook run")
		}

		playbookRun.SetChecklistFromPlaybook(*playbook)
		playbookRun.SetConfigurationFromPlaybook(*playbook, source)
	} else {
		// For checklists, verify a channel ID and verify user has permission to post in the channel below.
		if channel == nil {
			return nil, errors.Wrap(app.ErrMalformedPlaybookRun, "channel ID is required for checklists")
		}

	}

	// Check the permissions on the channel: the user must be able to create it or,
	// if one's already provided, they need to be able to manage it.
	if channel == nil {
		permission := model.PermissionCreatePrivateChannel
		permissionMessage := "You are not able to create a private channel"
		if public {
			permission = model.PermissionCreatePublicChannel
			permissionMessage = "You are not able to create a public channel"
		}
		if !h.pluginAPI.User.HasPermissionToTeam(userID, playbookRun.TeamID, permission) {
			return nil, errors.Wrap(app.ErrNoPermissions, permissionMessage)
		}
	} else {
		permission := model.PermissionManagePublicChannelProperties
		permissionMessage := "You are not able to manage public channel properties"
		if channel.Type == model.ChannelTypePrivate {
			permission = model.PermissionManagePrivateChannelProperties
			permissionMessage = "You are not able to manage private channel properties"
		} else if channel.IsGroupOrDirect() {
			permission = model.PermissionReadChannel
			permissionMessage = "You do not have access to this channel"
		}

		if !h.pluginAPI.User.HasPermissionToChannel(userID, channel.Id, permission) {
			return nil, errors.Wrap(app.ErrNoPermissions, permissionMessage)
		}
	}

	// For channelChecklists specifically, verify user has permission to post in the channel
	if playbookRun.Type == app.RunTypeChannelChecklist && playbookRun.ChannelID != "" {
		if !h.pluginAPI.User.HasPermissionToChannel(userID, playbookRun.ChannelID, model.PermissionCreatePost) {
			return nil, errors.Wrap(app.ErrNoPermissions, "You do not have permission to create a checklist in this channel. You must be a member of the channel with posting permissions.")
		}
	}

	// Check the permissions on the provided post: the user must have access to the post's channel
	if playbookRun.PostID != "" {
		var post *model.Post
		post, err = h.pluginAPI.Post.GetPost(playbookRun.PostID)
		if err != nil {
			return nil, errors.Wrapf(err, "failed to get playbook run original post")
		}
		if !h.pluginAPI.User.HasPermissionToChannel(userID, post.ChannelId, model.PermissionReadChannel) {
			return nil, errors.New("user does not have access to the channel containing the playbook run's original post")
		}
	}

	if playbook != nil {
		// Pre-set ReporterUserID so {CREATOR} resolves during template resolution.
		// DefaultOwnerID fallback is applied inside ResolveRunCreationParams (only when playbook != nil).
		playbookRun.ReporterUserID = userID
		if err = h.playbookRunService.ResolveRunCreationParams(&playbookRun, playbook, initialPropertyValues, source); err != nil {
			return nil, errors.Wrap(err, "failed to resolve run creation params")
		}
	}

	if playbookRun.OwnerUserID == "" {
		return nil, errors.Wrap(app.ErrMalformedPlaybookRun, "missing owner user id of playbook run")
	}

	playbookRunReturned, err := h.playbookRunService.CreatePlaybookRun(&playbookRun, playbook, userID, public, source, initialPropertyValues)
	if err != nil {
		return nil, err
	}

	// force database retrieval to ensure all data is processed correctly (i.e participantIds)
	return h.playbookRunService.GetPlaybookRun(playbookRunReturned.ID)

}

func (h *PlaybookRunHandler) getRequesterInfo(userID string) (app.RequesterInfo, error) {
	return app.GetRequesterInfo(userID, h.pluginAPI)
}

// getPlaybookRuns handles the GET /runs endpoint.
func (h *PlaybookRunHandler) getPlaybookRuns(c *Context, w http.ResponseWriter, r *http.Request) {
	userID := r.Header.Get("Mattermost-User-ID")

	filterOptions, err := parsePlaybookRunsFilterOptions(r.URL, userID)
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "Bad parameter", err)
		return
	}

	// Add channel permission check if channel_id filter is used
	if filterOptions.ChannelID != "" {
		if !h.PermissionsCheck(w, c.logger, h.permissions.ChannelView(userID, filterOptions.ChannelID)) {
			return
		}
	}

	requesterInfo, err := h.getRequesterInfo(userID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	results, err := h.playbookRunService.GetPlaybookRuns(requesterInfo, *filterOptions)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	if err := h.enrichPlaybookRunList(results, userID, r.URL.Query()); err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	ReturnJSON(w, results, http.StatusOK)
}

// enrichPlaybookRunList optionally attaches favorite, follower, and playbook-title
// fields used by LHS/RHS clients that previously relied on GraphQL loaders.
func (h *PlaybookRunHandler) enrichPlaybookRunList(results *app.GetPlaybookRunsResults, userID string, query url.Values) error {
	if results == nil || len(results.Items) == 0 {
		return nil
	}

	includeFavorite := query.Get("include_favorite") == "true"
	includeFollowers := query.Get("include_followers") == "true"
	includePlaybookTitle := query.Get("include_playbook_title") == "true"
	if !includeFavorite && !includeFollowers && !includePlaybookTitle {
		return nil
	}

	runIDs := make([]string, len(results.Items))
	for i := range results.Items {
		runIDs[i] = results.Items[i].ID
	}

	if includeFavorite {
		items := make([]app.CategoryItem, len(results.Items))
		for i, run := range results.Items {
			items[i] = app.CategoryItem{ItemID: run.ID, Type: app.RunItemType}
		}
		// Favorites are per-team; group by team to avoid cross-team category misses.
		byTeam := map[string][]int{}
		for i, run := range results.Items {
			byTeam[run.TeamID] = append(byTeam[run.TeamID], i)
		}
		for teamID, indexes := range byTeam {
			teamItems := make([]app.CategoryItem, len(indexes))
			for j, idx := range indexes {
				teamItems[j] = items[idx]
			}
			favorites, err := h.categoryService.AreItemsFavorites(teamItems, teamID, userID)
			if err != nil {
				return errors.Wrap(err, "failed to load run favorites")
			}
			for j, idx := range indexes {
				results.Items[idx].IsFavorite = favorites[j]
			}
		}
	}

	if includeFollowers {
		followersByRun, err := h.playbookRunService.GetFollowersForRuns(runIDs)
		if err != nil {
			return err
		}
		for i := range results.Items {
			if followers, ok := followersByRun[results.Items[i].ID]; ok {
				results.Items[i].Followers = followers
			} else {
				results.Items[i].Followers = []string{}
			}
		}
	}

	if includePlaybookTitle {
		// Mirror GraphQL's playbooksLoader: one batched read, then only titles the requester may view.
		var playbookIDs []string
		seen := map[string]bool{}
		for _, run := range results.Items {
			if run.PlaybookID != "" && !seen[run.PlaybookID] {
				seen[run.PlaybookID] = true
				playbookIDs = append(playbookIDs, run.PlaybookID)
			}
		}
		if len(playbookIDs) > 0 {
			playbooks, err := h.playbookService.GetPlaybooksForTeam(
				app.RequesterInfo{UserID: userID},
				"",
				app.PlaybookFilterOptions{PlaybookIDs: playbookIDs, PerPage: len(playbookIDs)},
			)
			if err != nil {
				return errors.Wrap(err, "failed to get playbooks for run titles")
			}
			titles := map[string]string{}
			for _, pb := range h.permissions.FilterPlaybooksByViewPermission(userID, playbooks.Items) {
				titles[pb.ID] = pb.Title
			}
			for i := range results.Items {
				results.Items[i].PlaybookTitle = titles[results.Items[i].PlaybookID]
			}
		}
	}

	return nil
}

// getPlaybookRun handles the /runs/{id} endpoint.
func (h *PlaybookRunHandler) getPlaybookRun(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	playbookRunID := vars["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	if !h.PermissionsCheck(w, c.logger, h.permissions.RunView(userID, playbookRunID)) {
		return
	}

	playbookRunToGet, err := h.playbookRunService.GetPlaybookRun(playbookRunID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}
	h.playbookRunService.PopulatePhases(playbookRunToGet)

	ReturnJSON(w, playbookRunToGet, http.StatusOK)
}

// getPlaybookRunMetadata handles the /runs/{id}/metadata endpoint.
func (h *PlaybookRunHandler) getPlaybookRunMetadata(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	playbookRunID := vars["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	if !h.PermissionsCheck(w, c.logger, h.permissions.RunView(userID, playbookRunID)) {
		return
	}

	// Get the playbook run to access its channel ID
	playbookRun, err := h.playbookRunService.GetPlaybookRun(playbookRunID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	// Check if user has permission to view the channel
	hasChannelAccess := h.pluginAPI.User.HasPermissionToChannel(userID, playbookRun.ChannelID, model.PermissionReadChannel)
	// Get metadata with potentially filtered information
	playbookRunMetadata, err := h.playbookRunService.GetPlaybookRunMetadata(playbookRunID, hasChannelAccess)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	ReturnJSON(w, playbookRunMetadata, http.StatusOK)
}

func (h *PlaybookRunHandler) getRunTiming(c *Context, w http.ResponseWriter, r *http.Request) {
	playbookRunID := mux.Vars(r)["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	if !h.PermissionsCheck(w, c.logger, h.permissions.RunView(userID, playbookRunID)) {
		return
	}

	timing, err := h.playbookRunService.GetRunTiming(playbookRunID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	ReturnJSON(w, timing, http.StatusOK)
}

// getPlaybookRunByChannel handles the /runs/channel/{channel_id} endpoint.
// Notice that it returns both playbook runs as well as channel checklists
func (h *PlaybookRunHandler) getPlaybookRunByChannel(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	channelID := vars["channel_id"]
	userID := r.Header.Get("Mattermost-User-ID")

	if !h.PermissionsCheck(w, c.logger, h.permissions.ChannelView(userID, channelID)) {
		return
	}

	requesterInfo, err := h.getRequesterInfo(userID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	// get playbook runs for the specific channel and user
	playbookRunsResult, err := h.playbookRunService.GetPlaybookRuns(
		requesterInfo,
		app.PlaybookRunFilterOptions{
			ChannelID: channelID,
			Page:      0,
			PerPage:   2,
		},
	)

	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}
	playbookRuns := playbookRunsResult.Items
	if len(playbookRuns) == 0 {
		h.HandleErrorWithCode(w, c.logger, http.StatusNotFound, "Not found",
			errors.Errorf("playbook run for channel id %s not found", channelID))
		return
	}

	if len(playbookRuns) > 1 {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "multiple runs in the channel", nil)
		return
	}

	playbookRun := playbookRuns[0]
	ReturnJSON(w, &playbookRun, http.StatusOK)
}

// getOwners handles the /runs/owners api endpoint.
func (h *PlaybookRunHandler) getOwners(c *Context, w http.ResponseWriter, r *http.Request) {
	teamID := r.URL.Query().Get("team_id")

	userID := r.Header.Get("Mattermost-User-ID")
	options := app.PlaybookRunFilterOptions{
		TeamID: teamID,
	}

	requesterInfo, err := h.getRequesterInfo(userID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	owners, err := h.playbookRunService.GetOwners(requesterInfo, options)
	if err != nil {
		h.HandleError(w, c.logger, errors.Wrapf(err, "failed to get owners"))
		return
	}

	if owners == nil {
		owners = []app.OwnerInfo{}
	}

	ReturnJSON(w, owners, http.StatusOK)
}

func (h *PlaybookRunHandler) getChannels(c *Context, w http.ResponseWriter, r *http.Request) {
	userID := r.Header.Get("Mattermost-User-ID")

	filterOptions, err := parsePlaybookRunsFilterOptions(r.URL, userID)
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "Bad parameter", err)
		return
	}

	requesterInfo, err := h.getRequesterInfo(userID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	playbookRuns, err := h.playbookRunService.GetPlaybookRunsSummaries(requesterInfo, *filterOptions)
	if err != nil {
		h.HandleError(w, c.logger, errors.Wrapf(err, "failed to get playbookRuns"))
		return
	}

	channelIDs := make([]string, 0, len(playbookRuns))
	for _, playbookRun := range playbookRuns {
		channelIDs = append(channelIDs, playbookRun.ChannelID)
	}

	ReturnJSON(w, channelIDs, http.StatusOK)
}

// changeOwner handles the /runs/{id}/change-owner api endpoint.
func (h *PlaybookRunHandler) changeOwner(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	userID := r.Header.Get("Mattermost-User-ID")

	if !h.PermissionsCheck(w, c.logger, h.permissions.RunChangeOwner(userID, vars["id"])) {
		return
	}

	playbookRun, err := h.playbookRunService.GetPlaybookRun(vars["id"])
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}
	if err := app.EnsureRunIsActive(playbookRun); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "cannot modify a finished run", err)
		return
	}

	var params struct {
		OwnerID string `json:"owner_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&params); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "could not decode request body", err)
		return
	}

	if err := h.playbookRunService.ChangeOwner(vars["id"], userID, params.OwnerID); err != nil {
		if errors.Is(err, app.ErrInvalidOwner) {
			h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, err.Error(), err)
			return
		}
		h.HandleError(w, c.logger, err)
		return
	}

	ReturnJSON(w, map[string]any{}, http.StatusOK)
}

// setPhase handles the PUT /runs/{id}/phase endpoint: a person takes over the run's current phase.
func (h *PlaybookRunHandler) setPhase(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	userID := r.Header.Get("Mattermost-User-ID")

	if !h.PermissionsCheck(w, c.logger, h.permissions.RunSetPhase(userID, vars["id"])) {
		return
	}

	var params struct {
		ChecklistID string `json:"checklist_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&params); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "could not decode request body", err)
		return
	}

	if err := h.playbookRunService.SetRunPhase(vars["id"], userID, params.ChecklistID); err != nil {
		h.handlePhaseError(c, w, err)
		return
	}

	ReturnJSON(w, map[string]interface{}{}, http.StatusOK)
}

// handleTaskWriteError answers a failed task or checklist write: a run that finished while the
// request was in flight is the caller's mistake, anything else is a server error.
func (h *PlaybookRunHandler) handleTaskWriteError(c *Context, w http.ResponseWriter, err error) {
	if errors.Is(err, app.ErrPlaybookRunNotActive) {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "cannot modify a finished run", err)
		return
	}
	h.HandleError(w, c.logger, err)
}

// handlePhaseError answers the errors a phase change can end in.
func (h *PlaybookRunHandler) handlePhaseError(c *Context, w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, app.ErrPhasesNotEnabled), errors.Is(err, app.ErrPhaseNotFound), errors.Is(err, app.ErrPhaseTransition):
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, err.Error(), err)
	case errors.Is(err, app.ErrPlaybookRunNotActive):
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "cannot modify a finished run", err)
	case errors.Is(err, app.ErrPlaybookRunChanged):
		h.HandleErrorWithCode(w, c.logger, http.StatusConflict, "the run's phases changed at the same time, try again", err)
	default:
		h.HandleError(w, c.logger, err)
	}
}

// moveToNextPhase handles the POST /runs/{id}/phases/move endpoint: a run with phases of its own is
// moved to the next one, finishing the phase it leaves unless close_current is false. With
// expected_current_phase_id, the move is refused (409) when that phase is no longer the current one.
func (h *PlaybookRunHandler) moveToNextPhase(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	userID := r.Header.Get("Mattermost-User-ID")

	if !h.PermissionsCheck(w, c.logger, h.permissions.RunSetPhase(userID, vars["id"])) {
		return
	}

	params := struct {
		CloseCurrent           *bool  `json:"close_current"`
		ExpectedCurrentPhaseID string `json:"expected_current_phase_id"`
	}{}

	// No body at all means the default. The length cannot be told from the request, which a plugin
	// receives without one.
	if err := json.NewDecoder(r.Body).Decode(&params); err != nil && !errors.Is(err, io.EOF) {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "could not decode request body", err)
		return
	}
	closeCurrent := params.CloseCurrent == nil || *params.CloseCurrent

	if err := h.playbookRunService.MoveRunPhase(vars["id"], userID, closeCurrent, params.ExpectedCurrentPhaseID); err != nil {
		h.handlePhaseError(c, w, err)
		return
	}

	ReturnJSON(w, map[string]interface{}{}, http.StatusOK)
}

// setPhaseState handles the PUT /runs/{id}/phases/{phaseID}/state endpoint: a phase of a run with
// phases of its own is marked done ("done") or reopened ("started").
func (h *PlaybookRunHandler) setPhaseState(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	userID := r.Header.Get("Mattermost-User-ID")

	if !h.PermissionsCheck(w, c.logger, h.permissions.RunSetPhase(userID, vars["id"])) {
		return
	}

	var params struct {
		State string `json:"state"`
	}
	if err := json.NewDecoder(r.Body).Decode(&params); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "could not decode request body", err)
		return
	}
	if params.State != "done" && params.State != "started" {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, `state must be "done" or "started"`, errors.New("invalid phase state"))
		return
	}

	if err := h.playbookRunService.SetRunPhaseDone(vars["id"], userID, vars["phaseID"], params.State == "done"); err != nil {
		h.handlePhaseError(c, w, err)
		return
	}

	ReturnJSON(w, map[string]interface{}{}, http.StatusOK)
}

// updateStatusD handles the POST /runs/{id}/status endpoint, user has edit permissions
func (h *PlaybookRunHandler) status(c *Context, w http.ResponseWriter, r *http.Request) {
	playbookRunID := mux.Vars(r)["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	var options app.StatusUpdateOptions
	if err := json.NewDecoder(r.Body).Decode(&options); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "unable to decode body into StatusUpdateOptions", err)
		return
	}

	if publicMsg, internalErr := h.updateStatus(playbookRunID, userID, options); internalErr != nil {
		if errors.Is(internalErr, app.ErrNoPermissions) {
			h.HandleErrorWithCode(w, c.logger, http.StatusForbidden, publicMsg, internalErr)
		} else {
			h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, publicMsg, internalErr)
		}
		return
	}

	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"status":"OK"}`))
}

// updateStatus returns a publicMessage and an internal error
func (h *PlaybookRunHandler) updateStatus(playbookRunID, userID string, options app.StatusUpdateOptions) (string, error) {

	if options.FinishRun {
		if err := h.permissions.RunFinish(userID, playbookRunID); err != nil {
			return "Not authorized to finish this run", err
		}
	} else if err := h.permissions.RunManageProperties(userID, playbookRunID); err != nil {
		return "Not authorized", err
	}

	options.Message = strings.TrimSpace(options.Message)
	if options.Message == "" {
		return "message must not be empty", errors.New("message field empty")
	}

	if options.Reminder <= 0 && !options.FinishRun {
		return "the reminder must be set and not 0", errors.New("reminder was 0")
	}
	if options.Reminder < 0 || options.FinishRun {
		options.Reminder = 0
	}
	options.Reminder = options.Reminder * time.Second

	if err := h.playbookRunService.UpdateStatus(playbookRunID, userID, options); err != nil {
		return "An internal error has occurred. Check app server logs for details.", err
	}

	if options.FinishRun {
		if err := h.playbookRunService.FinishPlaybookRun(playbookRunID, userID); err != nil {
			return "An internal error has occurred. Check app server logs for details.", err
		}
	}

	return "", nil
}

// finish handles the PUT /runs/{id}/finish endpoint
func (h *PlaybookRunHandler) finish(c *Context, w http.ResponseWriter, r *http.Request) {
	playbookRunID := mux.Vars(r)["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	if !h.PermissionsCheck(w, c.logger, h.permissions.RunFinish(userID, playbookRunID)) {
		return
	}

	if err := h.playbookRunService.FinishPlaybookRun(playbookRunID, userID); err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"status":"OK"}`))
}

// getStatusUpdates handles the GET /runs/{id}/status endpoint
//
// Our goal is to deliver status updates to any user (when playbook is public) or
// any playbook member (when playbook is private). To do that we need to bypass the
// permissions system and avoid checking channel membership.
//
// This approach will be deprecated as a step towards channel-playbook decoupling.
func (h *PlaybookRunHandler) getStatusUpdates(c *Context, w http.ResponseWriter, r *http.Request) {
	playbookRunID := mux.Vars(r)["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	if !h.PermissionsCheck(w, c.logger, h.permissions.RunView(userID, playbookRunID)) {
		h.HandleErrorWithCode(w, c.logger, http.StatusForbidden, "not authorized to get status updates", nil)
		return
	}

	playbookRun, err := h.playbookRunService.GetPlaybookRun(playbookRunID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	posts := make([]*app.StatusPostComplete, 0)
	for _, p := range playbookRun.StatusPosts {
		post, err := h.pluginAPI.Post.GetPost(p.ID)
		if err != nil {
			c.logger.WithError(err).WithField("post_id", p.ID).Error("statusUpdates: can not retrieve post")
			continue
		}

		// Given the fact that we are bypassing some permissions,
		// an additional check is added to limit the risk
		if post.Type == "custom_run_update" {
			posts = append(posts, app.NewStatusPostComplete(post))
		}
	}

	// sort by creation date, so that the first element is the newest post
	sort.Slice(posts, func(i, j int) bool {
		return posts[i].CreateAt > posts[j].CreateAt
	})

	ReturnJSON(w, posts, http.StatusOK)
}

// restore "un-finishes" a playbook run
func (h *PlaybookRunHandler) restore(c *Context, w http.ResponseWriter, r *http.Request) {
	playbookRunID := mux.Vars(r)["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	if !h.PermissionsCheck(w, c.logger, h.permissions.RunRestore(userID, playbookRunID)) {
		return
	}

	if err := h.playbookRunService.RestorePlaybookRun(playbookRunID, userID); err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"status":"OK"}`))
}

// requestUpdate posts a status update request message in the run's channel
func (h *PlaybookRunHandler) requestUpdate(c *Context, w http.ResponseWriter, r *http.Request) {
	playbookRunID := mux.Vars(r)["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	if !h.PermissionsCheck(w, c.logger, h.permissions.RunView(userID, playbookRunID)) {
		h.HandleErrorWithCode(w, c.logger, http.StatusForbidden, "not authorized to post update request", nil)
		return
	}

	if err := h.playbookRunService.RequestUpdate(playbookRunID, userID); err != nil {
		h.HandleError(w, c.logger, err)
		return
	}
}

// requestJoinChannel posts a channel-join request message in the run's channel
func (h *PlaybookRunHandler) requestJoinChannel(c *Context, w http.ResponseWriter, r *http.Request) {
	playbookRunID := mux.Vars(r)["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	// user must be a participant to be able to request to join the channel
	if !h.PermissionsCheck(w, c.logger, h.permissions.RunManageProperties(userID, playbookRunID)) {
		h.HandleErrorWithCode(w, c.logger, http.StatusForbidden, "not authorized to request join channel", nil)
		return
	}

	playbookRun, err := h.playbookRunService.GetPlaybookRun(playbookRunID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}
	if err := app.EnsureRunIsActive(playbookRun); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "cannot modify a finished run", err)
		return
	}

	if err := h.playbookRunService.RequestJoinChannel(playbookRunID, userID); err != nil {
		h.HandleError(w, c.logger, err)
		return
	}
}

// addRunFavorite handles PUT /runs/{id}/favorite (mirrors GraphQL setRunFavorite with fav=true).
func (h *PlaybookRunHandler) addRunFavorite(c *Context, w http.ResponseWriter, r *http.Request) {
	h.setRunFavorite(c, w, r, true)
}

// removeRunFavorite handles DELETE /runs/{id}/favorite (mirrors GraphQL setRunFavorite with fav=false).
func (h *PlaybookRunHandler) removeRunFavorite(c *Context, w http.ResponseWriter, r *http.Request) {
	h.setRunFavorite(c, w, r, false)
}

func (h *PlaybookRunHandler) setRunFavorite(c *Context, w http.ResponseWriter, r *http.Request, favorite bool) {
	playbookRunID := mux.Vars(r)["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	if !h.PermissionsCheck(w, c.logger, h.permissions.RunView(userID, playbookRunID)) {
		return
	}

	playbookRun, err := h.playbookRunService.GetPlaybookRun(playbookRunID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	item := app.CategoryItem{ItemID: playbookRun.ID, Type: app.RunItemType}

	// REST favorite endpoints are idempotent: skip when already in the target state.
	// (The shared category service errors in that case, which GraphQL relies on.)
	isFavorite, err := h.categoryService.IsItemFavorite(item, playbookRun.TeamID, userID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}
	if isFavorite != favorite {
		if favorite {
			err = h.categoryService.AddFavorite(item, playbookRun.TeamID, userID)
		} else {
			err = h.categoryService.DeleteFavorite(item, playbookRun.TeamID, userID)
		}
		if err != nil {
			h.HandleError(w, c.logger, err)
			return
		}
	}

	w.WriteHeader(http.StatusNoContent)
}

// finishDialog handles the POST /runs/{id}/finish-dialog endpoint, called when a
// user submits the Finish Run dialog.
func (h *PlaybookRunHandler) finishDialog(c *Context, w http.ResponseWriter, r *http.Request) {
	playbookRunID := mux.Vars(r)["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	if err := h.permissions.RunFinish(userID, playbookRunID); err != nil {
		if errors.Is(err, app.ErrNotFound) || errors.Is(err, app.ErrNoPermissions) {
			ReturnJSON(w, &model.SubmitDialogResponse{
				Error: "You don't have permission to finish this run.",
			}, http.StatusOK)
		} else {
			h.HandleError(w, c.logger, err)
		}
		return
	}

	if err := h.playbookRunService.FinishPlaybookRun(playbookRunID, userID); err != nil {
		h.HandleError(w, c.logger, err)
		return
	}
}

func (h *PlaybookRunHandler) toggleStatusUpdates(c *Context, w http.ResponseWriter, r *http.Request) {
	playbookRunID := mux.Vars(r)["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	var payload struct {
		StatusEnabled bool `json:"status_enabled"`
	}

	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	if err := h.playbookRunService.ToggleStatusUpdates(playbookRunID, userID, payload.StatusEnabled); err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	ReturnJSON(w, map[string]any{"success": true}, http.StatusOK)

}

func (h *PlaybookRunHandler) toggleRetrospective(c *Context, w http.ResponseWriter, r *http.Request) {
	playbookRunID := mux.Vars(r)["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	var payload struct {
		RetrospectiveEnabled *bool `json:"retrospective_enabled"`
	}

	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "unable to decode payload", err)
		return
	}

	if payload.RetrospectiveEnabled == nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "retrospective_enabled is required", errors.New("missing retrospective_enabled"))
		return
	}

	if !h.PermissionsCheck(w, c.logger, h.permissions.RunToggleRetrospective(userID, playbookRunID)) {
		return
	}

	if err := h.playbookRunService.ToggleRetrospectiveEnabled(playbookRunID, userID, *payload.RetrospectiveEnabled); err != nil {
		if errors.Is(err, app.ErrChannelArchived) {
			h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "cannot toggle retrospective for an archived channel", err)
			return
		}
		h.HandleError(w, c.logger, err)
		return
	}

	ReturnJSON(w, map[string]any{"success": true}, http.StatusOK)
}

// updateStatusDialog handles the POST /runs/{id}/update-status-dialog endpoint, called when a
// user submits the Update Status dialog.
func (h *PlaybookRunHandler) updateStatusDialog(c *Context, w http.ResponseWriter, r *http.Request) {
	playbookRunID := mux.Vars(r)["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	var request *model.SubmitDialogRequest
	err := json.NewDecoder(r.Body).Decode(&request)
	if err != nil || request == nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to decode SubmitDialogRequest", err)
		return
	}

	var options app.StatusUpdateOptions
	if message, ok := request.Submission[app.DialogFieldMessageKey]; ok {
		messageStr, valid := message.(string)
		if !valid {
			h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "message must be a string", nil)
			return
		}
		options.Message = messageStr
	}

	if reminderI, ok := request.Submission[app.DialogFieldReminderInSecondsKey]; ok {
		reminderStr, valid := reminderI.(string)
		if !valid {
			h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "reminder must be a string", nil)
			return
		}
		var reminder int
		reminder, err = strconv.Atoi(reminderStr)
		if err != nil {
			h.HandleError(w, c.logger, err)
			return
		}
		options.Reminder = time.Duration(reminder)
	}

	if finishB, ok := request.Submission[app.DialogFieldFinishRun]; ok {
		var finish bool
		if finish, ok = finishB.(bool); ok {
			options.FinishRun = finish
		}
	}

	if publicMsg, internalErr := h.updateStatus(playbookRunID, userID, options); internalErr != nil {
		if options.FinishRun && (errors.Is(internalErr, app.ErrNoPermissions) || errors.Is(internalErr, app.ErrNotFound)) {
			// FinishRun permission failures must return 403 so clients can enforce OwnerGroupOnlyActions.
			// ErrNotFound also returns 403 to avoid disclosing run existence to unauthorized callers.
			h.HandleErrorWithCode(w, c.logger, http.StatusForbidden, publicMsg, internalErr)
		} else if errors.Is(internalErr, app.ErrNoPermissions) || errors.Is(internalErr, app.ErrNotFound) {
			// Dialog handlers return HTTP 200 with SubmitDialogResponse so the dialog can show errors.
			ReturnJSON(w, &model.SubmitDialogResponse{
				Error: publicMsg,
			}, http.StatusOK)
		} else {
			h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, publicMsg, internalErr)
		}
		return
	}

	w.WriteHeader(http.StatusOK)
}

// reminderButtonUpdate handles the POST /runs/{id}/reminder/button-update endpoint, called when a
// user clicks on the reminder interactive button
func (h *PlaybookRunHandler) reminderButtonUpdate(c *Context, w http.ResponseWriter, r *http.Request) {
	playbookRunID := mux.Vars(r)["id"]
	var requestData *model.PostActionIntegrationRequest
	err := json.NewDecoder(r.Body).Decode(&requestData)
	if err != nil || requestData == nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "missing request data", nil)
		return
	}

	if !h.PermissionsCheck(w, c.logger, h.permissions.RunManageProperties(requestData.UserId, playbookRunID)) {
		return
	}

	if err = h.playbookRunService.OpenUpdateStatusDialog(playbookRunID, requestData.UserId, requestData.TriggerId); err != nil {
		h.HandleError(w, c.logger, errors.New("reminderButtonUpdate failed to open update status dialog"))
		return
	}

	ReturnJSON(w, nil, http.StatusOK)
}

// reminderReset handles the POST /runs/{id}/reminder endpoint, called when a
// user clicks on the reminder custom_update_status time selector
func (h *PlaybookRunHandler) reminderReset(c *Context, w http.ResponseWriter, r *http.Request) {
	playbookRunID := mux.Vars(r)["id"]
	userID := r.Header.Get("Mattermost-User-ID")
	var payload struct {
		NewReminderSeconds int `json:"new_reminder_seconds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	if payload.NewReminderSeconds <= 0 {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "new_reminder_seconds must be > 0", errors.New("new_reminder_seconds was <= 0"))
		return
	}

	storedPlaybookRun, err := h.playbookRunService.GetPlaybookRun(playbookRunID)
	if err != nil {
		err = errors.Wrapf(err, "reminderReset: no playbook run for path's playbookRunID: %s", playbookRunID)
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "no playbook run for path's playbookRunID", err)
		return
	}

	if !h.PermissionsCheck(w, c.logger, h.permissions.RunManageProperties(userID, storedPlaybookRun.ID)) {
		return
	}

	if err = h.playbookRunService.ResetReminder(playbookRunID, time.Duration(payload.NewReminderSeconds)*time.Second); err != nil {
		err = errors.Wrapf(err, "reminderReset: error setting new reminder for playbookRunID %s", playbookRunID)
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "error removing reminder post", err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *PlaybookRunHandler) noRetrospectiveButton(c *Context, w http.ResponseWriter, r *http.Request) {
	playbookRunID := mux.Vars(r)["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	playbookRunToCancelRetro, err := h.playbookRunService.GetPlaybookRun(playbookRunID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	if !h.PermissionsCheck(w, c.logger, h.permissions.RunManageProperties(userID, playbookRunToCancelRetro.ID)) {
		return
	}

	if err := h.playbookRunService.CancelRetrospective(playbookRunToCancelRetro.ID, userID); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusInternalServerError, "unable to cancel retrospective", err)
		return
	}

	ReturnJSON(w, nil, http.StatusOK)
}

// addManualTimelineEvent handles the POST /runs/{id}/timeline endpoint.
// User has been authenticated to edit the playbook run.
func (h *PlaybookRunHandler) addManualTimelineEvent(c *Context, w http.ResponseWriter, r *http.Request) {
	if !h.licenseChecker.TimelineAllowed() {
		h.HandleErrorWithCode(w, c.logger, http.StatusForbidden, "timeline feature is not covered by current server license", nil)
		return
	}

	playbookRunID := mux.Vars(r)["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	var params struct {
		EventAt int64  `json:"event_at"`
		Summary string `json:"summary"`
		Details string `json:"details"`
	}
	if err := json.NewDecoder(r.Body).Decode(&params); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "unable to decode timeline event", err)
		return
	}

	event, err := h.playbookRunService.AddManualTimelineEvent(playbookRunID, userID, params.EventAt, params.Summary, params.Details)
	if errors.Is(err, app.ErrMalformedPlaybookRun) {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, err.Error(), err)
		return
	}
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	ReturnJSON(w, event, http.StatusCreated)
}

// verifyTimeline handles the GET /runs/{id}/timeline/verify endpoint.
func (h *PlaybookRunHandler) verifyTimeline(c *Context, w http.ResponseWriter, r *http.Request) {
	playbookRunID := mux.Vars(r)["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	if !h.PermissionsCheck(w, c.logger, h.permissions.RunView(userID, playbookRunID)) {
		return
	}

	result, err := h.playbookRunService.VerifyTimeline(playbookRunID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	ReturnJSON(w, result, http.StatusOK)
}

// removeTimelineEvent handles the DELETE /runs/{id}/timeline/{eventID} endpoint.
// User has been authenticated to edit the playbook run.
func (h *PlaybookRunHandler) removeTimelineEvent(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	id := vars["id"]
	userID := r.Header.Get("Mattermost-User-ID")
	eventID := vars["eventID"]

	if err := h.playbookRunService.RemoveTimelineEvent(id, userID, eventID); err != nil {
		if errors.Is(err, app.ErrPhaseEventNotDeletable) {
			h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, err.Error(), err)
			return
		}
		h.HandleError(w, c.logger, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *PlaybookRunHandler) getChecklistAutocompleteItem(c *Context, w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	channelID := query.Get("channel_id")
	userID := r.Header.Get("Mattermost-User-ID")

	// Require channel_id to prevent unauthorized access to runs from other channels
	if channelID == "" {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "channel_id is required", nil)
		return
	}

	// Verify user has access to the channel
	// Return 404 instead of 403 to avoid leaking information about private channel existence
	if !h.pluginAPI.User.HasPermissionToChannel(userID, channelID, model.PermissionReadChannel) {
		h.HandleErrorWithCode(w, c.logger, http.StatusNotFound, "Not found", nil)
		return
	}

	playbookRuns, err := h.playbookRunService.GetPlaybookRunsForChannelByUser(channelID, userID)
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusInternalServerError,
			fmt.Sprintf("unable to retrieve runs for channel id %s", channelID), err)
		return
	}
	if len(playbookRuns) == 0 {
		h.HandleErrorWithCode(w, c.logger, http.StatusNotFound, "Not found",
			errors.Errorf("playbook run for channel id %s not found", channelID))
		return
	}

	data, err := h.playbookRunService.GetChecklistItemAutocomplete(playbookRuns)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	ReturnJSON(w, data, http.StatusOK)
}

func (h *PlaybookRunHandler) getChecklistAutocomplete(c *Context, w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	channelID := query.Get("channel_id")
	userID := r.Header.Get("Mattermost-User-ID")

	// Require channel_id to prevent unauthorized access to runs from other channels
	if channelID == "" {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "channel_id is required", nil)
		return
	}

	// Verify user has access to the channel
	// Return 404 instead of 403 to avoid leaking information about private channel existence
	if !h.pluginAPI.User.HasPermissionToChannel(userID, channelID, model.PermissionReadChannel) {
		h.HandleErrorWithCode(w, c.logger, http.StatusNotFound, "Not found", nil)
		return
	}

	playbookRuns, err := h.playbookRunService.GetPlaybookRunsForChannelByUser(channelID, userID)
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusInternalServerError,
			fmt.Sprintf("unable to retrieve runs for channel id %s", channelID), err)
		return
	}
	if len(playbookRuns) == 0 {
		h.HandleErrorWithCode(w, c.logger, http.StatusNotFound, "Not found",
			errors.Errorf("playbook run for channel id %s not found", channelID))
		return
	}

	data, err := h.playbookRunService.GetChecklistAutocomplete(playbookRuns)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	ReturnJSON(w, data, http.StatusOK)
}

func (h *PlaybookRunHandler) getChannelRunsAutocomplete(c *Context, w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	channelID := query.Get("channel_id")
	userID := r.Header.Get("Mattermost-User-ID")

	// Require channel_id to prevent unauthorized access to runs from other channels
	if channelID == "" {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "channel_id is required", nil)
		return
	}

	// Verify user has access to the channel
	// Return 404 instead of 403 to avoid leaking information about private channel existence
	if !h.pluginAPI.User.HasPermissionToChannel(userID, channelID, model.PermissionReadChannel) {
		h.HandleErrorWithCode(w, c.logger, http.StatusNotFound, "Not found", nil)
		return
	}

	playbookRuns, err := h.playbookRunService.GetPlaybookRunsForChannelByUser(channelID, userID)
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusInternalServerError,
			fmt.Sprintf("unable to retrieve runs for channel id %s", channelID), err)
		return
	}
	if len(playbookRuns) == 0 {
		h.HandleErrorWithCode(w, c.logger, http.StatusNotFound, "Not found",
			errors.Errorf("playbook run for channel id %s not found", channelID))
		return
	}

	data, err := h.playbookRunService.GetRunsAutocomplete(playbookRuns)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	ReturnJSON(w, data, http.StatusOK)
}

func (h *PlaybookRunHandler) getPlaybookRunsForChannelByUser(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	channelID := vars["channel_id"]
	userID := r.Header.Get("Mattermost-User-ID")

	if !h.PermissionsCheck(w, c.logger, h.permissions.ChannelView(userID, channelID)) {
		return
	}

	playbookRuns, err := h.playbookRunService.GetPlaybookRunsForChannelByUser(channelID, userID)
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusInternalServerError,
			fmt.Sprintf("unable to retrieve runs for channel id %s", channelID), err)
		return
	}

	ReturnJSON(w, playbookRuns, http.StatusOK)
}

func (h *PlaybookRunHandler) itemSetState(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	id := vars["id"]
	checklistNum, err := strconv.Atoi(vars["checklist"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse checklist", err)
		return
	}
	itemNum, err := strconv.Atoi(vars["item"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse item", err)
		return
	}
	userID := r.Header.Get("Mattermost-User-ID")

	var params struct {
		NewState          string            `json:"new_state"`
		RequirementValues map[string]string `json:"requirement_values"`
		BlockedReason     string            `json:"blocked_reason"`
		BlockedByUserIDs  []string          `json:"blocked_by_user_ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&params); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to unmarshal", err)
		return
	}

	if !app.IsValidChecklistItemState(params.NewState) {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "bad parameter new state", nil)
		return
	}

	var opts []app.ModifyCheckedStateOptions
	if params.RequirementValues != nil || params.BlockedReason != "" || len(params.BlockedByUserIDs) > 0 {
		opts = append(opts, app.ModifyCheckedStateOptions{
			RequirementValues: params.RequirementValues,
			BlockedReason:     params.BlockedReason,
			BlockedByUserIDs:  params.BlockedByUserIDs,
		})
	}

	if err := h.playbookRunService.ModifyCheckedState(id, userID, params.NewState, checklistNum, itemNum, opts...); err != nil {
		if errors.Is(err, app.ErrAssigneeOnlyComplete) {
			h.HandleErrorWithCode(w, c.logger, http.StatusForbidden, "only the assignee can complete this task", err)
			return
		}
		if errors.Is(err, app.ErrMalformedPlaybookRun) {
			h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "unable to modify checklist item state", err)
			return
		}
		h.handleTaskWriteError(c, w, err)
		return
	}

	ReturnJSON(w, map[string]any{}, http.StatusOK)
}

func (h *PlaybookRunHandler) itemSetAssignee(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	id := vars["id"]
	checklistNum, err := strconv.Atoi(vars["checklist"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse checklist", err)
		return
	}
	itemNum, err := strconv.Atoi(vars["item"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse item", err)
		return
	}
	userID := r.Header.Get("Mattermost-User-ID")

	var params struct {
		AssigneeID              string `json:"assignee_id"`
		AssigneeType            string `json:"assignee_type"`
		AssigneePropertyFieldID string `json:"assignee_property_field_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&params); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to unmarshal", err)
		return
	}

	params.AssigneeID = strings.TrimSpace(params.AssigneeID)
	params.AssigneeType = strings.TrimSpace(params.AssigneeType)
	params.AssigneePropertyFieldID = strings.TrimSpace(params.AssigneePropertyFieldID)

	// At most one of the three assignment modes may be set in a single request.
	modes := 0
	if params.AssigneeID != "" {
		modes++
	}
	if params.AssigneeType != "" {
		modes++
	}
	if params.AssigneePropertyFieldID != "" {
		modes++
	}
	if modes > 1 {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "assignee_id, assignee_type, and assignee_property_field_id are mutually exclusive", errors.New("multiple assignee fields set"))
		return
	}

	switch {
	case params.AssigneePropertyFieldID != "":
		if !model.IsValidId(params.AssigneePropertyFieldID) {
			h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "invalid assignee_property_field_id", errors.New("invalid id format"))
			return
		}
		if err := h.playbookRunService.SetPropertyUserAssignee(id, userID, checklistNum, itemNum, params.AssigneePropertyFieldID); err != nil {
			if errors.Is(err, app.ErrAssigneeOnlyChangeAssignee) {
				h.HandleErrorWithCode(w, c.logger, http.StatusForbidden, "only the assignee or run owner can change the assignee of this task", err)
			} else if errors.Is(err, app.ErrMalformedPlaybookRun) || errors.Is(err, app.ErrPropertyFieldNotOnRun) {
				h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, err.Error(), err)
			} else {
				h.HandleError(w, c.logger, err)
			}
			return
		}
	case params.AssigneeType != "":
		if err := h.playbookRunService.SetRoleAssignee(id, userID, params.AssigneeType, checklistNum, itemNum); err != nil {
			if errors.Is(err, app.ErrAssigneeOnlyChangeAssignee) {
				h.HandleErrorWithCode(w, c.logger, http.StatusForbidden, "only the assignee or run owner can change the assignee of this task", err)
			} else if errors.Is(err, app.ErrMalformedPlaybookRun) {
				h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, err.Error(), err)
			} else {
				h.HandleError(w, c.logger, err)
			}
			return
		}
	default:
		// Empty body / empty assignee_id keeps the existing "clear assignee" semantics.
		if err := h.playbookRunService.SetAssignee(id, userID, params.AssigneeID, checklistNum, itemNum); err != nil {
			if errors.Is(err, app.ErrAssigneeOnlyChangeAssignee) {
				h.HandleErrorWithCode(w, c.logger, http.StatusForbidden, "only the assignee or run owner can change the assignee of this task", err)
			} else {
				h.HandleError(w, c.logger, err)
			}
			return
		}
	}

	ReturnJSON(w, map[string]any{}, http.StatusOK)
}

func (h *PlaybookRunHandler) itemSetAssigneeOnlyComplete(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	id := vars["id"]
	checklistNum, err := strconv.Atoi(vars["checklist"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse checklist", err)
		return
	}
	itemNum, err := strconv.Atoi(vars["item"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse item", err)
		return
	}
	userID := r.Header.Get("Mattermost-User-ID")

	var params struct {
		AssigneeOnlyComplete bool `json:"assignee_only_complete"`
	}
	if err := json.NewDecoder(r.Body).Decode(&params); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to unmarshal", err)
		return
	}

	if err := h.playbookRunService.SetAssigneeOnlyComplete(id, userID, checklistNum, itemNum, params.AssigneeOnlyComplete); err != nil {
		if errors.Is(err, app.ErrAssigneeOnlyChangeAssignee) {
			h.HandleErrorWithCode(w, c.logger, http.StatusForbidden, "only the assignee or run owner can change the assignee of this task", err)
			return
		}
		if errors.Is(err, app.ErrAssigneeRequiredForLock) {
			h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "assign someone before locking this task", err)
			return
		}
		h.HandleError(w, c.logger, err)
		return
	}

	ReturnJSON(w, map[string]interface{}{}, http.StatusOK)
}

func (h *PlaybookRunHandler) itemSetDueDate(c *Context, w http.ResponseWriter, r *http.Request) {
	if !h.licenseChecker.ChecklistItemDueDateAllowed() {
		h.HandleErrorWithCode(w, c.logger, http.StatusForbidden, "checklist item due date feature is not covered by current server license", nil)
		return
	}

	vars := mux.Vars(r)
	id := vars["id"]
	checklistNum, err := strconv.Atoi(vars["checklist"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse checklist", err)
		return
	}
	itemNum, err := strconv.Atoi(vars["item"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse item", err)
		return
	}
	userID := r.Header.Get("Mattermost-User-ID")

	var params struct {
		DueDate int64 `json:"due_date"`
	}
	if err := json.NewDecoder(r.Body).Decode(&params); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to unmarshal", err)
		return
	}

	if err := h.playbookRunService.SetDueDate(id, userID, params.DueDate, checklistNum, itemNum); err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	ReturnJSON(w, map[string]any{}, http.StatusOK)
}

func wroteSlashCommandVariableError(h *PlaybookRunHandler, c *Context, w http.ResponseWriter, err error) bool {
	if errors.Is(err, app.ErrSlashCommandVariable) {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, err.Error(), err)
		return true
	}
	return false
}

func wroteChecklistItemTitleError(h *PlaybookRunHandler, c *Context, w http.ResponseWriter, err error) bool {
	if errors.Is(err, app.ErrChecklistItemTitleTooLong) {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, err.Error(), err)
		return true
	}
	return false
}

func (h *PlaybookRunHandler) itemSetCommand(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	id := vars["id"]
	checklistNum, err := strconv.Atoi(vars["checklist"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse checklist", err)
		return
	}
	itemNum, err := strconv.Atoi(vars["item"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse item", err)
		return
	}
	userID := r.Header.Get("Mattermost-User-ID")

	var params struct {
		Command string `json:"command"`
	}
	if err := json.NewDecoder(r.Body).Decode(&params); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to unmarshal", err)
		return
	}

	if err := h.playbookRunService.SetCommandToChecklistItem(id, userID, checklistNum, itemNum, params.Command); err != nil {
		if wroteSlashCommandVariableError(h, c, w, err) {
			return
		}
		h.HandleError(w, c.logger, err)
		return
	}

	ReturnJSON(w, map[string]any{}, http.StatusOK)
}

// itemSetTaskActions handles PUT /runs/{id}/checklists/{checklist}/item/{item}/task_actions
// (mirrors GraphQL updateRunTaskActions). RunManageProperties + active-run checks come from middleware.
func (h *PlaybookRunHandler) itemSetTaskActions(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	id := vars["id"]
	checklistNum, err := strconv.Atoi(vars["checklist"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse checklist", err)
		return
	}
	if checklistNum < 0 {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "invalid checklist number", errors.New("invalid checklist number"))
		return
	}
	itemNum, err := strconv.Atoi(vars["item"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse item", err)
		return
	}
	if itemNum < 0 {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "invalid item number", errors.New("invalid item number"))
		return
	}
	userID := r.Header.Get("Mattermost-User-ID")

	var params struct {
		TaskActions *[]app.TaskAction `json:"task_actions"`
	}
	if err := json.NewDecoder(r.Body).Decode(&params); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to unmarshal", err)
		return
	}
	if params.TaskActions == nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "missing task_actions", nil)
		return
	}

	if err := validateTaskActions(*params.TaskActions); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "invalid task actions", err)
		return
	}

	if err := h.playbookRunService.SetTaskActionsToChecklistItem(id, userID, checklistNum, itemNum, *params.TaskActions); err != nil {
		if errors.Is(err, app.ErrMalformedPlaybookRun) {
			h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "invalid task actions", err)
			return
		}
		h.HandleError(w, c.logger, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *PlaybookRunHandler) itemSetAIPrompt(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	checklistNum, err := strconv.Atoi(vars["checklist"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse checklist", err)
		return
	}
	itemNum, err := strconv.Atoi(vars["item"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse item", err)
		return
	}
	userID := r.Header.Get("Mattermost-User-ID")

	var params struct {
		AIPrompt string `json:"ai_prompt"`
	}
	if err = json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&params); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to unmarshal", err)
		return
	}

	if err = h.playbookRunService.SetAIPromptToChecklistItem(vars["id"], userID, checklistNum, itemNum, params.AIPrompt); err != nil {
		handleAIPromptError(h.ErrorHandler, c.logger, w, err)
		return
	}

	ReturnJSON(w, map[string]any{}, http.StatusOK)
}

// itemGetAIPrompt returns the item's AI prompt with the run's values filled in.
func (h *PlaybookRunHandler) itemGetAIPrompt(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	userID := r.Header.Get("Mattermost-User-ID")
	if !h.PermissionsCheck(w, c.logger, h.permissions.RunView(userID, vars["id"])) {
		return
	}
	checklistNum, err := strconv.Atoi(vars["checklist"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse checklist", err)
		return
	}
	itemNum, err := strconv.Atoi(vars["item"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse item", err)
		return
	}

	prompt, err := h.playbookRunService.ResolveChecklistItemAIPrompt(vars["id"], checklistNum, itemNum)
	if err != nil {
		handleAIPromptError(h.ErrorHandler, c.logger, w, err)
		return
	}

	ReturnJSON(w, map[string]string{"prompt": prompt}, http.StatusOK)
}

func (h *PlaybookRunHandler) itemRun(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	playbookRunID := vars["id"]
	checklistNum, err := strconv.Atoi(vars["checklist"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse checklist", err)
		return
	}
	itemNum, err := strconv.Atoi(vars["item"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse item", err)
		return
	}
	userID := r.Header.Get("Mattermost-User-ID")

	// Check the body is empty
	if _, err := r.Body.Read(make([]byte, 1)); err != io.EOF {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "request body must be empty", nil)
		return
	}

	result, err := h.playbookRunService.RunChecklistItemSlashCommand(playbookRunID, userID, checklistNum, itemNum)
	if err != nil {
		if errors.Is(err, app.ErrNoPermissions) {
			h.HandleErrorWithCode(w, c.logger, http.StatusForbidden, "Not authorized", err)
		} else if wroteSlashCommandVariableError(h, c, w, err) {
			return
		} else {
			h.HandleError(w, c.logger, err)
		}
		return
	}

	ReturnJSON(w, map[string]any{"trigger_id": result.TriggerID, "command": result.Command}, http.StatusOK)
}

func (h *PlaybookRunHandler) itemDuplicate(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	playbookRunID := vars["id"]
	checklistNum, err := strconv.Atoi(vars["checklist"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse checklist", err)
		return
	}
	itemNum, err := strconv.Atoi(vars["item"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse item", err)
		return
	}
	userID := r.Header.Get("Mattermost-User-ID")

	// Check the body is empty
	if _, err := r.Body.Read(make([]byte, 1)); err != io.EOF {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "request body must be empty", nil)
		return
	}

	if err := h.playbookRunService.DuplicateChecklistItem(playbookRunID, userID, checklistNum, itemNum); err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	w.WriteHeader(http.StatusCreated)
}

func (h *PlaybookRunHandler) addChecklist(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	id := vars["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	var checklist app.Checklist
	if err := json.NewDecoder(r.Body).Decode(&checklist); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to decode Checklist", err)
		return
	}

	checklist.Title = strings.TrimSpace(checklist.Title)
	if checklist.Title == "" {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "bad parameter: checklist title",
			errors.New("checklist title must not be blank"))
		return
	}

	if err := h.playbookRunService.AddChecklist(id, userID, checklist); err != nil {
		if wroteChecklistItemTitleError(h, c, w, err) {
			return
		}
		if errors.Is(err, app.ErrMalformedPlaybookRun) {
			h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "invalid checklist", err)
			return
		}
		if wroteSlashCommandVariableError(h, c, w, err) {
			return
		}
		h.HandleError(w, c.logger, err)
		return
	}

	w.WriteHeader(http.StatusCreated)
}

func (h *PlaybookRunHandler) removeChecklist(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	id := vars["id"]
	checklistNum, err := strconv.Atoi(vars["checklist"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse checklist", err)
		return
	}
	userID := r.Header.Get("Mattermost-User-ID")

	if err := h.playbookRunService.RemoveChecklist(id, userID, checklistNum); err != nil {
		if errors.Is(err, app.ErrPhasePinned) {
			h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, err.Error(), err)
			return
		}
		h.HandleError(w, c.logger, err)
		return
	}

	w.WriteHeader(http.StatusCreated)
}

func (h *PlaybookRunHandler) duplicateChecklist(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	playbookRunID := vars["id"]
	checklistNum, err := strconv.Atoi(vars["checklist"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse checklist", err)
		return
	}
	userID := r.Header.Get("Mattermost-User-ID")

	if err := h.playbookRunService.DuplicateChecklist(playbookRunID, userID, checklistNum); err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	w.WriteHeader(http.StatusCreated)
}

func (h *PlaybookRunHandler) addChecklistItem(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	id := vars["id"]
	checklistNum, err := strconv.Atoi(vars["checklist"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse checklist", err)
		return
	}
	userID := r.Header.Get("Mattermost-User-ID")

	var checklistItem app.ChecklistItem
	if err := json.NewDecoder(r.Body).Decode(&checklistItem); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to decode ChecklistItem", err)
		return
	}

	checklistItem.Title = strings.TrimSpace(checklistItem.Title)
	if checklistItem.Title == "" {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "bad parameter: checklist item title",
			errors.New("checklist item title must not be blank"))
		return
	}

	if err := h.playbookRunService.AddChecklistItem(id, userID, checklistNum, checklistItem); err != nil {
		if wroteChecklistItemTitleError(h, c, w, err) {
			return
		}
		if errors.Is(err, app.ErrMalformedPlaybookRun) {
			h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "invalid checklist item", err)
			return
		}
		if wroteSlashCommandVariableError(h, c, w, err) {
			return
		}
		h.HandleError(w, c.logger, err)
		return
	}

	w.WriteHeader(http.StatusCreated)
}

// addChecklistItemDialog handles the interactive dialog submission when a user clicks add new task
func (h *PlaybookRunHandler) addChecklistItemDialog(c *Context, w http.ResponseWriter, r *http.Request) {
	userID := r.Header.Get("Mattermost-User-ID")
	vars := mux.Vars(r)
	playbookRunID := vars["id"]
	checklistNum, err := strconv.Atoi(vars["checklist"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse checklist", err)
		return
	}

	var request *model.SubmitDialogRequest
	err = json.NewDecoder(r.Body).Decode(&request)
	if err != nil || request == nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to decode SubmitDialogRequest", err)
		return
	}

	if userID != request.UserId {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "interactive dialog's userID must be the same as the requester's userID", nil)
		return
	}

	var name, description string
	if rawName, ok := request.Submission[app.DialogFieldItemNameKey].(string); ok {
		name = rawName
	}
	if rawDescription, ok := request.Submission[app.DialogFieldItemDescriptionKey].(string); ok {
		description = rawDescription
	}

	checklistItem := app.ChecklistItem{
		Title:       name,
		Description: description,
	}

	checklistItem.Title = strings.TrimSpace(checklistItem.Title)
	if checklistItem.Title == "" {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "bad parameter: checklist item title",
			errors.New("checklist item title must not be blank"))
		return
	}

	if err := h.playbookRunService.AddChecklistItem(playbookRunID, userID, checklistNum, checklistItem); err != nil {
		if wroteChecklistItemTitleError(h, c, w, err) {
			return
		}
		if errors.Is(err, app.ErrMalformedPlaybookRun) {
			h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "invalid checklist item", err)
			return
		}
		if wroteSlashCommandVariableError(h, c, w, err) {
			return
		}
		h.HandleError(w, c.logger, err)
		return
	}

	w.WriteHeader(http.StatusOK)

}

// fillRequirementsDialog handles interactive dialog submission for filling task requirements
// from slash commands and marking the checklist item complete.
func (h *PlaybookRunHandler) fillRequirementsDialog(c *Context, w http.ResponseWriter, r *http.Request) {
	userID := r.Header.Get("Mattermost-User-ID")
	vars := mux.Vars(r)
	playbookRunID := vars["id"]
	checklistNum, err := strconv.Atoi(vars["checklist"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse checklist", err)
		return
	}
	itemNum, err := strconv.Atoi(vars["item"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse item", err)
		return
	}

	var request *model.SubmitDialogRequest
	err = json.NewDecoder(r.Body).Decode(&request)
	if err != nil || request == nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to decode SubmitDialogRequest", err)
		return
	}

	if userID != request.UserId {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "interactive dialog's userID must be the same as the requester's userID", nil)
		return
	}

	playbookRun, err := h.playbookRunService.GetPlaybookRun(playbookRunID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}
	if !app.IsValidChecklistItemIndex(playbookRun.Checklists, checklistNum, itemNum) {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "invalid checklist item indices", nil)
		return
	}

	requirementValues := make(map[string]string, len(playbookRun.Checklists[checklistNum].Items[itemNum].Requirements))
	for _, req := range playbookRun.Checklists[checklistNum].Items[itemNum].Requirements {
		if raw, ok := request.Submission[req.ID].(string); ok {
			requirementValues[req.ID] = strings.TrimSpace(raw)
		}
	}

	if err := h.playbookRunService.ModifyCheckedState(
		playbookRunID,
		userID,
		app.ChecklistItemStateClosed,
		checklistNum,
		itemNum,
		app.ModifyCheckedStateOptions{RequirementValues: requirementValues},
	); err != nil {
		if errors.Is(err, app.ErrMalformedPlaybookRun) {
			h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "unable to complete task requirements", err)
			return
		}
		h.handleTaskWriteError(c, w, err)
		return
	}

	w.WriteHeader(http.StatusOK)
}

func (h *PlaybookRunHandler) itemDelete(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	id := vars["id"]
	checklistNum, err := strconv.Atoi(vars["checklist"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse checklist", err)
		return
	}
	itemNum, err := strconv.Atoi(vars["item"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse item", err)
		return
	}
	userID := r.Header.Get("Mattermost-User-ID")

	if err := h.playbookRunService.RemoveChecklistItem(id, userID, checklistNum, itemNum); err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *PlaybookRunHandler) checklistSkip(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	id := vars["id"]
	checklistNum, err := strconv.Atoi(vars["checklist"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse checklist", err)
		return
	}
	userID := r.Header.Get("Mattermost-User-ID")

	if err := h.playbookRunService.SkipChecklist(id, userID, checklistNum); err != nil {
		if errors.Is(err, app.ErrMalformedPlaybookRun) {
			h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "unable to skip", err)
			return
		}
		h.handleTaskWriteError(c, w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *PlaybookRunHandler) checklistRestore(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	id := vars["id"]
	checklistNum, err := strconv.Atoi(vars["checklist"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse checklist", err)
		return
	}
	userID := r.Header.Get("Mattermost-User-ID")

	if err := h.playbookRunService.RestoreChecklist(id, userID, checklistNum); err != nil {
		h.handleTaskWriteError(c, w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *PlaybookRunHandler) itemSkip(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	id := vars["id"]
	checklistNum, err := strconv.Atoi(vars["checklist"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse checklist", err)
		return
	}
	itemNum, err := strconv.Atoi(vars["item"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse item", err)
		return
	}
	userID := r.Header.Get("Mattermost-User-ID")

	if err := h.playbookRunService.SkipChecklistItem(id, userID, checklistNum, itemNum); err != nil {
		if errors.Is(err, app.ErrMalformedPlaybookRun) {
			h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "unable to skip", err)
			return
		}
		h.handleTaskWriteError(c, w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *PlaybookRunHandler) itemRestore(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	id := vars["id"]
	checklistNum, err := strconv.Atoi(vars["checklist"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse checklist", err)
		return
	}
	itemNum, err := strconv.Atoi(vars["item"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse item", err)
		return
	}
	userID := r.Header.Get("Mattermost-User-ID")

	if err := h.playbookRunService.RestoreChecklistItem(id, userID, checklistNum, itemNum); err != nil {
		h.handleTaskWriteError(c, w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *PlaybookRunHandler) itemEdit(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	id := vars["id"]
	checklistNum, err := strconv.Atoi(vars["checklist"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse checklist", err)
		return
	}
	itemNum, err := strconv.Atoi(vars["item"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse item", err)
		return
	}
	userID := r.Header.Get("Mattermost-User-ID")

	var params struct {
		Title       string `json:"title"`
		Command     string `json:"command"`
		Description string `json:"description"`
	}
	if err := json.NewDecoder(r.Body).Decode(&params); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to unmarshal edit params state", err)
		return
	}

	if err := h.playbookRunService.EditChecklistItem(id, userID, checklistNum, itemNum, params.Title, params.Command, params.Description); err != nil {
		if wroteChecklistItemTitleError(h, c, w, err) {
			return
		}
		if wroteSlashCommandVariableError(h, c, w, err) {
			return
		}
		h.HandleError(w, c.logger, err)
		return
	}

	w.WriteHeader(http.StatusOK)
}

func (h *PlaybookRunHandler) renameChecklist(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	id := vars["id"]
	checklistNum, err := strconv.Atoi(vars["checklist"])
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to parse checklist", err)
		return
	}
	userID := r.Header.Get("Mattermost-User-ID")

	var modificationParams struct {
		NewTitle string `json:"title"`
	}
	if err := json.NewDecoder(r.Body).Decode(&modificationParams); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to unmarshal new title", err)
		return
	}

	if modificationParams.NewTitle == "" {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "bad parameter: checklist title",
			errors.New("checklist title must not be blank"))
		return
	}

	if err := h.playbookRunService.RenameChecklist(id, userID, checklistNum, modificationParams.NewTitle); err != nil {
		if errors.Is(err, app.ErrPlaybookRunNotActive) {
			h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, err.Error(), err)
			return
		}
		h.HandleError(w, c.logger, err)
		return
	}

	w.WriteHeader(http.StatusOK)
}

func (h *PlaybookRunHandler) moveChecklist(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	id := vars["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	var params struct {
		SourceChecklistIdx int `json:"source_checklist_idx"`
		DestChecklistIdx   int `json:"dest_checklist_idx"`
	}
	if err := json.NewDecoder(r.Body).Decode(&params); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to unmarshal edit params", err)
		return
	}

	if err := h.playbookRunService.MoveChecklist(id, userID, params.SourceChecklistIdx, params.DestChecklistIdx); err != nil {
		if errors.Is(err, app.ErrPhasesReorder) {
			h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, err.Error(), err)
			return
		}
		h.HandleError(w, c.logger, err)
		return
	}

	w.WriteHeader(http.StatusOK)
}

func (h *PlaybookRunHandler) moveChecklistItem(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	id := vars["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	var params struct {
		SourceChecklistIdx int `json:"source_checklist_idx"`
		SourceItemIdx      int `json:"source_item_idx"`
		DestChecklistIdx   int `json:"dest_checklist_idx"`
		DestItemIdx        int `json:"dest_item_idx"`
	}
	if err := json.NewDecoder(r.Body).Decode(&params); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "failed to unmarshal edit params", err)
		return
	}

	if err := h.playbookRunService.MoveChecklistItem(id, userID, params.SourceChecklistIdx, params.SourceItemIdx, params.DestChecklistIdx, params.DestItemIdx); err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	w.WriteHeader(http.StatusOK)
}

func (h *PlaybookRunHandler) postPlaybookRunCreatedMessage(playbookRun *app.PlaybookRun, channelID string) error {
	channel, err := h.pluginAPI.Channel.Get(playbookRun.ChannelID)
	if err != nil {
		return err
	}

	post := &model.Post{
		Message: fmt.Sprintf("Playbook run %s started in ~%s", playbookRun.Name, channel.Name),
	}
	h.poster.EphemeralPost(playbookRun.OwnerUserID, channelID, post)

	return nil
}

func (h *PlaybookRunHandler) updateRetrospective(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	playbookRunID := vars["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	var retroUpdate app.RetrospectiveUpdate

	if err := json.NewDecoder(r.Body).Decode(&retroUpdate); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "unable to decode payload", err)
		return
	}

	if err := h.playbookRunService.UpdateRetrospective(playbookRunID, userID, retroUpdate); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusInternalServerError, "unable to update retrospective", err)
		return
	}

	w.WriteHeader(http.StatusOK)
}

func (h *PlaybookRunHandler) publishRetrospective(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	playbookRunID := vars["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	var retroUpdate app.RetrospectiveUpdate

	if err := json.NewDecoder(r.Body).Decode(&retroUpdate); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "unable to decode payload", err)
		return
	}

	if err := h.playbookRunService.PublishRetrospective(playbookRunID, userID, retroUpdate); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusInternalServerError, "unable to publish retrospective", err)
		return
	}

	w.WriteHeader(http.StatusOK)
}

func (h *PlaybookRunHandler) follow(c *Context, w http.ResponseWriter, r *http.Request) {
	playbookRunID := mux.Vars(r)["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	if !h.PermissionsCheck(w, c.logger, h.permissions.RunView(userID, playbookRunID)) {
		return
	}

	if err := h.playbookRunService.Follow(playbookRunID, userID); err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	w.WriteHeader(http.StatusOK)
}

func (h *PlaybookRunHandler) unfollow(c *Context, w http.ResponseWriter, r *http.Request) {
	playbookRunID := mux.Vars(r)["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	if !h.PermissionsCheck(w, c.logger, h.permissions.RunView(userID, playbookRunID)) {
		return
	}

	if err := h.playbookRunService.Unfollow(playbookRunID, userID); err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	w.WriteHeader(http.StatusOK)
}

func (h *PlaybookRunHandler) getFollowers(c *Context, w http.ResponseWriter, r *http.Request) {
	playbookRunID := mux.Vars(r)["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	if !h.PermissionsCheck(w, c.logger, h.permissions.RunView(userID, playbookRunID)) {
		return
	}

	var followers []string
	var err error
	if followers, err = h.playbookRunService.GetFollowers(playbookRunID); err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	ReturnJSON(w, followers, http.StatusOK)
}

// parsePlaybookRunsFilterOptions is only for parsing. Put validation logic in app.validateOptions.
func parsePlaybookRunsFilterOptions(u *url.URL, currentUserID string) (*app.PlaybookRunFilterOptions, error) {
	teamID := u.Query().Get("team_id")

	pageParam := u.Query().Get("page")
	if pageParam == "" {
		pageParam = "0"
	}
	page, err := strconv.Atoi(pageParam)
	if err != nil {
		return nil, errors.Wrapf(err, "bad parameter 'page'")
	}

	perPageParam := u.Query().Get("per_page")
	if perPageParam == "" {
		perPageParam = "0"
	}
	perPage, err := strconv.Atoi(perPageParam)
	if err != nil {
		return nil, errors.Wrapf(err, "bad parameter 'per_page'")
	}

	sort := u.Query().Get("sort")
	direction := u.Query().Get("direction")

	// Parse statuses= query string parameters as an array.
	statuses := u.Query()["statuses"]

	ownerID := u.Query().Get("owner_user_id")
	if ownerID == client.Me {
		ownerID = currentUserID
	}

	searchTerm := u.Query().Get("search_term")

	participantID := u.Query().Get("participant_id")
	if participantID == client.Me {
		participantID = currentUserID
	}

	participantOrFollowerID := u.Query().Get("participant_or_follower_id")
	if participantOrFollowerID == client.Me {
		participantOrFollowerID = currentUserID
	}

	playbookID := u.Query().Get("playbook_id")

	// Get channel_id parameter from URL query
	channelID := u.Query().Get("channel_id")

	activeGTEParam := u.Query().Get("active_gte")
	if activeGTEParam == "" {
		activeGTEParam = "0"
	}
	activeGTE, _ := strconv.ParseInt(activeGTEParam, 10, 64)

	activeLTParam := u.Query().Get("active_lt")
	if activeLTParam == "" {
		activeLTParam = "0"
	}
	activeLT, _ := strconv.ParseInt(activeLTParam, 10, 64)

	startedGTEParam := u.Query().Get("started_gte")
	if startedGTEParam == "" {
		startedGTEParam = "0"
	}
	startedGTE, _ := strconv.ParseInt(startedGTEParam, 10, 64)

	startedLTParam := u.Query().Get("started_lt")
	if startedLTParam == "" {
		startedLTParam = "0"
	}
	startedLT, _ := strconv.ParseInt(startedLTParam, 10, 64)

	// Parse types= query string parameters as an array.
	types := u.Query()["types"]

	// Parse since parameter for timestamp-based activity filtering
	sinceParam := u.Query().Get("since")
	var activitySince int64
	if sinceParam != "" {
		activitySince, err = strconv.ParseInt(sinceParam, 10, 64)
		if err != nil {
			return nil, errors.Wrapf(err, "bad parameter 'since'")
		}
	}

	// Parse omit_ended param - default to false for backward compatibility
	omitEndedParam := u.Query().Get("omit_ended")
	omitEnded := omitEndedParam == "true" // Default to false if not specified or invalid

	includeFavorites := u.Query().Get("include_favorites") == "true"
	skipExtras := u.Query().Get("skip_extras") == "true"
	skipChecklists := u.Query().Get("skip_checklists") == "true"

	options := app.PlaybookRunFilterOptions{
		TeamID:                  teamID,
		Page:                    page,
		PerPage:                 perPage,
		Sort:                    app.SortField(sort),
		Direction:               app.SortDirection(direction),
		Statuses:                statuses,
		OwnerID:                 ownerID,
		SearchTerm:              searchTerm,
		ParticipantID:           participantID,
		ParticipantOrFollowerID: participantOrFollowerID,
		IncludeFavorites:        includeFavorites,
		PlaybookID:              playbookID,
		ChannelID:               channelID,
		ActiveGTE:               activeGTE,
		ActiveLT:                activeLT,
		StartedGTE:              startedGTE,
		StartedLT:               startedLT,
		Types:                   types,
		ActivitySince:           activitySince,
		SkipExtras:              skipExtras,
		SkipChecklists:          skipChecklists,
		OmitEnded:               omitEnded,
	}

	options, err = options.Validate()
	if err != nil {
		return nil, err
	}

	return &options, nil
}

func (h *PlaybookRunHandler) getRunPropertyFields(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	playbookRunID := vars["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	if err := h.permissions.RunView(userID, playbookRunID); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusForbidden, "Not authorized", err)
		return
	}

	// Parse optional updated_since query parameter
	var updatedSince int64 = 0
	if updatedSinceStr := r.URL.Query().Get("updated_since"); updatedSinceStr != "" {
		parsed, err := strconv.ParseInt(updatedSinceStr, 10, 64)
		if err != nil {
			h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "invalid updated_since parameter", err)
			return
		}
		updatedSince = parsed
	}

	propertyFields, err := h.propertyService.GetRunPropertyFieldsSince(playbookRunID, updatedSince)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	ReturnJSON(w, propertyFields, http.StatusOK)
}

func (h *PlaybookRunHandler) getRunPropertyValues(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	playbookRunID := vars["id"]
	userID := r.Header.Get("Mattermost-User-ID")

	if err := h.permissions.RunView(userID, playbookRunID); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusForbidden, "Not authorized", err)
		return
	}

	// Parse optional updated_since query parameter
	var updatedSince int64 = 0
	if updatedSinceStr := r.URL.Query().Get("updated_since"); updatedSinceStr != "" {
		parsed, err := strconv.ParseInt(updatedSinceStr, 10, 64)
		if err != nil {
			h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "invalid updated_since parameter", err)
			return
		}
		updatedSince = parsed
	}

	propertyValues, err := h.propertyService.GetRunPropertyValuesSince(playbookRunID, updatedSince)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	ReturnJSON(w, propertyValues, http.StatusOK)
}

func (h *PlaybookRunHandler) setRunPropertyValue(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	playbookRunID := vars["id"]
	fieldID := vars["fieldID"]
	userID := r.Header.Get("Mattermost-User-ID")

	if err := h.permissions.RunManageProperties(userID, playbookRunID); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusForbidden, "Not authorized", err)
		return
	}

	playbookRun, err := h.playbookRunService.GetPlaybookRun(playbookRunID)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}
	if err := app.EnsureRunIsActive(playbookRun); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "cannot modify a finished run", err)
		return
	}

	var valueRequest struct {
		Value json.RawMessage `json:"value"`
	}
	if err := json.NewDecoder(r.Body).Decode(&valueRequest); err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusBadRequest, "unable to decode payload", err)
		return
	}

	propertyValue, err := h.playbookRunService.SetRunPropertyValue(userID, playbookRunID, fieldID, valueRequest.Value)
	if err != nil {
		h.HandleError(w, c.logger, err)
		return
	}

	ReturnJSON(w, propertyValue, http.StatusOK)
}
