// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
	stripmd "github.com/writeas/go-strip-markdown"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
	"github.com/mattermost/mattermost/server/public/pluginapi"
	"github.com/mattermost/mattermost/server/public/shared/i18n"

	"github.com/mattermost/mattermost-plugin-playbooks/server/bot"
	"github.com/mattermost/mattermost-plugin-playbooks/server/config"
	"github.com/mattermost/mattermost-plugin-playbooks/server/httptools"
	"github.com/mattermost/mattermost-plugin-playbooks/server/metrics"
	"github.com/mattermost/mattermost-plugin-playbooks/server/timeutils"
)

const checklistItemDescriptionCharLimit = 4000
const propertyValueMaxDisplayLength = 50
const MaxRunNameLength = 1024
const maxAuditCommandRunes = 1024

const (
	// PlaybookRunCreatedWSEvent is for playbook run creation.
	PlaybookRunCreatedWSEvent = "playbook_run_created"
	playbookRunUpdatedWSEvent = "playbook_run_updated"

	// playbookRunUpdatedIncrementalWSEvent is for incremental updates
	playbookRunUpdatedIncrementalWSEvent = "playbook_run_updated_incremental"

	noAssigneeName = "No Assignee"

	// runAudiencePerPage is the page size used to walk a run channel's members when
	// resolving websocket recipients.
	runAudiencePerPage = 200

	// maxRunAudienceMembers caps how many channel members a single run event is resolved
	// against, bounding the permission checks a run update costs on very large channels.
	maxRunAudienceMembers = 5000
)

// Actions recorded in a TaskStateModified timeline event's details.
const (
	taskStateActionCheck               = "check"
	taskStateActionUncheck             = "uncheck"
	taskStateActionSkip                = "skip"
	taskStateActionRestore             = "restore"
	taskStateActionRequirementsUpdated = "requirements_updated"
	taskStateActionStart               = "start"
	taskStateActionBlock               = "block"
	taskStateActionUnblock             = "unblock"
)

// taskStatePastTense gives the verb each action reads as in a timeline event summary.
var taskStatePastTense = map[string]string{
	taskStateActionCheck:               "checked off",
	taskStateActionUncheck:             "unchecked",
	taskStateActionSkip:                "skipped",
	taskStateActionRestore:             "restored",
	taskStateActionRequirementsUpdated: "updated requirements for",
	taskStateActionStart:               "started",
	taskStateActionBlock:               "blocked",
	taskStateActionUnblock:             "unblocked",
}

// TaskStateModifiedDetails is the JSON payload of a task_state_modified timeline event. Clients read
// action to label the task-activity chip and item_id to attach it to the right checklist item.
type TaskStateModifiedDetails struct {
	Action           string   `json:"action,omitempty"`
	Task             string   `json:"task,omitempty"`
	ItemID           string   `json:"item_id,omitempty"`
	BlockedReason    string   `json:"blocked_reason,omitempty"`
	BlockedByUserIDs []string `json:"blocked_by_user_ids,omitempty"`
}

// PropertyChangedDetails represents the details of a property change timeline event
type PropertyChangedDetails struct {
	PropertyFieldID   string          `json:"property_field_id"`
	PropertyFieldName string          `json:"property_field_name"`
	OldValue          json.RawMessage `json:"old_value"`
	NewValue          json.RawMessage `json:"new_value"`
	OldValueDisplay   *string         `json:"old_value_display"`
	NewValueDisplay   *string         `json:"new_value_display"`
}

// sendPlaybookRunObjectUpdatedWS sends updates for a playbook run object to all participants.
// If incremental updates are enabled, it compares the previous and current states once
// and sends granular update events with only the changed fields. It also sends more
// specific events for checklist and checklist item changes. If incremental updates are
// disabled, it sends full update events for backward compatibility.
func (s *PlaybookRunServiceImpl) sendPlaybookRunObjectUpdatedWS(playbookRunID string, previousRun, currentRun *PlaybookRun, additionalUserIDs ...string) {
	logger := logrus.WithField("playbook_run_id", playbookRunID)

	// Determine if incremental updates are enabled
	if !s.configService.IsIncrementalUpdatesEnabled() {
		if currentRun != nil {
			currentRun.ComputeTaskProgress()
		}
		// If incremental updates are disabled, fall back to the standard WS update
		sendWSOptions := RunWSOptions{
			AdditionalUserIDs: additionalUserIDs,
			PlaybookRun:       currentRun,
		}
		s.sendPlaybookRunUpdatedWS(playbookRunID, withRunWSOptions(&sendWSOptions))
		return
	}

	// Get the current state only if we don't already have it
	if currentRun == nil {
		var err error
		currentRun, err = s.GetPlaybookRun(playbookRunID)
		if err != nil {
			logger.WithError(err).Error("failed to get current state of playbook run")
			return
		}
	}
	phases := s.reconcilePhases(currentRun)
	currentRun.ComputeTaskProgress()

	if previousRun != nil {
		previousRun.ComputeTaskProgress()
	}

	// Pre-calculate changed fields for incremental updates
	changedFields := DetectChangedFields(previousRun, currentRun)
	if len(changedFields) == 0 {
		// No changes detected, nothing to send
		return
	}

	s.addPhasesToChanges(currentRun, changedFields, phases)

	// Extract checklist deletes from changed fields
	var checklistDeletes []string
	if deletes, ok := changedFields["_checklist_deletes"].([]string); ok {
		checklistDeletes = deletes
		// Remove the internal key from changed fields
		delete(changedFields, "_checklist_deletes")
	}

	// Extract timeline event deletes from changed fields
	var timelineEventDeletes []string
	if deletes, ok := changedFields["_timeline_event_deletes"].([]string); ok {
		timelineEventDeletes = deletes
		// Remove the internal key from changed fields
		delete(changedFields, "_timeline_event_deletes")
	}

	// Extract status post deletes from changed fields
	var statusPostDeletes []string
	if deletes, ok := changedFields["_status_post_deletes"].([]string); ok {
		statusPostDeletes = deletes
		// Remove the internal key from changed fields
		delete(changedFields, "_status_post_deletes")
	}

	// Prepare the update data
	update := PlaybookRunUpdate{
		ID:                   currentRun.ID,
		PlaybookRunUpdatedAt: currentRun.UpdateAt,
		ChangedFields:        changedFields,
		ChecklistDeletes:     checklistDeletes,
		TimelineEventDeletes: timelineEventDeletes,
		StatusPostDeletes:    statusPostDeletes,
	}

	// Send the incremental update
	s.PublishRunEventToViewers(playbookRunUpdatedIncrementalWSEvent, update, currentRun, additionalUserIDs...)
}

// PlaybookRunServiceImpl holds the information needed by the PlaybookRunService's methods to complete their functions.
type PlaybookRunServiceImpl struct {
	pluginAPI        *pluginapi.Client
	httpClient       *http.Client
	configService    config.Service
	store            PlaybookRunStore
	poster           bot.Poster
	scheduler        JobOnceScheduler
	api              plugin.API
	playbookService  PlaybookService
	actionService    ChannelActionService
	permissions      *PermissionsService
	licenseChecker   LicenseChecker
	metricsService   *metrics.Metrics
	propertyService  PropertyService
	conditionService ConditionService
}

var allNonSpaceNonWordRegex = regexp.MustCompile(`[^\w\s]`)

// DialogFieldPlaybookIDKey is the key for the playbook ID field used in OpenCreatePlaybookRunDialog.
const DialogFieldPlaybookIDKey = "playbookID"

// DialogFieldNameKey is the key for the playbook run name field used in OpenCreatePlaybookRunDialog.
const DialogFieldNameKey = "playbookRunName"

// DialogFieldDescriptionKey is the key for the description textarea field used in UpdatePlaybookRunDialog
const DialogFieldDescriptionKey = "description"

// DialogFieldMessageKey is the key for the message textarea field used in UpdatePlaybookRunDialog
const DialogFieldMessageKey = "message"

// DialogFieldReminderInSecondsKey is the key for the reminder select field used in UpdatePlaybookRunDialog
const DialogFieldReminderInSecondsKey = "reminder"

// DialogFieldFinishRun is the key for the "Finish run" bool field used in UpdatePlaybookRunDialog
const DialogFieldFinishRun = "finish_run"

// DialogFieldPlaybookRunKey is the key for the playbook run chosen in AddToTimelineDialog
const DialogFieldPlaybookRunKey = "playbook_run"

// DialogFieldSummary is the key for the summary in AddToTimelineDialog
const DialogFieldSummary = "summary"

// DialogFieldItemName is the key for the playbook run name in AddChecklistItemDialog
const DialogFieldItemNameKey = "name"

// DialogFieldDescriptionKey is the key for the description in AddChecklistItemDialog
const DialogFieldItemDescriptionKey = "description"

// DialogFieldCommandKey is the key for the command in AddChecklistItemDialog
const DialogFieldItemCommandKey = "command"

// NewPlaybookRunService creates a new PlaybookRunServiceImpl.
func NewPlaybookRunService(
	pluginAPI *pluginapi.Client,
	store PlaybookRunStore,
	poster bot.Poster,
	configService config.Service,
	scheduler JobOnceScheduler,
	api plugin.API,
	playbookService PlaybookService,
	channelActionService ChannelActionService,
	licenseChecker LicenseChecker,
	metricsService *metrics.Metrics,
	propertyService PropertyService,
	conditionService ConditionService,
) *PlaybookRunServiceImpl {
	service := &PlaybookRunServiceImpl{
		pluginAPI:        pluginAPI,
		store:            store,
		poster:           poster,
		configService:    configService,
		scheduler:        scheduler,
		httpClient:       httptools.MakeClient(pluginAPI),
		api:              api,
		playbookService:  playbookService,
		actionService:    channelActionService,
		licenseChecker:   licenseChecker,
		metricsService:   metricsService,
		propertyService:  propertyService,
		conditionService: conditionService,
	}

	service.permissions = NewPermissionsService(service.playbookService, service, service.pluginAPI, service.configService, service.licenseChecker)

	return service
}

// GetPlaybookRunsSummaries returns the ID, name, channel and team of the runs matching the options.
func (s *PlaybookRunServiceImpl) GetPlaybookRunsSummaries(requesterInfo RequesterInfo, options PlaybookRunFilterOptions) ([]PlaybookRunSummary, error) {
	return s.store.GetPlaybookRunsSummaries(requesterInfo, options)
}

// GetPlaybookRuns returns filtered playbook runs and the total count before paging.
func (s *PlaybookRunServiceImpl) GetPlaybookRuns(requesterInfo RequesterInfo, options PlaybookRunFilterOptions) (*GetPlaybookRunsResults, error) {
	results, err := s.store.GetPlaybookRuns(requesterInfo, options)
	if err != nil {
		return nil, err
	}

	runIDs := make([]string, len(results.Items))
	for i, run := range results.Items {
		runIDs[i] = run.ID
	}

	// Default to empty maps
	fieldsMap := make(map[string][]PropertyField)
	valuesMap := make(map[string][]PropertyValue)

	if s.licenseChecker.PlaybookAttributesAllowed() {
		var err error
		fieldsMap, err = s.propertyService.GetRunsPropertyFields(runIDs)
		if err != nil {
			return nil, errors.Wrap(err, "failed to get property fields for runs")
		}

		valuesMap, err = s.propertyService.GetRunsPropertyValues(runIDs)
		if err != nil {
			return nil, errors.Wrap(err, "failed to get property values for runs")
		}
	}

	for i := range results.Items {
		runID := results.Items[i].ID
		if fields, exists := fieldsMap[runID]; exists {
			results.Items[i].PropertyFields = fields
		}
		if values, exists := valuesMap[runID]; exists {
			results.Items[i].PropertyValues = values
		}
		results.Items[i].ComputeTaskProgress()
		if options.SkipChecklists {
			results.Items[i].Checklists = nil
			results.Items[i].ItemsOrder = nil
		}
	}

	return results, nil
}

func (s *PlaybookRunServiceImpl) buildPlaybookRunCreationMessage(playbookTitle, playbookID string, playbookRun *PlaybookRun, reporter *model.User) (string, error) {
	return fmt.Sprintf(
		"##### [%s](%s)\n@%s ran the [%s](%s) playbook.",
		playbookRun.Name,
		GetRunDetailsRelativeURL(playbookRun.ID),
		reporter.Username,
		playbookTitle,
		GetPlaybookDetailsRelativeURL(playbookID),
	), nil
}

// PlaybookRunWebhookPayload is the body of the payload sent via playbook run webhooks.
type PlaybookRunWebhookPayload struct {
	PlaybookRun

	// ChannelURL is the absolute URL of the playbook run channel.
	ChannelURL string `json:"channel_url"`

	// DetailsURL is the absolute URL of the playbook run overview page.
	DetailsURL string `json:"details_url"`

	// Event is metadata concerning the event that triggered this webhook.
	Event PlaybookRunWebhookEvent `json:"event"`
}

type PlaybookRunWebhookEvent struct {
	// Type is the type of event emitted.
	Type timelineEventType `json:"type"`

	// At is the time when the event occurred.
	At int64 `json:"at"`

	// UserId is the user who triggered the event.
	UserID string `json:"user_id"`

	// Payload is optional, event-specific metadata.
	Payload interface{} `json:"payload"`
}

// sendWebhooksOnCreation sends a POST request to the creation webhook URL.
// It blocks until a response is received.
func (s *PlaybookRunServiceImpl) sendWebhooksOnCreation(playbookRun PlaybookRun) {
	siteURL := s.pluginAPI.Configuration.GetConfig().ServiceSettings.SiteURL
	if siteURL == nil {
		logrus.Error("cannot send webhook on creation, please set siteURL")
		return
	}

	channel, err := s.pluginAPI.Channel.Get(playbookRun.ChannelID)
	if err != nil {
		logrus.WithError(err).Error("cannot send webhook on creation, not able to get playbookRun.ChannelID")
		return
	}

	var channelURL string
	if playbookRun.TeamID != "" {
		team, err := s.pluginAPI.Team.Get(playbookRun.TeamID)
		if err != nil {
			logrus.WithError(err).Error("cannot send webhook on creation, not able to get playbookRun.TeamID")
			return
		}
		channelURL = getURLForChannel(*siteURL, team.Name, channel)
	} else if teamName := s.ownerFirstTeamName(playbookRun.OwnerUserID); teamName != "" {
		channelURL = getURLForChannel(*siteURL, teamName, channel)
	}

	detailsURL := getRunDetailsURL(*siteURL, playbookRun.ID)

	event := PlaybookRunWebhookEvent{
		Type:   PlaybookRunCreated,
		At:     playbookRun.CreateAt,
		UserID: playbookRun.ReporterUserID,
	}

	payload := PlaybookRunWebhookPayload{
		PlaybookRun: playbookRun,
		ChannelURL:  channelURL,
		DetailsURL:  detailsURL,
		Event:       event,
	}

	body, err := json.Marshal(payload)
	if err != nil {
		logrus.WithError(err).Error("cannot send webhook on creation, unable to marshal payload")
		return
	}

	triggerWebhooks(s, playbookRun.WebhookOnCreationURLs, body)
}

func normalizeAndValidateRunCreationParams(playbookRun *PlaybookRun, pb *Playbook) error {
	if playbookRun == nil {
		return errors.New("playbookRun cannot be nil")
	}
	if pb == nil {
		return nil
	}
	if playbookRun.PlaybookID != "" && pb.ID != playbookRun.PlaybookID {
		return errors.Wrap(ErrMalformedPlaybookRun, "playbook ID mismatch between run and supplied playbook")
	}
	if playbookRun.PlaybookID == "" {
		playbookRun.PlaybookID = pb.ID
	}
	if pb.NewChannelOnly && playbookRun.ChannelID != "" {
		return errors.Wrap(ErrMalformedPlaybookRun, "this playbook requires runs to create a new channel, but a channel_id was provided")
	}
	return nil
}

// CreatePlaybookRun creates a new playbook run. When a Playbook is provided, callers should
// call ResolveRunCreationParams first so that template errors surface before a run number is
// consumed. CreatePlaybookRun always allocates the sequential identifier itself, so callers
// cannot inject a pre-set RunNumber or SequentialID.
func (s *PlaybookRunServiceImpl) CreatePlaybookRun(playbookRun *PlaybookRun, pb *Playbook, userID string, public bool, source string, initialPropertyValues map[string]json.RawMessage) (*PlaybookRun, error) {
	auditRec := plugin.MakeAuditRecord("createPlaybookRun", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	// Add parameters and context
	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "source", source)
	if playbookRun != nil {
		model.AddEventParameterAuditableToAuditRec(auditRec, "playbookRun", *playbookRun)
	}
	if pb != nil {
		model.AddEventParameterAuditableToAuditRec(auditRec, "playbook", *pb)
	}

	if err := normalizeAndValidateRunCreationParams(playbookRun, pb); err != nil {
		return nil, err
	}

	if playbookRun.DefaultOwnerID != "" {
		// Check if the user is a member of the team to which the playbook run belongs.
		if !IsMemberOfTeam(playbookRun.DefaultOwnerID, playbookRun.TeamID, s.pluginAPI) {
			logrus.WithFields(logrus.Fields{
				"user_id": playbookRun.DefaultOwnerID,
				"team_id": playbookRun.TeamID,
			}).Warn("default owner specified, but it is not a member of the playbook run's team")
		} else {
			playbookRun.OwnerUserID = playbookRun.DefaultOwnerID
		}
	}
	if playbookRun.OwnerUserID == "" {
		playbookRun.OwnerUserID = userID
	}

	playbookRun.ReporterUserID = userID
	playbookRun.ID = model.NewId()

	logger := logrus.WithField("playbook_run_id", playbookRun.ID)

	if playbookRun.Type != RunTypePlaybook && playbookRun.Type != RunTypeChannelChecklist {
		return nil, errors.Wrap(ErrMalformedPlaybookRun, "invalid run type")
	}

	// Resolve owner before any allocation so {OWNER} resolves from fresh data even if the
	// caller skipped ResolveRunCreationParams.
	if pb != nil {
		s.resolveOwner(playbookRun, logger)
		playbookRun.TimingMetrics = append([]TimingMetric(nil), pb.TimingMetrics...)
		playbookRun.Exercise = pb.PlaybookType == PlaybookTypeExercise
		playbookRun.DisabledTaskStates = append([]string(nil), pb.DisabledTaskStates...)
	}

	// Stamp CreateAt before name resolution so {RUN_DATE} uses this single clock reading for both
	// the dry-run validation and the real resolve.
	now := model.GetMillis()
	playbookRun.CreateAt = now

	// Allocate the sequential identifier server-side. This is the sole allocation point so no
	// caller can inject a pre-set RunNumber / SequentialID.
	var channelDisplayName string
	if pb != nil {
		var allocErr error
		channelDisplayName, allocErr = s.resolveAndAllocate(playbookRun, pb, initialPropertyValues, source)
		if allocErr != nil {
			return nil, allocErr
		}
	}

	var err error
	var channel *model.Channel
	createdChannel := false

	if playbookRun.ChannelID == "" {
		header := "This channel was created as part of a playbook run. To view more information, select the shield icon then select *Tasks* or *Overview*."
		if pb != nil {
			overviewURL := GetRunDetailsRelativeURL(playbookRun.ID)
			playbookURL := GetPlaybookDetailsRelativeURL(pb.ID)
			header = fmt.Sprintf("This channel was created as part of the [%s](%s) playbook. Visit [the overview page](%s) for more information.",
				pb.Title, playbookURL, overviewURL)
		}

		channel, err = s.createPlaybookRunChannel(playbookRun, header, public, channelDisplayName)
		if err != nil {
			return nil, err
		}

		playbookRun.ChannelID = channel.Id
		playbookRun.ChannelCreatedByRun = true
		if pb != nil {
			playbookRun.AutoArchiveChannel = pb.AutoArchiveChannel
		}
		createdChannel = true
	} else {
		channel, err = s.pluginAPI.Channel.Get(playbookRun.ChannelID)
		if err != nil {
			return nil, err
		}

	}

	if !createdChannel && !channel.IsGroupOrDirect() && playbookRun.OwnerUserID != playbookRun.ReporterUserID {
		if _, memberErr := s.pluginAPI.Channel.GetMember(channel.Id, playbookRun.OwnerUserID); memberErr != nil {
			if !errors.Is(memberErr, pluginapi.ErrNotFound) {
				return nil, errors.Wrap(memberErr, "failed to check channel membership for run owner")
			}
			if err = s.permissions.ChannelManageMembers(userID, channel.Id); err != nil {
				return nil, errors.Wrap(err, "unable to assign run owner")
			}
		}
	}

	if pb != nil && pb.MessageOnJoinEnabled && pb.MessageOnJoin != "" {
		welcomeAction := GenericChannelAction{
			GenericChannelActionWithoutPayload: GenericChannelActionWithoutPayload{
				ChannelID:   playbookRun.ChannelID,
				Enabled:     true,
				ActionType:  ActionTypeWelcomeMessage,
				TriggerType: TriggerTypeNewMemberJoins,
			},
			Payload: WelcomeMessagePayload{
				Message: pb.MessageOnJoin,
			},
		}

		if _, err = s.actionService.Create(welcomeAction); err != nil {
			logger.WithError(err).WithField("channel_id", playbookRun.ChannelID).Error("unable to create welcome action for new run in channel")
		}
	}

	if pb != nil && pb.CategorizeChannelEnabled && pb.CategoryName != "" {
		categorizeChannelAction := GenericChannelAction{
			GenericChannelActionWithoutPayload: GenericChannelActionWithoutPayload{
				ChannelID:   playbookRun.ChannelID,
				Enabled:     true,
				ActionType:  ActionTypeCategorizeChannel,
				TriggerType: TriggerTypeNewMemberJoins,
			},
			Payload: CategorizeChannelPayload{
				CategoryName: pb.CategoryName,
			},
		}

		if _, err = s.actionService.Create(categorizeChannelAction); err != nil {
			logger.WithError(err).WithField("channel_id", playbookRun.ChannelID).Error("unable to create welcome action for new run in channel")
		}
	}

	playbookRun.LastStatusUpdateAt = now
	playbookRun.CurrentStatus = StatusInProgress

	// Start with a blank playbook with one empty checklist if one isn't provided
	if playbookRun.PlaybookID == "" {
		playbookRun.Checklists = []Checklist{
			{
				Title: "Tasks",
				Items: []ChecklistItem{},
			},
		}
	}

	// Resolve role-based task assignments (Owner/Creator) before persisting
	resolveRoleAssignments(playbookRun.Checklists, playbookRun.OwnerUserID, playbookRun.ReporterUserID)

	playbookRun, err = s.store.CreatePlaybookRun(playbookRun)
	if err != nil {
		err := errors.Wrap(err, "failed to create playbook run")
		auditRec.AddErrorDesc(err.Error())
		return nil, err
	}

	if pb != nil && s.licenseChecker.PlaybookAttributesAllowed() {
		propertyCopyResult, err := s.propertyService.CopyPlaybookPropertiesToRun(pb.ID, playbookRun.ID)
		if err != nil {
			logger.WithError(err).Warn("failed to copy playbook properties to run")
			remapAssigneePropertyFieldIDs(playbookRun.Checklists, nil)
			playbookRun, err = s.store.UpdatePlaybookRun(playbookRun)
			if err != nil {
				logger.WithError(err).Warn("failed to persist cleared property field IDs after copy failure")
			}
		} else {
			// Assign the copied property fields to the run
			playbookRun.PropertyFields = propertyCopyResult.CopiedFields

			// Remap AssigneePropertyFieldID from playbook-level to run-level field IDs.
			remapAssigneePropertyFieldIDs(playbookRun.Checklists, propertyCopyResult.FieldMappings)

			// Resolve any property_user assignees from the run's initial property values.
			resolvePropertyUserAssignmentsFromRun(playbookRun)

			// Copy conditions from playbook to run using the field mappings if license allows
			conditionsWereCopied := false
			if s.licenseChecker.ConditionalPlaybooksAllowed() {
				conditionMapping, err := s.conditionService.CopyPlaybookConditionsToRun(pb.ID, playbookRun.ID, propertyCopyResult)
				if err != nil {
					logger.WithError(err).Warn("failed to copy playbook conditions to run")
				} else {
					// Update checklist item condition IDs to reference the new condition IDs
					playbookRun.SwapConditionIDs(conditionMapping)

					if len(conditionMapping) > 0 {
						conditionsWereCopied = true
						// Evaluate conditions with default property values as a baseline.
						_, err = s.conditionService.EvaluateAllConditionsForRun(playbookRun)
						if err != nil {
							logger.WithError(err).Warn("failed to evaluate conditions for run")
						}
					}
				}
			}

			if len(initialPropertyValues) > 0 {
				playbookRun, err = s.applyInitialPropertyValues(playbookRun, propertyCopyResult, initialPropertyValues, logger)
				if err != nil {
					return nil, errors.Wrap(err, "failed to apply initial property values")
				}

				// Re-evaluate conditions with the actual initial property values so the run
				// starts in the correct visibility state rather than the default-value state.
				if conditionsWereCopied {
					_, err = s.conditionService.EvaluateAllConditionsForRun(playbookRun)
					if err != nil {
						return nil, errors.Wrap(err, "failed to re-evaluate conditions after applying initial property values")
					}
				}
			}

			// Persist checklist remapping (and condition ID/visibility updates if any) in one write.
			playbookRun, err = s.store.UpdatePlaybookRun(playbookRun)
			if err != nil {
				logger.WithError(err).Warn("failed to update playbook run with property field remapping")
			}
		}
	}

	s.metricsService.IncrementRunsCreatedCount(1)

	// Add result for audit
	auditRec.AddEventResultState(*playbookRun)

	err = s.addPlaybookRunInitialMemberships(playbookRun, channel, createdChannel)
	if err != nil {
		err := errors.Wrap(err, "failed to setup core memberships at run/channel")
		auditRec.AddErrorDesc(err.Error())
		return nil, err
	}

	invitedUserIDs := playbookRun.InvitedUserIDs

	for _, groupID := range playbookRun.InvitedGroupIDs {
		groupLogger := logger.WithField("group_id", groupID)

		var group *model.Group
		group, err = s.pluginAPI.Group.Get(groupID)
		if err != nil {
			groupLogger.WithError(err).Error("failed to query group")
			continue
		}

		if !group.AllowReference {
			groupLogger.Warn("group that does not allow references")
			continue
		}

		perPage := 1000
		for page := 0; ; page++ {
			var users []*model.User
			users, err = s.pluginAPI.Group.GetMemberUsers(groupID, page, perPage)
			if err != nil {
				groupLogger.WithError(err).Error("failed to query group")
				break
			}
			for _, user := range users {
				invitedUserIDs = append(invitedUserIDs, user.Id)
			}

			if len(users) < perPage {
				break
			}
		}
	}

	_, err = s.AddParticipants(playbookRun.ID, invitedUserIDs, playbookRun.ReporterUserID, false, true)
	if err != nil {
		logrus.WithError(err).WithFields(map[string]any{
			"playbookRunId":  playbookRun.ID,
			"invitedUserIDs": invitedUserIDs,
		}).Warn("failed to add invited users on playbook run creation")
	}

	var reporter *model.User
	reporter, err = s.pluginAPI.User.Get(playbookRun.ReporterUserID)
	if err != nil {
		err := errors.Wrapf(err, "failed to resolve user %s", playbookRun.ReporterUserID)
		auditRec.AddErrorDesc(err.Error())
		return nil, err
	}

	// Do we send a DM to the new owner?
	if playbookRun.OwnerUserID != playbookRun.ReporterUserID {
		startMessage := fmt.Sprintf("You have been assigned ownership of the run: [%s](%s), reported by @%s.",
			playbookRun.Name, GetRunDetailsRelativeURL(playbookRun.ID), reporter.Username)

		if err = s.poster.DM(playbookRun.OwnerUserID, &model.Post{Message: startMessage}); err != nil {
			err := errors.Wrapf(err, "failed to send DM on CreatePlaybookRun")
			auditRec.AddErrorDesc(err.Error())
			return nil, err
		}
	}

	if pb != nil {
		var message string
		message, err = s.buildPlaybookRunCreationMessage(pb.Title, pb.ID, playbookRun, reporter)
		if err != nil {
			err := errors.Wrapf(err, "failed to build the playbook run creation message")
			auditRec.AddErrorDesc(err.Error())
			return nil, err
		}

		if playbookRun.StatusUpdateBroadcastChannelsEnabled {
			s.broadcastPlaybookRunMessageToChannels(playbookRun.BroadcastChannelIDs, &model.Post{Message: message}, creationMessage, playbookRun, logger)
		}

		// dm to users who are auto-following the playbook
		err = s.dmPostToAutoFollows(&model.Post{Message: message}, pb.ID, playbookRun.ID, userID)
		if err != nil {
			logger.WithError(err).Error("failed to dm post to auto follows")
		}
	}

	event := &TimelineEvent{
		PlaybookRunID: playbookRun.ID,
		CreateAt:      playbookRun.CreateAt,
		EventAt:       playbookRun.CreateAt,
		EventType:     PlaybookRunCreated,
		SubjectUserID: playbookRun.ReporterUserID,
	}

	if _, err = s.store.CreateTimelineEvent(event); err != nil {
		err := errors.Wrap(err, "failed to create timeline event")
		auditRec.AddErrorDesc(err.Error())
		return nil, err
	}
	playbookRun.TimelineEvents = append(playbookRun.TimelineEvents, *event)

	// The run starts in its first phase.
	if _, recordErr := s.recordPhaseEvents(playbookRun); recordErr != nil {
		logger.WithError(recordErr).Warn("failed to read state changes to record phases")
	}

	//auto-follow playbook run
	if pb != nil {
		var autoFollows []string
		autoFollows, err = s.playbookService.GetAutoFollows(pb.ID)
		if err != nil {
			err := errors.Wrapf(err, "failed to get autoFollows of the playbook `%s`", pb.ID)
			auditRec.AddErrorDesc(err.Error())
			return nil, err
		}
		for _, autoFollow := range autoFollows {
			if err = s.Follow(playbookRun.ID, autoFollow); err != nil {
				logger.WithError(err).WithFields(logrus.Fields{
					"playbook_run_id": playbookRun.ID,
					"auto_follow":     autoFollow,
				}).Warn("failed to follow the playbook run")
			}
		}
	}

	if len(playbookRun.WebhookOnCreationURLs) != 0 {
		s.sendWebhooksOnCreation(*playbookRun)
	}

	playbookRun.ComputeTaskProgress()

	if playbookRun.PostID == "" {
		auditRec.Success()
		return playbookRun, nil
	}

	// Post the content and link of the original post
	post, err := s.pluginAPI.Post.GetPost(playbookRun.PostID)
	if err != nil {
		err := errors.Wrapf(err, "failed to get original post")
		auditRec.AddErrorDesc(err.Error())
		return nil, err
	}

	postURL := fmt.Sprintf("/_redirect/pl/%s", playbookRun.PostID)
	postMessage := fmt.Sprintf("[Original Post](%s)\n > %s", postURL, post.Message)

	_, err = s.poster.PostMessage(channel.Id, postMessage)
	if err != nil {
		err := errors.Wrapf(err, "failed to post to channel")
		auditRec.AddErrorDesc(err.Error())
		return nil, err
	}

	auditRec.Success()
	return playbookRun, nil
}

func (s *PlaybookRunServiceImpl) failedInvitedUserActions(usersFailedToInvite []string, channel *model.Channel) {
	if len(usersFailedToInvite) == 0 {
		return
	}

	usernames := make([]string, 0, len(usersFailedToInvite))
	numDeletedUsers := 0
	for _, userID := range usersFailedToInvite {
		user, userErr := s.pluginAPI.User.Get(userID)
		if userErr != nil {
			// User does not exist anymore
			numDeletedUsers++
			continue
		}

		username := "@" + user.Username
		if user.DeleteAt != 0 {
			username += " (deactivated)"
		}
		usernames = append(usernames, username)
	}

	deletedUsersMsg := ""
	if numDeletedUsers > 0 {
		deletedUsersMsg = fmt.Sprintf(" %d users from the original list have been deleted since the creation of the playbook.", numDeletedUsers)
	}

	if _, err := s.poster.PostMessage(channel.Id, "Failed to invite the following users: %s. %s", strings.Join(usernames, ", "), deletedUsersMsg); err != nil {
		logrus.WithError(err).Error("failedInvitedUserActions: failed to post to channel")
	}
}

// OpenCreatePlaybookRunDialog opens a interactive dialog to start a new playbook run.
func (s *PlaybookRunServiceImpl) OpenCreatePlaybookRunDialog(teamID, requesterID, triggerID, postID, clientID string, playbooks []Playbook) error {

	filteredPlaybooks := make([]Playbook, 0, len(playbooks))
	for _, playbook := range playbooks {
		if err := s.permissions.RunCreate(requesterID, playbook, ""); err == nil {
			filteredPlaybooks = append(filteredPlaybooks, playbook)
		}
	}

	dialog, err := s.newPlaybookRunDialog(teamID, requesterID, postID, clientID, filteredPlaybooks)
	if err != nil {
		return errors.Wrapf(err, "failed to create new playbook run dialog")
	}

	dialogRequest := model.OpenDialogRequest{
		URL: fmt.Sprintf("/plugins/%s/api/v0/runs/dialog",
			s.configService.GetManifest().Id),
		Dialog:    *dialog,
		TriggerId: triggerID,
	}

	if err := s.pluginAPI.Frontend.OpenInteractiveDialog(dialogRequest); err != nil {
		return errors.Wrapf(err, "failed to open new playbook run dialog")
	}

	return nil
}

func (s *PlaybookRunServiceImpl) OpenUpdateStatusDialog(playbookRunID, userID, triggerID string) error {
	currentPlaybookRun, err := s.GetPlaybookRun(playbookRunID)
	if err != nil {
		return errors.Wrap(err, "failed to retrieve playbook run")
	}

	user, err := s.pluginAPI.User.Get(userID)
	if err != nil {
		return errors.Wrapf(err, "failed to to resolve user %s", userID)
	}

	message := ""
	newestPostID := findNewestNonDeletedPostID(currentPlaybookRun.StatusPosts)
	if newestPostID != "" {
		var post *model.Post
		post, err = s.pluginAPI.Post.GetPost(newestPostID)
		if err != nil {
			return errors.Wrap(err, "failed to find newest post")
		}
		message = post.Message
	} else {
		message = s.resolveMessageForRun(currentPlaybookRun.ReminderMessageTemplate, currentPlaybookRun)
	}

	dialog, err := s.newUpdatePlaybookRunDialog(currentPlaybookRun.Summary, message, len(currentPlaybookRun.BroadcastChannelIDs), currentPlaybookRun.PreviousReminder, user.Locale)
	if err != nil {
		return errors.Wrap(err, "failed to create update status dialog")
	}

	dialogRequest := model.OpenDialogRequest{
		URL: fmt.Sprintf("/plugins/%s/api/v0/runs/%s/update-status-dialog",
			s.configService.GetManifest().Id,
			playbookRunID),
		Dialog:    *dialog,
		TriggerId: triggerID,
	}

	if err := s.pluginAPI.Frontend.OpenInteractiveDialog(dialogRequest); err != nil {
		return errors.Wrap(err, "failed to open update status dialog")
	}

	return nil
}

func (s *PlaybookRunServiceImpl) OpenAddToTimelineDialog(requesterInfo RequesterInfo, postID, teamID, triggerID string) error {
	options := PlaybookRunFilterOptions{
		TeamID:        teamID,
		ParticipantID: requesterInfo.UserID,
		Sort:          SortByCreateAt,
		Direction:     DirectionDesc,
		Types:         []string{RunTypePlaybook},
		Page:          0,
		PerPage:       PerPageDefault,
	}

	runs, err := s.GetPlaybookRunsSummaries(requesterInfo, options)
	if err != nil {
		return errors.Wrap(err, "Error retrieving the playbook runs: %v")
	}

	dialog, err := s.newAddToTimelineDialog(runs, postID, requesterInfo.UserID)
	if err != nil {
		return errors.Wrap(err, "failed to create add to timeline dialog")
	}

	dialogRequest := model.OpenDialogRequest{
		URL: fmt.Sprintf("/plugins/%s/api/v0/runs/add-to-timeline-dialog",
			s.configService.GetManifest().Id),
		Dialog:    *dialog,
		TriggerId: triggerID,
	}

	if err := s.pluginAPI.Frontend.OpenInteractiveDialog(dialogRequest); err != nil {
		return errors.Wrap(err, "failed to open update status dialog")
	}

	return nil
}

func (s *PlaybookRunServiceImpl) OpenAddChecklistItemDialog(triggerID, userID, playbookRunID string, checklist int) error {
	user, err := s.pluginAPI.User.Get(userID)
	if err != nil {
		return errors.Wrapf(err, "failed to to resolve user %s", userID)
	}

	T := i18n.GetUserTranslations(user.Locale)

	dialog := &model.Dialog{
		Title: T("app.user.run.add_checklist_item.title"),
		Elements: []model.DialogElement{
			{
				DisplayName: T("app.user.run.add_checklist_item.name"),
				Name:        DialogFieldItemNameKey,
				Type:        "text",
				Default:     "",
			},
			{
				DisplayName: T("app.user.run.add_checklist_item.description"),
				Name:        DialogFieldItemDescriptionKey,
				Type:        "textarea",
				Default:     "",
				Optional:    true,
				MaxLength:   checklistItemDescriptionCharLimit,
			},
		},
		SubmitLabel:    T("app.user.run.add_checklist_item.submit_label"),
		NotifyOnCancel: false,
	}

	dialogRequest := model.OpenDialogRequest{
		URL: fmt.Sprintf("/plugins/%s/api/v0/runs/%s/checklists/%v/add-dialog",
			s.configService.GetManifest().Id, playbookRunID, checklist),
		Dialog:    *dialog,
		TriggerId: triggerID,
	}

	if err := s.pluginAPI.Frontend.OpenInteractiveDialog(dialogRequest); err != nil {
		return errors.Wrap(err, "failed to open update status dialog")
	}

	return nil
}

// maxInteractiveDialogRequirements is Mattermost's interactive dialog element limit.
const maxInteractiveDialogRequirements = 5

func (s *PlaybookRunServiceImpl) OpenFillRequirementsDialog(triggerID, userID, playbookRunID string, checklist, item int) error {
	playbookRun, err := s.store.GetPlaybookRun(playbookRunID)
	if err != nil {
		return errors.Wrap(err, "failed to get playbook run")
	}
	if !IsValidChecklistItemIndex(playbookRun.Checklists, checklist, item) {
		return errors.New("invalid checklist item indices")
	}

	checklistItem := playbookRun.Checklists[checklist].Items[item]
	if len(checklistItem.Requirements) == 0 {
		return errors.New("checklist item has no requirements")
	}
	if len(checklistItem.Requirements) > maxInteractiveDialogRequirements {
		return errors.Errorf("too many requirements for interactive dialog (max %d)", maxInteractiveDialogRequirements)
	}

	user, err := s.pluginAPI.User.Get(userID)
	if err != nil {
		return errors.Wrapf(err, "failed to to resolve user %s", userID)
	}
	T := i18n.GetUserTranslations(user.Locale)

	elements := make([]model.DialogElement, 0, len(checklistItem.Requirements))
	for _, req := range checklistItem.Requirements {
		elements = append(elements, model.DialogElement{
			DisplayName: req.Label,
			Name:        req.ID,
			Type:        "text",
			Default:     req.Value,
			Optional:    false,
			MaxLength:   MaxTaskRequirementValueLength,
		})
	}

	dialog := &model.Dialog{
		Title: T("app.user.run.fill_requirements.title"),
		IntroductionText: T("app.user.run.fill_requirements.intro", map[string]interface{}{
			"Task": checklistItem.Title,
		}),
		Elements:       elements,
		SubmitLabel:    T("app.user.run.fill_requirements.submit_label"),
		NotifyOnCancel: false,
	}

	dialogRequest := model.OpenDialogRequest{
		URL: fmt.Sprintf("/plugins/%s/api/v0/runs/%s/checklists/%v/item/%v/fill-requirements-dialog",
			s.configService.GetManifest().Id, playbookRunID, checklist, item),
		Dialog:    *dialog,
		TriggerId: triggerID,
	}

	if err := s.pluginAPI.Frontend.OpenInteractiveDialog(dialogRequest); err != nil {
		return errors.Wrap(err, "failed to open fill requirements dialog")
	}

	return nil
}

func (s *PlaybookRunServiceImpl) AddPostToTimeline(playbookRun *PlaybookRun, userID string, post *model.Post, summary string) error {
	auditRec := plugin.MakeAuditRecord("addPostToTimeline", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	// Add parameters and context
	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterAuditableToAuditRec(auditRec, "playbookRun", playbookRun)
	model.AddEventParameterToAuditRec(auditRec, "postID", post.Id)
	event := &TimelineEvent{
		PlaybookRunID: playbookRun.ID,
		CreateAt:      model.GetMillis(),
		DeleteAt:      0,
		EventAt:       post.CreateAt,
		EventType:     EventFromPost,
		Summary:       summary,
		Details:       "",
		PostID:        post.Id,
		SubjectUserID: post.UserId,
		CreatorUserID: userID,
	}

	playbookRun.ComputeTaskProgress()

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRun.Clone()
	}

	createdEvent, err := s.store.CreateTimelineEvent(event)
	if err != nil {
		err := errors.Wrapf(err, "failed to create timeline event for post (postID: %s) in run '%s'", post.Id, playbookRun.Name)
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	// Update the in-memory playbook run with the new timeline event
	playbookRun.TimelineEvents = append(playbookRun.TimelineEvents, *createdEvent)
	playbookRun.UpdateAt = model.GetMillis()

	s.sendPlaybookRunObjectUpdatedWS(playbookRun.ID, originalRun, playbookRun)

	// Mark success and add result state for audit
	auditRec.Success()
	model.AddEventParameterToAuditRec(auditRec, "timelineEventID", createdEvent.ID)
	model.AddEventParameterToAuditRec(auditRec, "eventCreateAt", createdEvent.CreateAt)
	auditRec.AddEventResultState(*playbookRun)

	return nil
}

const (
	maxManualEventSummaryRunes = 256
	maxManualEventDetailsRunes = 4000
	maxManualEventFutureMillis = int64(5 * 60 * 1000)
)

// AddManualTimelineEvent adds an event written by a user. eventAt may be before the run started,
// but not more than five minutes from now.
func (s *PlaybookRunServiceImpl) AddManualTimelineEvent(playbookRunID, userID string, eventAt int64, summary, details string) (*TimelineEvent, error) {
	auditRec := plugin.MakeAuditRecord("addManualTimelineEvent", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)
	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)
	model.AddEventParameterToAuditRec(auditRec, "eventAt", eventAt)

	summary = strings.TrimSpace(summary)
	details = strings.TrimSpace(details)
	now := model.GetMillis()
	switch {
	case summary == "":
		return nil, errors.Wrap(ErrMalformedPlaybookRun, "summary is required")
	case utf8.RuneCountInString(summary) > maxManualEventSummaryRunes:
		return nil, errors.Wrapf(ErrMalformedPlaybookRun, "summary cannot be longer than %d characters", maxManualEventSummaryRunes)
	case utf8.RuneCountInString(details) > maxManualEventDetailsRunes:
		return nil, errors.Wrapf(ErrMalformedPlaybookRun, "details cannot be longer than %d characters", maxManualEventDetailsRunes)
	case eventAt <= 0:
		return nil, errors.Wrap(ErrMalformedPlaybookRun, "event time is required")
	case eventAt > now+maxManualEventFutureMillis:
		return nil, errors.Wrap(ErrMalformedPlaybookRun, "event time cannot be in the future")
	}

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		run, err := s.GetPlaybookRun(playbookRunID)
		if err != nil {
			return nil, errors.Wrapf(err, "failed to retrieve playbook run %s", playbookRunID)
		}
		originalRun = run.Clone()
	}

	event, err := s.store.CreateTimelineEvent(&TimelineEvent{
		PlaybookRunID: playbookRunID,
		CreateAt:      now,
		EventAt:       eventAt,
		EventType:     ManualEvent,
		Summary:       summary,
		Details:       details,
		SubjectUserID: userID,
		CreatorUserID: userID,
	})
	if err != nil {
		err = errors.Wrapf(err, "failed to create manual timeline event in run %s", playbookRunID)
		auditRec.AddErrorDesc(err.Error())
		return nil, err
	}

	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, nil)

	auditRec.Success()
	model.AddEventParameterToAuditRec(auditRec, "timelineEventID", event.ID)
	return event, nil
}

// RemoveTimelineEvent removes the timeline event (sets the DeleteAt to the current time).
func (s *PlaybookRunServiceImpl) RemoveTimelineEvent(playbookRunID, userID, eventID string) error {
	auditRec := plugin.MakeAuditRecord("removeTimelineEvent", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	// Add parameters and context
	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)
	model.AddEventParameterToAuditRec(auditRec, "eventID", eventID)
	// Get the current playbook run state before changes if incremental updates are enabled
	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		var err error
		originalRun, err = s.GetPlaybookRun(playbookRunID)
		if err != nil {
			err := errors.Wrapf(err, "failed to retrieve playbook run (runID: %s) before removing timeline event", playbookRunID)
			auditRec.AddErrorDesc(err.Error())
			return err
		}
		originalRun = originalRun.Clone()
	}

	event, err := s.store.GetTimelineEvent(playbookRunID, eventID)
	if err != nil {
		err := errors.Wrapf(err, "failed to retrieve timeline event (eventID: %s) for removal from run (runID: %s)", eventID, playbookRunID)
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	// The run's phases are read from their events, so they stay.
	if isPhaseEvent(event.EventType) {
		err := errors.Wrapf(ErrPhaseEventNotDeletable, "eventID: %s", eventID)
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	// Add current context to audit
	model.AddEventParameterToAuditRec(auditRec, "eventType", string(event.EventType))
	model.AddEventParameterToAuditRec(auditRec, "eventCreateAt", event.CreateAt)

	event.DeleteAt = model.GetMillis()
	if err = s.store.UpdateTimelineEvent(event); err != nil {
		err := errors.Wrapf(err, "failed to update timeline event (eventID: %s) to mark as deleted in run (runID: %s)", eventID, playbookRunID)
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	playbookRunModified, err := s.GetPlaybookRun(playbookRunID)
	if err != nil {
		err := errors.Wrapf(err, "failed to retrieve updated playbook run (runID: %s) after removing timeline event", playbookRunID)
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, playbookRunModified)

	// Mark success and add result state for audit
	auditRec.Success()
	model.AddEventParameterToAuditRec(auditRec, "deletedAt", event.DeleteAt)
	auditRec.AddEventResultState(*playbookRunModified)

	return nil
}

func (s *PlaybookRunServiceImpl) buildStatusUpdatePost(statusUpdate, playbookRunID, authorID string) (*model.Post, error) {
	playbookRun, err := s.GetPlaybookRun(playbookRunID)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to retrieve playbook run for id '%s'", playbookRunID)
	}

	authorUser, err := s.pluginAPI.User.Get(authorID)
	if err != nil {
		return nil, errors.Wrapf(err, "error when trying to get the author user with ID '%s'", authorID)
	}

	numTasks := 0
	numTasksChecked := 0
	for _, checklist := range playbookRun.Checklists {
		numTasks += len(checklist.Items)
		for _, task := range checklist.Items {
			if task.State == ChecklistItemStateClosed {
				numTasksChecked++
			}
		}
	}

	return &model.Post{
		Message: statusUpdate,
		Type:    "custom_run_update",
		Props: map[string]interface{}{
			"numTasksChecked": numTasksChecked,
			"numTasks":        numTasks,
			"participantIds":  playbookRun.ParticipantIDs,
			"authorUsername":  authorUser.Username,
			"playbookRunId":   playbookRun.ID,
			"runName":         playbookRun.Name,
		},
	}, nil
}

// sendWebhooksOnUpdateStatus sends a POST request to the status update webhook URL.
// It blocks until a response is received.
func (s *PlaybookRunServiceImpl) sendWebhooksOnUpdateStatus(playbookRunID string, event *PlaybookRunWebhookEvent) {
	logger := logrus.WithField("playbook_run_id", playbookRunID)

	playbookRun, err := s.GetPlaybookRun(playbookRunID)
	if err != nil {
		logger.WithError(err).Error("cannot send webhook on update, not able to get playbookRun")
		return
	}

	siteURL := s.pluginAPI.Configuration.GetConfig().ServiceSettings.SiteURL
	if siteURL == nil {
		logger.Error("cannot send webhook on update, please set siteURL")
		return
	}

	channel, err := s.pluginAPI.Channel.Get(playbookRun.ChannelID)
	if err != nil {
		logger.WithField("channel_id", playbookRun.ChannelID).Error("cannot send webhook on update, not able to get playbookRun.ChannelID")
		return
	}

	var channelURL string
	if playbookRun.TeamID != "" {
		team, err := s.pluginAPI.Team.Get(playbookRun.TeamID)
		if err != nil {
			logger.WithField("team_id", playbookRun.TeamID).Error("cannot send webhook on update, not able to get playbookRun.TeamID")
			return
		}
		channelURL = getURLForChannel(*siteURL, team.Name, channel)
	} else if teamName := s.ownerFirstTeamName(playbookRun.OwnerUserID); teamName != "" {
		channelURL = getURLForChannel(*siteURL, teamName, channel)
	}

	detailsURL := getRunDetailsURL(*siteURL, playbookRun.ID)

	payload := PlaybookRunWebhookPayload{
		PlaybookRun: *playbookRun,
		ChannelURL:  channelURL,
		DetailsURL:  detailsURL,
		Event:       *event,
	}

	body, err := json.Marshal(payload)
	if err != nil {
		logger.WithError(err).Error("cannot send webhook on update, unable to marshal payload")
		return
	}

	triggerWebhooks(s, playbookRun.WebhookOnStatusUpdateURLs, body)
}

// UpdateStatus updates a playbook run's status.
func (s *PlaybookRunServiceImpl) UpdateStatus(playbookRunID, userID string, options StatusUpdateOptions) error {
	auditRec := plugin.MakeAuditRecord("updatePlaybookRunStatus", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	// Add parameters and context
	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)

	logger := logrus.WithField("playbook_run_id", playbookRunID)

	playbookRunToModify, err := s.GetPlaybookRun(playbookRunID)
	if err != nil {
		return errors.Wrap(err, "failed to retrieve playbook run")
	}

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRunToModify.Clone()
	}

	options.Message = s.resolveMessageForRun(options.Message, playbookRunToModify)

	originalPost, err := s.buildStatusUpdatePost(options.Message, playbookRunID, userID)
	if err != nil {
		return err
	}
	originalPost.ChannelId = playbookRunToModify.ChannelID

	channelPost := originalPost.Clone()
	if err = s.poster.Post(channelPost); err != nil {
		return errors.Wrap(err, "failed to post update status message")
	}

	// Add the status manually for the broadcasts
	playbookRunToModify.StatusPosts = append(playbookRunToModify.StatusPosts,
		StatusPost{
			ID:       channelPost.Id,
			CreateAt: channelPost.CreateAt,
			DeleteAt: channelPost.DeleteAt,
		})

	if err = s.store.UpdateStatus(&SQLStatusPost{
		PlaybookRunID: playbookRunID,
		PostID:        channelPost.Id,
	}); err != nil {
		return errors.Wrap(err, "failed to write status post to store. there is now inconsistent state")
	}

	if playbookRunToModify.StatusUpdateBroadcastChannelsEnabled {
		s.broadcastPlaybookRunMessageToChannels(playbookRunToModify.BroadcastChannelIDs, originalPost.Clone(), statusUpdateMessage, playbookRunToModify, logger)
	}

	err = s.dmPostToRunFollowers(originalPost.Clone(), statusUpdateMessage, playbookRunID, userID)
	if err != nil {
		logger.WithError(err).Error("failed to dm post to run followers")
	}

	// Remove pending reminder (if any), even if current reminder was set to "none" (0 minutes)
	if err = s.SetNewReminder(playbookRunID, options.Reminder); err != nil {
		return errors.Wrapf(err, "failed to set new reminder")
	}

	event := &TimelineEvent{
		PlaybookRunID: playbookRunID,
		CreateAt:      channelPost.CreateAt,
		EventAt:       channelPost.CreateAt,
		EventType:     StatusUpdated,
		PostID:        channelPost.Id,
		SubjectUserID: userID,
	}

	if _, err = s.store.CreateTimelineEvent(event); err != nil {
		return errors.Wrap(err, "failed to create timeline event")
	}
	s.recordTimelineReceipt(playbookRunID, TimelineReceiptStatusUpdate, userID)

	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, nil)

	if playbookRunToModify.StatusUpdateBroadcastWebhooksEnabled {

		webhookEvent := PlaybookRunWebhookEvent{
			Type:    StatusUpdated,
			At:      channelPost.CreateAt,
			UserID:  userID,
			Payload: options,
		}

		s.sendWebhooksOnUpdateStatus(playbookRunID, &webhookEvent)
	}

	// Mark success and add result state for audit
	auditRec.Success()
	model.AddEventParameterToAuditRec(auditRec, "postID", channelPost.Id)
	model.AddEventParameterToAuditRec(auditRec, "statusUpdateAt", channelPost.CreateAt)
	auditRec.AddEventResultState(*playbookRunToModify)

	return nil
}

func (s *PlaybookRunServiceImpl) OpenFinishPlaybookRunDialog(playbookRunID, userID, triggerID string) error {
	currentPlaybookRun, err := s.GetPlaybookRun(playbookRunID)
	if err != nil {
		return errors.Wrap(err, "failed to retrieve playbook run")
	}

	user, err := s.pluginAPI.User.Get(userID)
	if err != nil {
		return errors.Wrapf(err, "failed to to resolve user %s", userID)
	}

	numOutstanding := CountOutstandingChecklistItemsForFinishRun(currentPlaybookRun.Checklists)

	dialogRequest := model.OpenDialogRequest{
		URL: fmt.Sprintf("/plugins/%s/api/v0/runs/%s/finish-dialog",
			s.configService.GetManifest().Id,
			playbookRunID),
		Dialog:    *s.newFinishPlaybookRunDialog(currentPlaybookRun, numOutstanding, user.Locale),
		TriggerId: triggerID,
	}

	if err := s.pluginAPI.Frontend.OpenInteractiveDialog(dialogRequest); err != nil {
		return errors.Wrap(err, "failed to open finish run dialog")
	}

	return nil
}

func (s *PlaybookRunServiceImpl) buildRunFinishedMessage(playbookRun *PlaybookRun, userName string) string {
	announcementMsg := fmt.Sprintf(
		"### Run finished: [%s](%s)\n",
		playbookRun.Name,
		GetRunDetailsRelativeURL(playbookRun.ID),
	)
	announcementMsg += fmt.Sprintf(
		"@%s just marked [%s](%s) as finished. Visit the link above for more information.",
		userName,
		playbookRun.Name,
		GetRunDetailsRelativeURL(playbookRun.ID),
	)

	return announcementMsg
}

func (s *PlaybookRunServiceImpl) buildStatusUpdateMessage(playbookRun *PlaybookRun, userName string, status string) string {
	announcementMsg := fmt.Sprintf(
		"### Run status update %s : [%s](%s)\n",
		status,
		playbookRun.Name,
		GetRunDetailsRelativeURL(playbookRun.ID),
	)
	announcementMsg += fmt.Sprintf(
		"@%s %s status update for [%s](%s). Visit the link above for more information.",
		userName,
		status,
		playbookRun.Name,
		GetRunDetailsRelativeURL(playbookRun.ID),
	)

	return announcementMsg
}

// FinishPlaybookRun changes a run's state to Finished. If run is already in Finished state, the call is a noop.
func (s *PlaybookRunServiceImpl) FinishPlaybookRun(playbookRunID, userID string) error {
	auditRec := plugin.MakeAuditRecord("finishPlaybookRun", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	// Add parameters and context
	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)

	logger := logrus.WithField("playbook_run_id", playbookRunID)

	playbookRunToModify, err := s.GetPlaybookRun(playbookRunID)
	if err != nil {
		return errors.Wrap(err, "failed to retrieve playbook run")
	}

	// Add current run context to audit
	model.AddEventParameterToAuditRec(auditRec, "currentStatus", playbookRunToModify.CurrentStatus)
	model.AddEventParameterToAuditRec(auditRec, "teamID", playbookRunToModify.TeamID)
	model.AddEventParameterToAuditRec(auditRec, "ownerUserID", playbookRunToModify.OwnerUserID)

	if playbookRunToModify.CurrentStatus == StatusFinished {
		auditRec.Success()
		auditRec.AddEventResultState(*playbookRunToModify)
		return nil
	}

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRunToModify.Clone()
	}

	endAt := model.GetMillis()
	if err = s.store.FinishPlaybookRun(playbookRunID, endAt); err != nil {
		return err
	}

	user, err := s.pluginAPI.User.Get(userID)
	if err != nil {
		return errors.Wrapf(err, "failed to to resolve user %s", userID)
	}

	message := fmt.Sprintf("@%s marked [%s](%s) as finished.", user.Username, playbookRunToModify.Name, GetRunDetailsRelativeURL(playbookRunID))
	postID := ""
	post, err := s.poster.PostMessage(playbookRunToModify.ChannelID, message)
	if err != nil {
		logger.WithError(err).WithField("channel_id", playbookRunToModify.ChannelID).Error("failed to post the status update to channel")
	} else if post != nil {
		postID = post.Id
	}

	if playbookRunToModify.StatusUpdateBroadcastChannelsEnabled {
		s.broadcastPlaybookRunMessageToChannels(playbookRunToModify.BroadcastChannelIDs, &model.Post{Message: message}, finishMessage, playbookRunToModify, logger)
	}

	runFinishedMessage := s.buildRunFinishedMessage(playbookRunToModify, user.Username)
	err = s.dmPostToRunFollowers(&model.Post{Message: runFinishedMessage}, finishMessage, playbookRunToModify.ID, userID)
	if err != nil {
		logger.WithError(err).Error("failed to dm post to run followers")
	}

	// Remove pending reminder (if any), even if current reminder was set to "none" (0 minutes)
	s.RemoveReminder(playbookRunID)

	// We are resolving the playbook run. Send the reminder to fill out the retrospective
	// Also start the recurring reminder if enabled.
	if s.licenseChecker.RetrospectiveAllowed() {
		if playbookRunToModify.RetrospectiveEnabled && playbookRunToModify.RetrospectivePublishedAt == 0 {
			if err = s.postRetrospectiveReminder(playbookRunToModify, true); err != nil {
				return errors.Wrap(err, "couldn't post retrospective reminder")
			}
			s.scheduler.Cancel(RetrospectivePrefix + playbookRunID)
			if playbookRunToModify.RetrospectiveReminderIntervalSeconds != 0 {
				if err = s.SetReminder(RetrospectivePrefix+playbookRunID, time.Duration(playbookRunToModify.RetrospectiveReminderIntervalSeconds)*time.Second); err != nil {
					return errors.Wrap(err, "failed to set the retrospective reminder for playbook run")
				}
			}
		}
	}

	event := &TimelineEvent{
		PlaybookRunID: playbookRunID,
		CreateAt:      endAt,
		EventAt:       endAt,
		EventType:     RunFinished,
		PostID:        postID,
		SubjectUserID: userID,
	}

	if _, err = s.store.CreateTimelineEvent(event); err != nil {
		return errors.Wrap(err, "failed to create timeline event")
	}
	s.recordTimelineReceipt(playbookRunID, TimelineReceiptRunFinished, userID)

	s.metricsService.IncrementRunsFinishedCount(1)

	if s.shouldAutoArchiveChannel(playbookRunToModify) {
		playbookRunToModify = s.autoArchiveChannelOnFinish(playbookRunToModify, playbookRunID, userID, endAt, logger)
	}

	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, nil)

	if playbookRunToModify.StatusUpdateBroadcastWebhooksEnabled {

		webhookEvent := PlaybookRunWebhookEvent{
			Type:   RunFinished,
			At:     endAt,
			UserID: userID,
		}

		s.sendWebhooksOnUpdateStatus(playbookRunID, &webhookEvent)
	}

	// Mark success and add result state for audit
	auditRec.Success()
	model.AddEventParameterToAuditRec(auditRec, "endAt", endAt)
	model.AddEventParameterToAuditRec(auditRec, "finalStatus", StatusFinished)
	auditRec.AddEventResultState(*playbookRunToModify)

	return nil
}

func (s *PlaybookRunServiceImpl) ToggleStatusUpdates(playbookRunID, userID string, enable bool) error {
	auditRec := plugin.MakeAuditRecord("togglePlaybookRunStatusUpdates", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	// Add parameters and context
	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)
	model.AddEventParameterToAuditRec(auditRec, "enable", enable)

	playbookRunToModify, err := s.GetPlaybookRun(playbookRunID)
	logger := logrus.WithField("playbook_run_id", playbookRunID)
	if err != nil {
		return errors.Wrap(err, "failed to retrieve playbook run")
	}

	// Add current run context to audit
	model.AddEventParameterToAuditRec(auditRec, "currentlyEnabled", playbookRunToModify.StatusUpdateEnabled)
	model.AddEventParameterToAuditRec(auditRec, "teamID", playbookRunToModify.TeamID)

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRunToModify.Clone()
	}

	updateAt := model.GetMillis()
	playbookRunToModify.StatusUpdateEnabled = enable

	if playbookRunToModify, err = s.store.UpdatePlaybookRun(playbookRunToModify); err != nil {
		return err
	}

	user, err := s.pluginAPI.User.Get(userID)
	T := i18n.GetUserTranslations(user.Locale)
	if err != nil {
		return errors.Wrapf(err, "failed to to resolve user %s", userID)
	}

	statusUpdate := "enabled"
	eventType := StatusUpdatesEnabled
	if !enable {
		statusUpdate = "disabled"
		eventType = StatusUpdatesDisabled
	}

	data := map[string]interface{}{
		"RunName":  playbookRunToModify.Name,
		"RunURL":   GetRunDetailsRelativeURL(playbookRunID),
		"Username": user.Username,
	}

	message := T("app.user.run.status_disable", data)
	if enable {
		message = T("app.user.run.status_enable", data)
	}

	postID := ""
	post, err := s.poster.PostMessage(playbookRunToModify.ChannelID, message)
	if err != nil {
		logger.WithError(err).WithField("channel_id", playbookRunToModify.ChannelID).Error("failed to post the status update to channel")
	} else if post != nil {
		postID = post.Id
	}

	if playbookRunToModify.StatusUpdateBroadcastChannelsEnabled {
		s.broadcastPlaybookRunMessageToChannels(playbookRunToModify.BroadcastChannelIDs, &model.Post{Message: message}, statusUpdateMessage, playbookRunToModify, logger)
	}

	runStatusUpdateMessage := s.buildStatusUpdateMessage(playbookRunToModify, user.Username, statusUpdate)
	if err = s.dmPostToRunFollowers(&model.Post{Message: runStatusUpdateMessage}, statusUpdateMessage, playbookRunToModify.ID, userID); err != nil {
		logger.WithError(err).Error("failed to dm post toggle-run-status-updates to run followers")
	}

	// Remove pending reminder (if any), even if current reminder was set to "none" (0 minutes)
	if !enable {
		s.RemoveReminder(playbookRunID)
	}

	event := &TimelineEvent{
		PlaybookRunID: playbookRunID,
		CreateAt:      updateAt,
		EventAt:       updateAt,
		EventType:     eventType,
		PostID:        postID,
		SubjectUserID: userID,
	}

	if _, err = s.store.CreateTimelineEvent(event); err != nil {
		return errors.Wrap(err, "failed to create timeline event")
	}

	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, nil)

	if playbookRunToModify.StatusUpdateBroadcastWebhooksEnabled {

		webhookEvent := PlaybookRunWebhookEvent{
			Type:   eventType,
			At:     updateAt,
			UserID: userID,
		}

		s.sendWebhooksOnUpdateStatus(playbookRunID, &webhookEvent)
	}

	// Mark success and add result state for audit
	auditRec.Success()
	model.AddEventParameterToAuditRec(auditRec, "updateAt", updateAt)
	model.AddEventParameterToAuditRec(auditRec, "finalState", enable)
	auditRec.AddEventResultState(*playbookRunToModify)

	return nil
}

// RestorePlaybookRun reverts a run from the Finished state. If run was not in Finished state, the call is a noop.
func (s *PlaybookRunServiceImpl) RestorePlaybookRun(playbookRunID, userID string) error {
	auditRec := plugin.MakeAuditRecord("restorePlaybookRun", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	// Add parameters and context
	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)

	logger := logrus.WithField("playbook_run_id", playbookRunID)

	playbookRunToRestore, err := s.GetPlaybookRun(playbookRunID)
	if err != nil {
		return errors.Wrap(err, "failed to retrieve playbook run")
	}

	// Add current run context to audit
	model.AddEventParameterToAuditRec(auditRec, "currentStatus", playbookRunToRestore.CurrentStatus)
	model.AddEventParameterToAuditRec(auditRec, "teamID", playbookRunToRestore.TeamID)
	model.AddEventParameterToAuditRec(auditRec, "ownerUserID", playbookRunToRestore.OwnerUserID)

	if playbookRunToRestore.CurrentStatus != StatusFinished {
		auditRec.Success()
		auditRec.AddEventResultState(*playbookRunToRestore)
		return nil
	}

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRunToRestore.Clone()
	}

	restoreAt := model.GetMillis()
	if err = s.store.RestorePlaybookRun(playbookRunID, restoreAt); err != nil {
		return err
	}

	user, err := s.pluginAPI.User.Get(userID)
	if err != nil {
		return errors.Wrapf(err, "failed to to resolve user %s", userID)
	}

	// Un-archive the channel before posting so the message lands in an active channel.
	// Always clear AutoArchivedChannel when set — even if the channel was manually unarchived
	// before the restore, the marker must be cleared so future finishes start fresh.
	if playbookRunToRestore.AutoArchivedChannel && playbookRunToRestore.ChannelID != "" {
		unarchived := s.restoreChannelByID(playbookRunToRestore.ChannelID, logger)
		candidate := *playbookRunToRestore
		candidate.AutoArchivedChannel = false
		if updatedRun, err := s.store.UpdatePlaybookRun(&candidate); err != nil {
			logger.WithError(err).Warn("failed to reset AutoArchivedChannel flag on run restore")
		} else {
			playbookRunToRestore = updatedRun
		}
		if unarchived {
			unarchiveEvent := &TimelineEvent{
				PlaybookRunID: playbookRunID,
				CreateAt:      restoreAt + 1,
				EventAt:       restoreAt + 1,
				EventType:     ChannelUnarchived,
				SubjectUserID: userID,
			}
			if _, err := s.store.CreateTimelineEvent(unarchiveEvent); err != nil {
				logger.WithError(err).Warn("failed to create channel_unarchived timeline event")
			}
		}
	}

	message := fmt.Sprintf("@%s changed the status of [%s](%s) from Finished to In Progress.", user.Username, playbookRunToRestore.Name, GetRunDetailsRelativeURL(playbookRunID))
	postID := ""
	post, err := s.poster.PostMessage(playbookRunToRestore.ChannelID, message)
	if err != nil {
		logger.WithField("channel_id", playbookRunToRestore.ChannelID).Error("failed to post the status update to channel")
	} else if post != nil {
		postID = post.Id
	}

	if playbookRunToRestore.StatusUpdateBroadcastChannelsEnabled {
		s.broadcastPlaybookRunMessageToChannels(playbookRunToRestore.BroadcastChannelIDs, &model.Post{Message: message}, restoreMessage, playbookRunToRestore, logger)
	}

	event := &TimelineEvent{
		PlaybookRunID: playbookRunID,
		CreateAt:      restoreAt,
		EventAt:       restoreAt,
		EventType:     RunRestored,
		PostID:        postID,
		SubjectUserID: userID,
	}

	if _, err = s.store.CreateTimelineEvent(event); err != nil {
		return errors.Wrap(err, "failed to create timeline event")
	}

	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, nil)

	if playbookRunToRestore.StatusUpdateBroadcastWebhooksEnabled {

		webhookEvent := PlaybookRunWebhookEvent{
			Type:   RunRestored,
			At:     restoreAt,
			UserID: userID,
		}

		s.sendWebhooksOnUpdateStatus(playbookRunID, &webhookEvent)
	}

	// Mark success and add result state for audit
	auditRec.Success()
	model.AddEventParameterToAuditRec(auditRec, "restoreAt", restoreAt)
	model.AddEventParameterToAuditRec(auditRec, "finalStatus", StatusInProgress)
	auditRec.AddEventResultState(*playbookRunToRestore)

	return nil
}

// shouldAutoArchiveChannel returns true if the run's channel should be auto-archived on finish:
// AutoArchiveChannel was snapshotted from the playbook at run creation and the channel was
// created by this run (not linked).
func (s *PlaybookRunServiceImpl) shouldAutoArchiveChannel(run *PlaybookRun) bool {
	return run.AutoArchiveChannel && run.ChannelCreatedByRun && run.ChannelID != ""
}

// deleteChannelByID archives (soft-deletes) the given channel. Returns true on success.
func (s *PlaybookRunServiceImpl) deleteChannelByID(channelID string, logger *logrus.Entry) bool {
	if err := s.pluginAPI.Channel.Delete(channelID); err != nil {
		logger.WithError(err).Warn("failed to archive channel")
		return false
	}
	return true
}

// restoreChannelByID clears DeleteAt on the given channel (un-archives it).
// NOTE: Get→mutate→Update is not atomic. Channel.Update sends the full channel object, so any
// concurrent channel property edit (display name, purpose) made between Get and Update will be
// silently overwritten. This is acceptable as a best-effort operation until the plugin API
// exposes a dedicated RestoreChannel method.
func (s *PlaybookRunServiceImpl) restoreChannelByID(channelID string, logger *logrus.Entry) bool {
	ch, err := s.pluginAPI.Channel.Get(channelID)
	if err != nil {
		logger.WithError(err).Warn("failed to get channel for un-archive")
		return false
	}
	if ch.DeleteAt == 0 {
		return false
	}
	ch.DeleteAt = 0
	if err := s.pluginAPI.Channel.Update(ch); err != nil {
		logger.WithError(err).Warn("failed to un-archive channel")
		return false
	}
	return true
}

// autoArchiveChannelOnFinish persists AutoArchivedChannel, archives the channel, and records the
// timeline event. Returns the (possibly updated) run. See shouldAutoArchiveChannel for the guard.
func (s *PlaybookRunServiceImpl) autoArchiveChannelOnFinish(run *PlaybookRun, playbookRunID, userID string, endAt int64, logger *logrus.Entry) *PlaybookRun {
	// Persist the flag first so that if the archive call fails and we reset the flag,
	// the worst-case double-failure leaves AutoArchivedChannel=true in the DB (safe: the
	// next restore will call restoreChannelByID which no-ops on an already-active channel
	// and clears the flag). The old "archive first, persist second" order could leave the
	// channel permanently archived with AutoArchivedChannel=false.
	run.AutoArchivedChannel = true
	updatedRun, err := s.store.UpdatePlaybookRun(run)
	if err != nil {
		logger.WithError(err).Warn("failed to persist AutoArchivedChannel flag; skipping channel archive")
		return run
	}
	run = updatedRun

	if !s.deleteChannelByID(run.ChannelID, logger.WithField("context", "auto-archive on run finish")) {
		run.AutoArchivedChannel = false
		if resetRun, resetErr := s.store.UpdatePlaybookRun(run); resetErr != nil {
			// Flag is true but channel is not archived. The next restore will call
			// restoreChannelByID, which returns alreadyActive=true for an active
			// channel and clears the flag as a no-op — safe recovery path.
			logger.WithField("channel_id", run.ChannelID).
				WithError(resetErr).Error("failed to reset AutoArchivedChannel after archive failure — flag is true but channel not archived; next restore will clear it")
		} else {
			run = resetRun
		}
		return run
	}

	archiveEvent := &TimelineEvent{
		PlaybookRunID: playbookRunID,
		CreateAt:      endAt + 1,
		EventAt:       endAt + 1,
		EventType:     ChannelArchived,
		SubjectUserID: userID,
	}
	if _, err := s.store.CreateTimelineEvent(archiveEvent); err != nil {
		logger.WithError(err).Warn("failed to create channel_archived timeline event")
	}
	return run
}

// updateAllChecklistsAndItemsTimestamps sets the UpdateAt field for all checklist items in the given checklists
func updateAllChecklistsAndItemsTimestamps(checklists []Checklist, now int64) {
	for i := range checklists {
		checklist := &checklists[i]
		checklist.UpdateAt = now
		for j := range checklist.Items {
			checklist.Items[j].UpdateAt = now
		}
	}
}

// updateChecklistItemTimestamp updates the timestamp field (UpdateAt) for a checklist item
// This should be called whenever a checklist item is modified to ensure proper incremental sync
func updateChecklistItemTimestamp(item *ChecklistItem, timestamp int64) {
	if timestamp == 0 {
		timestamp = model.GetMillis()
	}
	item.UpdateAt = timestamp
}

// updateChecklistAndItemTimestamp updates both a checklist item and its parent checklist timestamp
// This ensures proper synchronization of both the item and its parent checklist
func updateChecklistAndItemTimestamp(checklist *Checklist, item *ChecklistItem, timestamp int64) {
	if timestamp == 0 {
		timestamp = model.GetMillis()
	}
	// Update the item timestamp using the existing function
	updateChecklistItemTimestamp(item, timestamp)
	// Update the parent checklist timestamp
	checklist.UpdateAt = timestamp
}

func (s *PlaybookRunServiceImpl) ToggleRetrospectiveEnabled(playbookRunID, userID string, enabled bool) error {
	auditRec := plugin.MakeAuditRecord("togglePlaybookRunRetrospective", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)
	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "retrospectiveEnabled", enabled)

	playbookRunToModify, err := s.GetPlaybookRun(playbookRunID)
	if err != nil {
		wrappedErr := errors.Wrapf(err, "failed to retrieve playbook run (runID: %s)", playbookRunID)
		auditRec.AddErrorDesc(wrappedErr.Error())
		return wrappedErr
	}

	channel, err := s.pluginAPI.Channel.Get(playbookRunToModify.ChannelID)
	if err != nil {
		wrappedErr := errors.Wrapf(err, "failed to get channel for run (runID: %s)", playbookRunID)
		auditRec.AddErrorDesc(wrappedErr.Error())
		return wrappedErr
	}
	if channel.DeleteAt > 0 && !IsSystemAdmin(userID, s.pluginAPI) {
		wrappedErr := errors.Wrap(ErrChannelArchived, "cannot toggle retrospective for an archived channel")
		auditRec.AddErrorDesc(wrappedErr.Error())
		return wrappedErr
	}

	model.AddEventParameterToAuditRec(auditRec, "currentlyEnabled", playbookRunToModify.RetrospectiveEnabled)

	if enabled == playbookRunToModify.RetrospectiveEnabled {
		auditRec.Success()
		auditRec.AddEventResultState(*playbookRunToModify)
		return nil
	}

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRunToModify.Clone()
	}

	updateAt := model.GetMillis()
	playbookRunToModify.RetrospectiveEnabled = enabled

	playbookRunToModify, err = s.store.UpdatePlaybookRun(playbookRunToModify)
	if err != nil {
		wrappedErr := errors.Wrapf(err, "failed to update RetrospectiveEnabled for playbook run (runID: %s)", playbookRunID)
		auditRec.AddErrorDesc(wrappedErr.Error())
		return wrappedErr
	}

	reminderKey := RetrospectivePrefix + playbookRunID

	// Scheduler side-effects: disabling cancels any pending reminder; re-enabling on a finished,
	// unpublished run restarts it so the owner still gets prompted.
	if !enabled {
		s.scheduler.Cancel(reminderKey)
	} else if s.licenseChecker.RetrospectiveAllowed() &&
		playbookRunToModify.CurrentStatus == StatusFinished &&
		playbookRunToModify.RetrospectivePublishedAt == 0 {
		// Reminder/scheduler errors are intentionally non-fatal: the toggle has already
		// been persisted to the DB. Failure here means the owner won't be automatically
		// prompted, but the retrospective is still enabled and can be submitted manually.
		if remErr := s.postRetrospectiveReminder(playbookRunToModify, false); remErr != nil {
			s.pluginAPI.Log.Error("failed to post retrospective reminder after re-enable", "runID", playbookRunID, "error", remErr.Error())
		}
		if playbookRunToModify.RetrospectiveReminderIntervalSeconds != 0 {
			if remErr := s.SetReminder(reminderKey, time.Duration(playbookRunToModify.RetrospectiveReminderIntervalSeconds)*time.Second); remErr != nil {
				s.pluginAPI.Log.Error("failed to restart retrospective reminder after re-enable", "runID", playbookRunID, "error", remErr.Error())
			}
		}
	}

	eventType := RetrospectiveEnabled
	if !enabled {
		eventType = RetrospectiveDisabled
	}
	if _, err = s.store.CreateTimelineEvent(&TimelineEvent{
		PlaybookRunID: playbookRunID,
		CreateAt:      updateAt,
		EventAt:       updateAt,
		EventType:     eventType,
		SubjectUserID: userID,
	}); err != nil {
		auditRec.AddErrorDesc(err.Error())
		return errors.Wrap(err, "failed to create timeline event")
	}

	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, nil, userID)

	auditRec.Success()
	model.AddEventParameterToAuditRec(auditRec, "updateAt", updateAt)
	auditRec.AddEventResultState(*playbookRunToModify)

	return nil
}

// GraphqlUpdate updates fields based on a setmap.
// userID is the acting user and is recorded on the audit record.
func (s *PlaybookRunServiceImpl) GraphqlUpdate(id, userID string, setmap map[string]interface{}) error {
	if len(setmap) == 0 {
		return nil
	}

	auditRec := plugin.MakeAuditRecord("graphqlUpdatePlaybookRun", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	auditRec.Actor.UserId = userID
	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", id)

	fieldNames := make([]string, 0, len(setmap))
	for fieldName := range setmap {
		fieldNames = append(fieldNames, fieldName)
	}
	model.AddEventParameterToAuditRec(auditRec, "fieldsUpdated", strings.Join(fieldNames, ","))

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		var err error
		originalRun, err = s.GetPlaybookRun(id)
		if err != nil {
			err := errors.Wrapf(err, "failed to retrieve playbook run (runID: %s) before GraphQL update", id)
			auditRec.AddErrorDesc(err.Error())
			return err
		}
		originalRun = originalRun.Clone()
	}

	now := model.GetMillis()
	if checklists, ok := setmap["Checklists"].([]Checklist); ok {
		updateAllChecklistsAndItemsTimestamps(checklists, now)
		model.AddEventParameterToAuditRec(auditRec, "checklistsUpdated", len(checklists))
	}

	setmap["UpdateAt"] = now

	if err := s.store.GraphqlUpdate(id, setmap); err != nil {
		err := errors.Wrapf(err, "failed to execute GraphQL update for playbook run (runID: %s) with fields [%s]", id, strings.Join(fieldNames, ","))
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	// Get the updated playbook run state after changes
	currentRun, err := s.GetPlaybookRun(id)
	if err != nil {
		err := errors.Wrapf(err, "failed to retrieve updated playbook run (runID: %s) after GraphQL update", id)
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	s.sendPlaybookRunObjectUpdatedWS(id, originalRun, currentRun)

	// Mark success and add result state for audit
	auditRec.Success()
	model.AddEventParameterToAuditRec(auditRec, "updateAt", now)
	auditRec.AddEventResultState(*currentRun)

	return nil
}

func (s *PlaybookRunServiceImpl) postRetrospectiveReminder(playbookRun *PlaybookRun, isInitial bool) error {
	retrospectiveURL := getRunRetrospectiveURL("", playbookRun.ID)

	attachments := []*model.MessageAttachment{
		{
			Actions: []*model.PostAction{
				{
					Type: "button",
					Name: "No Retrospective",
					Integration: &model.PostActionIntegration{
						URL: fmt.Sprintf("/plugins/%s/api/v0/runs/%s/no-retrospective-button",
							s.configService.GetManifest().Id,
							playbookRun.ID),
					},
				},
			},
		},
	}

	customPostType := "custom_retro_rem"
	if isInitial {
		customPostType = "custom_retro_rem_first"
	}

	if _, err := s.poster.PostCustomMessageWithAttachmentsf(playbookRun.ChannelID, customPostType, attachments, "@channel Reminder to [fill out the retrospective](%s).", retrospectiveURL); err != nil {
		return errors.Wrap(err, "failed to post retro reminder to channel")
	}

	return nil
}

// GetPlaybookRun gets a playbook run by ID. Returns error if it could not be found.
func (s *PlaybookRunServiceImpl) GetPlaybookRun(playbookRunID string) (*PlaybookRun, error) {
	playbookRun, err := s.store.GetPlaybookRun(playbookRunID)
	if err != nil {
		return nil, err
	}

	// Default to empty slices
	playbookRun.PropertyFields = []PropertyField{}
	playbookRun.PropertyValues = []PropertyValue{}

	if s.licenseChecker.PlaybookAttributesAllowed() {
		propertyFields, err := s.propertyService.GetRunPropertyFields(playbookRunID)
		if err != nil {
			return nil, errors.Wrap(err, "failed to get run property fields")
		}
		playbookRun.PropertyFields = propertyFields

		propertyValues, err := s.propertyService.GetRunPropertyValues(playbookRunID)
		if err != nil {
			return nil, errors.Wrap(err, "failed to get run property values")
		}
		playbookRun.PropertyValues = propertyValues
	}

	playbookRun.ComputeTaskProgress()

	return playbookRun, nil
}

// GetPlaybookRunMetadata gets ancillary metadata about a playbook run.
func (s *PlaybookRunServiceImpl) GetPlaybookRunMetadata(playbookRunID string, hasChannelAccess bool) (*Metadata, error) {
	playbookRun, err := s.GetPlaybookRun(playbookRunID)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to retrieve playbook run '%s'", playbookRunID)
	}

	// For DM/GM runs, TeamID is empty - get team name only if TeamID is present
	teamName := ""
	if playbookRun.TeamID != "" {
		team, err := s.pluginAPI.Team.Get(playbookRun.TeamID)
		if err != nil {
			return nil, errors.Wrapf(err, "failed to retrieve team id '%s'", playbookRun.TeamID)
		}
		teamName = team.Name
	}

	numParticipants, err := s.store.GetHistoricalPlaybookRunParticipantsCount(playbookRun.ChannelID)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to get the count of playbook run members for channel id '%s'", playbookRun.ChannelID)
	}

	followers, err := s.GetFollowers(playbookRunID)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to get followers of playbook run %s", playbookRunID)
	}

	metadata := &Metadata{
		TeamName:        teamName,
		Followers:       followers,
		NumParticipants: numParticipants,
	}

	// Return early if user doesn't have channel access
	if !hasChannelAccess {
		return metadata, nil
	}

	// Get channel details only if user has channel access
	channel, err := s.pluginAPI.Channel.Get(playbookRun.ChannelID)
	if err != nil {
		s.pluginAPI.Log.Warn("failed to retrieve channel id", "channel_id", playbookRun.ChannelID)
		return metadata, nil
	}

	if channel != nil {
		metadata.ChannelName = channel.Name
		metadata.ChannelDisplayName = channel.DisplayName
		metadata.TotalPosts = channel.TotalMsgCount
	}
	return metadata, nil
}

// GetPlaybookRunsForChannelByUser get the playbookRuns list associated with this channel and user.
func (s *PlaybookRunServiceImpl) GetPlaybookRunsForChannelByUser(channelID string, userID string) ([]PlaybookRun, error) {
	result, err := s.store.GetPlaybookRuns(
		RequesterInfo{
			UserID: userID,
		},

		PlaybookRunFilterOptions{
			ChannelID: channelID,
			Statuses:  []string{StatusInProgress},
			Page:      0,
			PerPage:   1000,
			Sort:      SortByCreateAt,
			Direction: DirectionDesc,
			Types:     []string{RunTypePlaybook, RunTypeChannelChecklist},
		},
	)

	if err != nil {
		return nil, err
	}
	return result.Items, nil
}

// GetOwners returns all the owners of the playbook runs selected by options
func (s *PlaybookRunServiceImpl) GetOwners(requesterInfo RequesterInfo, options PlaybookRunFilterOptions) ([]OwnerInfo, error) {
	owners, err := s.store.GetOwners(requesterInfo, options)
	if err != nil {
		return nil, errors.Wrap(err, "can't get owners from the store")
	}

	// System admin can see fullname no matter the settings
	if IsSystemAdmin(requesterInfo.UserID, s.pluginAPI) {
		return owners, nil
	}
	// If ShowFullName is true return owners info unedited
	showFullName := s.pluginAPI.Configuration.GetConfig().PrivacySettings.ShowFullName
	if showFullName != nil && *showFullName {
		return owners, nil
	}
	// Remove names otherwise
	for k, o := range owners {
		o.FirstName = ""
		o.LastName = ""
		owners[k] = o
	}
	return owners, nil
}

// IsOwner returns true if the userID is the owner for playbookRunID.
func (s *PlaybookRunServiceImpl) IsOwner(playbookRunID, userID string) bool {
	playbookRun, err := s.GetPlaybookRun(playbookRunID)
	if err != nil {
		return false
	}
	return playbookRun.OwnerUserID == userID
}

// ChangeOwner processes a request from userID to change the owner for playbookRunID
// to ownerID. Changing to the same ownerID is a no-op.
func (s *PlaybookRunServiceImpl) ChangeOwner(playbookRunID, userID, ownerID string) error {
	auditRec := plugin.MakeAuditRecord("changePlaybookRunOwner", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	// Add parameters and context
	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)
	model.AddEventParameterToAuditRec(auditRec, "newOwnerID", ownerID)
	playbookRunToModify, err := s.GetPlaybookRun(playbookRunID)
	if err != nil {
		return err
	}

	// Add current run context to audit
	model.AddEventParameterToAuditRec(auditRec, "currentOwnerID", playbookRunToModify.OwnerUserID)
	model.AddEventParameterToAuditRec(auditRec, "teamID", playbookRunToModify.TeamID)

	if playbookRunToModify.OwnerUserID == ownerID {
		auditRec.Success()
		auditRec.AddEventResultState(*playbookRunToModify)
		return nil
	}

	var oldOwner *model.User
	if playbookRunToModify.OwnerUserID != "" {
		oldOwner, err = s.pluginAPI.User.Get(playbookRunToModify.OwnerUserID)
		if err != nil {
			s.pluginAPI.Log.Warn("failed to resolve previous owner; proceeding with owner change", "user_id", playbookRunToModify.OwnerUserID, "err", err.Error())
		}
	}
	newOwner, err := s.pluginAPI.User.Get(ownerID)
	if err != nil {
		return errors.Wrapf(err, "failed to to resolve user %s", ownerID)
	}
	subjectUser, err := s.pluginAPI.User.Get(userID)
	if err != nil {
		return errors.Wrapf(err, "failed to to resolve user %s", userID)
	}

	// Validate that the new owner is a member of the run's team/channel before assigning.
	// AddParticipants silently skips non-members; setting OwnerUserID to a non-member
	// with OwnerGroupOnlyActions enabled would lock the run for all other participants.
	if playbookRunToModify.TeamID == "" {
		if _, memberErr := s.pluginAPI.Channel.GetMember(playbookRunToModify.ChannelID, ownerID); memberErr != nil {
			return errors.Wrap(ErrInvalidOwner, fmt.Sprintf("user %s is not a member of the run's channel and cannot be set as owner", newOwner.Username))
		}
	} else {
		if !IsMemberOfTeam(ownerID, playbookRunToModify.TeamID, s.pluginAPI) {
			return errors.Wrap(ErrInvalidOwner, fmt.Sprintf("user %s is not a member of the run's team and cannot be set as owner", newOwner.Username))
		}
	}

	// add owner as user
	_, err = s.AddParticipants(playbookRunID, []string{ownerID}, userID, false, false)
	if err != nil {
		return errors.Wrap(err, "failed to add owner as a participant")
	}

	// Snapshot AFTER AddParticipants so the WS diff only includes the owner change.
	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRunToModify.Clone()
	}

	// Collect item titles before mutation so we can emit AssigneeChanged events per re-assigned task.
	var ownerRoleItemTitles []string
	for _, cl := range playbookRunToModify.Checklists {
		for _, item := range cl.Items {
			if item.AssigneeType == AssigneeTypeOwner && item.AssigneeID != ownerID {
				ownerRoleItemTitles = append(ownerRoleItemTitles, item.Title)
			}
		}
	}

	playbookRunToModify.OwnerUserID = ownerID
	resolveOwnerRoleAssignments(playbookRunToModify.Checklists, ownerID)
	if _, err = s.store.UpdatePlaybookRun(playbookRunToModify); err != nil {
		return errors.Wrapf(err, "failed to update playbook run owner")
	}

	oldOwnerUsername := ""
	if oldOwner != nil {
		oldOwnerUsername = oldOwner.Username
	}

	// Emit one AssigneeChanged timeline event per task that was re-assigned due to the owner change.
	reassignedAt := model.GetMillis()
	for _, title := range ownerRoleItemTitles {
		taskEvent := &TimelineEvent{
			PlaybookRunID: playbookRunID,
			CreateAt:      reassignedAt,
			EventAt:       reassignedAt,
			EventType:     AssigneeChanged,
			Summary:       fmt.Sprintf("changed assignee of checklist item **%s** from **@%s** to **@%s**", stripmd.Strip(title), oldOwnerUsername, newOwner.Username),
			SubjectUserID: userID,
		}
		if _, teErr := s.store.CreateTimelineEvent(taskEvent); teErr != nil {
			logrus.WithError(teErr).WithField("playbook_run_id", playbookRunID).Warn("failed to create AssigneeChanged event for owner role task")
		}
	}

	// Do we send a DM to the new owner?
	if ownerID != userID {
		msg := fmt.Sprintf("@%s changed the owner for run: [%s](%s) from **@%s** to **@%s**",
			subjectUser.Username, playbookRunToModify.Name, GetRunDetailsRelativeURL(playbookRunToModify.ID),
			oldOwnerUsername, newOwner.Username)
		// DM notification to new owner is best-effort: a delivery failure must not abort the owner change.
		if err = s.poster.DM(ownerID, &model.Post{Message: msg}); err != nil {
			logrus.WithError(err).WithField("playbook_run_id", playbookRunID).Warn("failed to send DM to new owner in ChangeOwner")
		}
	}

	eventTime := model.GetMillis()
	event := &TimelineEvent{
		PlaybookRunID: playbookRunID,
		CreateAt:      eventTime,
		EventAt:       eventTime,
		EventType:     OwnerChanged,
		Summary:       fmt.Sprintf("@%s to @%s", oldOwnerUsername, newOwner.Username),
		SubjectUserID: ownerID,
		CreatorUserID: userID,
	}

	createdEvent, err := s.store.CreateTimelineEvent(event)
	if err != nil {
		return errors.Wrap(err, "failed to create timeline event")
	}
	playbookRunToModify.TimelineEvents = append(playbookRunToModify.TimelineEvents, *createdEvent)

	// Re-read the run to pick up any changes from AddParticipants before sending the WS event.
	// Use the service-level GetPlaybookRun (not store-level) so PropertyFields/PropertyValues
	// are populated — otherwise DetectChangedFields sees them as removed and sends null to the
	// frontend, wiping the property data that the AssigneeDropdown needs to resolve Run User assignees.
	updatedRun, err := s.GetPlaybookRun(playbookRunID)
	if err != nil {
		logrus.WithError(err).WithField("playbook_run_id", playbookRunID).Warn("failed to re-read playbook run after ChangeOwner for WS event")
		updatedRun = playbookRunToModify
	}
	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, updatedRun)

	// Mark success and add result state for audit
	auditRec.Success()
	if oldOwner != nil {
		model.AddEventParameterToAuditRec(auditRec, "oldOwnerId", oldOwner.Id)
	}
	model.AddEventParameterToAuditRec(auditRec, "newOwnerId", newOwner.Id)
	model.AddEventParameterToAuditRec(auditRec, "changeTimestamp", eventTime)
	auditRec.AddEventResultState(*updatedRun)

	return nil
}

func (s *PlaybookRunServiceImpl) modifyCheckedState(playbookRunID, userID, newState string, target *checklistTarget, opts ...ModifyCheckedStateOptions) error {
	auditRec := plugin.MakeAuditRecord("modifyChecklistItemState", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	// Add parameters and context
	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)
	model.AddEventParameterToAuditRec(auditRec, "newState", newState)
	model.AddEventParameterToAuditRec(auditRec, "checklistNumber", target.checklistNumber)
	model.AddEventParameterToAuditRec(auditRec, "itemNumber", target.itemNumber)

	playbookRunToModify, checklistNumber, itemNumber, err := s.checklistItemTargetVerify(playbookRunID, target)
	if err != nil {
		return err
	}

	if !IsValidChecklistItemIndex(playbookRunToModify.Checklists, checklistNumber, itemNumber) {
		return errors.New("invalid checklist item indicies")
	}

	itemToCheck := playbookRunToModify.Checklists[checklistNumber].Items[itemNumber]

	// Add current context to audit
	model.AddEventParameterToAuditRec(auditRec, "taskTitle", itemToCheck.Title)
	model.AddEventParameterToAuditRec(auditRec, "currentState", itemToCheck.State)

	if err = checkTaskStateAllowed(playbookRunToModify, itemToCheck.State, newState); err != nil {
		return err
	}

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRunToModify.Clone()
	}

	var requirementValues map[string]string
	var blockedReason string
	var blockedByUserIDs []string
	if len(opts) > 0 {
		requirementValues = opts[0].RequirementValues
		blockedReason = strings.TrimSpace(opts[0].BlockedReason)
		blockedByUserIDs = opts[0].BlockedByUserIDs
	}

	if newState == ChecklistItemStateBlocked && newState != itemToCheck.State {
		blockedByUserIDs, err = s.validateBlock(playbookRunToModify, itemToCheck, blockedReason, blockedByUserIDs)
		if err != nil {
			return err
		}
	}

	requirementsChanged := false
	if len(itemToCheck.Requirements) > 0 && requirementValues != nil {
		reqs := make([]TaskRequirement, len(itemToCheck.Requirements))
		copy(reqs, itemToCheck.Requirements)
		itemToCheck.Requirements = reqs
		for i := range itemToCheck.Requirements {
			if val, ok := requirementValues[itemToCheck.Requirements[i].ID]; ok {
				if itemToCheck.Requirements[i].Value != val {
					itemToCheck.Requirements[i].Value = val
					requirementsChanged = true
				}
			}
		}
		if err := ValidateTaskRequirements(itemToCheck.Requirements); err != nil {
			return errors.Wrap(ErrMalformedPlaybookRun, err.Error())
		}
	}

	// Always require all fields when the item is closed while beta features are enabled,
	// including re-saving an already-closed item. Saving values alone (open state) may leave fields empty.
	if newState == ChecklistItemStateClosed && len(itemToCheck.Requirements) > 0 && s.configService.IsTaskRequirementsEnabled() {
		for _, req := range itemToCheck.Requirements {
			if strings.TrimSpace(req.Value) == "" {
				return errors.Wrap(ErrMalformedPlaybookRun, "all task requirements must be filled before checking off")
			}
		}
	}

	if newState == itemToCheck.State && !requirementsChanged {
		auditRec.Success()
		return nil
	}

	if err := checkAssigneeOnlyComplete(itemToCheck, userID); err != nil {
		return err
	}

	stateChanged := newState != itemToCheck.State
	timestamp := model.GetMillis()

	action := taskStateAction(itemToCheck.State, newState)
	if !stateChanged && requirementsChanged {
		action = taskStateActionRequirementsUpdated
	}

	var stateChanges []ChecklistItemStateChange
	var assignedToBlocker, handedBack bool
	if stateChanged {
		fromState := itemToCheck.State
		itemToCheck.State = newState
		itemToCheck.StateModified = timestamp
		itemToCheck.BlockedReason = ""
		itemToCheck.BlockedByUserIDs = nil
		if newState == ChecklistItemStateBlocked {
			itemToCheck.BlockedReason = blockedReason
			itemToCheck.BlockedByUserIDs = blockedByUserIDs
			assignedToBlocker = assignToBlocker(&itemToCheck, timestamp)
		} else if fromState == ChecklistItemStateBlocked {
			handedBack = handBackFromBlocker(&itemToCheck, playbookRunToModify, timestamp)
		}
		if newState == ChecklistItemStateSkipped {
			// Keeps this endpoint a strict superset of SkipChecklistItem, which is the only other way to
			// set LastSkipped. Deliberately not cleared on restore: the field means "last time this was
			// skipped", and the delete_at wire alias is what makes it look like a deletion marker.
			itemToCheck.LastSkipped = timestamp
		}
		stateChanges = append(stateChanges, newChecklistItemStateChange(playbookRunID, userID, playbookRunToModify.Checklists[checklistNumber], itemToCheck, fromState, timestamp))
	}
	updateChecklistAndItemTimestamp(&playbookRunToModify.Checklists[checklistNumber], &itemToCheck, timestamp)
	playbookRunToModify.Checklists[checklistNumber].Items[itemNumber] = itemToCheck

	_, err = s.store.UpdatePlaybookRunWithStateChanges(playbookRunToModify, stateChanges)
	if err != nil {
		return errors.Wrapf(err, "failed to update playbook run, is now in inconsistent state")
	}

	if err := s.createTaskStateModifiedEvent(playbookRunID, userID, action, itemToCheck, timestamp); err != nil {
		return err
	}
	if assignedToBlocker || handedBack {
		s.createBlockAssigneeEvent(playbookRunID, userID, itemToCheck, handedBack)
	}
	if assignedToBlocker {
		s.addAssigneeParticipantAndDM(playbookRunID, userID, itemToCheck.AssigneeID, playbookRunToModify.ParticipantIDs, playbookRunToModify.OwnerUserID, "")
	}
	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, nil)

	if action == taskStateActionBlock {
		s.notifyBlockedBy(playbookRunToModify, userID, itemToCheck)
	}

	// Mark success and add result state for audit
	auditRec.Success()
	model.AddEventParameterToAuditRec(auditRec, "action", action)
	model.AddEventParameterToAuditRec(auditRec, "finalState", newState)
	auditRec.AddEventResultState(*playbookRunToModify)

	return nil
}

// ToggleCheckedState checks or unchecks the specified checklist item
func (s *PlaybookRunServiceImpl) ToggleCheckedState(playbookRunID, userID string, checklistNumber, itemNumber int) error {
	auditRec := plugin.MakeAuditRecord("toggleChecklistItemState", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	// Add parameters and context
	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)
	model.AddEventParameterToAuditRec(auditRec, "checklistNumber", checklistNumber)
	model.AddEventParameterToAuditRec(auditRec, "itemNumber", itemNumber)
	playbookRunToModify, err := s.checklistItemParamsVerify(playbookRunID, userID, checklistNumber, itemNumber)
	if err != nil {
		return err
	}

	if !IsValidChecklistItemIndex(playbookRunToModify.Checklists, checklistNumber, itemNumber) {
		return errors.New("invalid checklist item indices")
	}

	item := playbookRunToModify.Checklists[checklistNumber].Items[itemNumber]

	// Add current context to audit
	model.AddEventParameterToAuditRec(auditRec, "taskTitle", item.Title)
	model.AddEventParameterToAuditRec(auditRec, "currentState", item.State)

	isOpen := item.State == ChecklistItemStateOpen
	newState := ChecklistItemStateOpen
	if isOpen {
		newState = ChecklistItemStateClosed
	}

	model.AddEventParameterToAuditRec(auditRec, "newState", newState)

	// Mark success (ModifyCheckedState handles the actual operation)
	auditRec.Success()

	return s.ModifyCheckedState(playbookRunID, userID, newState, checklistNumber, itemNumber)
}

// taskStateAction names the transition from one item state to another for the timeline.
func taskStateAction(fromState, toState string) string {
	switch {
	case toState == ChecklistItemStateOpen && fromState == ChecklistItemStateSkipped:
		return taskStateActionRestore
	case toState == ChecklistItemStateOpen:
		return taskStateActionUncheck
	case toState == ChecklistItemStateSkipped:
		return taskStateActionSkip
	case toState == ChecklistItemStateBlocked:
		return taskStateActionBlock
	case toState == ChecklistItemStateInProgress && fromState == ChecklistItemStateBlocked:
		return taskStateActionUnblock
	case toState == ChecklistItemStateInProgress:
		return taskStateActionStart
	default:
		return taskStateActionCheck
	}
}

// validateBlock checks that the item may move to the blocked state with the given reason and
// returns the deduplicated users it is blocked by.
func (s *PlaybookRunServiceImpl) validateBlock(run *PlaybookRun, item ChecklistItem, reason string, blockedByUserIDs []string) ([]string, error) {
	if item.State != ChecklistItemStateOpen && item.State != ChecklistItemStateInProgress {
		return nil, errors.Wrap(ErrMalformedPlaybookRun, "only open or started tasks can be blocked")
	}
	if reason == "" {
		return nil, errors.Wrap(ErrMalformedPlaybookRun, "a reason is required to block a task")
	}
	if utf8.RuneCountInString(reason) > MaxBlockedReasonLength {
		return nil, errors.Wrapf(ErrMalformedPlaybookRun, "blocked reason exceeds maximum length of %d characters", MaxBlockedReasonLength)
	}

	var userIDs []string
	seen := make(map[string]bool)
	for _, userID := range blockedByUserIDs {
		if seen[userID] {
			continue
		}
		seen[userID] = true
		userIDs = append(userIDs, userID)
	}
	if len(userIDs) > MaxBlockedByUsers {
		return nil, errors.Wrapf(ErrMalformedPlaybookRun, "a task can be blocked by at most %d users", MaxBlockedByUsers)
	}
	for _, userID := range userIDs {
		user, err := s.pluginAPI.User.Get(userID)
		if err != nil || user.DeleteAt != 0 || user.IsBot {
			return nil, errors.Wrapf(ErrMalformedPlaybookRun, "user %s cannot be set as blocking the task", userID)
		}
	}
	if len(userIDs) > 0 {
		viewers := s.permissions.FilterRunViewers(userIDs, run)
		for _, userID := range userIDs {
			if !slices.Contains(viewers, userID) {
				return nil, errors.Wrapf(ErrMalformedPlaybookRun, "user %s cannot view this run, so cannot be set as blocking the task", userID)
			}
		}
	}
	return userIDs, nil
}

// checkAssigneeOnlyComplete returns ErrAssigneeOnlyComplete when the item is locked to its
// assignee and the acting user is not that assignee. Unassigned locked items are not restricted.
func checkAssigneeOnlyComplete(item ChecklistItem, userID string) error {
	if !item.AssigneeOnlyComplete || item.AssigneeID == "" || item.AssigneeID == userID {
		return nil
	}
	if item.BlockHandback != nil && item.BlockHandback.AssigneeID == userID {
		return nil
	}
	return ErrAssigneeOnlyComplete
}

// checkAssigneeOnlyChangeAssignee returns ErrAssigneeOnlyChangeAssignee when the item is locked
// to an assignee and the acting user is neither that assignee nor the run owner.
// Locked but unassigned items are not restricted.
func checkAssigneeOnlyChangeAssignee(item ChecklistItem, userID, ownerUserID string) error {
	if !item.AssigneeOnlyComplete || item.AssigneeID == "" {
		return nil
	}
	if userID == ownerUserID {
		return nil
	}
	if item.AssigneeID == userID {
		return nil
	}
	return ErrAssigneeOnlyChangeAssignee
}

func itemHasAssignee(item ChecklistItem) bool {
	if item.AssigneeID != "" {
		return true
	}
	return item.AssigneeType == AssigneeTypeOwner ||
		item.AssigneeType == AssigneeTypeCreator ||
		item.AssigneeType == AssigneeTypePropertyUser ||
		(item.AssigneeType == AssigneeTypeGroup && item.AssigneeGroupID != "")
}

// validateChecklistItemAssignee rejects malformed assignee settings on a checklist item written
// through a bulk path (AddChecklist/AddChecklistItem) rather than the dedicated assignee endpoints.
// Group assignees are validated the same way SetGroupAssignee validates them, so a bulk write can't
// persist an unknown or non-referenceable group.
func (s *PlaybookRunServiceImpl) validateChecklistItemAssignee(item ChecklistItem) error {
	return ValidateChecklistItemAssignee(item, s.pluginAPI.Group.Get)
}

// ValidateChecklistItemAssignee rejects malformed assignee settings on a checklist item written
// outside the dedicated assignee setters — the run bulk paths (AddChecklist/AddChecklistItem) and
// playbook create/update/import. getGroup resolves a group by ID (pass pluginAPI.Group.Get). Group
// assignees are validated the same way SetGroupAssignee validates them, so no path can persist an
// unknown or non-referenceable group, or an unenforceable completion lock on a group.
func ValidateChecklistItemAssignee(item ChecklistItem, getGroup func(groupID string) (*model.Group, error)) error {
	if !IsValidAssigneeType(item.AssigneeType) {
		return errors.Wrapf(ErrMalformedPlaybookRun, "invalid assignee type %q", item.AssigneeType)
	}
	if item.AssigneeType != AssigneeTypeGroup {
		return nil
	}
	if item.AssigneeOnlyComplete {
		return errors.Wrap(ErrMalformedPlaybookRun, "assignee-only completion is not supported for group-assigned tasks")
	}
	if item.AssigneeID != "" {
		// A bulk write could otherwise persist a group item that still carries a user assignee,
		// which would surface the task in that user's digest even though they aren't a member.
		return errors.Wrap(ErrMalformedPlaybookRun, "group-assigned tasks cannot also have a user assignee")
	}
	if item.AssigneeGroupID == "" {
		return errors.Wrap(ErrMalformedPlaybookRun, "group assignee requires a group id")
	}
	group, err := getGroup(item.AssigneeGroupID)
	if err != nil {
		return errors.Wrapf(ErrMalformedPlaybookRun, "failed to resolve assignee group %s", item.AssigneeGroupID)
	}
	if !group.AllowReference {
		return errors.Wrap(ErrMalformedPlaybookRun, "assignee group does not allow references")
	}
	return nil
}

// SetAssigneeOnlyComplete sets whether only the assignee may check/uncheck the checklist item.
func (s *PlaybookRunServiceImpl) SetAssigneeOnlyComplete(playbookRunID, userID string, checklistNumber, itemNumber int, assigneeOnlyComplete bool) error {
	auditRec := plugin.MakeAuditRecord("setChecklistItemAssigneeOnlyComplete", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)
	model.AddEventParameterToAuditRec(auditRec, "checklistNumber", checklistNumber)
	model.AddEventParameterToAuditRec(auditRec, "itemNumber", itemNumber)
	model.AddEventParameterToAuditRec(auditRec, "assigneeOnlyComplete", assigneeOnlyComplete)

	playbookRunToModify, err := s.checklistItemParamsVerify(playbookRunID, userID, checklistNumber, itemNumber)
	if err != nil {
		return err
	}

	itemToCheck := &playbookRunToModify.Checklists[checklistNumber].Items[itemNumber]
	model.AddEventParameterToAuditRec(auditRec, "taskTitle", itemToCheck.Title)

	if itemToCheck.AssigneeOnlyComplete == assigneeOnlyComplete {
		auditRec.Success()
		return nil
	}

	// Assignee-only completion restricts the lock to a single assignee user; a group has no single
	// assignee, so the lock could never be enforced. Reject it rather than store an inert lock.
	if assigneeOnlyComplete && itemToCheck.AssigneeType == AssigneeTypeGroup {
		return errors.Wrap(ErrMalformedPlaybookRun, "assignee-only completion is not supported for group-assigned tasks")
	}

	if assigneeOnlyComplete && !itemHasAssignee(*itemToCheck) {
		return ErrAssigneeRequiredForLock
	}

	// When already locked, only the assignee or run owner may change (including unlock) the lock.
	if err := checkAssigneeOnlyChangeAssignee(*itemToCheck, userID, playbookRunToModify.OwnerUserID); err != nil {
		return err
	}

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRunToModify.Clone()
	}

	itemToCheck.AssigneeOnlyComplete = assigneeOnlyComplete
	updateChecklistAndItemTimestamp(&playbookRunToModify.Checklists[checklistNumber], itemToCheck, 0)

	playbookRunToModify, err = s.store.UpdatePlaybookRun(playbookRunToModify)
	if err != nil {
		return errors.Wrapf(err, "failed to update playbook run; it is now in an inconsistent state")
	}

	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, nil)

	auditRec.Success()
	auditRec.AddEventResultState(*playbookRunToModify)

	return nil
}

// SetAssignee sets the assignee for the specified checklist item
// Idempotent, will not perform any actions if the checklist item is already assigned to assigneeID
func (s *PlaybookRunServiceImpl) SetAssignee(playbookRunID, userID, assigneeID string, checklistNumber, itemNumber int) error {
	auditRec := plugin.MakeAuditRecord("setChecklistItemAssignee", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	// Add parameters and context
	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)
	model.AddEventParameterToAuditRec(auditRec, "assigneeID", assigneeID)
	model.AddEventParameterToAuditRec(auditRec, "checklistNumber", checklistNumber)
	model.AddEventParameterToAuditRec(auditRec, "itemNumber", itemNumber)
	playbookRunToModify, err := s.checklistItemParamsVerify(playbookRunID, userID, checklistNumber, itemNumber)
	if err != nil {
		return err
	}

	itemToCheck := &playbookRunToModify.Checklists[checklistNumber].Items[itemNumber]

	// Add current context to audit
	model.AddEventParameterToAuditRec(auditRec, "taskTitle", itemToCheck.Title)
	model.AddEventParameterToAuditRec(auditRec, "currentAssigneeID", itemToCheck.AssigneeID)

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRunToModify.Clone()
	}

	// Only skip the store write if BOTH the assignee AND the type are already correct.
	// If AssigneeType is still a role-based value ("owner"/"creator"), we MUST fall through
	// to the store write to persist the clear.
	if applyAssigneeUpdate(itemToCheck, assigneeID) && (assigneeID != "" || !itemToCheck.AssigneeOnlyComplete) {
		auditRec.Success()
		return nil
	}

	if err := checkAssigneeOnlyChangeAssignee(*itemToCheck, userID, playbookRunToModify.OwnerUserID); err != nil {
		return err
	}

	newAssigneeUserAtMention := noAssigneeName
	if assigneeID != "" {
		var newUser *model.User
		newUser, err = s.pluginAPI.User.Get(assigneeID)
		if err != nil {
			return errors.Wrapf(err, "failed to resolve user %s", assigneeID)
		}
		newAssigneeUserAtMention = "@" + newUser.Username
	}

	oldAssigneeUserAtMention := noAssigneeName
	if itemToCheck.AssigneeID != "" {
		var oldUser *model.User
		oldUser, err = s.pluginAPI.User.Get(itemToCheck.AssigneeID)
		if err != nil {
			return errors.Wrapf(err, "failed to resolve user %s", itemToCheck.AssigneeID)
		}
		oldAssigneeUserAtMention = "@" + oldUser.Username
	}

	itemToCheck.AssigneeID = assigneeID
	if assigneeID == "" {
		itemToCheck.AssigneeOnlyComplete = false
	}
	timestamp := model.GetMillis()
	itemToCheck.AssigneeModified = timestamp
	updateChecklistAndItemTimestamp(&playbookRunToModify.Checklists[checklistNumber], itemToCheck, timestamp)

	playbookRunToModify, err = s.store.UpdatePlaybookRun(playbookRunToModify)
	if err != nil {
		return errors.Wrapf(err, "failed to update playbook run; it is now in an inconsistent state")
	}

	var dmMsg string
	if assigneeID != "" && assigneeID != userID {
		if subjectUser, userErr := s.pluginAPI.User.Get(userID); userErr != nil {
			s.pluginAPI.Log.Warn("failed to get user for assignee DM", "user_id", userID, "err", userErr.Error())
		} else {
			runURL := fmt.Sprintf("[%s](%s?from=dm_assignedtask)\n", playbookRunToModify.Name, GetRunDetailsRelativeURL(playbookRunID))
			dmMsg = fmt.Sprintf("@%s assigned you the task **%s** (previously assigned to %s) for the run: %s   #taskassigned",
				subjectUser.Username, stripmd.Strip(itemToCheck.Title), oldAssigneeUserAtMention, runURL)
		}
	}
	s.addAssigneeParticipantAndDM(playbookRunID, userID, assigneeID, playbookRunToModify.ParticipantIDs, playbookRunToModify.OwnerUserID, dmMsg)

	modifyMessage := fmt.Sprintf("changed assignee of checklist item **%s** from **%s** to **%s**",
		stripmd.Strip(itemToCheck.Title), oldAssigneeUserAtMention, newAssigneeUserAtMention)
	event := &TimelineEvent{
		PlaybookRunID: playbookRunID,
		CreateAt:      itemToCheck.AssigneeModified,
		EventAt:       itemToCheck.AssigneeModified,
		EventType:     AssigneeChanged,
		Summary:       modifyMessage,
		SubjectUserID: userID,
	}

	if _, err = s.store.CreateTimelineEvent(event); err != nil {
		return errors.Wrap(err, "failed to create timeline event")
	}

	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, nil)

	// Mark success and add result state for audit
	auditRec.Success()
	model.AddEventParameterToAuditRec(auditRec, "assigneeModified", itemToCheck.AssigneeModified)
	auditRec.AddEventResultState(*playbookRunToModify)

	return nil
}

// SetPropertyUserAssignee sets a checklist item's assignee to whoever the given User-type
// property field resolves to on this run.
func (s *PlaybookRunServiceImpl) SetPropertyUserAssignee(playbookRunID, userID string, checklistNumber, itemNumber int, propertyFieldID string) error {
	auditRec := plugin.MakeAuditRecord("setChecklistItemPropertyUserAssignee", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)
	model.AddEventParameterToAuditRec(auditRec, "propertyFieldID", propertyFieldID)
	model.AddEventParameterToAuditRec(auditRec, "checklistNumber", checklistNumber)
	model.AddEventParameterToAuditRec(auditRec, "itemNumber", itemNumber)

	if propertyFieldID == "" {
		return errors.Wrap(ErrMalformedPlaybookRun, "propertyFieldID must not be empty")
	}

	playbookRun, err := s.checklistItemParamsVerify(playbookRunID, userID, checklistNumber, itemNumber)
	if err != nil {
		return err
	}

	itemToCheck := &playbookRun.Checklists[checklistNumber].Items[itemNumber]
	model.AddEventParameterToAuditRec(auditRec, "taskTitle", itemToCheck.Title)

	// Find the run-level field that matches either by its own ID (run-level) or its parent ID
	// (playbook-level). Callers may pass either form.
	var runFieldID string
	var runFieldName string
	for _, pf := range playbookRun.PropertyFields {
		if pf.ID == propertyFieldID || pf.Attrs.ParentID == propertyFieldID {
			if pf.Type != model.PropertyFieldTypeUser {
				return errors.Wrap(ErrMalformedPlaybookRun, "property field is not of user type")
			}
			runFieldID = pf.ID
			runFieldName = pf.Name
			break
		}
	}
	if runFieldID == "" {
		return errors.Wrapf(ErrPropertyFieldNotOnRun, "property field %s not found on run", propertyFieldID)
	}

	var resolvedUserID string
	for _, pv := range playbookRun.PropertyValues {
		if pv.FieldID == runFieldID {
			resolvedUserID = extractUserIDFromPropertyValue(pv.Value)
			break
		}
	}
	if resolvedUserID == "" {
		s.pluginAPI.Log.Debug("property field has no user value set; task will be unassigned", "field_id", runFieldID, "run_id", playbookRunID)
	}

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRun.Clone()
	}

	noChangeNeeded := runFieldID == itemToCheck.AssigneePropertyFieldID &&
		itemToCheck.AssigneeType == AssigneeTypePropertyUser &&
		resolvedUserID == itemToCheck.AssigneeID
	if noChangeNeeded {
		auditRec.Success()
		return nil
	}

	if err := checkAssigneeOnlyChangeAssignee(*itemToCheck, userID, playbookRun.OwnerUserID); err != nil {
		return err
	}

	applyPropertyUserAssigneeUpdate(itemToCheck, runFieldID, resolvedUserID)

	timestamp := model.GetMillis()
	itemToCheck.AssigneeModified = timestamp
	updateChecklistAndItemTimestamp(&playbookRun.Checklists[checklistNumber], itemToCheck, timestamp)

	playbookRun, err = s.store.UpdatePlaybookRun(playbookRun)
	if err != nil {
		return errors.Wrapf(err, "failed to update playbook run; it is now in an inconsistent state")
	}

	if resolvedUserID != "" {
		runURL := fmt.Sprintf("[%s](%s?from=dm_assignedtask)\n", playbookRun.Name, GetRunDetailsRelativeURL(playbookRunID))
		var dmMessage string
		if actor, aErr := s.pluginAPI.User.Get(userID); aErr == nil {
			dmMessage = fmt.Sprintf("@%s assigned you the task **%s** for the run: %s   #taskassigned",
				actor.Username, stripmd.Strip(itemToCheck.Title), runURL)
		}
		s.addAssigneeParticipantAndDM(playbookRunID, userID, resolvedUserID, playbookRun.ParticipantIDs, playbookRun.OwnerUserID, dmMessage)
	}

	modifyMessage := fmt.Sprintf("set assignee of checklist item **%s** to property field %s", stripmd.Strip(itemToCheck.Title), runFieldName)
	event := &TimelineEvent{
		PlaybookRunID: playbookRunID,
		CreateAt:      timestamp,
		EventAt:       timestamp,
		EventType:     AssigneeChanged,
		Summary:       modifyMessage,
		SubjectUserID: userID,
	}
	if _, err = s.store.CreateTimelineEvent(event); err != nil {
		return errors.Wrap(err, "failed to create timeline event")
	}

	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, nil)

	auditRec.Success()
	model.AddEventParameterToAuditRec(auditRec, "assigneeModified", itemToCheck.AssigneeModified)
	auditRec.AddEventResultState(*playbookRun)

	return nil
}

// SetGroupAssignee assigns a checklist item to the group identified by groupID. The group must be a
// referenceable group (AllowReference); its members are added as run participants and each receives a
// task-assigned DM. Idempotent when the item is already assigned to the same group.
func (s *PlaybookRunServiceImpl) SetGroupAssignee(playbookRunID, userID string, checklistNumber, itemNumber int, groupID string) error {
	auditRec := plugin.MakeAuditRecord("setChecklistItemGroupAssignee", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)
	model.AddEventParameterToAuditRec(auditRec, "groupID", groupID)
	model.AddEventParameterToAuditRec(auditRec, "checklistNumber", checklistNumber)
	model.AddEventParameterToAuditRec(auditRec, "itemNumber", itemNumber)

	if groupID == "" {
		return errors.Wrap(ErrMalformedPlaybookRun, "groupID must not be empty")
	}

	group, err := s.pluginAPI.Group.Get(groupID)
	if err != nil {
		// An unknown/unresolvable group is a bad request, not a server error — map it to a client
		// error (handled as 400), matching ValidateChecklistItemAssignee.
		return errors.Wrapf(ErrMalformedPlaybookRun, "failed to resolve group %s: %s", groupID, err.Error())
	}
	if !group.AllowReference {
		return errors.Wrap(ErrMalformedPlaybookRun, "group does not allow references")
	}

	playbookRunToModify, err := s.checklistItemParamsVerify(playbookRunID, userID, checklistNumber, itemNumber)
	if err != nil {
		return err
	}

	itemToCheck := &playbookRunToModify.Checklists[checklistNumber].Items[itemNumber]
	model.AddEventParameterToAuditRec(auditRec, "taskTitle", itemToCheck.Title)

	if itemToCheck.AssigneeType == AssigneeTypeGroup && itemToCheck.AssigneeGroupID == groupID {
		// The assignment is unchanged, but an earlier attempt may have failed to add some
		// members as participants. Reconcile only members not yet in the run so a transient
		// add failure is repaired, without re-DMing members who were already added.
		var originalRun *PlaybookRun
		if s.configService.IsIncrementalUpdatesEnabled() {
			originalRun = playbookRunToModify.Clone()
		}
		if repairedRun := s.repairMissingGroupMembers(playbookRunToModify, userID, groupID, group.DisplayName, itemToCheck.Title); repairedRun != nil {
			// Broadcast the repaired membership so cached clients don't keep stale participant
			// and timeline data (the per-member Follow update captures its before-state after
			// the insert, so it omits the participant change).
			s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, repairedRun)
		}
		auditRec.Success()
		return nil
	}

	if err := checkAssigneeOnlyChangeAssignee(*itemToCheck, userID, playbookRunToModify.OwnerUserID); err != nil {
		return err
	}

	// Resolve members before committing so a membership-lookup failure aborts the whole assignment
	// (leaving it retryable) rather than persisting a group assignment that silently adds and
	// notifies no one.
	memberIDs, err := s.resolveGroupMemberIDs(groupID)
	if err != nil {
		return errors.Wrapf(err, "failed to resolve members of group %s", groupID)
	}

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRunToModify.Clone()
	}

	timestamp := model.GetMillis()
	itemToCheck.AssigneeType = AssigneeTypeGroup
	itemToCheck.AssigneeGroupID = groupID
	itemToCheck.AssigneeID = ""
	itemToCheck.AssigneePropertyFieldID = ""
	// Group tasks can't use assignee-only completion; clear any lock inherited from a prior
	// user/role assignee so a stale flag can't reactivate if the task is later reassigned.
	itemToCheck.AssigneeOnlyComplete = false
	itemToCheck.BlockHandback = nil
	itemToCheck.AssigneeModified = timestamp
	updateChecklistAndItemTimestamp(&playbookRunToModify.Checklists[checklistNumber], itemToCheck, timestamp)

	playbookRunToModify, err = s.store.UpdatePlaybookRun(playbookRunToModify)
	if err != nil {
		return errors.Wrapf(err, "failed to update playbook run; it is now in an inconsistent state")
	}

	dmMessage := s.groupAssigneeDMMessage(playbookRunToModify, userID, group.DisplayName, itemToCheck.Title)
	s.addGroupMemberParticipantsAndDM(playbookRunID, userID, memberIDs, playbookRunToModify.ParticipantIDs, playbookRunToModify.OwnerUserID, dmMessage)

	modifyMessage := fmt.Sprintf("set assignee of checklist item **%s** to group **%s**", stripmd.Strip(itemToCheck.Title), group.DisplayName)
	event := &TimelineEvent{
		PlaybookRunID: playbookRunID,
		CreateAt:      timestamp,
		EventAt:       timestamp,
		EventType:     AssigneeChanged,
		Summary:       modifyMessage,
		SubjectUserID: userID,
	}
	// The assignment is already committed and members/DMs were sent, so a timeline-event
	// failure must not drop the websocket update: a same-group retry no-ops at the
	// idempotency guard above and would never deliver it. Log and continue, matching how
	// owner reassignment treats a failed AssigneeChanged event.
	if _, err = s.store.CreateTimelineEvent(event); err != nil {
		logrus.WithError(err).WithField("playbook_run_id", playbookRunID).Warn("failed to create AssigneeChanged timeline event for group task")
	}

	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, nil)

	auditRec.Success()
	model.AddEventParameterToAuditRec(auditRec, "assigneeModified", itemToCheck.AssigneeModified)
	auditRec.AddEventResultState(*playbookRunToModify)

	return nil
}

// SetRoleAssignee sets a role-based assignee type ("owner" or "creator") for the specified checklist item.
func (s *PlaybookRunServiceImpl) SetRoleAssignee(playbookRunID, userID, assigneeType string, checklistNumber, itemNumber int) error {
	auditRec := plugin.MakeAuditRecord("setChecklistItemRoleAssignee", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)
	model.AddEventParameterToAuditRec(auditRec, "assigneeType", assigneeType)
	model.AddEventParameterToAuditRec(auditRec, "checklistNumber", checklistNumber)
	model.AddEventParameterToAuditRec(auditRec, "itemNumber", itemNumber)

	if assigneeType != AssigneeTypeOwner && assigneeType != AssigneeTypeCreator {
		return errors.Wrap(ErrMalformedPlaybookRun, "invalid role assignee type: must be 'owner' or 'creator'")
	}

	playbookRunToModify, err := s.checklistItemParamsVerify(playbookRunID, userID, checklistNumber, itemNumber)
	if err != nil {
		return err
	}

	itemToCheck := &playbookRunToModify.Checklists[checklistNumber].Items[itemNumber]
	model.AddEventParameterToAuditRec(auditRec, "taskTitle", itemToCheck.Title)

	// Resolve the concrete user ID for the role upfront so the idempotency check
	// can compare both the type AND the resolved ID — if the owner changed since
	// the role was last set, AssigneeType matches but AssigneeID is stale.
	var resolvedAssigneeID string
	switch assigneeType {
	case AssigneeTypeOwner:
		resolvedAssigneeID = playbookRunToModify.OwnerUserID
	case AssigneeTypeCreator:
		resolvedAssigneeID = playbookRunToModify.ReporterUserID
	}

	if itemToCheck.AssigneeType == assigneeType && itemToCheck.AssigneeID == resolvedAssigneeID && itemToCheck.AssigneePropertyFieldID == "" && itemToCheck.AssigneeGroupID == "" {
		auditRec.Success()
		return nil
	}

	if err := checkAssigneeOnlyChangeAssignee(*itemToCheck, userID, playbookRunToModify.OwnerUserID); err != nil {
		return err
	}

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRunToModify.Clone()
	}

	timestamp := model.GetMillis()
	itemToCheck.AssigneeType = assigneeType
	itemToCheck.AssigneeID = resolvedAssigneeID
	itemToCheck.AssigneePropertyFieldID = ""
	itemToCheck.AssigneeGroupID = ""
	itemToCheck.BlockHandback = nil
	itemToCheck.AssigneeModified = timestamp
	updateChecklistAndItemTimestamp(&playbookRunToModify.Checklists[checklistNumber], itemToCheck, timestamp)

	playbookRunToModify, err = s.store.UpdatePlaybookRun(playbookRunToModify)
	if err != nil {
		return errors.Wrapf(err, "failed to update playbook run; it is now in an inconsistent state")
	}

	var dmMsg string
	if resolvedAssigneeID != "" && resolvedAssigneeID != userID {
		if subjectUser, userErr := s.pluginAPI.User.Get(userID); userErr != nil {
			s.pluginAPI.Log.Warn("failed to get user for role assignee DM", "user_id", userID, "err", userErr.Error())
		} else {
			runURL := fmt.Sprintf("[%s](%s?from=dm_assignedtask)\n", playbookRunToModify.Name, GetRunDetailsRelativeURL(playbookRunID))
			dmMsg = fmt.Sprintf("@%s assigned you the task **%s** (as %s) for the run: %s   #taskassigned",
				subjectUser.Username, stripmd.Strip(itemToCheck.Title), assigneeType, runURL)
		}
	}
	s.addAssigneeParticipantAndDM(playbookRunID, userID, resolvedAssigneeID, playbookRunToModify.ParticipantIDs, playbookRunToModify.OwnerUserID, dmMsg)

	modifyMessage := fmt.Sprintf("set assignee of checklist item **%s** to %s", stripmd.Strip(itemToCheck.Title), assigneeType)
	event := &TimelineEvent{
		PlaybookRunID: playbookRunID,
		CreateAt:      timestamp,
		EventAt:       timestamp,
		EventType:     AssigneeChanged,
		Summary:       modifyMessage,
		SubjectUserID: userID,
	}
	if _, err = s.store.CreateTimelineEvent(event); err != nil {
		return errors.Wrap(err, "failed to create timeline event")
	}

	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, nil)

	auditRec.Success()
	model.AddEventParameterToAuditRec(auditRec, "assigneeModified", itemToCheck.AssigneeModified)
	auditRec.AddEventResultState(*playbookRunToModify)
	return nil
}

func (s *PlaybookRunServiceImpl) SetCommandToChecklistItem(playbookRunID, userID string, checklistNumber, itemNumber int, newCommand string) error {
	playbookRunToModify, err := s.checklistItemParamsVerify(playbookRunID, userID, checklistNumber, itemNumber)
	if err != nil {
		return err
	}

	if !IsValidChecklistItemIndex(playbookRunToModify.Checklists, checklistNumber, itemNumber) {
		return errors.New("invalid checklist item indices")
	}
	if err := s.validateRunCommand(playbookRunToModify, newCommand); err != nil {
		return err
	}

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRunToModify.Clone()
	}

	// CommandLastRun is reset to avoid misunderstandings when the command is changed but the date
	// of the previous run is set (and show rerun in the UI)
	if playbookRunToModify.Checklists[checklistNumber].Items[itemNumber].Command != newCommand {
		playbookRunToModify.Checklists[checklistNumber].Items[itemNumber].CommandLastRun = 0
	}
	playbookRunToModify.Checklists[checklistNumber].Items[itemNumber].Command = newCommand
	updateChecklistAndItemTimestamp(&playbookRunToModify.Checklists[checklistNumber], &playbookRunToModify.Checklists[checklistNumber].Items[itemNumber], 0)

	playbookRunToModify, err = s.store.UpdatePlaybookRun(playbookRunToModify)
	if err != nil {
		return errors.Wrapf(err, "failed to update playbook run")
	}

	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, playbookRunToModify)

	return nil
}

func (s *PlaybookRunServiceImpl) SetTaskActionsToChecklistItem(playbookRunID, userID string, checklistNumber, itemNumber int, taskActions []TaskAction) error {
	playbookRunToModify, err := s.checklistItemParamsVerify(playbookRunID, userID, checklistNumber, itemNumber)
	if err != nil {
		return err
	}

	if !IsValidChecklistItemIndex(playbookRunToModify.Checklists, checklistNumber, itemNumber) {
		return errors.New("invalid checklist item indices")
	}

	item := playbookRunToModify.Checklists[checklistNumber].Items[itemNumber]
	if err := ValidateRequirementsExclusiveOfTaskActions(item.Requirements, taskActions); err != nil {
		return errors.Wrap(ErrMalformedPlaybookRun, err.Error())
	}

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRunToModify.Clone()
	}

	playbookRunToModify.Checklists[checklistNumber].Items[itemNumber].TaskActions = taskActions
	updateChecklistAndItemTimestamp(&playbookRunToModify.Checklists[checklistNumber], &playbookRunToModify.Checklists[checklistNumber].Items[itemNumber], 0)

	if playbookRunToModify, err = s.store.UpdatePlaybookRun(playbookRunToModify); err != nil {
		return errors.Wrapf(err, "failed to update playbook run")
	}

	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, playbookRunToModify)

	return nil
}

// SetDueDate sets absolute due date timestamp for the specified checklist item
func (s *PlaybookRunServiceImpl) SetDueDate(playbookRunID, userID string, duedate int64, checklistNumber, itemNumber int) error {
	auditRec := plugin.MakeAuditRecord("setChecklistItemDueDate", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	// Add parameters and context
	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)
	model.AddEventParameterToAuditRec(auditRec, "duedate", duedate)
	model.AddEventParameterToAuditRec(auditRec, "checklistNumber", checklistNumber)
	model.AddEventParameterToAuditRec(auditRec, "itemNumber", itemNumber)
	playbookRunToModify, err := s.checklistItemParamsVerify(playbookRunID, userID, checklistNumber, itemNumber)
	if err != nil {
		return err
	}

	if !IsValidChecklistItemIndex(playbookRunToModify.Checklists, checklistNumber, itemNumber) {
		return errors.New("invalid checklist item indices")
	}

	itemToCheck := playbookRunToModify.Checklists[checklistNumber].Items[itemNumber]

	// Add current context to audit
	model.AddEventParameterToAuditRec(auditRec, "taskTitle", itemToCheck.Title)
	model.AddEventParameterToAuditRec(auditRec, "currentDueDate", itemToCheck.DueDate)

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRunToModify.Clone()
	}
	itemToCheck.DueDate = duedate
	updateChecklistAndItemTimestamp(&playbookRunToModify.Checklists[checklistNumber], &itemToCheck, 0)
	playbookRunToModify.Checklists[checklistNumber].Items[itemNumber] = itemToCheck

	playbookRunToModify, err = s.store.UpdatePlaybookRun(playbookRunToModify)
	if err != nil {
		return errors.Wrapf(err, "failed to update playbook run; it is now in an inconsistent state")
	}
	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, playbookRunToModify)

	// Mark success and add result state for audit
	auditRec.Success()
	model.AddEventParameterToAuditRec(auditRec, "finalDueDate", duedate)
	auditRec.AddEventResultState(*playbookRunToModify)

	return nil
}

func capAuditCommand(command string) string {
	if utf8.RuneCountInString(command) <= maxAuditCommandRunes {
		return command
	}
	return string([]rune(command)[:maxAuditCommandRunes])
}

// RunChecklistItemSlashCommand executes the slash command associated with the specified checklist
// item.
func (s *PlaybookRunServiceImpl) RunChecklistItemSlashCommand(playbookRunID, userID string, checklistNumber, itemNumber int) (result RunSlashCommandResult, retErr error) {
	auditRec := plugin.MakeAuditRecord("runChecklistItemSlashCommand", model.AuditStatusFail)
	defer func() {
		if retErr != nil {
			auditRec.AddErrorDesc(retErr.Error())
		}
		s.api.LogAuditRec(auditRec)
	}()
	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)
	model.AddEventParameterToAuditRec(auditRec, "checklistNumber", checklistNumber)
	model.AddEventParameterToAuditRec(auditRec, "itemNumber", itemNumber)

	playbookRun, err := s.checklistItemParamsVerify(playbookRunID, userID, checklistNumber, itemNumber)
	if err != nil {
		return RunSlashCommandResult{}, err
	}

	if !CanPostToChannel(userID, playbookRun.ChannelID, s.pluginAPI) {
		return RunSlashCommandResult{}, errors.Wrapf(ErrNoPermissions, "user `%s` does not have permission to post in run channel `%s`", userID, playbookRun.ChannelID)
	}

	if !IsValidChecklistItemIndex(playbookRun.Checklists, checklistNumber, itemNumber) {
		return RunSlashCommandResult{}, errors.New("invalid checklist item indices")
	}

	itemToRun := playbookRun.Checklists[checklistNumber].Items[itemNumber]
	if strings.TrimSpace(itemToRun.Command) == "" {
		return RunSlashCommandResult{}, errors.New("no slash command associated with this checklist item")
	}
	model.AddEventParameterToAuditRec(auditRec, "commandTemplate", capAuditCommand(itemToRun.Command))

	command, err := s.resolveSlashCommandForRun(itemToRun.Command, playbookRun)
	if err != nil {
		if errors.Is(err, ErrSlashCommandVariable) {
			s.poster.EphemeralPost(userID, playbookRun.ChannelID, &model.Post{Message: err.Error()})
		}
		return RunSlashCommandResult{}, err
	}

	cmdResponse, err := s.pluginAPI.SlashCommand.Execute(&model.CommandArgs{
		Command:   command,
		UserId:    userID,
		TeamId:    playbookRun.TeamID,
		ChannelId: playbookRun.ChannelID,
	})
	if err == pluginapi.ErrNotFound {
		trigger := strings.Fields(command)[0]
		s.poster.EphemeralPost(userID, playbookRun.ChannelID, &model.Post{Message: fmt.Sprintf("Failed to find slash command **%s**", trigger)})

		return RunSlashCommandResult{}, errors.Wrap(err, "failed to find slash command")
	} else if err != nil {
		s.poster.EphemeralPost(userID, playbookRun.ChannelID, &model.Post{Message: fmt.Sprintf("Failed to execute slash command **%s**", command)})

		return RunSlashCommandResult{}, errors.Wrap(err, "failed to run slash command")
	}
	auditRec.Success()
	model.AddEventParameterToAuditRec(auditRec, "resolvedCommand", capAuditCommand(command))

	// Fetch the playbook run again, in case the slash command actually changed the run
	// (e.g. `/playbook owner`).
	playbookRun, err = s.GetPlaybookRun(playbookRunID)
	if err != nil {
		return RunSlashCommandResult{}, errors.Wrapf(err, "failed to retrieve playbook run after running slash command")
	}

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRun.Clone()
	}

	// Record the last (successful) run time.
	timestamp := model.GetMillis()
	playbookRun.Checklists[checklistNumber].Items[itemNumber].CommandLastRun = timestamp
	updateChecklistAndItemTimestamp(&playbookRun.Checklists[checklistNumber], &playbookRun.Checklists[checklistNumber].Items[itemNumber], timestamp)

	var updatedRun *PlaybookRun
	updatedRun, err = s.store.UpdatePlaybookRun(playbookRun)
	if err != nil {
		return RunSlashCommandResult{}, errors.Wrapf(err, "failed to update playbook run recording run of slash command")
	}

	eventTime := model.GetMillis()
	event := &TimelineEvent{
		PlaybookRunID: playbookRunID,
		CreateAt:      eventTime,
		EventAt:       eventTime,
		EventType:     RanSlashCommand,
		Summary:       fmt.Sprintf("ran the slash command: `%s`", command),
		SubjectUserID: userID,
	}

	if _, err = s.store.CreateTimelineEvent(event); err != nil {
		return RunSlashCommandResult{}, errors.Wrap(err, "failed to create timeline event")
	}
	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, updatedRun)

	return RunSlashCommandResult{TriggerID: cmdResponse.TriggerId, Command: command}, nil
}

func (s *PlaybookRunServiceImpl) DuplicateChecklistItem(playbookRunID, userID string, checklistNumber, itemNumber int) error {
	playbookRunToModify, err := s.checklistParamsVerify(playbookRunID, userID, checklistNumber)
	if err != nil {
		return err
	}

	if !IsValidChecklistItemIndex(playbookRunToModify.Checklists, checklistNumber, itemNumber) {
		return errors.New("invalid checklist item indices")
	}

	checklistItem := playbookRunToModify.Checklists[checklistNumber].Items[itemNumber]
	checklistItem.ID = ""
	updateChecklistAndItemTimestamp(&playbookRunToModify.Checklists[checklistNumber], &checklistItem, 0)

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRunToModify.Clone()
	}

	playbookRunToModify.Checklists[checklistNumber].Items = append(
		playbookRunToModify.Checklists[checklistNumber].Items[:itemNumber+1],
		playbookRunToModify.Checklists[checklistNumber].Items[itemNumber:]...)
	playbookRunToModify.Checklists[checklistNumber].Items[itemNumber+1] = checklistItem

	playbookRunToModify, err = s.store.UpdatePlaybookRun(playbookRunToModify)
	if err != nil {
		return errors.Wrapf(err, "failed to update playbook run")
	}

	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, playbookRunToModify)

	return nil
}

// AddChecklist adds a checklist to the specified run
func (s *PlaybookRunServiceImpl) AddChecklist(playbookRunID, userID string, checklist Checklist) error {
	auditRec := plugin.MakeAuditRecord("addChecklistToPlaybookRun", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	// Add parameters and context
	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)
	model.AddEventParameterToAuditRec(auditRec, "checklistTitle", checklist.Title)
	model.AddEventParameterToAuditRec(auditRec, "checklistItemCount", len(checklist.Items))

	playbookRunToModify, err := s.GetPlaybookRun(playbookRunID)
	if err != nil {
		err := errors.Wrapf(err, "failed to retrieve playbook run (runID: %s) for adding checklist '%s'", playbookRunID, checklist.Title)
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	// Add current context to audit
	model.AddEventParameterToAuditRec(auditRec, "currentChecklistCount", len(playbookRunToModify.Checklists))

	for _, item := range checklist.Items {
		if err := ValidateChecklistItemTitle(item.Title); err != nil {
			auditRec.AddErrorDesc(err.Error())
			return err
		}
		if err := ValidateTaskRequirements(item.Requirements); err != nil {
			err := errors.Wrap(ErrMalformedPlaybookRun, err.Error())
			auditRec.AddErrorDesc(err.Error())
			return err
		}
		if err := ValidateRequirementsExclusiveOfTaskActions(item.Requirements, item.TaskActions); err != nil {
			err := errors.Wrap(ErrMalformedPlaybookRun, err.Error())
			auditRec.AddErrorDesc(err.Error())
			return err
		}
		if err := s.validateRunCommand(playbookRunToModify, item.Command); err != nil {
			auditRec.AddErrorDesc(err.Error())
			return err
		}
		if err := s.validateChecklistItemAssignee(item); err != nil {
			auditRec.AddErrorDesc(err.Error())
			return err
		}
	}

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRunToModify.Clone()
	}
	timestamp := model.GetMillis()
	updateAllChecklistsAndItemsTimestamps([]Checklist{checklist}, timestamp)

	playbookRunToModify.Checklists = append(playbookRunToModify.Checklists, checklist)

	playbookRunToModify, err = s.store.UpdatePlaybookRun(playbookRunToModify)
	if err != nil {
		err := errors.Wrapf(err, "failed to update playbook run '%s' after adding checklist '%s'", playbookRunID, checklist.Title)
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, playbookRunToModify)

	// Mark success and add result state for audit
	auditRec.Success()
	model.AddEventParameterToAuditRec(auditRec, "finalChecklistCount", len(playbookRunToModify.Checklists))
	model.AddEventParameterToAuditRec(auditRec, "timestamp", timestamp)
	auditRec.AddEventResultState(*playbookRunToModify)

	return nil
}

// DuplicateChecklist duplicates a checklist
func (s *PlaybookRunServiceImpl) DuplicateChecklist(playbookRunID, userID string, checklistNumber int) error {
	playbookRunToModify, err := s.checklistParamsVerify(playbookRunID, userID, checklistNumber)
	if err != nil {
		return err
	}

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRunToModify.Clone()
	}

	duplicate := playbookRunToModify.Checklists[checklistNumber].Clone()

	// Clear IDs so populateChecklistIDs will generate new ones to prevent conflicts
	duplicate.ID = ""
	for i := range duplicate.Items {
		duplicate.Items[i].ID = ""
	}

	timestamp := model.GetMillis()
	updateAllChecklistsAndItemsTimestamps([]Checklist{duplicate}, timestamp)

	playbookRunToModify.Checklists = append(playbookRunToModify.Checklists, duplicate)

	playbookRunToModify, err = s.store.UpdatePlaybookRun(playbookRunToModify)
	if err != nil {
		return errors.Wrapf(err, "failed to update playbook run")
	}

	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, playbookRunToModify)

	return nil
}

// RemoveChecklist removes the specified checklist
func (s *PlaybookRunServiceImpl) RemoveChecklist(playbookRunID, userID string, checklistNumber int) error {
	auditRec := plugin.MakeAuditRecord("removeChecklistFromPlaybookRun", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	// Add parameters and context
	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)
	model.AddEventParameterToAuditRec(auditRec, "checklistNumber", checklistNumber)
	playbookRunToModify, err := s.checklistParamsVerify(playbookRunID, userID, checklistNumber)
	if err != nil {
		err := errors.Wrapf(err, "failed to verify checklist parameters for removal (runID: %s, checklistNumber: %d)", playbookRunID, checklistNumber)
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	// Add current context to audit
	checklistToRemove := playbookRunToModify.Checklists[checklistNumber]
	if playbookRunToModify.PhaseOverrideChecklistID != "" && playbookRunToModify.PhaseOverrideChecklistID == checklistToRemove.ID {
		err := errors.Wrap(ErrPhasePinned, "move the phase to another task list first")
		auditRec.AddErrorDesc(err.Error())
		return err
	}
	model.AddEventParameterToAuditRec(auditRec, "checklistTitle", checklistToRemove.Title)
	model.AddEventParameterToAuditRec(auditRec, "checklistItemCount", len(checklistToRemove.Items))
	model.AddEventParameterToAuditRec(auditRec, "currentChecklistCount", len(playbookRunToModify.Checklists))

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRunToModify.Clone()
	}

	playbookRunToModify.Checklists = append(playbookRunToModify.Checklists[:checklistNumber], playbookRunToModify.Checklists[checklistNumber+1:]...)

	runName := playbookRunToModify.Name
	playbookRunToModify, err = s.store.UpdatePlaybookRun(playbookRunToModify)
	if err != nil {
		err := errors.Wrapf(err, "failed to update playbook run '%s' after removing checklist '%s'", runName, checklistToRemove.Title)
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, playbookRunToModify)

	// Mark success and add result state for audit
	auditRec.Success()
	model.AddEventParameterToAuditRec(auditRec, "finalChecklistCount", len(playbookRunToModify.Checklists))
	model.AddEventParameterToAuditRec(auditRec, "removedChecklistTitle", checklistToRemove.Title)
	auditRec.AddEventResultState(*playbookRunToModify)

	return nil
}

// RenameChecklist adds a checklist to the specified run
func (s *PlaybookRunServiceImpl) RenameChecklist(playbookRunID, userID string, checklistNumber int, newTitle string) error {
	auditRec := plugin.MakeAuditRecord("renameChecklistInPlaybookRun", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	// Add parameters and context
	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)
	model.AddEventParameterToAuditRec(auditRec, "checklistNumber", checklistNumber)
	model.AddEventParameterToAuditRec(auditRec, "newTitle", newTitle)
	playbookRunToModify, err := s.checklistParamsVerify(playbookRunID, userID, checklistNumber)
	if err != nil {
		err := errors.Wrapf(err, "failed to verify checklist parameters for rename (runID: %s, checklistNumber: %d)", playbookRunID, checklistNumber)
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	// Prevent renaming checklists in finished runs
	if playbookRunToModify.CurrentStatus == StatusFinished {
		err := errors.Wrap(ErrPlaybookRunNotActive, "cannot rename checklist in a finished run")
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	// Add current context to audit
	currentChecklist := playbookRunToModify.Checklists[checklistNumber]
	model.AddEventParameterToAuditRec(auditRec, "currentTitle", currentChecklist.Title)

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRunToModify.Clone()
	}

	playbookRunToModify.Checklists[checklistNumber].Title = newTitle
	playbookRunToModify.Checklists[checklistNumber].UpdateAt = model.GetMillis()

	runName := playbookRunToModify.Name
	playbookRunToModify, err = s.store.UpdatePlaybookRun(playbookRunToModify)
	if err != nil {
		err := errors.Wrapf(err, "failed to update playbook run '%s' after renaming checklist from '%s' to '%s'", runName, currentChecklist.Title, newTitle)
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, playbookRunToModify)

	// Mark success and add result state for audit
	auditRec.Success()
	model.AddEventParameterToAuditRec(auditRec, "finalTitle", newTitle)
	auditRec.AddEventResultState(*playbookRunToModify)

	return nil
}

// AddChecklistItem adds an item to the specified checklist
func (s *PlaybookRunServiceImpl) AddChecklistItem(playbookRunID, userID string, checklistNumber int, checklistItem ChecklistItem) error {
	auditRec := plugin.MakeAuditRecord("addItemToChecklist", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	// Add parameters and context
	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)
	model.AddEventParameterToAuditRec(auditRec, "checklistNumber", checklistNumber)
	model.AddEventParameterToAuditRec(auditRec, "itemTitle", checklistItem.Title)
	model.AddEventParameterToAuditRec(auditRec, "itemCommand", checklistItem.Command)
	playbookRunToModify, err := s.checklistParamsVerify(playbookRunID, userID, checklistNumber)
	if err != nil {
		err := errors.Wrapf(err, "failed to verify checklist parameters for adding item (runID: %s, checklistNumber: %d)", playbookRunID, checklistNumber)
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	// Add current context to audit
	currentChecklist := playbookRunToModify.Checklists[checklistNumber]
	model.AddEventParameterToAuditRec(auditRec, "checklistTitle", currentChecklist.Title)
	model.AddEventParameterToAuditRec(auditRec, "currentItemCount", len(currentChecklist.Items))

	if err := ValidateChecklistItemTitle(checklistItem.Title); err != nil {
		auditRec.AddErrorDesc(err.Error())
		return err
	}
	if err := ValidateTaskRequirements(checklistItem.Requirements); err != nil {
		err := errors.Wrap(ErrMalformedPlaybookRun, err.Error())
		auditRec.AddErrorDesc(err.Error())
		return err
	}
	if err := ValidateRequirementsExclusiveOfTaskActions(checklistItem.Requirements, checklistItem.TaskActions); err != nil {
		err := errors.Wrap(ErrMalformedPlaybookRun, err.Error())
		auditRec.AddErrorDesc(err.Error())
		return err
	}
	if err := s.validateRunCommand(playbookRunToModify, checklistItem.Command); err != nil {
		auditRec.AddErrorDesc(err.Error())
		return err
	}
	if err := s.validateChecklistItemAssignee(checklistItem); err != nil {
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRunToModify.Clone()
	}

	updateChecklistAndItemTimestamp(&playbookRunToModify.Checklists[checklistNumber], &checklistItem, 0)
	playbookRunToModify.Checklists[checklistNumber].Items = append(playbookRunToModify.Checklists[checklistNumber].Items, checklistItem)

	runName := playbookRunToModify.Name
	playbookRunToModify, err = s.store.UpdatePlaybookRun(playbookRunToModify)
	if err != nil {
		err := errors.Wrapf(err, "failed to update playbook run '%s' after adding item '%s' to checklist '%s'", runName, checklistItem.Title, currentChecklist.Title)
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, playbookRunToModify)

	// Mark success and add result state for audit
	auditRec.Success()
	model.AddEventParameterToAuditRec(auditRec, "finalItemCount", len(playbookRunToModify.Checklists[checklistNumber].Items))
	auditRec.AddEventResultState(*playbookRunToModify)

	return nil
}

// RemoveChecklistItem removes the item at the given index from the given checklist
func (s *PlaybookRunServiceImpl) RemoveChecklistItem(playbookRunID, userID string, checklistNumber, itemNumber int) error {
	auditRec := plugin.MakeAuditRecord("removeItemFromChecklist", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	// Add parameters and context
	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)
	model.AddEventParameterToAuditRec(auditRec, "checklistNumber", checklistNumber)
	model.AddEventParameterToAuditRec(auditRec, "itemNumber", itemNumber)
	playbookRunToModify, err := s.checklistItemParamsVerify(playbookRunID, userID, checklistNumber, itemNumber)
	if err != nil {
		err := errors.Wrapf(err, "failed to verify checklist item parameters for removal (runID: %s, checklistNumber: %d, itemNumber: %d)", playbookRunID, checklistNumber, itemNumber)
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	// Add current context to audit
	currentChecklist := playbookRunToModify.Checklists[checklistNumber]
	itemToRemove := currentChecklist.Items[itemNumber]
	model.AddEventParameterToAuditRec(auditRec, "checklistTitle", currentChecklist.Title)
	model.AddEventParameterToAuditRec(auditRec, "itemTitle", itemToRemove.Title)
	model.AddEventParameterToAuditRec(auditRec, "currentItemCount", len(currentChecklist.Items))

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRunToModify.Clone()
	}
	playbookRunToModify.Checklists[checklistNumber].Items = append(
		playbookRunToModify.Checklists[checklistNumber].Items[:itemNumber],
		playbookRunToModify.Checklists[checklistNumber].Items[itemNumber+1:]...,
	)

	playbookRunToModify.Checklists[checklistNumber].UpdateAt = model.GetMillis()

	runName := playbookRunToModify.Name
	playbookRunToModify, err = s.store.UpdatePlaybookRun(playbookRunToModify)
	if err != nil {
		err := errors.Wrapf(err, "failed to update playbook run '%s' after removing item '%s' from checklist '%s'", runName, itemToRemove.Title, currentChecklist.Title)
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, playbookRunToModify)

	// Mark success and add result state for audit
	auditRec.Success()
	model.AddEventParameterToAuditRec(auditRec, "finalItemCount", len(playbookRunToModify.Checklists[checklistNumber].Items))
	model.AddEventParameterToAuditRec(auditRec, "removedItemTitle", itemToRemove.Title)
	auditRec.AddEventResultState(*playbookRunToModify)

	return nil
}

func (s *PlaybookRunServiceImpl) skipChecklist(playbookRunID, userID string, target *checklistTarget) error {
	playbookRunToModify, checklistNumber, _, err := s.checklistTargetVerify(playbookRunID, target)
	if err != nil {
		return err
	}
	if err = checkTaskStateAllowed(playbookRunToModify, ChecklistItemStateOpen, ChecklistItemStateSkipped); err != nil {
		return err
	}

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRunToModify.Clone()
	}

	timestamp := model.GetMillis()
	checklist := &playbookRunToModify.Checklists[checklistNumber]
	var stateChanges []ChecklistItemStateChange
	for itemNumber := range checklist.Items {
		item := &checklist.Items[itemNumber]
		item.LastSkipped = timestamp
		if item.State == ChecklistItemStateSkipped {
			continue
		}
		fromState := item.State
		item.State = ChecklistItemStateSkipped
		item.StateModified = timestamp
		item.BlockedReason = ""
		item.BlockedByUserIDs = nil
		handBackFromBlocker(item, playbookRunToModify, timestamp)
		stateChanges = append(stateChanges, newChecklistItemStateChange(playbookRunID, userID, *checklist, *item, fromState, timestamp))
	}
	updateAllChecklistsAndItemsTimestamps([]Checklist{*checklist}, timestamp)

	playbookRunToModify, err = s.store.UpdatePlaybookRunWithStateChanges(playbookRunToModify, stateChanges)
	if err != nil {
		return errors.Wrapf(err, "failed to update playbook run")
	}

	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, playbookRunToModify)

	return nil
}

func (s *PlaybookRunServiceImpl) restoreChecklist(playbookRunID, userID string, target *checklistTarget) error {
	playbookRunToModify, checklistNumber, _, err := s.checklistTargetVerify(playbookRunID, target)
	if err != nil {
		return err
	}

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRunToModify.Clone()
	}

	timestamp := model.GetMillis()
	checklist := &playbookRunToModify.Checklists[checklistNumber]
	var stateChanges []ChecklistItemStateChange
	for itemNumber := range checklist.Items {
		item := &checklist.Items[itemNumber]
		if item.State == ChecklistItemStateOpen {
			continue
		}
		fromState := item.State
		item.State = ChecklistItemStateOpen
		item.StateModified = timestamp
		item.BlockedReason = ""
		item.BlockedByUserIDs = nil
		handBackFromBlocker(item, playbookRunToModify, timestamp)
		stateChanges = append(stateChanges, newChecklistItemStateChange(playbookRunID, userID, *checklist, *item, fromState, timestamp))
	}
	updateAllChecklistsAndItemsTimestamps([]Checklist{*checklist}, timestamp)

	playbookRunToModify, err = s.store.UpdatePlaybookRunWithStateChanges(playbookRunToModify, stateChanges)
	if err != nil {
		return errors.Wrapf(err, "failed to update playbook run")
	}

	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, playbookRunToModify)

	return nil
}

func (s *PlaybookRunServiceImpl) skipChecklistItem(playbookRunID, userID string, target *checklistTarget) error {
	auditRec := plugin.MakeAuditRecord("skipChecklistItem", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	// Add parameters and context
	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)
	model.AddEventParameterToAuditRec(auditRec, "checklistNumber", target.checklistNumber)
	model.AddEventParameterToAuditRec(auditRec, "itemNumber", target.itemNumber)

	playbookRunToModify, checklistNumber, itemNumber, err := s.checklistItemTargetVerify(playbookRunID, target)
	if err != nil {
		return err
	}

	itemToSkip := &playbookRunToModify.Checklists[checklistNumber].Items[itemNumber]

	// Add current context to audit
	model.AddEventParameterToAuditRec(auditRec, "taskTitle", itemToSkip.Title)
	model.AddEventParameterToAuditRec(auditRec, "currentState", itemToSkip.State)

	if err = checkTaskStateAllowed(playbookRunToModify, itemToSkip.State, ChecklistItemStateSkipped); err != nil {
		return err
	}

	if itemToSkip.State == ChecklistItemStateSkipped {
		auditRec.Success()
		return nil
	}

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRunToModify.Clone()
	}

	timestamp := model.GetMillis()
	fromState := itemToSkip.State
	itemToSkip.LastSkipped = timestamp
	itemToSkip.State = ChecklistItemStateSkipped
	itemToSkip.StateModified = timestamp
	itemToSkip.BlockedReason = ""
	itemToSkip.BlockedByUserIDs = nil
	handedBack := handBackFromBlocker(itemToSkip, playbookRunToModify, timestamp)
	updateChecklistAndItemTimestamp(&playbookRunToModify.Checklists[checklistNumber], itemToSkip, timestamp)

	skippedItem := *itemToSkip
	stateChanges := []ChecklistItemStateChange{
		newChecklistItemStateChange(playbookRunID, userID, playbookRunToModify.Checklists[checklistNumber], skippedItem, fromState, timestamp),
	}
	playbookRunToModify, err = s.store.UpdatePlaybookRunWithStateChanges(playbookRunToModify, stateChanges)
	if err != nil {
		return errors.Wrapf(err, "failed to update playbook run")
	}

	if err := s.createTaskStateModifiedEvent(playbookRunID, userID, taskStateActionSkip, skippedItem, timestamp); err != nil {
		return err
	}
	if handedBack {
		s.createBlockAssigneeEvent(playbookRunID, userID, skippedItem, true)
	}

	// Pass a nil current run so the run is refetched and the WS payload carries the timeline event
	// created just above; passing the in-memory run would broadcast a stale event list.
	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, nil)

	// Mark success and add result state for audit
	auditRec.Success()
	model.AddEventParameterToAuditRec(auditRec, "action", taskStateActionSkip)
	model.AddEventParameterToAuditRec(auditRec, "finalState", ChecklistItemStateSkipped)
	auditRec.AddEventResultState(*playbookRunToModify)

	return nil
}

// createTaskStateModifiedEvent records a task_state_modified timeline event for a checklist item
// state change, so clients can attribute the change to a user and a time. action must be one of the
// taskStateAction constants.
func (s *PlaybookRunServiceImpl) createTaskStateModifiedEvent(playbookRunID, userID, action string, item ChecklistItem, timestamp int64) error {
	title := stripmd.Strip(item.Title)

	detailsJSON, err := json.Marshal(TaskStateModifiedDetails{
		Action:           action,
		Task:             title,
		ItemID:           item.ID,
		BlockedReason:    item.BlockedReason,
		BlockedByUserIDs: item.BlockedByUserIDs,
	})
	if err != nil {
		return errors.Wrap(err, "failed to encode timeline event details")
	}

	event := &TimelineEvent{
		PlaybookRunID: playbookRunID,
		CreateAt:      timestamp,
		EventAt:       timestamp,
		EventType:     TaskStateModified,
		Summary:       fmt.Sprintf("%s checklist item **%v**", taskStatePastTense[action], title),
		SubjectUserID: userID,
		Details:       string(detailsJSON),
	}

	if _, err := s.store.CreateTimelineEvent(event); err != nil {
		return errors.Wrap(err, "failed to create timeline event")
	}

	return nil
}

func (s *PlaybookRunServiceImpl) restoreChecklistItem(playbookRunID, userID string, target *checklistTarget) error {
	auditRec := plugin.MakeAuditRecord("restoreChecklistItem", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	// Add parameters and context
	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)
	model.AddEventParameterToAuditRec(auditRec, "checklistNumber", target.checklistNumber)
	model.AddEventParameterToAuditRec(auditRec, "itemNumber", target.itemNumber)

	playbookRunToModify, checklistNumber, itemNumber, err := s.checklistItemTargetVerify(playbookRunID, target)
	if err != nil {
		return err
	}

	itemToRestore := &playbookRunToModify.Checklists[checklistNumber].Items[itemNumber]

	// Add current context to audit
	model.AddEventParameterToAuditRec(auditRec, "taskTitle", itemToRestore.Title)
	model.AddEventParameterToAuditRec(auditRec, "currentState", itemToRestore.State)

	if itemToRestore.State != ChecklistItemStateSkipped {
		auditRec.Success()
		return nil
	}

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRunToModify.Clone()
	}

	timestamp := model.GetMillis()
	itemToRestore.State = ChecklistItemStateOpen
	itemToRestore.StateModified = timestamp
	updateChecklistAndItemTimestamp(&playbookRunToModify.Checklists[checklistNumber], itemToRestore, timestamp)

	restoredItem := *itemToRestore
	stateChanges := []ChecklistItemStateChange{
		newChecklistItemStateChange(playbookRunID, userID, playbookRunToModify.Checklists[checklistNumber], restoredItem, ChecklistItemStateSkipped, timestamp),
	}
	playbookRunToModify, err = s.store.UpdatePlaybookRunWithStateChanges(playbookRunToModify, stateChanges)
	if err != nil {
		return errors.Wrapf(err, "failed to update playbook run")
	}

	if err := s.createTaskStateModifiedEvent(playbookRunID, userID, taskStateActionRestore, restoredItem, timestamp); err != nil {
		return err
	}

	// A nil current run forces a refetch so the new timeline event ships with the WS payload.
	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, nil)

	// Mark success and add result state for audit
	auditRec.Success()
	model.AddEventParameterToAuditRec(auditRec, "action", taskStateActionRestore)
	model.AddEventParameterToAuditRec(auditRec, "finalState", ChecklistItemStateOpen)
	auditRec.AddEventResultState(*playbookRunToModify)

	return nil
}

// EditChecklistItem changes the title of a specified checklist item
func (s *PlaybookRunServiceImpl) EditChecklistItem(playbookRunID, userID string, checklistNumber, itemNumber int, newTitle, newCommand, newDescription string) error {
	auditRec := plugin.MakeAuditRecord("editChecklistItem", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	// Add parameters and context
	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)
	model.AddEventParameterToAuditRec(auditRec, "checklistNumber", checklistNumber)
	model.AddEventParameterToAuditRec(auditRec, "itemNumber", itemNumber)
	playbookRunToModify, err := s.checklistItemParamsVerify(playbookRunID, userID, checklistNumber, itemNumber)
	if err != nil {
		return err
	}

	// Add current context to audit
	item := playbookRunToModify.Checklists[checklistNumber].Items[itemNumber]
	model.AddEventParameterToAuditRec(auditRec, "currentTitle", item.Title)
	model.AddEventParameterToAuditRec(auditRec, "currentCommand", item.Command)
	if err := ValidateChecklistItemTitle(newTitle); err != nil {
		auditRec.AddErrorDesc(err.Error())
		return err
	}
	if err := s.validateRunCommand(playbookRunToModify, newCommand); err != nil {
		return err
	}

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRunToModify.Clone()
	}

	playbookRunToModify.Checklists[checklistNumber].Items[itemNumber].Title = newTitle
	playbookRunToModify.Checklists[checklistNumber].Items[itemNumber].Command = newCommand
	playbookRunToModify.Checklists[checklistNumber].Items[itemNumber].Description = newDescription
	updateChecklistAndItemTimestamp(&playbookRunToModify.Checklists[checklistNumber], &playbookRunToModify.Checklists[checklistNumber].Items[itemNumber], 0)

	playbookRunToModify, err = s.store.UpdatePlaybookRun(playbookRunToModify)
	if err != nil {
		return errors.Wrapf(err, "failed to update playbook run")
	}

	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, playbookRunToModify)

	// Mark success and add result state for audit
	auditRec.Success()
	model.AddEventParameterToAuditRec(auditRec, "finalTitle", newTitle)
	model.AddEventParameterToAuditRec(auditRec, "finalCommand", newCommand)
	auditRec.AddEventResultState(*playbookRunToModify)

	return nil
}

// MoveChecklist moves a checklist to a new location
func (s *PlaybookRunServiceImpl) MoveChecklist(playbookRunID, userID string, sourceChecklistIdx, destChecklistIdx int) error {
	playbookRunToModify, err := s.checklistParamsVerify(playbookRunID, userID, sourceChecklistIdx)
	if err != nil {
		return err
	}

	if playbookRunToModify.UseChecklistsAsPhases {
		return ErrPhasesReorder
	}

	if destChecklistIdx < 0 || destChecklistIdx >= len(playbookRunToModify.Checklists) {
		return errors.New("invalid destChecklist")
	}

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRunToModify.Clone()
	}

	// Get checklist to move
	checklistMoved := playbookRunToModify.Checklists[sourceChecklistIdx]

	timestamp := model.GetMillis()
	checklistMoved.UpdateAt = timestamp

	// Delete checklist to move
	copy(playbookRunToModify.Checklists[sourceChecklistIdx:], playbookRunToModify.Checklists[sourceChecklistIdx+1:])
	playbookRunToModify.Checklists[len(playbookRunToModify.Checklists)-1] = Checklist{}

	// Insert checklist in new location
	copy(playbookRunToModify.Checklists[destChecklistIdx+1:], playbookRunToModify.Checklists[destChecklistIdx:])
	playbookRunToModify.Checklists[destChecklistIdx] = checklistMoved

	playbookRunToModify.ItemsOrder = playbookRunToModify.GetItemsOrder()

	playbookRunToModify, err = s.store.UpdatePlaybookRun(playbookRunToModify)
	if err != nil {
		return errors.Wrapf(err, "failed to update playbook run")
	}

	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, playbookRunToModify)

	return nil
}

// MoveChecklistItem moves a checklist item to a new location
func (s *PlaybookRunServiceImpl) MoveChecklistItem(playbookRunID, userID string, sourceChecklistIdx, sourceItemIdx, destChecklistIdx, destItemIdx int) error {
	playbookRunToModify, err := s.checklistItemParamsVerify(playbookRunID, userID, sourceChecklistIdx, sourceItemIdx)
	if err != nil {
		return err
	}

	if destChecklistIdx < 0 || destChecklistIdx >= len(playbookRunToModify.Checklists) {
		return errors.New("invalid destChecklist")
	}

	lenDestItems := len(playbookRunToModify.Checklists[destChecklistIdx].Items)
	if (destItemIdx < 0) || (sourceChecklistIdx == destChecklistIdx && destItemIdx >= lenDestItems) || (destItemIdx > lenDestItems) {
		return errors.New("invalid destItem")
	}

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRunToModify.Clone()
	}

	timestamp := model.GetMillis()

	// Moved item
	sourceChecklist := playbookRunToModify.Checklists[sourceChecklistIdx].Items
	itemMoved := sourceChecklist[sourceItemIdx]
	updateChecklistItemTimestamp(&itemMoved, timestamp)

	// Delete item to move
	sourceChecklist = append(sourceChecklist[:sourceItemIdx], sourceChecklist[sourceItemIdx+1:]...)

	// Insert item in new location
	destChecklist := playbookRunToModify.Checklists[destChecklistIdx].Items
	if sourceChecklistIdx == destChecklistIdx {
		destChecklist = sourceChecklist
	}

	destChecklist = append(destChecklist, ChecklistItem{})
	copy(destChecklist[destItemIdx+1:], destChecklist[destItemIdx:])
	destChecklist[destItemIdx] = itemMoved

	// Update the playbookRunToModify checklists. If the source and destination indices
	// are the same, we only need to update the checklist to its final state (destChecklist)
	if sourceChecklistIdx == destChecklistIdx {
		playbookRunToModify.Checklists[sourceChecklistIdx].Items = destChecklist
		playbookRunToModify.Checklists[sourceChecklistIdx].UpdateAt = timestamp
		playbookRunToModify.Checklists[sourceChecklistIdx].ItemsOrder = playbookRunToModify.Checklists[sourceChecklistIdx].GetItemsOrder()
	} else {
		playbookRunToModify.Checklists[sourceChecklistIdx].Items = sourceChecklist
		playbookRunToModify.Checklists[destChecklistIdx].Items = destChecklist
		playbookRunToModify.Checklists[sourceChecklistIdx].ItemsOrder = playbookRunToModify.Checklists[sourceChecklistIdx].GetItemsOrder()
		playbookRunToModify.Checklists[destChecklistIdx].ItemsOrder = playbookRunToModify.Checklists[destChecklistIdx].GetItemsOrder()
		playbookRunToModify.Checklists[sourceChecklistIdx].UpdateAt = timestamp
		playbookRunToModify.Checklists[destChecklistIdx].UpdateAt = timestamp
	}

	playbookRunToModify, err = s.store.UpdatePlaybookRun(playbookRunToModify)
	if err != nil {
		return errors.Wrapf(err, "failed to update playbook run")
	}

	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, playbookRunToModify)

	return nil
}

// GetChecklistAutocomplete returns the list of checklist items for playbookRuns to be used in autocomplete
func (s *PlaybookRunServiceImpl) GetChecklistAutocomplete(playbookRuns []PlaybookRun) ([]model.AutocompleteListItem, error) {
	ret := make([]model.AutocompleteListItem, 0)
	multipleRuns := len(playbookRuns) > 1

	for j, playbookRun := range playbookRuns {
		runIndex := ""
		runName := ""
		// include run number and name only if there are multiple runs
		if multipleRuns {
			runIndex = fmt.Sprintf("%d ", j)
			runName = fmt.Sprintf("\"%s\" - ", playbookRun.Name)
		}

		for i, checklist := range playbookRun.Checklists {
			ret = append(ret, model.AutocompleteListItem{
				Item: fmt.Sprintf("%s%d", runIndex, i),
				Hint: fmt.Sprintf("%s\"%s\"", runName, stripmd.Strip(checklist.Title)),
			})
		}
	}

	return ret, nil
}

// GetChecklistItemAutocomplete returns the list of checklist items for playbookRuns to be used in autocomplete
func (s *PlaybookRunServiceImpl) GetChecklistItemAutocomplete(playbookRuns []PlaybookRun) ([]model.AutocompleteListItem, error) {
	ret := make([]model.AutocompleteListItem, 0)
	multipleRuns := len(playbookRuns) > 1

	for k, playbookRun := range playbookRuns {
		runIndex := ""
		runName := ""
		// include run number and name only if there are multiple runs
		if multipleRuns {
			runIndex = fmt.Sprintf("%d ", k)
			runName = fmt.Sprintf("\"%s\" - ", playbookRun.Name)
		}

		for i, checklist := range playbookRun.Checklists {
			for j, item := range checklist.Items {
				ret = append(ret, model.AutocompleteListItem{
					Item: fmt.Sprintf("%s%d %d", runIndex, i, j),
					Hint: fmt.Sprintf("%s\"%s\"", runName, stripmd.Strip(item.Title)),
				})
			}
		}
	}

	return ret, nil
}

// GetRunsAutocomplete returns the list of runs to be used in autocomplete
func (s *PlaybookRunServiceImpl) GetRunsAutocomplete(playbookRuns []PlaybookRun) ([]model.AutocompleteListItem, error) {
	if len(playbookRuns) <= 1 {
		return nil, nil
	}
	ret := make([]model.AutocompleteListItem, 0)

	for i, playbookRun := range playbookRuns {
		ret = append(ret, model.AutocompleteListItem{
			Item: fmt.Sprintf("%d", i),
			Hint: fmt.Sprintf("\"%s\"", playbookRun.Name),
		})
	}

	return ret, nil
}

type TodoDigestMessageItems struct {
	overdueRuns    []RunLink
	assignedRuns   []AssignedRun
	inProgressRuns []RunLink
}

func (s *PlaybookRunServiceImpl) getTodoDigestMessageItems(userID string) (*TodoDigestMessageItems, error) {
	runsOverdue, err := s.GetOverdueUpdateRuns(userID)
	if err != nil {
		return nil, err
	}

	runsAssigned, err := s.GetRunsWithAssignedTasks(userID)
	if err != nil {
		return nil, err
	}

	runsInProgress, err := s.GetParticipatingRuns(userID)
	if err != nil {
		return nil, err
	}

	return &TodoDigestMessageItems{
		overdueRuns:    runsOverdue,
		assignedRuns:   runsAssigned,
		inProgressRuns: runsInProgress,
	}, nil

}

// buildTodoDigestMessage
// gathers the list of assigned tasks, participating runs, and overdue updates and builds a combined message with them
func (s *PlaybookRunServiceImpl) buildTodoDigestMessage(userID string, force bool, shouldSendFullData bool) (*model.Post, error) {
	digestMessageItems, err := s.getTodoDigestMessageItems(userID)
	if err != nil {
		return nil, err
	}

	// if we have no items to send and we're not forced to, return early
	if len(digestMessageItems.assignedRuns) == 0 &&
		len(digestMessageItems.overdueRuns) == 0 &&
		len(digestMessageItems.inProgressRuns) == 0 &&
		!force {
		return nil, nil
	}

	user, err := s.pluginAPI.User.Get(userID)
	if err != nil {
		return nil, err
	}

	// Runs are always capped: /playbooks/runs is available as a paginated fallback.
	// Tasks are only capped for scheduled digests; /playbook todo shows the full list
	// because there is no equivalent paginated page for tasks yet.
	runsMaxItems := digestMaxItems
	tasksMaxItems := 0
	if !force {
		tasksMaxItems = digestMaxItems
	}

	part1 := buildRunsOverdueMessage(digestMessageItems.overdueRuns, user.Locale, runsMaxItems)

	timezone, err := timeutils.GetUserTimezone(user)
	if err != nil {
		logrus.WithError(err).WithFields(logrus.Fields{
			"user_id": user.Id,
		}).Warn("failed to get user timezone")
	}

	part2 := buildAssignedTaskMessageSummary(digestMessageItems.assignedRuns, user.Locale, timezone, !force, tasksMaxItems)
	part3 := buildRunsInProgressMessage(digestMessageItems.inProgressRuns, user.Locale, runsMaxItems)

	var message string
	if shouldSendFullData || len(digestMessageItems.overdueRuns) > 0 {
		message += part1
	}
	if shouldSendFullData || len(digestMessageItems.assignedRuns) > 0 {
		message += part2
	}
	if shouldSendFullData || len(digestMessageItems.inProgressRuns) > 0 {
		message += part3
	}

	T := i18n.GetUserTranslations(user.Locale)
	footer := "\n" + T("app.user.digest.message_truncated")
	capped := capDigestMessage(message, footer, model.PostMessageMaxRunesV2)
	if capped != message {
		logrus.WithFields(logrus.Fields{
			"user_id": userID,
			"runes":   utf8.RuneCountInString(message),
		}).Warn("todo digest exceeded max post size; truncating")
	}

	return &model.Post{Message: capped}, nil
}

// EphemeralPostTodoDigestToUser
// builds todo digest message and sends an ephemeral post to userID, channelID. Use force = true to send post even if there are no items.
func (s *PlaybookRunServiceImpl) EphemeralPostTodoDigestToUser(userID string, channelID string, force bool, shouldSendFullData bool) error {
	todoDigestMessage, err := s.buildTodoDigestMessage(userID, force, shouldSendFullData)
	if err != nil {
		return err
	}

	if todoDigestMessage != nil {
		s.poster.EphemeralPost(userID, channelID, todoDigestMessage)
		return nil
	}

	return nil
}

// DMTodoDigestToUser
// DMs the message to userID. Use force = true to DM even if there are no items.
func (s *PlaybookRunServiceImpl) DMTodoDigestToUser(userID string, force bool, shouldSendFullData bool) error {
	todoDigestMessage, err := s.buildTodoDigestMessage(userID, force, shouldSendFullData)
	if err != nil {
		return err
	}

	if todoDigestMessage != nil {
		return s.poster.DM(userID, todoDigestMessage)
	}

	return nil
}

// GetRunsWithAssignedTasks returns the list of runs that have tasks assigned to userID, including
// tasks assigned to groups the user belongs to.
func (s *PlaybookRunServiceImpl) GetRunsWithAssignedTasks(userID string) ([]AssignedRun, error) {
	// Resolve the user's groups so group-assigned tasks surface in their digest. A lookup failure
	// shouldn't drop the user's direct assignments, so log and continue with no groups.
	var groupIDs []string
	groups, err := s.pluginAPI.Group.ListForUser(userID)
	if err != nil {
		logrus.WithError(err).WithField("user_id", userID).Warn("failed to list groups for user while gathering assigned tasks")
	} else {
		groupIDs = make([]string, 0, len(groups))
		for _, group := range groups {
			groupIDs = append(groupIDs, group.Id)
		}
	}

	runs, err := s.store.GetRunsWithAssignedTasks(userID, groupIDs)
	if err != nil {
		return nil, err
	}

	// A referenceable group can include users outside the run's team/channel, and members may join
	// the group after assignment. Drop any run the user can't actually view so group membership
	// never leaks a run's name or task titles. Fail closed: skip the run on any permission error.
	viewable := make([]AssignedRun, 0, len(runs))
	for _, run := range runs {
		if viewErr := s.permissions.RunView(userID, run.PlaybookRunID); viewErr != nil {
			if !errors.Is(viewErr, ErrNoPermissions) {
				logrus.WithError(viewErr).WithFields(logrus.Fields{
					"user_id":         userID,
					"playbook_run_id": run.PlaybookRunID,
				}).Warn("skipping run in assigned-tasks digest; could not verify view permission")
			}
			continue
		}
		viewable = append(viewable, run)
	}

	return viewable, nil
}

// GetParticipatingRuns returns the list of active runs with userID as a participant
func (s *PlaybookRunServiceImpl) GetParticipatingRuns(userID string) ([]RunLink, error) {
	return s.store.GetParticipatingRuns(userID)
}

// GetOverdueUpdateRuns returns the list of userID's runs that have overdue updates
func (s *PlaybookRunServiceImpl) GetOverdueUpdateRuns(userID string) ([]RunLink, error) {
	return s.store.GetOverdueUpdateRuns(userID)
}

func (s *PlaybookRunServiceImpl) checklistParamsVerify(playbookRunID, userID string, checklistNumber int) (*PlaybookRun, error) {
	playbookRunToModify, err := s.GetPlaybookRun(playbookRunID)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to retrieve playbook run")
	}

	if checklistNumber < 0 || checklistNumber >= len(playbookRunToModify.Checklists) {
		return nil, errors.New("invalid checklist number")
	}

	fillMissingChecklistIDs(playbookRunToModify.Checklists)
	return playbookRunToModify, nil
}

func (s *PlaybookRunServiceImpl) checklistItemParamsVerify(playbookRunID, userID string, checklistNumber, itemNumber int) (*PlaybookRun, error) {
	playbookRunToModify, err := s.checklistParamsVerify(playbookRunID, userID, checklistNumber)
	if err != nil {
		return nil, err
	}

	if itemNumber < 0 || itemNumber >= len(playbookRunToModify.Checklists[checklistNumber].Items) {
		return nil, errors.New("invalid item number")
	}

	return playbookRunToModify, nil
}

// NukeDB removes all playbook run related data.
func (s *PlaybookRunServiceImpl) NukeDB() error {
	return s.store.NukeDB()
}

// ChangeCreationDate changes the creation date of the playbook run.
func (s *PlaybookRunServiceImpl) ChangeCreationDate(playbookRunID string, creationTimestamp time.Time) error {
	return s.store.ChangeCreationDate(playbookRunID, creationTimestamp)
}

func (s *PlaybookRunServiceImpl) createPlaybookRunChannel(playbookRun *PlaybookRun, header string, public bool, channelDisplayName string) (*model.Channel, error) {
	channelType := model.ChannelTypePrivate
	if public {
		channelType = model.ChannelTypeOpen
	}

	displayName := channelDisplayName
	if displayName == "" {
		displayName = playbookRun.Name
	}

	displayName = truncateRunes(displayName, model.ChannelDisplayNameMaxRunes)
	channelSlug := truncateRunes(cleanChannelName(displayName), maxChannelSlugLength)

	channel := &model.Channel{
		TeamId:      playbookRun.TeamID,
		Type:        channelType,
		DisplayName: displayName,
		Name:        channelSlug,
		Header:      header,
	}

	if channel.Name == "" {
		channel.Name = model.NewId()
	}

	// Prefer the channel name the user chose. But if it already exists, add some random bits
	// and try exactly once more.
	err := s.pluginAPI.Channel.Create(channel)
	if err != nil {
		if appErr, ok := err.(*model.AppError); ok {
			// Let the user correct display name errors:
			if appErr.Id == "model.channel.is_valid.display_name.app_error" ||
				appErr.Id == "model.channel.is_valid.1_or_more.app_error" {
				return nil, ErrChannelDisplayNameInvalid
			}

			// We can fix channel Name errors:
			if appErr.Id == "store.sql_channel.save_channel.exists.app_error" {
				channel.Name = addRandomBits(channel.Name)
				err = s.pluginAPI.Channel.Create(channel)
			}
		}

		if err != nil {
			return nil, errors.Wrapf(err, "failed to create channel")
		}
	}

	return channel, nil
}

// addPlaybookRunInitialMemberships creates the memberships in run and channels for the most core users: playbooksbot, reporter and owner
func (s *PlaybookRunServiceImpl) addPlaybookRunInitialMemberships(playbookRun *PlaybookRun, channel *model.Channel, createdChannel bool) error {
	// For DM/GM channels, skip team/channel member operations since:
	// 1. DM/GM channels have no team (TeamId is empty)
	// 2. Members are implicit in the DM/GM - we can't add/remove them
	// 3. Channel roles don't apply to DM/GM channels
	isDMGM := channel.IsGroupOrDirect()

	if !isDMGM {
		if _, err := s.pluginAPI.Team.CreateMember(channel.TeamId, s.configService.GetConfiguration().BotUserID); err != nil {
			return errors.Wrapf(err, "failed to add bot to the team")
		}

		// channel related
		if _, err := s.pluginAPI.Channel.AddMember(channel.Id, s.configService.GetConfiguration().BotUserID); err != nil {
			return errors.Wrapf(err, "failed to add bot to the channel")
		}

		if _, err := s.pluginAPI.Channel.AddUser(channel.Id, playbookRun.ReporterUserID, s.configService.GetConfiguration().BotUserID); err != nil {
			return errors.Wrapf(err, "failed to add reporter to the channel")
		}

		if playbookRun.OwnerUserID != playbookRun.ReporterUserID {
			if _, err := s.pluginAPI.Channel.AddUser(channel.Id, playbookRun.OwnerUserID, s.configService.GetConfiguration().BotUserID); err != nil {
				return errors.Wrapf(err, "failed to add owner to channel")
			}
		}

		if createdChannel {
			_, userRoleID, adminRoleID := s.GetSchemeRolesForChannel(channel)
			if _, err := s.pluginAPI.Channel.UpdateChannelMemberRoles(channel.Id, playbookRun.OwnerUserID, fmt.Sprintf("%s %s", userRoleID, adminRoleID)); err != nil {
				logrus.WithError(err).WithFields(logrus.Fields{
					"channel_id":    channel.Id,
					"owner_user_id": playbookRun.OwnerUserID,
				}).Warn("failed to promote owner to admin")
			}
		}
	}

	// run related - still add participants for tracking purposes even in DM/GM
	participants := []string{playbookRun.OwnerUserID}
	if playbookRun.OwnerUserID != playbookRun.ReporterUserID {
		participants = append(participants, playbookRun.ReporterUserID)
	}
	_, err := s.AddParticipants(playbookRun.ID, participants, playbookRun.ReporterUserID, false, true)
	if err != nil {
		return errors.Wrap(err, "failed to add owner/reporter as a participant")
	}
	return nil
}

func (s *PlaybookRunServiceImpl) GetSchemeRolesForChannel(channel *model.Channel) (string, string, string) {
	// get channel roles
	if guestRole, userRole, adminRole, err := s.store.GetSchemeRolesForChannel(channel.Id); err == nil {
		return guestRole, userRole, adminRole
	}

	// get team roles if channel roles are not available
	if guestRole, userRole, adminRole, err := s.store.GetSchemeRolesForTeam(channel.TeamId); err == nil {
		return guestRole, userRole, adminRole
	}

	// return default roles
	return model.ChannelGuestRoleId, model.ChannelUserRoleId, model.ChannelAdminRoleId
}

func (s *PlaybookRunServiceImpl) newFinishPlaybookRunDialog(playbookRun *PlaybookRun, outstanding int, locale string) *model.Dialog {
	T := i18n.GetUserTranslations(locale)

	data := map[string]interface{}{
		"RunName": playbookRun.Name,
		"Count":   outstanding,
	}
	message := T("app.user.run.confirm_finish.num_outstanding", data)

	return &model.Dialog{
		Title:            T("app.user.run.confirm_finish.title"),
		IntroductionText: message,
		SubmitLabel:      T("app.user.run.confirm_finish.submit_label"),
		NotifyOnCancel:   false,
	}
}

func (s *PlaybookRunServiceImpl) newPlaybookRunDialog(teamID, requesterID, postID, clientID string, playbooks []Playbook) (*model.Dialog, error) {
	user, err := s.pluginAPI.User.Get(requesterID)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to fetch owner user")
	}

	T := i18n.GetUserTranslations(user.Locale)

	state, err := json.Marshal(DialogState{
		PostID:   postID,
		ClientID: clientID,
	})
	if err != nil {
		return nil, errors.Wrapf(err, "failed to marshal DialogState")
	}

	var options []*model.PostActionOptions
	for _, playbook := range playbooks {
		options = append(options, &model.PostActionOptions{
			Text:  playbook.Title,
			Value: playbook.ID,
		})
	}

	data := map[string]interface{}{
		"Username": getUserDisplayName(user),
	}
	introText := T("app.user.new_run.intro", data)

	defaultPlaybookID := ""
	if len(playbooks) == 1 {
		defaultPlaybookID = playbooks[0].ID
	}

	// Name is optional when a single playbook has a ChannelNameTemplate that is dialog-safe
	// (i.e. has no property placeholders — those are rejected for RunSourceDialog in prepareTemplate).
	nameOptional := false
	nameMinLength := 1
	nameDefault := ""
	if len(playbooks) == 1 && playbooks[0].ChannelMode == PlaybookRunCreateNewChannel && playbooks[0].ChannelNameTemplate != "" {
		var fields []PropertyField
		var err error
		if ReferencesFieldOverridableToken(playbooks[0].ChannelNameTemplate) {
			fields, _, err = s.loadTemplateFields(&playbooks[0], "")
			if err != nil {
				logrus.WithError(err).WithField("playbook_id", playbooks[0].ID).Warn("failed to load property fields for the run dialog; requiring a run name")
			}
		}
		hasPropertyPlaceholders := err != nil || len(PropertyPlaceholders(playbooks[0].ChannelNameTemplate, fields)) > 0
		if !hasPropertyPlaceholders {
			nameOptional = true
			nameMinLength = 0
			nameDefault = playbooks[0].ChannelNameTemplate
		}
	}

	return &model.Dialog{
		Title:            T("app.user.new_run.title"),
		IntroductionText: introText,
		Elements: []model.DialogElement{
			{
				DisplayName: T("app.user.new_run.playbook"),
				Name:        DialogFieldPlaybookIDKey,
				Type:        "select",
				Options:     options,
				Default:     defaultPlaybookID,
				Optional:    false,
			},
			{
				DisplayName: T("app.user.new_run.run_name"),
				Name:        DialogFieldNameKey,
				Type:        "text",
				Default:     nameDefault,
				MinLength:   nameMinLength,
				MaxLength:   MaxRunNameLength,
				Optional:    nameOptional,
			},
		},
		SubmitLabel:    T("app.user.new_run.submit_label"),
		NotifyOnCancel: false,
		State:          string(state),
	}, nil
}

func (s *PlaybookRunServiceImpl) newUpdatePlaybookRunDialog(description, message string, broadcastChannelNum int, reminderTimer time.Duration, locale string) (*model.Dialog, error) {
	T := i18n.GetUserTranslations(locale)

	data := map[string]interface{}{
		"Count": broadcastChannelNum,
	}
	introductionText := T("app.user.run.update_status.num_channel", data)

	reminderOptions := []*model.PostActionOptions{
		{
			Text:  "15min",
			Value: "900",
		},
		{
			Text:  "30min",
			Value: "1800",
		},
		{
			Text:  "60min",
			Value: "3600",
		},
		{
			Text:  "4hr",
			Value: "14400",
		},
		{
			Text:  "24hr",
			Value: "86400",
		},
		{
			Text:  "1Week",
			Value: "604800",
		},
	}

	if s.configService.IsConfiguredForDevelopmentAndTesting() {
		reminderOptions = append(reminderOptions, nil)
		copy(reminderOptions[2:], reminderOptions[1:])
		reminderOptions[1] = &model.PostActionOptions{
			Text:  "10sec",
			Value: "10",
		}
	}

	return &model.Dialog{
		Title:            T("app.user.run.update_status.title"),
		IntroductionText: introductionText,
		Elements: []model.DialogElement{
			{
				DisplayName: T("app.user.run.update_status.change_since_last_update"),
				Name:        DialogFieldMessageKey,
				Type:        "textarea",
				Default:     message,
			},
			{
				DisplayName: T("app.user.run.update_status.reminder_for_next_update"),
				Name:        DialogFieldReminderInSecondsKey,
				Type:        "select",
				Options:     reminderOptions,
				Optional:    true,
				Default:     fmt.Sprintf("%d", reminderTimer/time.Second),
			},
			{
				DisplayName: T("app.user.run.update_status.finish_run"),
				Name:        DialogFieldFinishRun,
				Placeholder: T("app.user.run.update_status.finish_run.placeholder"),
				Type:        "bool",
				Optional:    true,
			},
		},
		SubmitLabel:    T("app.user.run.update_status.submit_label"),
		NotifyOnCancel: false,
	}, nil
}

func (s *PlaybookRunServiceImpl) newAddToTimelineDialog(playbookRuns []PlaybookRunSummary, postID, userID string) (*model.Dialog, error) {
	user, err := s.pluginAPI.User.Get(userID)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to to resolve user %s", userID)
	}

	T := i18n.GetUserTranslations(user.Locale)

	var options []*model.PostActionOptions
	for _, i := range playbookRuns {
		options = append(options, &model.PostActionOptions{
			Text:  i.Name,
			Value: i.ID,
		})
	}

	state, err := json.Marshal(DialogStateAddToTimeline{
		PostID: postID,
	})
	if err != nil {
		return nil, errors.Wrapf(err, "failed to marshal DialogState")
	}

	post, err := s.pluginAPI.Post.GetPost(postID)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to marshal DialogState")
	}
	defaultSummary := ""
	if post.Message != "" {
		end := min(40, len(post.Message))
		defaultSummary = post.Message[:end]
		if len(post.Message) > end {
			defaultSummary += "..."
		}
	}

	defaultPlaybookRuns, err := s.GetPlaybookRunsForChannelByUser(post.ChannelId, userID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, errors.Wrapf(err, "failed to get playbookRunID for channel")
	}

	defaultRunID := ""
	if len(defaultPlaybookRuns) == 1 {
		defaultRunID = defaultPlaybookRuns[0].ID
	}

	return &model.Dialog{
		Title: T("app.user.run.add_to_timeline.title"),
		Elements: []model.DialogElement{
			{
				DisplayName: T("app.user.run.add_to_timeline.playbook_run"),
				Name:        DialogFieldPlaybookRunKey,
				Type:        "select",
				Options:     options,
				Default:     defaultRunID,
			},
			{
				DisplayName: T("app.user.run.add_to_timeline.summary"),
				Name:        DialogFieldSummary,
				Type:        "text",
				MaxLength:   64,
				Placeholder: T("app.user.run.add_to_timeline.summary.placeholder"),
				Default:     defaultSummary,
				HelpText:    T("app.user.run.add_to_timeline.summary.help"),
			},
		},
		SubmitLabel:    T("app.user.run.add_to_timeline.submit_label"),
		NotifyOnCancel: false,
		State:          string(state),
	}, nil
}

// structure to handle optional parameters for sendPlaybookRunUpdatedWS
type RunWSOptions struct {
	AdditionalUserIDs []string
	PlaybookRun       *PlaybookRun
}
type RunWSOption func(options *RunWSOptions)

func withRunWSOptions(options *RunWSOptions) RunWSOption {
	return func(o *RunWSOptions) {
		o.AdditionalUserIDs = append(o.AdditionalUserIDs, options.AdditionalUserIDs...)
		if options.PlaybookRun != nil {
			o.PlaybookRun = options.PlaybookRun
		}
	}
}

// PublishRunEventToViewers sends a websocket event carrying run data to the users allowed to
// view the run, plus any additionalUserIDs that pass the same check. Membership of the run's
// channel does not by itself grant access to a playbook-based run, so recipients are filtered
// with the predicate the REST API uses instead of broadcasting to the whole channel. Run
// payloads can exceed the best-effort UDP size cap, so delivery uses the reliable cluster path.
func (s *PlaybookRunServiceImpl) PublishRunEventToViewers(event string, payload interface{}, run *PlaybookRun, additionalUserIDs ...string) {
	var candidateUserIDs []string

	if s.permissions.RunViewIsChannelScoped(run) {
		// Access to a channel checklist is access to its channel, so broadcasting to the
		// channel already matches who may view the run.
		s.poster.PublishWebsocketEventToChannelReliable(event, payload, run.ChannelID)
		if len(additionalUserIDs) == 0 {
			return
		}
		candidateUserIDs = s.getNonMembersIDs(run.ChannelID, additionalUserIDs)
	} else {
		candidateUserIDs = s.getRunAudienceIDs(run, additionalUserIDs)
	}

	for _, userID := range s.permissions.FilterRunViewers(candidateUserIDs, run) {
		s.poster.PublishWebsocketEventToUserReliable(event, payload, userID)
	}
}

// getRunAudienceIDs lists everyone who could plausibly be interested in an update to the run:
// the members of its channel, its owner and participants, and additionalUserIDs. The result is
// deduplicated and still needs to be filtered for view access.
func (s *PlaybookRunServiceImpl) getRunAudienceIDs(run *PlaybookRun, additionalUserIDs []string) []string {
	seen := make(map[string]bool)
	audience := make([]string, 0, len(run.ParticipantIDs)+len(additionalUserIDs))

	add := func(userIDs ...string) {
		for _, userID := range userIDs {
			if userID == "" || seen[userID] {
				continue
			}
			seen[userID] = true
			audience = append(audience, userID)
		}
	}

	logger := logrus.WithFields(logrus.Fields{
		"channel_id":      run.ChannelID,
		"playbook_run_id": run.ID,
	})

	for page := 0; len(audience) < maxRunAudienceMembers; page++ {
		members, err := s.pluginAPI.Channel.ListMembers(run.ChannelID, page, runAudiencePerPage)
		if err != nil {
			// The owner and participants added below still get the event, so the run stays
			// live for the people driving it.
			logger.WithError(err).Warn("failed to list run channel members while resolving websocket recipients")
			break
		}

		if len(members) == 0 {
			break
		}

		for _, member := range members {
			add(member.UserId)
		}
	}

	if len(audience) >= maxRunAudienceMembers {
		logger.WithField("limit", maxRunAudienceMembers).Warn("run channel exceeds the websocket recipient limit; some members will not receive live run updates")
	}

	add(run.OwnerUserID)
	add(run.ParticipantIDs...)
	add(additionalUserIDs...)

	return audience
}

func (s *PlaybookRunServiceImpl) getNonMembersIDs(channelID string, userIDs []string) []string {
	members, err := s.pluginAPI.Channel.ListMembersByIDs(channelID, userIDs)
	if err != nil {
		return userIDs
	}

	membersMap := make(map[string]bool, len(members))
	for _, member := range members {
		membersMap[member.UserId] = true
	}

	addedUsers := make(map[string]bool, len(members))
	nonMembers := make([]string, 0, len(userIDs))
	for _, userID := range userIDs {
		if !membersMap[userID] && !addedUsers[userID] {
			addedUsers[userID] = true
			nonMembers = append(nonMembers, userID)
		}
	}

	return nonMembers
}

// Individual Websocket messages will be sent to the owner/participants and users
// (optionally passed as parameter)
func (s *PlaybookRunServiceImpl) sendPlaybookRunUpdatedWS(playbookRunID string, options ...RunWSOption) {
	var err error

	sendWSOptions := RunWSOptions{}
	for _, option := range options {
		option(&sendWSOptions)
	}

	// Get playbookRun if not provided
	playbookRun := sendWSOptions.PlaybookRun
	if playbookRun == nil {
		playbookRun, err = s.GetPlaybookRun(playbookRunID)
		if err != nil {
			logrus.WithError(err).WithField("playbookRunID", playbookRunID).Error("failed to retrieve playbook run when sending websocket")
			return
		}
	}

	s.PopulatePhases(playbookRun)

	s.PublishRunEventToViewers(playbookRunUpdatedWSEvent, playbookRun, playbookRun, sendWSOptions.AdditionalUserIDs...)
}

func (s *PlaybookRunServiceImpl) UpdateRetrospective(playbookRunID, updaterID string, newRetrospective RetrospectiveUpdate) error {
	auditRec := plugin.MakeAuditRecord("updatePlaybookRunRetrospective", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	// Add parameters and context
	model.AddEventParameterToAuditRec(auditRec, "userID", updaterID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)
	model.AddEventParameterToAuditRec(auditRec, "retrospectiveTextLength", len(newRetrospective.Text))
	model.AddEventParameterToAuditRec(auditRec, "metricsCount", len(newRetrospective.Metrics))

	playbookRunToModify, err := s.GetPlaybookRun(playbookRunID)
	if err != nil {
		err := errors.Wrapf(err, "failed to retrieve playbook run (runID: %s) for retrospective update", playbookRunID)
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	// Add current context to audit
	model.AddEventParameterToAuditRec(auditRec, "previousRetrospectiveLength", len(playbookRunToModify.Retrospective))
	model.AddEventParameterToAuditRec(auditRec, "previousMetricsCount", len(playbookRunToModify.MetricsData))

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRunToModify.Clone()
	}

	playbookRunToModify.Retrospective = newRetrospective.Text
	playbookRunToModify.MetricsData = newRetrospective.Metrics

	playbookRunToModify, err = s.store.UpdatePlaybookRun(playbookRunToModify)
	if err != nil {
		err := errors.Wrapf(err, "failed to update playbook run '%s' with new retrospective content", playbookRunToModify.Name)
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, playbookRunToModify)

	// Mark success and add result state for audit
	auditRec.Success()
	model.AddEventParameterToAuditRec(auditRec, "finalRetrospectiveLength", len(newRetrospective.Text))
	model.AddEventParameterToAuditRec(auditRec, "finalMetricsCount", len(newRetrospective.Metrics))
	auditRec.AddEventResultState(*playbookRunToModify)

	return nil
}

func (s *PlaybookRunServiceImpl) PublishRetrospective(playbookRunID, publisherID string, retrospective RetrospectiveUpdate) error {
	auditRec := plugin.MakeAuditRecord("publishPlaybookRunRetrospective", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	// Add parameters and context
	model.AddEventParameterToAuditRec(auditRec, "userID", publisherID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)
	model.AddEventParameterToAuditRec(auditRec, "retrospectiveTextLength", len(retrospective.Text))
	model.AddEventParameterToAuditRec(auditRec, "metricsCount", len(retrospective.Metrics))

	logger := logrus.WithField("playbook_run_id", playbookRunID)

	playbookRunToPublish, err := s.GetPlaybookRun(playbookRunID)
	if err != nil {
		err := errors.Wrapf(err, "failed to retrieve playbook run (runID: %s) for retrospective publishing", playbookRunID)
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	// Add current context to audit
	model.AddEventParameterToAuditRec(auditRec, "currentlyPublished", playbookRunToPublish.RetrospectivePublishedAt > 0)
	model.AddEventParameterToAuditRec(auditRec, "wasAlreadyCanceled", playbookRunToPublish.RetrospectiveWasCanceled)

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRunToPublish.Clone()
	}

	now := model.GetMillis()

	// Update the text to keep syncronized
	playbookRunToPublish.Retrospective = retrospective.Text
	playbookRunToPublish.MetricsData = retrospective.Metrics
	playbookRunToPublish.RetrospectivePublishedAt = now
	playbookRunToPublish.RetrospectiveWasCanceled = false

	playbookRunToPublish, err = s.store.UpdatePlaybookRun(playbookRunToPublish)
	if err != nil {
		err := errors.Wrapf(err, "failed to update playbook run '%s' for retrospective publishing", playbookRunToPublish.Name)
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	publisherUser, err := s.pluginAPI.User.Get(publisherID)
	if err != nil {
		err := errors.Wrapf(err, "failed to retrieve publisher user (userID: %s) for retrospective publishing", publisherID)
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	retrospectiveURL := getRunRetrospectiveURL("", playbookRunToPublish.ID)
	post, err := s.buildRetrospectivePost(playbookRunToPublish, publisherUser, retrospectiveURL)
	if err != nil {
		err := errors.Wrapf(err, "failed to build retrospective post for run '%s'", playbookRunToPublish.Name)
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	if err = s.poster.Post(post); err != nil {
		err := errors.Wrapf(err, "failed to post retrospective to channel for run '%s'", playbookRunToPublish.Name)
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	retrospectivePublishedMessage := fmt.Sprintf("@%s published the retrospective report for [%s](%s).\n%s", publisherUser.Username, playbookRunToPublish.Name, retrospectiveURL, retrospective.Text)
	err = s.dmPostToRunFollowers(&model.Post{Message: retrospectivePublishedMessage}, retroMessage, playbookRunToPublish.ID, publisherID)
	if err != nil {
		logger.WithError(err).Error("failed to dm post to run followers")
	}

	event := &TimelineEvent{
		PlaybookRunID: playbookRunID,
		CreateAt:      now,
		EventAt:       now,
		EventType:     PublishedRetrospective,
		SubjectUserID: publisherID,
	}

	if _, err = s.store.CreateTimelineEvent(event); err != nil {
		err := errors.Wrapf(err, "failed to create timeline event for retrospective publishing in run '%s'", playbookRunToPublish.Name)
		auditRec.AddErrorDesc(err.Error())
		return err
	}
	s.recordTimelineReceipt(playbookRunID, TimelineReceiptRetroPublish, publisherID)

	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, nil)

	// Mark success and add result state for audit
	auditRec.Success()
	model.AddEventParameterToAuditRec(auditRec, "publishedAt", now)
	model.AddEventParameterToAuditRec(auditRec, "publisherId", publisherID)
	model.AddEventParameterToAuditRec(auditRec, "retrospectiveURL", retrospectiveURL)
	auditRec.AddEventResultState(*playbookRunToPublish)

	return nil
}

func (s *PlaybookRunServiceImpl) buildRetrospectivePost(playbookRunToPublish *PlaybookRun, publisherUser *model.User, retrospectiveURL string) (*model.Post, error) {
	props := map[string]interface{}{
		"metricsData":       "null",
		"metricsConfigs":    "null",
		"retrospectiveText": playbookRunToPublish.Retrospective,
	}

	// If run has metrics data, get playbooks metrics configs and include them in custom post
	if len(playbookRunToPublish.MetricsData) > 0 {
		playbook, err := s.playbookService.Get(playbookRunToPublish.PlaybookID)
		if err != nil {
			return nil, errors.Wrap(err, "failed to get playbook")
		}

		metricsConfigs, err := json.Marshal(playbook.Metrics)
		if err != nil {
			return nil, errors.Wrap(err, "unable to marshal metrics configs")
		}

		metricsData, err := json.Marshal(playbookRunToPublish.MetricsData)
		if err != nil {
			return nil, errors.Wrap(err, "cannot post retro, unable to marshal metrics data")
		}
		props["metricsData"] = string(metricsData)
		props["metricsConfigs"] = string(metricsConfigs)
	}

	return &model.Post{
		Message:   fmt.Sprintf("@channel Retrospective for [%s](%s) has been published by @%s\n[See the full retrospective](%s)\n", playbookRunToPublish.Name, GetRunDetailsRelativeURL(playbookRunToPublish.ID), publisherUser.Username, retrospectiveURL),
		Type:      "custom_retro",
		ChannelId: playbookRunToPublish.ChannelID,
		Props:     props,
	}, nil
}

func (s *PlaybookRunServiceImpl) CancelRetrospective(playbookRunID, cancelerID string) error {
	auditRec := plugin.MakeAuditRecord("cancelPlaybookRunRetrospective", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	// Add parameters and context
	model.AddEventParameterToAuditRec(auditRec, "userID", cancelerID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)

	playbookRunToCancel, err := s.GetPlaybookRun(playbookRunID)
	if err != nil {
		err := errors.Wrapf(err, "failed to retrieve playbook run (runID: %s) for retrospective cancellation", playbookRunID)
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	// Add current context to audit
	model.AddEventParameterToAuditRec(auditRec, "currentlyPublished", playbookRunToCancel.RetrospectivePublishedAt > 0)
	model.AddEventParameterToAuditRec(auditRec, "currentRetrospectiveLength", len(playbookRunToCancel.Retrospective))

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRunToCancel.Clone()
	}

	now := model.GetMillis()

	// Update the text to keep syncronized
	playbookRunToCancel.Retrospective = "No retrospective for this run."
	playbookRunToCancel.RetrospectivePublishedAt = now
	playbookRunToCancel.RetrospectiveWasCanceled = true

	playbookRunToCancel, err = s.store.UpdatePlaybookRun(playbookRunToCancel)
	if err != nil {
		err := errors.Wrapf(err, "failed to update playbook run '%s' for retrospective cancellation", playbookRunToCancel.Name)
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	cancelerUser, err := s.pluginAPI.User.Get(cancelerID)
	if err != nil {
		err := errors.Wrapf(err, "failed to retrieve canceler user (userID: %s) for retrospective cancellation", cancelerID)
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	if _, err = s.poster.PostMessage(playbookRunToCancel.ChannelID, "@channel Retrospective for [%s](%s) has been canceled by @%s\n", playbookRunToCancel.Name, GetRunDetailsRelativeURL(playbookRunID), cancelerUser.Username); err != nil {
		err := errors.Wrapf(err, "failed to post retrospective cancellation message to channel for run '%s'", playbookRunToCancel.Name)
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	event := &TimelineEvent{
		PlaybookRunID: playbookRunID,
		CreateAt:      now,
		EventAt:       now,
		EventType:     CanceledRetrospective,
		SubjectUserID: cancelerID,
	}

	if _, err = s.store.CreateTimelineEvent(event); err != nil {
		err := errors.Wrapf(err, "failed to create timeline event for retrospective cancellation in run '%s'", playbookRunToCancel.Name)
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, nil)

	// Mark success and add result state for audit
	auditRec.Success()
	model.AddEventParameterToAuditRec(auditRec, "canceledAt", now)
	model.AddEventParameterToAuditRec(auditRec, "cancelerID", cancelerID)
	auditRec.AddEventResultState(*playbookRunToCancel)

	return nil
}

// RequestJoinChannel posts a channel-join request message in the run's channel
func (s *PlaybookRunServiceImpl) RequestJoinChannel(playbookRunID, requesterID string) error {
	playbookRun, err := s.GetPlaybookRun(playbookRunID)
	if err != nil {
		return errors.Wrap(err, "failed to retrieve playbook run")
	}

	// avoid sending request if user is already a member of the channel
	if s.pluginAPI.User.HasPermissionToChannel(requesterID, playbookRun.ChannelID, model.PermissionReadChannel) {
		return fmt.Errorf("user %s is already a member of the channel %s", requesterID, playbookRunID)
	}

	requesterUser, err := s.pluginAPI.User.Get(requesterID)
	if err != nil {
		return errors.Wrap(err, "failed to get requester user")
	}

	T := i18n.GetUserTranslations(requesterUser.Locale)
	data := map[string]interface{}{
		"Name": requesterUser.Username,
	}

	_, err = s.poster.PostMessage(playbookRun.ChannelID, T("app.user.run.request_join_channel", data))
	if err != nil {
		return errors.Wrap(err, "failed to post to channel")
	}
	return nil
}

// RequestUpdate posts a status update request message in the run's channel
func (s *PlaybookRunServiceImpl) RequestUpdate(playbookRunID, requesterID string) error {
	auditRec := plugin.MakeAuditRecord("requestPlaybookRunUpdate", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	// Add parameters and context
	model.AddEventParameterToAuditRec(auditRec, "userID", requesterID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)

	playbookRun, err := s.GetPlaybookRun(playbookRunID)
	if err != nil {
		err := errors.Wrapf(err, "failed to retrieve playbook run (runID: %s) for update request", playbookRunID)
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	// Add current context to audit
	model.AddEventParameterToAuditRec(auditRec, "channelID", playbookRun.ChannelID)

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRun.Clone()
	}

	requesterUser, err := s.pluginAPI.User.Get(requesterID)
	if err != nil {
		err := errors.Wrapf(err, "failed to retrieve requester user (userID: %s) for update request", requesterID)
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	T := i18n.GetUserTranslations(requesterUser.Locale)
	data := map[string]interface{}{
		"RunName": playbookRun.Name,
		"RunURL":  GetRunDetailsRelativeURL(playbookRunID),
		"Name":    requesterUser.Username,
	}

	post, err := s.poster.PostMessage(playbookRun.ChannelID, T("app.user.run.request_update", data))
	if err != nil {
		err := errors.Wrapf(err, "failed to post update request message in channel for run '%s'", playbookRun.Name)
		auditRec.AddErrorDesc(err.Error())
		return err
	}
	if post == nil {
		err := fmt.Errorf("failed to post update request message in channel for run '%s'", playbookRun.Name)
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	// create timeline event
	event := &TimelineEvent{
		PlaybookRunID: playbookRunID,
		CreateAt:      post.CreateAt,
		EventAt:       post.CreateAt,
		EventType:     StatusUpdateRequested,
		PostID:        post.Id,
		SubjectUserID: requesterID,
		CreatorUserID: requesterID,
		Summary:       fmt.Sprintf("@%s requested a status update", requesterUser.Username),
	}

	if _, err = s.store.CreateTimelineEvent(event); err != nil {
		err := errors.Wrapf(err, "failed to create timeline event for update request in run '%s'", playbookRun.Name)
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	// send updated run through websocket
	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, nil)

	// Mark success and add result state for audit
	auditRec.Success()
	model.AddEventParameterToAuditRec(auditRec, "postID", post.Id)
	model.AddEventParameterToAuditRec(auditRec, "timelineEventID", event.ID)
	auditRec.AddEventResultState(*playbookRun)

	return nil
}

// Leave removes user from the run's participants
func (s *PlaybookRunServiceImpl) RemoveParticipants(playbookRunID string, userIDs []string, requesterUserID string) error {
	auditRec := plugin.MakeAuditRecord("removePlaybookRunParticipants", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	// Add parameters and context
	model.AddEventParameterToAuditRec(auditRec, "requesterUserID", requesterUserID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)
	model.AddEventParameterToAuditRec(auditRec, "userIDsCount", len(userIDs))

	if len(userIDs) == 0 {
		auditRec.Success()
		return nil
	}

	playbookRun, err := s.GetPlaybookRun(playbookRunID)
	if err != nil {
		return errors.Wrap(err, "failed to retrieve playbook run")
	}

	// Add current run context to audit
	model.AddEventParameterToAuditRec(auditRec, "teamID", playbookRun.TeamID)
	model.AddEventParameterToAuditRec(auditRec, "currentParticipantCount", len(playbookRun.ParticipantIDs))

	// Check if any user is the owner
	for _, userID := range userIDs {
		if playbookRun.OwnerUserID == userID {
			return errors.Wrap(ErrMalformedPlaybookRun, "owner user can't leave the run")
		}
	}

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRun.Clone()
	}

	if err = s.store.RemoveParticipants(playbookRunID, userIDs); err != nil {
		return errors.Wrapf(err, "users `%+v` failed to remove participation in run `%s`", userIDs, playbookRunID)
	}

	requesterUser, err := s.pluginAPI.User.Get(requesterUserID)
	if err != nil {
		return errors.Wrap(err, "failed to get requester user")
	}

	canManageMembers := false
	if playbookRun.RemoveChannelMemberOnRemovedParticipant {
		if err := s.permissions.ChannelManageMembers(requesterUserID, playbookRun.ChannelID); err != nil {
			logrus.WithFields(logrus.Fields{
				"user_id":    requesterUserID,
				"channel_id": playbookRun.ChannelID,
			}).Warn("leaveActions: user does not have permission to manage channel members")
		} else {
			canManageMembers = true
		}
	}

	users := make([]*model.User, 0)
	for _, userID := range userIDs {
		user := requesterUser
		if userID != requesterUserID {
			user, err = s.pluginAPI.User.Get(userID)
			if err != nil {
				return errors.Wrap(err, "failed to get user")
			}
		}
		users = append(users, user)
		if canManageMembers {
			s.leaveActions(playbookRun, userID)
		}
	}

	err = s.changeParticipantsTimeline(playbookRunID, requesterUser, users, "left")
	if err != nil {
		return err
	}

	// ws send run
	playbookRun, err = s.GetPlaybookRun(playbookRunID)
	if err != nil {
		return errors.Wrap(err, "failed to refresh playbook run after timeline event creation")
	}

	userIDs = append(userIDs, requesterUserID)
	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, playbookRun, userIDs...)

	// Mark success and add result state for audit
	auditRec.Success()
	model.AddEventParameterToAuditRec(auditRec, "usersRemoved", len(userIDs)-1) // Subtract 1 for requesterUserID
	model.AddEventParameterToAuditRec(auditRec, "finalParticipantCount", len(playbookRun.ParticipantIDs))
	auditRec.AddEventResultState(*playbookRun)

	return nil
}

// leaveActions removes the user from the run's channel. The caller must verify
// that RemoveChannelMemberOnRemovedParticipant is enabled and that the requester
// has ChannelManageMembers permission before calling.
func (s *PlaybookRunServiceImpl) leaveActions(playbookRun *PlaybookRun, userID string) {
	// DM/GM channels can't have members removed — skip the action
	channel, err := s.pluginAPI.Channel.Get(playbookRun.ChannelID)
	if err != nil {
		logrus.WithError(err).WithField("channel_id", playbookRun.ChannelID).Error("leaveActions: failed to get channel")
		return
	}
	if channel.IsGroupOrDirect() {
		return
	}
	// Don't do anything if the user not a channel member
	member, _ := s.pluginAPI.Channel.GetMember(playbookRun.ChannelID, userID)
	if member == nil {
		return
	}

	// Permission check is done by the caller (consolidated in PermissionsService)
	// To be added to the UI as an optional action
	if err := s.api.DeleteChannelMember(playbookRun.ChannelID, userID); err != nil {
		logrus.WithError(err).WithField("user_id", userID).Error("failed to remove user from linked channel")
	}
}

func (s *PlaybookRunServiceImpl) AddParticipants(playbookRunID string, userIDs []string, requesterUserID string, forceAddToChannel bool, sendWebsocket bool) ([]string, error) {
	auditRec := plugin.MakeAuditRecord("addPlaybookRunParticipants", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	// Add parameters and context
	model.AddEventParameterToAuditRec(auditRec, "requesterUserID", requesterUserID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)
	model.AddEventParameterToAuditRec(auditRec, "userIDsCount", len(userIDs))
	model.AddEventParameterToAuditRec(auditRec, "forceAddToChannel", forceAddToChannel)
	model.AddEventParameterToAuditRec(auditRec, "sendWebsocket", sendWebsocket)

	usersFailedToInvite := make([]string, 0)
	usersToInvite := make([]string, 0)

	if len(userIDs) == 0 {
		auditRec.Success()
		return nil, nil
	}

	playbookRun, err := s.GetPlaybookRun(playbookRunID)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to get run %s", playbookRunID)
	}

	// Add current run context to audit
	model.AddEventParameterToAuditRec(auditRec, "currentParticipantCount", len(playbookRun.ParticipantIDs))

	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = playbookRun.Clone()
	}

	// Ensure new participants are active users and team members (for team-based runs) or channel members (for DM/GM runs)
	usersByID := make(map[string]*model.User, len(userIDs))
	for _, userID := range userIDs {
		var user *model.User
		user, err = s.pluginAPI.User.Get(userID)
		if err != nil || user.DeleteAt != 0 {
			usersFailedToInvite = append(usersFailedToInvite, userID)
			continue
		}

		if playbookRun.TeamID == "" {
			// For DM/GM runs, check channel membership instead of team membership
			if _, err = s.pluginAPI.Channel.GetMember(playbookRun.ChannelID, userID); err != nil {
				usersFailedToInvite = append(usersFailedToInvite, userID)
				continue
			}
		} else {
			// For team-based runs, check team membership
			var member *model.TeamMember
			member, err = s.pluginAPI.Team.GetMember(playbookRun.TeamID, userID)
			if err != nil || member.DeleteAt != 0 {
				usersFailedToInvite = append(usersFailedToInvite, userID)
				continue
			}
		}
		usersByID[userID] = user
		usersToInvite = append(usersToInvite, userID)
	}

	if err = s.store.AddParticipants(playbookRun.ID, usersToInvite); err != nil {
		return nil, errors.Wrapf(err, "users `%+v` failed to participate in run `%s`", usersToInvite, playbookRun.ID)
	}

	channel, err := s.pluginAPI.Channel.Get(playbookRun.ChannelID)
	if err != nil {
		logrus.WithError(err).WithField("channel_id", playbookRun.ChannelID).Error("failed to get channel")
	}
	s.failedInvitedUserActions(usersFailedToInvite, channel)

	requesterUser, err := s.pluginAPI.User.Get(requesterUserID)
	if err != nil {
		return usersToInvite, errors.Wrap(err, "failed to get requester user")
	}

	shouldAddToChannel := false
	if playbookRun.CreateChannelMemberOnNewParticipant || forceAddToChannel {
		if err := s.permissions.ChannelManageMembers(requesterUserID, playbookRun.ChannelID); err != nil {
			logrus.WithFields(logrus.Fields{
				"user_id":    requesterUserID,
				"channel_id": playbookRun.ChannelID,
			}).Warn("participateActions: user does not have permission to manage channel members")
		} else {
			shouldAddToChannel = true
		}
	}

	users := make([]*model.User, 0)
	for _, userID := range usersToInvite {
		user := usersByID[userID]
		users = append(users, user)

		if shouldAddToChannel {
			s.participateActions(playbookRun, user)
		}

		// Participate implies following the run
		if err = s.Follow(playbookRunID, userID); err != nil {
			return usersToInvite, errors.Wrap(err, "failed to make participant follow run")
		}
	}

	err = s.changeParticipantsTimeline(playbookRun.ID, requesterUser, users, "joined")
	if err != nil {
		return usersToInvite, err
	}

	// ws send run
	if len(usersToInvite) > 0 && sendWebsocket {
		playbookRun, err = s.GetPlaybookRun(playbookRunID)
		if err != nil {
			return usersToInvite, errors.Wrap(err, "failed to refresh playbook run after timeline event creation")
		}

		combinedUserIDs := append(usersToInvite, requesterUserID)
		s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, playbookRun, combinedUserIDs...)
	}

	// Mark success and add result state for audit
	auditRec.Success()
	model.AddEventParameterToAuditRec(auditRec, "usersSuccessfullyAdded", len(usersToInvite))
	model.AddEventParameterToAuditRec(auditRec, "usersFailedToInvite", len(usersFailedToInvite))
	if len(usersToInvite) > 0 {
		// Only add result state if we actually made changes
		model.AddEventParameterAuditableToAuditRec(auditRec, "playbookRun", *playbookRun)
		auditRec.AddEventResultState(*playbookRun)
	}

	return usersToInvite, nil
}

// changeParticipantsTimeline handles timeline event creation for run participation change triggers:
// participate/leave events and add/remove participants (multiple allowed)
func (s *PlaybookRunServiceImpl) changeParticipantsTimeline(playbookRunID string, requesterUser *model.User, users []*model.User, action string) error {
	type Details struct {
		Action    string   `json:"action,omitempty"`
		Requester string   `json:"requester,omitempty"`
		Users     []string `json:"users,omitempty"`
	}
	var details Details
	if len(users) == 0 {
		return nil
	}

	now := model.GetMillis()

	event := &TimelineEvent{
		PlaybookRunID: playbookRunID,
		CreateAt:      now,
		EventAt:       now,
		Summary:       "", // copies managed in webapp using the injected data
		CreatorUserID: requesterUser.Id,
		SubjectUserID: requesterUser.Id,
	}

	event.EventType = ParticipantsChanged
	if len(users) == 1 && users[0].Id == requesterUser.Id {
		event.EventType = UserJoinedLeft
	}
	if len(users) == 1 {
		event.SubjectUserID = users[0].Id
	}

	details.Action = action
	details.Requester = requesterUser.Username
	details.Users = make([]string, 0)
	for _, u := range users {
		details.Users = append(details.Users, u.Username)
	}
	detailsJSON, err := json.Marshal(details)
	if err != nil {
		return errors.Wrap(err, "failed to encode timeline event details")
	}
	event.Details = string(detailsJSON)

	if _, err := s.store.CreateTimelineEvent(event); err != nil {
		return errors.Wrap(err, "failed to create timeline event")
	}

	return nil
}

// participateActions adds the user to the run's channel. The caller must verify
// that CreateChannelMemberOnNewParticipant (or forceAddToChannel) is enabled and
// that the requester has ChannelManageMembers permission before calling.
func (s *PlaybookRunServiceImpl) participateActions(playbookRun *PlaybookRun, user *model.User) {
	// DM/GM channels can't have members added — skip the action
	channel, err := s.pluginAPI.Channel.Get(playbookRun.ChannelID)
	if err != nil {
		logrus.WithError(err).WithField("channel_id", playbookRun.ChannelID).Error("participateActions: failed to get channel")
		return
	}
	if channel.IsGroupOrDirect() {
		return
	}
	// Don't do anything if the user is a channel member
	member, _ := s.pluginAPI.Channel.GetMember(playbookRun.ChannelID, user.Id)
	if member != nil {
		return
	}

	// Add user to the channel
	if _, err := s.api.AddChannelMember(playbookRun.ChannelID, user.Id); err != nil {
		logrus.WithError(err).WithField("user_id", user.Id).Error("participateActions: failed to add user to linked channel")
	}
}

func (s *PlaybookRunServiceImpl) postMessageToThreadAndSaveRootID(playbookRunID, channelID string, post *model.Post) error {
	channelIDsToRootIDs, err := s.store.GetBroadcastChannelIDsToRootIDs(playbookRunID)
	if err != nil {
		return errors.Wrapf(err, "error when trying to retrieve ChannelIDsToRootIDs map for playbookRunId '%s'", playbookRunID)
	}

	err = s.poster.PostMessageToThread(channelIDsToRootIDs[channelID], post)
	if err != nil {
		return errors.Wrapf(err, "failed to PostMessageToThread for channelID '%s'", channelID)
	}
	if post.Id == "" {
		return nil
	}

	newRootID := post.RootId
	if newRootID == "" {
		newRootID = post.Id
	}

	if newRootID != channelIDsToRootIDs[channelID] {
		channelIDsToRootIDs[channelID] = newRootID
		if err = s.store.SetBroadcastChannelIDsToRootID(playbookRunID, channelIDsToRootIDs); err != nil {
			return errors.Wrapf(err, "failed to SetBroadcastChannelIDsToRootID for playbookID '%s'", playbookRunID)
		}
	}

	return nil
}

// Follow method lets user follow a specific playbook run
func (s *PlaybookRunServiceImpl) Follow(playbookRunID, userID string) error {
	auditRec := plugin.MakeAuditRecord("followPlaybookRun", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	// Add parameters and context
	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)

	originalRun, err := s.GetPlaybookRun(playbookRunID)
	if err != nil {
		return errors.Wrap(err, "failed to retrieve playbook run")
	}

	// Add current run context to audit
	model.AddEventParameterToAuditRec(auditRec, "teamID", originalRun.TeamID)

	if err := s.store.Follow(playbookRunID, userID); err != nil {
		return errors.Wrapf(err, "user `%s` failed to follow the run `%s`", userID, playbookRunID)
	}

	playbookRun, err := s.GetPlaybookRun(playbookRunID)
	if err != nil {
		return errors.Wrap(err, "failed to retrieve playbook run")
	}
	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, playbookRun, userID)

	// Mark success and add result state for audit
	auditRec.Success()
	auditRec.AddEventResultState(*playbookRun)

	return nil
}

// UnFollow method lets user unfollow a specific playbook run
func (s *PlaybookRunServiceImpl) Unfollow(playbookRunID, userID string) error {
	auditRec := plugin.MakeAuditRecord("unfollowPlaybookRun", model.AuditStatusFail)
	defer s.api.LogAuditRec(auditRec)

	// Add parameters and context
	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)

	originalRun, err := s.GetPlaybookRun(playbookRunID)
	if err != nil {
		return errors.Wrap(err, "failed to retrieve playbook run")
	}

	// Add current run context to audit
	model.AddEventParameterToAuditRec(auditRec, "teamID", originalRun.TeamID)

	if err := s.store.Unfollow(playbookRunID, userID); err != nil {
		return errors.Wrapf(err, "user `%s` failed to unfollow the run `%s`", userID, playbookRunID)
	}

	playbookRun, err := s.GetPlaybookRun(playbookRunID)
	if err != nil {
		return errors.Wrap(err, "failed to retrieve playbook run")
	}

	s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, playbookRun, userID)

	// Mark success and add result state for audit
	auditRec.Success()
	auditRec.AddEventResultState(*playbookRun)

	return nil
}

// UnfollowAllRuns removes userID as a follower from all playbook runs.
func (s *PlaybookRunServiceImpl) UnfollowAllRuns(userID string) error {
	if err := s.store.UnfollowAllRuns(userID); err != nil {
		return errors.Wrapf(err, "user `%s` failed to unfollow all runs", userID)
	}

	return nil
}

// GetFollowers returns list of followers for a specific playbook run
func (s *PlaybookRunServiceImpl) GetFollowers(playbookRunID string) ([]string, error) {
	var followers []string
	var err error
	if followers, err = s.store.GetFollowers(playbookRunID); err != nil {
		return nil, errors.Wrapf(err, "failed to get followers for the run `%s`", playbookRunID)
	}

	return followers, nil
}

// GetFollowersForRuns returns followers keyed by run ID for the given run IDs.
func (s *PlaybookRunServiceImpl) GetFollowersForRuns(playbookRunIDs []string) (map[string][]string, error) {
	followers, err := s.store.GetFollowersForRuns(playbookRunIDs)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get followers for runs")
	}
	return followers, nil
}

func getUserDisplayName(user *model.User) string {
	if user == nil {
		return ""
	}

	if user.FirstName != "" && user.LastName != "" {
		return fmt.Sprintf("%s %s", user.FirstName, user.LastName)
	}

	return fmt.Sprintf("@%s", user.Username)
}

func cleanChannelName(channelName string) string {
	// Lower case only
	channelName = strings.ToLower(channelName)
	// Trim spaces
	channelName = strings.TrimSpace(channelName)
	// Change all dashes to whitespace, remove everything that's not a word or whitespace, all space becomes dashes
	channelName = strings.ReplaceAll(channelName, "-", " ")
	channelName = allNonSpaceNonWordRegex.ReplaceAllString(channelName, "")
	channelName = strings.ReplaceAll(channelName, " ", "-")
	// Remove all leading and trailing dashes
	channelName = strings.Trim(channelName, "-")

	return channelName
}

func addRandomBits(name string) string {
	// Fix too long names (we're adding 5 chars):
	name = truncateRunes(name, maxChannelSlugLength)
	randBits := model.NewId()
	return fmt.Sprintf("%s-%s", name, randBits[:4])
}

func findNewestNonDeletedStatusPost(posts []StatusPost) *StatusPost {
	var newest *StatusPost
	for i, p := range posts {
		if p.DeleteAt == 0 && (newest == nil || p.CreateAt > newest.CreateAt) {
			newest = &posts[i]
		}
	}
	return newest
}

func findNewestNonDeletedPostID(posts []StatusPost) string {
	newest := findNewestNonDeletedStatusPost(posts)
	if newest == nil {
		return ""
	}

	return newest.ID
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// ownerFirstTeamName returns the name of the first active team the owner belongs to.
// Used to construct URLs for DM/GM channels which have no TeamID on the run.
func (s *PlaybookRunServiceImpl) ownerFirstTeamName(ownerUserID string) string {
	teams, err := s.pluginAPI.Team.List(pluginapi.FilterTeamsByUser(ownerUserID))
	if err != nil || len(teams) == 0 {
		return ""
	}
	return teams[0].Name
}

// Helper function to Trigger webhooks
func triggerWebhooks(s *PlaybookRunServiceImpl, webhooks []string, body []byte) {
	for i := range webhooks {
		url := webhooks[i]

		go func() {
			req, err := http.NewRequest("POST", url, bytes.NewReader(body))

			if err != nil {
				logrus.WithError(err).WithField("webhook_url", url).Error("failed to create a POST request to webhook URL")
				return
			}

			req.Header.Set("Content-Type", "application/json")

			resp, err := s.httpClient.Do(req)
			if err != nil {
				logrus.WithError(err).WithField("webhook_url", url).Warn("failed to send a POST request to webhook URL")
				return
			}

			defer resp.Body.Close()

			if resp.StatusCode < 200 || resp.StatusCode > 299 {
				err := errors.Errorf("response code is %d; expected a status code in the 2xx range", resp.StatusCode)
				logrus.WithError(err).WithField("webhook_url", url).Warn("failed to finish a POST request to webhook URL")
			}
		}()
	}

}

func buildAssignedTaskMessageSummary(runs []AssignedRun, locale string, timezone *time.Location, onlyTasksDueUntilToday bool, maxItems int) string {
	var msg strings.Builder

	T := i18n.GetUserTranslations(locale)
	total := 0
	for _, run := range runs {
		total += len(run.Tasks)
	}

	msg.WriteString("##### ")
	msg.WriteString(T("app.user.digest.tasks.heading"))
	msg.WriteString("\n")

	if total == 0 {
		msg.WriteString(T("app.user.digest.tasks.zero_assigned"))
		msg.WriteString("\n")
		return msg.String()
	}

	var tasksNoDueDate, tasksDoAfterToday int
	var displayedTasks, omittedTasks int
	currentTime := timeutils.GetTimeForMillis(model.GetMillis()).In(timezone)
	yesterday := currentTime.Add(-24 * time.Hour)

	appendTask := func(tasksInfo *strings.Builder, line string) {
		if maxItems > 0 && displayedTasks >= maxItems {
			omittedTasks++
			return
		}
		tasksInfo.WriteString(line)
		displayedTasks++
	}

	var runsInfo strings.Builder
	for _, run := range runs {
		var tasksInfo strings.Builder

		for _, task := range run.Tasks {
			// no due date
			if task.ChecklistItem.DueDate == 0 {
				// add information about tasks without due date only if the full list was requested
				if !onlyTasksDueUntilToday {
					appendTask(&tasksInfo, fmt.Sprintf("  - [ ] %s: %s\n", task.ChecklistTitle, task.Title))
				}
				tasksNoDueDate++
				continue
			}
			dueTime := time.Unix(task.ChecklistItem.DueDate/1000, 0).In(timezone)
			// due today
			if timeutils.IsSameDay(dueTime, currentTime) {
				appendTask(&tasksInfo, fmt.Sprintf("  - [ ] %s: %s **`%s`**\n", task.ChecklistTitle, task.Title, T("app.user.digest.tasks.due_today")))
				continue
			}
			// due yesterday
			if timeutils.IsSameDay(dueTime, yesterday) {
				appendTask(&tasksInfo, fmt.Sprintf("  - [ ] %s: %s **`%s`**\n", task.ChecklistTitle, task.Title, T("app.user.digest.tasks.due_yesterday")))
				continue
			}
			// due before yesterday
			if dueTime.Before(currentTime) {
				days := timeutils.GetDaysDiff(dueTime, currentTime)
				appendTask(&tasksInfo, fmt.Sprintf("  - [ ] %s: %s **`%s`**\n", task.ChecklistTitle, task.Title, T("app.user.digest.tasks.due_x_days_ago", days)))
				continue
			}
			// due after today
			if !onlyTasksDueUntilToday {
				days := timeutils.GetDaysDiff(currentTime, dueTime)
				appendTask(&tasksInfo, fmt.Sprintf("  - [ ] %s: %s `%s`\n", task.ChecklistTitle, task.Title, T("app.user.digest.tasks.due_in_x_days", days)))
			}
			tasksDoAfterToday++
		}

		// omit run's title if tasks info is empty
		if tasksInfo.String() != "" {
			fmt.Fprintf(&runsInfo, "[%s](%s?from=digest_assignedtask)\n", run.Name, GetRunDetailsRelativeURL(run.PlaybookRunID))
			runsInfo.WriteString(tasksInfo.String())
		}
	}

	// if we need tasks due now and there are only tasks that are due after today or without due date, skip a message
	if onlyTasksDueUntilToday && tasksDoAfterToday+tasksNoDueDate == total {
		return ""
	}

	// add title
	if onlyTasksDueUntilToday {
		msg.WriteString(T("app.user.digest.tasks.num_assigned_due_until_today", total-tasksDoAfterToday))
	} else {
		msg.WriteString(T("app.user.digest.tasks.num_assigned", total))
	}

	// add info about tasks
	msg.WriteString("\n\n")
	msg.WriteString(runsInfo.String())

	if omittedTasks > 0 {
		msg.WriteString(T("app.user.digest.more_tasks", omittedTasks))
		msg.WriteString("\n")
	}

	// add summary info for tasks without a due date or due date after today
	if tasksDoAfterToday > 0 && onlyTasksDueUntilToday {
		msg.WriteString(":information_source: ")
		msg.WriteString(T("app.user.digest.tasks.due_after_today", tasksDoAfterToday))
		msg.WriteString(" ")
		msg.WriteString(T("app.user.digest.tasks.all_tasks_command"))
	}
	return msg.String()
}

func buildRunsInProgressMessage(runs []RunLink, locale string, maxItems int) string {
	T := i18n.GetUserTranslations(locale)
	total := len(runs)

	msg := "\n"

	msg += "##### " + T("app.user.digest.runs_in_progress.heading") + "\n"
	if total == 0 {
		return msg + T("app.user.digest.runs_in_progress.zero_in_progress") + "\n"
	}

	msg += T("app.user.digest.runs_in_progress.num_in_progress", total) + "\n"

	limit := total
	if maxItems > 0 {
		limit = min(total, maxItems)
	}
	for _, run := range runs[:limit] {
		msg += fmt.Sprintf("- [%s](%s?from=digest_runsinprogress)\n", run.Name, GetRunDetailsRelativeURL(run.PlaybookRunID))
	}
	if maxItems > 0 && total > maxItems {
		msg += T("app.user.digest.more_runs", total-maxItems) + "\n"
	}

	return msg
}

func buildRunsOverdueMessage(runs []RunLink, locale string, maxItems int) string {
	T := i18n.GetUserTranslations(locale)
	total := len(runs)
	msg := "\n"
	msg += "##### " + T("app.user.digest.overdue_status_updates.heading") + "\n"
	if total == 0 {
		return msg + T("app.user.digest.overdue_status_updates.zero_overdue") + "\n"
	}

	msg += T("app.user.digest.overdue_status_updates.num_overdue", total) + "\n"

	limit := total
	if maxItems > 0 {
		limit = min(total, maxItems)
	}
	for _, run := range runs[:limit] {
		msg += fmt.Sprintf("- [%s](%s?from=digest_overduestatus)\n", run.Name, GetRunDetailsRelativeURL(run.PlaybookRunID))
	}
	if maxItems > 0 && total > maxItems {
		msg += T("app.user.digest.more_runs", total-maxItems) + "\n"
	}

	return msg
}

type messageType string

const (
	creationMessage            messageType = "creation"
	finishMessage              messageType = "finish"
	overdueStatusUpdateMessage messageType = "overdue status update"
	restoreMessage             messageType = "restore"
	retroMessage               messageType = "retrospective"
	statusUpdateMessage        messageType = "status update"
)

// broadcasting to channels
func (s *PlaybookRunServiceImpl) broadcastPlaybookRunMessageToChannels(channelIDs []string, post *model.Post, mType messageType, playbookRun *PlaybookRun, logger logrus.FieldLogger) {
	logger = logger.WithField("message_type", mType)

	for _, broadcastChannelID := range channelIDs {
		post.Id = "" // Reset the ID so we avoid cloning the whole object
		if err := s.broadcastPlaybookRunMessage(broadcastChannelID, post, mType, playbookRun); err != nil {
			logger.WithError(err).Error("failed to broadcast run to channel")

			if _, err = s.poster.PostMessage(playbookRun.ChannelID, fmt.Sprintf("Failed to broadcast run %s to the configured channel.", mType)); err != nil {
				logger.WithError(err).WithField("channel_id", playbookRun.ChannelID).Error("failed to post failure message to the channel")
			}
		}
	}
}

func (s *PlaybookRunServiceImpl) broadcastPlaybookRunMessage(broadcastChannelID string, post *model.Post, mType messageType, playbookRun *PlaybookRun) error {
	post.ChannelId = broadcastChannelID
	if err := IsChannelActiveInTeam(post.ChannelId, playbookRun.TeamID, s.pluginAPI); err != nil {
		return errors.Wrap(err, "announcement channel is not active")
	}

	if err := s.postMessageToThreadAndSaveRootID(playbookRun.ID, post.ChannelId, post); err != nil {
		return errors.Wrapf(err, "error posting '%s' message, for playbook '%s', to channelID '%s'", mType, playbookRun.ID, post.ChannelId)
	}

	return nil
}

// dm to users who follow

func (s *PlaybookRunServiceImpl) dmPostToRunFollowers(post *model.Post, mType messageType, playbookRunID, authorID string) error {
	followers, err := s.GetFollowers(playbookRunID)
	if err != nil {
		return errors.Wrap(err, "failed to get followers")
	}

	s.dmPostToUsersWithPermission(followers, post, playbookRunID, authorID)
	return nil
}

func (s *PlaybookRunServiceImpl) dmPostToAutoFollows(post *model.Post, playbookID, playbookRunID, authorID string) error {
	autoFollows, err := s.playbookService.GetAutoFollows(playbookID)
	if err != nil {
		return errors.Wrap(err, "failed to get auto follows")
	}

	s.dmPostToUsersWithPermission(autoFollows, post, playbookRunID, authorID)
	return nil
}

func (s *PlaybookRunServiceImpl) dmPostToUsersWithPermission(users []string, post *model.Post, playbookRunID, authorID string) {
	logger := logrus.WithFields(logrus.Fields{"playbook_run_id": playbookRunID})

	for _, user := range users {
		// Do not send update to the author
		if user == authorID {
			continue
		}

		// Check for access permissions
		if err := s.permissions.RunView(user, playbookRunID); err != nil {
			continue
		}

		post.Id = "" // Reset the ID so we avoid cloning the whole object
		post.RootId = ""
		if err := s.poster.DM(user, post); err != nil {
			logger.WithError(err).WithField("user_id", user).Warn("failed to broadcast post to the user")
		}
	}
}

func (s *PlaybookRunServiceImpl) MessageHasBeenPosted(post *model.Post) {
	runIDs, err := s.store.GetPlaybookRunIDsForChannel(post.ChannelId)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return
		}
		logrus.WithError(err).WithFields(logrus.Fields{
			"post_id":    post.Id,
			"channel_id": post.ChannelId,
		}).Error("unable retrieve run ID from post")
		return
	}

	for _, runID := range runIDs {
		// Get run
		run, err := s.GetPlaybookRun(runID)
		if err != nil {
			logrus.WithError(err).WithFields(logrus.Fields{
				"run_id": runID,
			}).Error("unable retrieve run from ID")
			return
		}
		// The tasks of a finished run cannot change.
		if run.CurrentStatus == StatusFinished {
			continue
		}

		for checklistNum, checklist := range run.Checklists {
			for itemNum, item := range checklist.Items {
				if len(item.Requirements) > 0 {
					// Requirements and mark-as-done message triggers are mutually exclusive.
					continue
				}
				for _, ta := range item.TaskActions {
					if ta.Trigger.Type == KeywordsByUsersTriggerType {
						t, err := NewKeywordsByUsersTrigger(ta.Trigger)
						if err != nil {
							logrus.WithError(err).WithFields(logrus.Fields{
								"type":         ta.Trigger.Type,
								"checklistNum": checklistNum,
								"itemNum":      itemNum,
							}).Error("unable to decode trigger")
							return
						}
						if t.IsTriggered(post) {
							err := s.doActions(ta.Actions, runID, post.UserId, ChecklistItemStateClosed, checklistNum, itemNum)
							if err != nil {
								logrus.WithError(err).WithFields(logrus.Fields{
									"run_id":       runID,
									"checklistNum": checklistNum,
									"itemNum":      itemNum,
								}).Error("can't process task actions")
								return
							}
						}
					}
				}
			}
		}
	}
}

func (s *PlaybookRunServiceImpl) doActions(taskActions []Action, runID string, userID string, ChecklistItemStateClosed string, checklistNum int, itemNum int) error {
	for _, action := range taskActions {
		if action.Type == MarkItemAsDoneActionType {
			a, err := NewMarkItemAsDoneAction(action)
			if err != nil {
				return errors.Wrapf(err, "unable to decode action")
			}
			if a.Payload.Enabled {
				if err := s.ModifyCheckedState(runID, userID, ChecklistItemStateClosed, checklistNum, itemNum); err != nil {
					return errors.Wrapf(err, "can't mark item as done")
				}
			}
		}
	}
	return nil
}

// GetPlaybookRunIDsForUser returns run ids where user is a participant or is following
func (s *PlaybookRunServiceImpl) GetPlaybookRunIDsForUser(userID string) ([]string, error) {
	return s.store.GetPlaybookRunIDsForUser(userID)
}

// createPropertyChangeTimelineEvent creates a timeline event for property changes and returns it.
func (s *PlaybookRunServiceImpl) createPropertyChangeTimelineEvent(
	userID string,
	playbookRunID string,
	propertyField *PropertyField,
	oldValue json.RawMessage,
	newValue json.RawMessage,
) (*TimelineEvent, error) {
	// Get user info for summary
	user, err := s.pluginAPI.User.Get(userID)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to resolve user %s", userID)
	}

	// Format values for display
	oldValueDisplay, oldIsEmpty := s.formatPropertyValueForDisplay(propertyField, oldValue)
	newValueDisplay, newIsEmpty := s.formatPropertyValueForDisplay(propertyField, newValue)

	// Build summary based on change type
	var summary string
	if oldIsEmpty && !newIsEmpty {
		// Initial set
		summary = fmt.Sprintf("@%s set %s to %s", user.Username, propertyField.Name, newValueDisplay)
	} else if newIsEmpty {
		// Cleared
		summary = fmt.Sprintf("@%s cleared %s", user.Username, propertyField.Name)
	} else {
		// Normal update
		summary = fmt.Sprintf("@%s updated %s from %s to %s", user.Username, propertyField.Name, oldValueDisplay, newValueDisplay)
	}

	// Create details struct
	details := PropertyChangedDetails{
		PropertyFieldID:   propertyField.ID,
		PropertyFieldName: propertyField.Name,
		OldValue:          oldValue,
		NewValue:          newValue,
		OldValueDisplay:   nil,
		NewValueDisplay:   nil,
	}

	// Set display values only if not empty
	if !oldIsEmpty {
		details.OldValueDisplay = &oldValueDisplay
	}
	if !newIsEmpty {
		details.NewValueDisplay = &newValueDisplay
	}

	detailsJSON, err := json.Marshal(details)
	if err != nil {
		return nil, errors.Wrap(err, "failed to marshal property change details")
	}

	// Create timeline event
	timestamp := model.GetMillis()
	event := &TimelineEvent{
		PlaybookRunID: playbookRunID,
		CreateAt:      timestamp,
		EventAt:       timestamp,
		EventType:     PropertyChanged,
		Summary:       summary,
		Details:       string(detailsJSON),
		SubjectUserID: userID,
	}

	createdEvent, err := s.store.CreateTimelineEvent(event)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create timeline event for property change")
	}

	return createdEvent, nil
}

// SetRunPropertyValue sets a property value for a playbook run and sends websocket updates
func (s *PlaybookRunServiceImpl) SetRunPropertyValue(userID, playbookRunID, propertyFieldID string, value json.RawMessage) (*PropertyValue, error) {
	auditRec := plugin.MakeAuditRecord("setRunPropertyValue", model.AuditStatusFail)
	if s.api != nil {
		defer s.api.LogAuditRec(auditRec)
	}

	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)
	model.AddEventParameterToAuditRec(auditRec, "propertyFieldID", propertyFieldID)

	run, err := s.GetPlaybookRun(playbookRunID)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get playbook run")
	}

	// get the property field at play:
	var propertyField *PropertyField
	for _, pf := range run.PropertyFields {
		if pf.ID == propertyFieldID {
			propertyField = &pf
			break
		}
	}

	if propertyField == nil {
		return nil, errors.Wrap(ErrPropertyFieldNotOnRun, "property field does not belong to this run")
	}

	// Items set via SetPropertyUserAssignee store the caller's field ID, which may be the
	// playbook-level parent ID rather than the run-level field ID. Compute the parent so
	// resolvePropertyUserAssignmentsForField can find both kinds of items.
	parentFieldID := propertyField.Attrs.ParentID

	var currentValue json.RawMessage
	for _, pfv := range run.PropertyValues {
		if pfv.FieldID == propertyFieldID {
			currentValue = pfv.Value
			break
		}
	}

	// For user-type fields, reject any non-empty user ID that is not a member of the
	// run's team/channel. This prevents an attacker with property-write access from adding
	// arbitrary users to the run as participants via addAssigneeParticipantAndDM.
	if propertyField.Type == model.PropertyFieldTypeUser {
		var targetUserID string
		if err := json.Unmarshal(value, &targetUserID); err == nil && targetUserID != "" {
			var notMember bool
			if run.TeamID == "" {
				_, memberErr := s.pluginAPI.Channel.GetMember(run.ChannelID, targetUserID)
				notMember = memberErr != nil
			} else {
				notMember = !IsMemberOfTeam(targetUserID, run.TeamID, s.pluginAPI)
			}
			if notMember {
				return nil, errors.Wrapf(ErrNoPermissions, "user %s does not have access to the run", targetUserID)
			}
		}
	}

	propertyValue, err := s.propertyService.UpsertRunPropertyValue(playbookRunID, propertyFieldID, value)
	if err != nil {
		return nil, errors.Wrap(err, "failed to upsert property value")
	}
	if propertyValue == nil {
		return nil, errors.New("upsert property value returned nil without error")
	}

	// Capture the full pre-mutation run for the WS incremental diff. Must be a deep clone
	// because resolvePropertyUserAssignmentsForField mutates run.Checklists in-place, and a
	// shallow struct copy would share the same backing slice.
	var originalRun *PlaybookRun
	if s.configService.IsIncrementalUpdatesEnabled() {
		originalRun = run.Clone()
	}

	// replace it in the run object we have at hand
	var found bool
	for i, pfv := range run.PropertyValues {
		if pfv.FieldID == propertyFieldID {
			run.PropertyValues[i] = *propertyValue
			found = true
			break
		}
	}
	if !found {
		run.PropertyValues = append(run.PropertyValues, *propertyValue)
	}

	newUserID := extractUserIDFromPropertyValue(value)

	fieldIDs := []string{propertyFieldID}
	if parentFieldID != "" {
		fieldIDs = append(fieldIDs, parentFieldID)
	}

	var affectedItemSnapshots []propertyUserItemSnapshot

	var valueChanged, shouldSendWS bool
	var evaluationResult *ConditionEvaluationResult

	if !s.propertyValuesEqual(propertyField, currentValue, value) {
		valueChanged = true
		shouldSendWS = true
		var err error
		evaluationResult, err = s.conditionService.EvaluateConditionsOnValueChanged(run, propertyFieldID)
		if err != nil {
			return nil, errors.Wrap(err, "failed to evaluate property conditions")
		}

		// Snapshot after condition evaluation so any newly-added items are included.
		affectedItemSnapshots = collectPropertyUserItemSnapshots(run.Checklists, fieldIDs)

		resolvePropertyUserAssignmentsForField(run.Checklists, fieldIDs, newUserID)

		if _, err := s.store.UpdatePlaybookRun(run); err != nil {
			return nil, errors.Wrap(err, "failed to update run checklists")
		}

		// ONLY post channel message if new tasks were added
		if evaluationResult != nil && evaluationResult.AnythingAdded() {
			s.PostPropertyChangeMessage(userID, run, propertyField, value, evaluationResult)
		}
	} else {
		// Value unchanged — still resolve assignees in case new condition tasks were added.
		// Snapshot before resolving so we can detect which items actually changed.
		affectedItemSnapshots = collectPropertyUserItemSnapshots(run.Checklists, fieldIDs)
		assigneesChanged := resolvePropertyUserAssignmentsForField(run.Checklists, fieldIDs, newUserID)
		if assigneesChanged {
			shouldSendWS = true
			if _, err := s.store.UpdatePlaybookRun(run); err != nil {
				return nil, errors.Wrap(err, "failed to persist property_user assignee re-resolution")
			}
		}
	}

	// Create AssigneeChanged timeline events for items whose resolved assignee changed.
	var anyAssigneeChanged bool
	for _, snap := range affectedItemSnapshots {
		item := &run.Checklists[snap.checklistIdx].Items[snap.itemIdx]
		if item.AssigneeID == snap.oldAssigneeID {
			continue
		}
		anyAssigneeChanged = true
		summary := fmt.Sprintf("changed assignee of checklist item **%s** via property field", stripmd.Strip(snap.title))
		te := &TimelineEvent{
			PlaybookRunID: playbookRunID,
			CreateAt:      item.AssigneeModified,
			EventAt:       item.AssigneeModified,
			EventType:     AssigneeChanged,
			Summary:       summary,
			SubjectUserID: userID,
		}
		if createdTE, teErr := s.store.CreateTimelineEvent(te); teErr != nil {
			logrus.WithError(teErr).WithField("run_id", playbookRunID).Warn("failed to create AssigneeChanged event for property_user")
		} else {
			run.TimelineEvents = append(run.TimelineEvents, *createdTE)
		}
	}

	// Add the newly resolved user as a participant and DM them once for the whole field change.
	participantsMaybeChanged := anyAssigneeChanged && newUserID != ""
	if participantsMaybeChanged {
		var dmMessage string
		if actor, aErr := s.pluginAPI.User.Get(userID); aErr == nil {
			runURL := fmt.Sprintf("[%s](%s?from=dm_assignedtask)\n", run.Name, GetRunDetailsRelativeURL(playbookRunID))
			dmMessage = fmt.Sprintf("@%s assigned you task(s) via the **%s** property for the run: %s   #taskassigned",
				actor.Username, propertyField.Name, runURL)
		} else {
			s.pluginAPI.Log.Warn("failed to get user for property-user assignee DM", "user_id", userID, "err", aErr.Error())
		}
		s.addAssigneeParticipantAndDM(playbookRunID, userID, newUserID, run.ParticipantIDs, run.OwnerUserID, dmMessage)
	}

	// Create timeline event for the property change and append it to the run so the
	// WS diff includes the new event and the frontend is notified without a page reload.
	if valueChanged {
		if createdEvent, err := s.createPropertyChangeTimelineEvent(userID, playbookRunID, propertyField, currentValue, value); err != nil {
			logrus.WithError(err).WithField("run_id", playbookRunID).Warn("failed to create timeline event for property change")
		} else {
			run.TimelineEvents = append(run.TimelineEvents, *createdEvent)
		}
	}

	// Send WS notification when the value changed or assignees were re-resolved.
	// Re-read the run only when addAssigneeParticipantAndDM ran, to pick up any participant
	// list changes it made in the store. Otherwise the in-memory run is already up to date.
	if shouldSendWS {
		wsRun := run
		if participantsMaybeChanged {
			if refreshed, wsErr := s.GetPlaybookRun(playbookRunID); wsErr != nil {
				logrus.WithError(wsErr).WithField("run_id", playbookRunID).Warn("failed to refresh run before websocket update after property change")
			} else {
				wsRun = refreshed
			}
		}
		s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, wsRun)
	}

	auditRec.Success()

	return propertyValue, nil
}

// applyInitialPropertyValues upserts caller-supplied initial property values onto a newly-created run.
// propertyCopyResult must come from CopyPlaybookPropertiesToRun so field/option mappings are available.
// Returns an error if any submitted value cannot be applied so that run creation is aborted rather than silently incomplete.
func (s *PlaybookRunServiceImpl) applyInitialPropertyValues(playbookRun *PlaybookRun, propertyCopyResult *PropertyCopyResult, initialValues map[string]json.RawMessage, logger *logrus.Entry) (*PlaybookRun, error) {
	runFieldByID := make(map[string]*PropertyField, len(propertyCopyResult.CopiedFields))
	for i := range propertyCopyResult.CopiedFields {
		runFieldByID[propertyCopyResult.CopiedFields[i].ID] = &propertyCopyResult.CopiedFields[i]
	}
	upsertedValues := make([]PropertyValue, 0, len(initialValues))
	for playbookFieldID, rawValue := range initialValues {
		runFieldID, ok := propertyCopyResult.FieldMappings[playbookFieldID]
		if !ok {
			return nil, errors.Errorf("initial property value references unknown playbook field ID %s", playbookFieldID)
		}
		if len(rawValue) == 0 {
			continue
		}
		translatedValue, err := translateOptionIDs(rawValue, propertyCopyResult.OptionMappings)
		if err != nil {
			return nil, errors.Wrapf(err, "failed to translate option IDs for initial property value for field %s", playbookFieldID)
		}
		runField, ok := runFieldByID[runFieldID]
		if !ok {
			return nil, errors.Errorf("run field %s (mapped from playbook field %s) not found in copied fields", runFieldID, playbookFieldID)
		}
		if _, err := s.propertyService.UpsertRunPropertyValueWithField(playbookRun.ID, runField, translatedValue); err != nil {
			return nil, errors.Wrapf(err, "failed to upsert initial property value for field %s", runFieldID)
		}
		upsertedValues = append(upsertedValues, PropertyValue{FieldID: runFieldID, Value: translatedValue})
	}
	playbookRun.PropertyValues = append(playbookRun.PropertyValues, upsertedValues...)
	return playbookRun, nil
}

// propertyValuesEqual compares two property values for equality based on the property field type
func (s *PlaybookRunServiceImpl) propertyValuesEqual(field *PropertyField, oldValue, newValue json.RawMessage) bool {
	switch field.Type {
	case "text":
		return s.compareTextValues(oldValue, newValue)
	case "select":
		return s.compareSelectValues(oldValue, newValue)
	case "multiselect":
		return s.compareMultiselectValues(oldValue, newValue)
	}
	return s.compareTextValues(oldValue, newValue)
}

// compareTextValues compares text property values
func (s *PlaybookRunServiceImpl) compareTextValues(oldValue, newValue json.RawMessage) bool {
	oldStr := s.normalizeStringValue(oldValue)
	newStr := s.normalizeStringValue(newValue)
	return oldStr == newStr
}

// compareSelectValues compares select property values
func (s *PlaybookRunServiceImpl) compareSelectValues(oldValue, newValue json.RawMessage) bool {
	oldStr := s.normalizeStringValue(oldValue)
	newStr := s.normalizeStringValue(newValue)
	return oldStr == newStr
}

// compareMultiselectValues compares multiselect property values as sets (order doesn't matter)
func (s *PlaybookRunServiceImpl) compareMultiselectValues(oldValue, newValue json.RawMessage) bool {
	var oldArray, newArray []string

	if len(oldValue) > 0 && string(oldValue) != "null" {
		if err := json.Unmarshal(oldValue, &oldArray); err != nil {
			return false
		}
	}

	if len(newValue) > 0 && string(newValue) != "null" {
		if err := json.Unmarshal(newValue, &newArray); err != nil {
			return false
		}
	}

	if len(oldArray) != len(newArray) {
		return false
	}

	newMap := make(map[string]struct{}, len(newArray))
	for _, val := range newArray {
		newMap[val] = struct{}{}
	}
	for _, oldVal := range oldArray {
		if _, exists := newMap[oldVal]; !exists {
			return false
		}
	}

	return true
}

// normalizeStringValue converts a JSON value to a normalized string
func (s *PlaybookRunServiceImpl) normalizeStringValue(value json.RawMessage) string {
	if len(value) == 0 {
		return ""
	}

	str := string(value)
	if str == "null" {
		return ""
	}

	// Try to unmarshal as string to handle quoted strings
	var unquoted string
	if err := json.Unmarshal(value, &unquoted); err == nil {
		return unquoted
	}

	return str
}

// PostPropertyChangeMessage posts a bot message when a property value changes
func (s *PlaybookRunServiceImpl) PostPropertyChangeMessage(userID string, run *PlaybookRun, propertyField *PropertyField, newValue json.RawMessage, evaluationResult *ConditionEvaluationResult) {
	// Get user info
	user, err := s.pluginAPI.User.Get(userID)
	if err != nil {
		logrus.WithError(err).WithField("user_id", userID).Error("failed to get user for property change message")
		return
	}

	// Format the new value for display
	displayValue, isEmpty := s.formatPropertyValueForDisplay(propertyField, newValue)

	// Build base message
	var message string
	if isEmpty {
		message = fmt.Sprintf("@%s cleared %s", user.Username, propertyField.Name)
	} else {
		message = fmt.Sprintf("@%s updated %s to %s", user.Username, propertyField.Name, displayValue)
	}

	// Add condition changes if any
	if evaluationResult != nil && evaluationResult.AnythingAdded() {
		var parts []string
		for checklistTitle, changes := range evaluationResult.ChecklistChanges {
			if changes.Added > 0 {
				if changes.Added == 1 {
					parts = append(parts, fmt.Sprintf("the addition of 1 new task to **%s** checklist", checklistTitle))
				} else {
					parts = append(parts, fmt.Sprintf("the addition of %d new tasks to **%s** checklist", changes.Added, checklistTitle))
				}
			}
		}

		if len(parts) > 0 {
			message += ", resulting in " + strings.Join(parts, ", ")
		}
	}

	// Post the message
	_, err = s.poster.PostMessage(run.ChannelID, "%s", message)
	if err != nil {
		logrus.WithError(err).WithFields(logrus.Fields{
			"user_id":           userID,
			"playbook_run_id":   run.ID,
			"property_field_id": propertyField.ID,
			"channel_id":        run.ChannelID,
		}).Error("failed to post property change message")
	}
}

func resolveRoleAssignments(checklists []Checklist, ownerID, creatorID string) {
	for ci := range checklists {
		for ii := range checklists[ci].Items {
			item := &checklists[ci].Items[ii] //nolint:gosec
			switch item.AssigneeType {
			case AssigneeTypeOwner:
				item.AssigneeID = ownerID
			case AssigneeTypeCreator:
				item.AssigneeID = creatorID
			}
		}
	}
}

// resolveOwnerRoleAssignments re-resolves ONLY Owner role assignments when ownership changes.
func resolveOwnerRoleAssignments(checklists []Checklist, ownerID string) {
	now := model.GetMillis()
	for ci := range checklists {
		for ii := range checklists[ci].Items {
			item := &checklists[ci].Items[ii] //nolint:gosec
			if item.AssigneeType == AssigneeTypeOwner && item.AssigneeID != ownerID {
				item.AssigneeID = ownerID
				item.AssigneeModified = now
				updateChecklistAndItemTimestamp(&checklists[ci], item, now) //nolint:gosec
			}
		}
	}
}

// applyAssigneeUpdate normalizes the item to a specific-user assignment.
// Returns true when the item was already in that state (caller may skip the store write);
// returns false when role/property-field state must still be persisted, even if AssigneeID is unchanged.
func applyAssigneeUpdate(item *ChecklistItem, assigneeID string) (noChangeNeeded bool) {
	noChangeNeeded = assigneeID == item.AssigneeID && item.AssigneeType == AssigneeTypeSpecificUser && item.AssigneePropertyFieldID == "" && item.AssigneeGroupID == ""
	item.AssigneeType = AssigneeTypeSpecificUser
	item.AssigneePropertyFieldID = ""
	item.AssigneeGroupID = ""
	if !noChangeNeeded {
		item.BlockHandback = nil
	}
	return noChangeNeeded
}

// applyPropertyUserAssigneeUpdate sets the item's assignee type to property_user, sets the field
// ID and the already-resolved user ID. Returns true if no change was needed (all fields already match).
func applyPropertyUserAssigneeUpdate(item *ChecklistItem, propertyFieldID string, resolvedUserID string) (noChangeNeeded bool) {
	noChangeNeeded = propertyFieldID == item.AssigneePropertyFieldID &&
		item.AssigneeType == AssigneeTypePropertyUser &&
		resolvedUserID == item.AssigneeID &&
		item.AssigneeGroupID == ""
	item.AssigneeType = AssigneeTypePropertyUser
	item.AssigneePropertyFieldID = propertyFieldID
	item.AssigneeID = resolvedUserID
	item.AssigneeGroupID = ""
	if !noChangeNeeded {
		item.BlockHandback = nil
	}
	return noChangeNeeded
}

// extractUserIDFromPropertyValue extracts a user ID from a JSON property value.
// Property values for User fields are stored as quoted JSON strings like `"uXYZ123"`.
// The same wire format is validated by validatePropertyValue in property_service.go.
func extractUserIDFromPropertyValue(value json.RawMessage) string {
	if value == nil {
		return ""
	}
	var userID string
	if err := json.Unmarshal(value, &userID); err != nil {
		return ""
	}
	return userID
}

// addAssigneeParticipantAndDM adds resolvedUserID as a run participant (if not already)
// and sends them a DM notification. Both operations are best-effort and do not abort the
// caller on failure. Pass dmMessage="" to skip the DM (e.g. when the actor IS the assignee).
func (s *PlaybookRunServiceImpl) addAssigneeParticipantAndDM(playbookRunID, actorUserID, resolvedUserID string, participantIDs []string, ownerUserID, dmMessage string) {
	if resolvedUserID == "" {
		return
	}
	if resolvedUserID != ownerUserID {
		if !slices.Contains(participantIDs, resolvedUserID) {
			// Anyone authorized to set the assignee in the first place (run owner, any
			// participant, admin, or channel-post-permission holder for channelChecklist/DM-GM
			// runs) is also authorized to trigger this auto-add — matching the same gate already
			// enforced at every HTTP/GraphQL entry point that reaches this helper, and matching
			// the explicit AddRunParticipants invite flow, which permits the identical outcome.
			logFields := logrus.Fields{
				"actor_user_id":   actorUserID,
				"target_user_id":  resolvedUserID,
				"playbook_run_id": playbookRunID,
			}
			if err := s.permissions.RunManageProperties(actorUserID, playbookRunID); err != nil {
				if errors.Is(err, ErrNoPermissions) {
					logrus.WithError(err).WithFields(logFields).Warn("actor lacks permission to add assignee as run participant")
				} else {
					logrus.WithError(err).WithFields(logFields).Warn("failed to determine actor's permission to add assignee as run participant")
				}
				return
			}
			addedUserIDs, err := s.AddParticipants(playbookRunID, []string{resolvedUserID}, actorUserID, false, false)
			if err != nil {
				logrus.WithError(err).WithFields(logFields).Warn("failed to add assignee as participant")
			}
			// Check membership by result, not by error: AddParticipants can return a
			// non-empty result alongside an error (DB write succeeded, a later step
			// didn't), and can silently drop a target who fails membership validation.
			if !slices.Contains(addedUserIDs, resolvedUserID) {
				return
			}
		}
	}
	// Only DM users who can actually view the run. A group member who has since lost team access may
	// still be in participantIDs (membership isn't pruned on team removal), and the DM carries the
	// run and task names.
	if dmMessage != "" && resolvedUserID != actorUserID && s.permissions.RunView(resolvedUserID, playbookRunID) == nil {
		if err := s.poster.DM(resolvedUserID, &model.Post{Message: dmMessage}); err != nil {
			logrus.WithError(err).WithFields(logrus.Fields{
				"target_user_id":  resolvedUserID,
				"playbook_run_id": playbookRunID,
			}).Warn("failed to send DM to property_user assignee")
		}
	}
}

// resolveGroupMemberIDs returns the user IDs of all members of the given group, paging through the
// group membership API.
func (s *PlaybookRunServiceImpl) resolveGroupMemberIDs(groupID string) ([]string, error) {
	var memberIDs []string
	perPage := 1000
	for page := 0; ; page++ {
		users, err := s.pluginAPI.Group.GetMemberUsers(groupID, page, perPage)
		if err != nil {
			return nil, errors.Wrapf(err, "failed to get member users for group %s", groupID)
		}
		for _, user := range users {
			memberIDs = append(memberIDs, user.Id)
		}
		if len(users) < perPage {
			break
		}
	}
	return memberIDs, nil
}

// addGroupMemberParticipantsAndDM adds each of the given group members as a run participant (if not
// already) and DMs them. Best-effort, mirroring addAssigneeParticipantAndDM: failures are logged and
// do not abort the caller. Callers resolve the member IDs beforehand (see SetGroupAssignee) so a
// membership-lookup failure aborts the assignment rather than committing it with no members added.
// For large groups this performs one participant add per member.
func (s *PlaybookRunServiceImpl) addGroupMemberParticipantsAndDM(playbookRunID, actorUserID string, memberIDs []string, participantIDs []string, ownerUserID, dmMessage string) {
	for _, memberID := range memberIDs {
		s.addAssigneeParticipantAndDM(playbookRunID, actorUserID, memberID, participantIDs, ownerUserID, dmMessage)
	}
}

// groupAssigneeDMMessage builds the task-assignment DM sent to each group member. Returns an empty
// string (no DM) when the acting user can't be resolved.
func (s *PlaybookRunServiceImpl) groupAssigneeDMMessage(playbookRun *PlaybookRun, actorUserID, groupDisplayName, taskTitle string) string {
	actor, err := s.pluginAPI.User.Get(actorUserID)
	if err != nil {
		return ""
	}
	runURL := fmt.Sprintf("[%s](%s?from=dm_assignedtask)\n", playbookRun.Name, GetRunDetailsRelativeURL(playbookRun.ID))
	return fmt.Sprintf("@%s assigned your group **%s** the task **%s** for the run: %s   #taskassigned",
		actor.Username, groupDisplayName, stripmd.Strip(taskTitle), runURL)
}

// repairMissingGroupMembers re-adds and DMs group members who are not yet participants of the run.
// It runs on a same-group reassignment (a no-op for the assignment itself) so a transient
// participant-add failure from an earlier attempt is repaired, without re-DMing members who were
// already added. A member who was added but whose DM failed is already a participant, so they are
// skipped here and not re-notified. A membership-lookup failure leaves the (correct) assignment
// untouched and is logged rather than surfaced as an error.
//
// It returns the post-repair run when membership actually changed (for the caller to broadcast),
// or nil when there was nothing to repair or no add succeeded.
func (s *PlaybookRunServiceImpl) repairMissingGroupMembers(playbookRun *PlaybookRun, actorUserID, groupID, groupDisplayName, taskTitle string) *PlaybookRun {
	memberIDs, err := s.resolveGroupMemberIDs(groupID)
	if err != nil {
		logrus.WithError(err).WithField("playbook_run_id", playbookRun.ID).Warn("failed to resolve group members to repair group assignment")
		return nil
	}

	var missing []string
	for _, memberID := range memberIDs {
		if !slices.Contains(playbookRun.ParticipantIDs, memberID) {
			missing = append(missing, memberID)
		}
	}
	if len(missing) == 0 {
		return nil
	}

	participantCountBefore := len(playbookRun.ParticipantIDs)
	dmMessage := s.groupAssigneeDMMessage(playbookRun, actorUserID, groupDisplayName, taskTitle)
	s.addGroupMemberParticipantsAndDM(playbookRun.ID, actorUserID, missing, playbookRun.ParticipantIDs, playbookRun.OwnerUserID, dmMessage)

	// Report the post-repair run only if an add actually landed (adds are best-effort and only
	// ever grow the participant set), so a no-op retry stays free of a redundant broadcast.
	updatedRun, err := s.GetPlaybookRun(playbookRun.ID)
	if err != nil {
		logrus.WithError(err).WithField("playbook_run_id", playbookRun.ID).Warn("failed to reload run after repairing group members")
		return nil
	}
	if len(updatedRun.ParticipantIDs) == participantCountBefore {
		return nil
	}
	return updatedRun
}

// resolvePropertyUserAssignmentsForField returns true if any item's AssigneeID changed.
// fieldIDs may contain a run-level field ID and/or its playbook-level parent ID so that
// items stored with either form are resolved in a single pass.
func resolvePropertyUserAssignmentsForField(checklists []Checklist, fieldIDs []string, userID string) bool {
	anyChanged := false
	now := model.GetMillis()
	for ci := range checklists {
		for ii := range checklists[ci].Items {
			item := &checklists[ci].Items[ii]
			// AssigneePropertyFieldID equality is the load-bearing guard; the AssigneeType
			// check prevents accidentally retyping items that happen to share the field ID.
			if item.AssigneeType == AssigneeTypePropertyUser && slices.Contains(fieldIDs, item.AssigneePropertyFieldID) {
				noChangeNeeded := applyPropertyUserAssigneeUpdate(item, item.AssigneePropertyFieldID, userID)
				if !noChangeNeeded {
					item.AssigneeModified = now
					updateChecklistAndItemTimestamp(&checklists[ci], item, now)
					anyChanged = true
				}
			}
		}
	}
	return anyChanged
}

// resolvePropertyUserAssignmentsFromRun resolves property_user assignees by looking up
// each item's field ID in the run's in-memory PropertyValues slice.
// Returns true if any item's AssigneeID changed.
func resolvePropertyUserAssignmentsFromRun(run *PlaybookRun) bool {
	if run == nil {
		return false
	}
	pvMap := make(map[string]json.RawMessage, len(run.PropertyValues))
	for _, pv := range run.PropertyValues {
		pvMap[pv.FieldID] = pv.Value
	}

	now := model.GetMillis()
	anyChanged := false
	for ci := range run.Checklists {
		for ii := range run.Checklists[ci].Items {
			item := &run.Checklists[ci].Items[ii]
			if item.AssigneeType != AssigneeTypePropertyUser || item.AssigneePropertyFieldID == "" {
				continue
			}
			resolvedUserID := extractUserIDFromPropertyValue(pvMap[item.AssigneePropertyFieldID])
			noChangeNeeded := applyPropertyUserAssigneeUpdate(item, item.AssigneePropertyFieldID, resolvedUserID)
			if !noChangeNeeded {
				item.AssigneeModified = now
				anyChanged = true
			}
		}
	}
	return anyChanged
}

// remapAssigneePropertyFieldIDs updates AssigneePropertyFieldID on checklist items
// from playbook-level field IDs to run-level field IDs using the provided mapping.
func remapAssigneePropertyFieldIDs(checklists []Checklist, fieldMappings map[string]string) {
	for ci := range checklists {
		for ii := range checklists[ci].Items {
			item := &checklists[ci].Items[ii]
			if item.AssigneePropertyFieldID == "" {
				continue
			}
			if newID, ok := fieldMappings[item.AssigneePropertyFieldID]; ok {
				item.AssigneePropertyFieldID = newID
			} else {
				// Field not copied to the run (e.g., deleted from the playbook).
				// Clear the stale reference so the item falls back to unassigned
				// rather than remaining permanently unresolvable.
				item.AssigneePropertyFieldID = ""
				item.AssigneeType = AssigneeTypeSpecificUser
				item.AssigneeID = ""
			}
		}
	}
}

// propertyUserItemSnapshot captures a checklist item's identity and its AssigneeID at a
// point in time so that post-mutation code can detect which items actually changed.
type propertyUserItemSnapshot struct {
	checklistIdx  int
	itemIdx       int
	title         string
	oldAssigneeID string
}

// collectPropertyUserItemSnapshots returns snapshots for all checklist items whose
// AssigneeType is property_user and whose AssigneePropertyFieldID matches one of fieldIDs.
func collectPropertyUserItemSnapshots(checklists []Checklist, fieldIDs []string) []propertyUserItemSnapshot {
	var snapshots []propertyUserItemSnapshot
	for ci := range checklists {
		for ii := range checklists[ci].Items {
			item := &checklists[ci].Items[ii]
			if item.AssigneeType == AssigneeTypePropertyUser && slices.Contains(fieldIDs, item.AssigneePropertyFieldID) {
				snapshots = append(snapshots, propertyUserItemSnapshot{
					checklistIdx:  ci,
					itemIdx:       ii,
					title:         item.Title,
					oldAssigneeID: item.AssigneeID,
				})
			}
		}
	}
	return snapshots
}

// formatPropertyValueForDisplay formats a property value for display in bot messages and timeline events,
// resolving user and multiuser values to display names.
// Returns the display string and a boolean indicating if the value is empty
func (s *PlaybookRunServiceImpl) formatPropertyValueForDisplay(propertyField *PropertyField, value json.RawMessage) (string, bool) {
	str, empty := s.makeRunNameFormatFunc()(propertyField, value)
	if empty {
		return "", true
	}
	if len([]rune(str)) > propertyValueMaxDisplayLength {
		return truncateRunes(str, propertyValueMaxDisplayLength-3) + "...", false
	}
	return str, false
}

// ResolveRunCreationParams validates template placeholders and resolves the run owner.
// Call before CreatePlaybookRun to surface template errors before a run number is consumed.
// It does not allocate a sequential run number; that happens exclusively in CreatePlaybookRun.
func (s *PlaybookRunServiceImpl) ResolveRunCreationParams(playbookRun *PlaybookRun, pb *Playbook, initialValues map[string]json.RawMessage, source string) error {
	if pb == nil {
		return nil
	}

	logger := logrus.WithField("playbook_id", pb.ID)

	if playbookRun.PlaybookID != "" && pb.ID != playbookRun.PlaybookID {
		return errors.Wrap(ErrMalformedPlaybookRun, "playbook ID mismatch between run and supplied playbook")
	}
	if playbookRun.PlaybookID == "" {
		playbookRun.PlaybookID = pb.ID
	}

	fields, attributesLicensed, err := s.loadTemplateFields(pb, strings.TrimSpace(playbookRun.Name))
	if err != nil {
		return err
	}

	s.resolveOwner(playbookRun, logger)

	template, err := s.prepareTemplate(pb, source, fields, attributesLicensed, logger)
	if err != nil {
		return err
	}

	sanitizedValues := s.sanitizePropertyValues(fields, initialValues, logger)
	return s.dryRunValidateTemplate(pb, playbookRun, template, fields, sanitizedValues, nil, logger)
}

// resolveAndAllocate prepares the run name template, allocates the sequential run number, and
// resolves all placeholders. It is the sole allocation point — no other path may set RunNumber
// or SequentialID. Returns the channel display name.
func (s *PlaybookRunServiceImpl) resolveAndAllocate(playbookRun *PlaybookRun, pb *Playbook, initialValues map[string]json.RawMessage, source string) (string, error) {
	logger := logrus.WithField("playbook_id", pb.ID)

	if playbookRun.PlaybookID == "" {
		playbookRun.PlaybookID = pb.ID
	}

	userSuppliedName := strings.TrimSpace(playbookRun.Name)

	// Re-read the authoritative playbook row just before allocating the run number so that
	// RunNumberPrefix and ChannelNameTemplate come from the same consistent snapshot as the
	// allocated SequentialID. An admin editing the playbook between preflight and submit would
	// otherwise produce a run whose stamped name disagrees with the stored sequential ID.
	latestPb, err := s.playbookService.Get(pb.ID)
	if err != nil {
		return "", errors.Wrap(err, "failed to re-read playbook before allocation")
	}
	pb = &latestPb

	fields, attributesLicensed, err := s.loadTemplateFields(pb, userSuppliedName)
	if err != nil {
		return "", err
	}

	template, err := s.prepareTemplate(pb, source, fields, attributesLicensed, logger)
	if err != nil {
		return "", err
	}

	sanitizedValues := s.sanitizePropertyValues(fields, initialValues, logger)

	// Create one formatFunc instance shared between dry-run validation and real resolution
	// to avoid duplicate pluginAPI.User.Get calls for user-type fields.
	formatFunc := s.makeRunNameFormatFunc()

	if err := s.dryRunValidateTemplate(pb, playbookRun, template, fields, sanitizedValues, formatFunc, logger); err != nil {
		return "", err
	}

	// Allocate sequential run number. Gaps are acceptable (Jira-style) if creation fails after this point.
	var runNumber int64
	if playbookRun.PlaybookID != "" {
		runNumber, err = s.playbookService.IncrementRunNumber(playbookRun.PlaybookID)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				return "", errors.Wrap(ErrMalformedPlaybookRun, "playbook not found during run creation")
			}
			return "", errors.Wrap(err, "failed to allocate run number")
		}
	}

	return s.resolveRunName(playbookRun, pb, template, fields, sanitizedValues, userSuppliedName, runNumber, formatFunc, logger)
}

// loadTemplateFields checks whether the attributes licence is active and, if the playbook's
// channel name template or the caller-supplied name contains placeholders, fetches the
// associated property fields — tokens in a user-supplied name are resolved the same as the
// template's, so its fields must be loaded too.
func (s *PlaybookRunServiceImpl) loadTemplateFields(pb *Playbook, userSuppliedName string) (fields []PropertyField, attributesLicensed bool, err error) {
	attributesLicensed = s.licenseChecker.PlaybookAttributesAllowed()
	if attributesLicensed && (strings.Contains(pb.ChannelNameTemplate, "{") || strings.Contains(userSuppliedName, "{")) {
		fields, err = s.propertyService.GetPropertyFields(pb.ID)
		if err != nil {
			return nil, false, errors.Wrap(err, "failed to load property fields for template resolution")
		}
	}
	return fields, attributesLicensed, nil
}

// resolveOwner applies the DefaultOwnerID fallback and validates team membership,
// falling back to ReporterUserID when the resolved owner is not on the team.
func (s *PlaybookRunServiceImpl) resolveOwner(playbookRun *PlaybookRun, logger *logrus.Entry) {
	if playbookRun.OwnerUserID == "" && playbookRun.DefaultOwnerID != "" {
		if playbookRun.TeamID != "" && !IsMemberOfTeam(playbookRun.DefaultOwnerID, playbookRun.TeamID, s.pluginAPI) {
			logger.WithFields(logrus.Fields{
				"user_id":     playbookRun.DefaultOwnerID,
				"team_id":     playbookRun.TeamID,
				"run_id":      playbookRun.ID,
				"playbook_id": playbookRun.PlaybookID,
			}).Warn("default owner is not a member of the run's team; falling back to run creator as owner")
		} else {
			playbookRun.OwnerUserID = playbookRun.DefaultOwnerID
		}
	}
	if playbookRun.OwnerUserID == "" {
		playbookRun.OwnerUserID = playbookRun.ReporterUserID
	}
}

// prepareTemplate validates and self-heals the channel name template from the playbook snapshot.
// It returns the cleaned template string to use for name resolution.
func (s *PlaybookRunServiceImpl) prepareTemplate(pb *Playbook, source string, fields []PropertyField, attributesLicensed bool, logger *logrus.Entry) (string, error) {
	// Snapshot to local to avoid TOCTOU with concurrent playbook mutations.
	template := pb.ChannelNameTemplate

	// Self-heal: strip unknown field placeholders left by a failed delete, then persist atomically.
	// Only runs when the license is active so that fields are loaded and the known-field set is
	// accurate. When the license is inactive the second check below returns an error immediately,
	// leaving the template intact for when the license is re-activated.
	if template != "" && attributesLicensed {
		if unknownFields := ValidateTemplate(template, ResolveOptions{Fields: fields}); len(unknownFields) > 0 {
			cleaned := template
			for _, f := range unknownFields {
				cleaned = StripFieldFromTemplate(cleaned, f)
			}
			if cleaned != template {
				updated, err := s.playbookService.UpdateChannelNameTemplateIfUnchanged(pb.ID, template, cleaned)
				if err != nil {
					logger.WithError(err).Warn("failed to persist cleaned channel name template; proceeding with stale template stripped in-memory")
					template = cleaned
				} else if updated {
					template = cleaned
				} else {
					logger.Warn("channel name template changed concurrently; skipping self-heal write to avoid overwriting admin edit")
				}
			}
		}
	}

	// Property placeholders require an active attributes license and cannot be supplied
	// via dialog or slash command (those sources have no property value input). This only
	// matters when the template will actually be used to resolve the run name — an unlocked
	// template is just a prefill suggestion, so its placeholders must not block run creation.
	// Check against the cleaned template so deleted-field ghosts don't trip this gate.
	if TemplateLocked(pb, template) {
		if propertyPlaceholders := PropertyPlaceholders(template, fields); len(propertyPlaceholders) > 0 {
			if !attributesLicensed {
				return "", errors.Wrap(ErrMalformedPlaybookRun, "this playbook uses property-based name templates but the attributes license is not active")
			}
			switch source {
			case RunSourceDialog:
				return "", errors.Wrap(ErrMalformedPlaybookRun, "this playbook requires property values that cannot be provided via the dialog; use the webapp creation flow instead")
			case RunSourceCommand:
				return "", errors.Wrap(ErrMalformedPlaybookRun, "this playbook uses property-based name templates; please create runs via the web interface")
			}
		}
	}

	return template, nil
}

// sanitizePropertyValues filters initialValues to known fields and sanitizes each value.
// Invalid values are dropped with a warning.
func (s *PlaybookRunServiceImpl) sanitizePropertyValues(fields []PropertyField, initialValues map[string]json.RawMessage, logger *logrus.Entry) map[string]json.RawMessage {
	fieldByID := make(map[string]*PropertyField, len(fields))
	for i := range fields {
		fieldByID[fields[i].ID] = &fields[i]
	}
	sanitized := make(map[string]json.RawMessage, len(initialValues))
	for fieldID, rawVal := range initialValues {
		f, ok := fieldByID[fieldID]
		if !ok {
			continue
		}
		val, err := s.propertyService.SanitizePropertyValue(f.Type, rawVal)
		if err != nil {
			logger.WithError(err).WithField("field_id", fieldID).Warn("skipping invalid property value during template resolution; will be validated in CreatePlaybookRun")
			continue
		}
		sanitized[fieldID] = val
	}
	return sanitized
}

// dryRunValidateTemplate validates that all fields referenced by the channel name template have
// non-empty values. It uses a sentinel sequential ID to avoid consuming a real run number.
// sanitizedValues must come from sanitizePropertyValues — callers are responsible for sanitizing once.
// Pass a non-nil formatFunc to share its user-display-name cache with a subsequent resolveRunName call.
func (s *PlaybookRunServiceImpl) dryRunValidateTemplate(pb *Playbook, playbookRun *PlaybookRun, template string, fields []PropertyField, sanitizedValues map[string]json.RawMessage, formatFunc FormatFunc, logger *logrus.Entry) error {
	if !TemplateLocked(pb, template) {
		return nil
	}
	if formatFunc == nil {
		formatFunc = s.makeRunNameFormatFunc()
	}
	systemTokens := s.buildSystemTokens(playbookRun, "")

	const dryRunSeqSentinel int64 = 99999
	dryRunTokens := make(map[string]string, len(systemTokens))
	for k, v := range systemTokens {
		dryRunTokens[k] = v
	}
	dryRunTokens["SEQ"] = FormatSequentialID(pb.RunNumberPrefix, dryRunSeqSentinel)

	_, unresolved := ResolveTemplate(template, ResolveOptions{
		Fields:       fields,
		Values:       sanitizedValues,
		SystemTokens: dryRunTokens,
		FormatFunc:   formatFunc,
	})
	if len(unresolved) > 0 {
		return errors.Wrapf(ErrMalformedPlaybookRun, "channel name template references fields with missing or empty values: %s", strings.Join(unresolved, ", "))
	}
	return nil
}

// resolveRunName resolves the channel name template using the given runNumber (already allocated
// by the caller), sets playbookRun.Name, RunNumber, and SequentialID, and returns the channel
// display name. sanitizedValues must come from sanitizePropertyValues — callers are responsible
// for sanitizing once. Pass a non-nil formatFunc to reuse its user-display-name cache from a
// prior dryRunValidateTemplate call.
func (s *PlaybookRunServiceImpl) resolveRunName(playbookRun *PlaybookRun, pb *Playbook, template string, fields []PropertyField, sanitizedValues map[string]json.RawMessage, userSuppliedName string, runNumber int64, formatFunc FormatFunc, logger *logrus.Entry) (string, error) {
	playbookRun.RunNumber = runNumber
	seqID := FormatSequentialID(pb.RunNumberPrefix, runNumber)
	playbookRun.SequentialID = seqID

	if formatFunc == nil {
		formatFunc = s.makeRunNameFormatFunc()
	}
	systemTokens := s.buildSystemTokens(playbookRun, "")
	systemTokens["SEQ"] = seqID

	var resolvedRunName, resolvedChannelName string
	locked := TemplateLocked(pb, template)
	if locked {
		resolved, unresolved := ResolveTemplate(template, ResolveOptions{
			Fields:       fields,
			Values:       sanitizedValues,
			SystemTokens: systemTokens,
			FormatFunc:   formatFunc,
		})
		if len(unresolved) > 0 {
			for _, u := range unresolved {
				if strings.EqualFold(u, "SEQ") && seqID == "" {
					return "", errors.Wrap(ErrMalformedPlaybookRun, "channel name template uses {SEQ} but run number was not allocated — playbook migration may be incomplete")
				}
			}
			return "", errors.Wrapf(ErrMalformedPlaybookRun, "channel name template references unknown or unresolved fields: %s", strings.Join(unresolved, ", "))
		}
		resolvedRunName = strings.TrimSpace(truncateRunes(resolved, MaxRunNameLength))
		resolvedChannelName = strings.Join(strings.Fields(truncateRunes(resolvedRunName, model.ChannelDisplayNameMaxRunes)), " ")
	}

	if resolvedRunName == "" {
		switch {
		case locked:
			// The template is authoritative but resolved to nothing (e.g. a whitespace-only
			// literal) — a non-empty userSuppliedName must NOT be allowed to silently win here,
			// and the "allows overriding the name" message below would be backwards for a
			// locked template, so this case must come before the userSuppliedName check.
			return "", errors.Wrap(ErrMalformedPlaybookRun, "channel name template resolved to an empty name")
		case userSuppliedName != "":
			// Best-effort: resolve any recognized tokens within the user's own name too, so
			// typing e.g. "Release {Version}" behaves the same whether that text came from the
			// playbook's template or was typed freehand. Unlike the template branch above, an
			// unresolved token here is left as literal text rather than rejected — the user
			// didn't necessarily intend it as a placeholder.
			resolvedRunName, _ = ResolveTemplate(userSuppliedName, ResolveOptions{
				Fields:       fields,
				Values:       sanitizedValues,
				SystemTokens: systemTokens,
				FormatFunc:   formatFunc,
			})
		case template != "":
			return "", errors.Wrap(ErrMalformedPlaybookRun, "run name is required: this playbook's channel name template allows overriding the name")
		case seqID != "":
			resolvedRunName = seqID + " - Untitled"
		default:
			resolvedRunName = "Untitled"
		}
		resolvedRunName = strings.TrimSpace(truncateRunes(resolvedRunName, MaxRunNameLength))
	}

	playbookRun.Name = resolvedRunName
	if resolvedChannelName == "" {
		resolvedChannelName = resolvedRunName
	}
	return resolvedChannelName, nil
}

// resolveRunTemplate runs ResolveTemplate with standard run-context system tokens and FormatFunc.
// ResolveRunCreationParams calls ResolveTemplate directly (not this helper) so it can share one
// makeRunNameFormatFunc() instance — and its user-display-name cache — across the dry-run and real
// resolve passes, avoiding duplicate pluginAPI.User.Get calls for user-type fields.
func (s *PlaybookRunServiceImpl) resolveRunTemplate(template string, run *PlaybookRun, seqID string, fields []PropertyField, values map[string]json.RawMessage) (string, []string) {
	return ResolveTemplate(template, ResolveOptions{
		Fields:       fields,
		Values:       values,
		SystemTokens: s.buildSystemTokens(run, seqID),
		FormatFunc:   s.makeRunNameFormatFunc(),
	})
}

// buildSystemTokens returns the SEQ/OWNER/CREATOR/RUN_DATE token map for template resolution.
// Empty userID produces an empty token; user lookup failures fall back to the raw user ID.
func (s *PlaybookRunServiceImpl) buildSystemTokens(run *PlaybookRun, seqID string) map[string]string {
	ownerName := ""
	if run.OwnerUserID != "" {
		ownerName = s.resolveUserDisplayName(run.OwnerUserID)
	}
	creatorName := ""
	var creator *model.User
	if run.ReporterUserID != "" {
		var err error
		creator, err = s.pluginAPI.User.Get(run.ReporterUserID)
		if err != nil {
			creator = nil
		}
		creatorName = s.userDisplayName(run.ReporterUserID, creator)
	}
	return map[string]string{
		"SEQ":      seqID,
		"OWNER":    ownerName,
		"CREATOR":  creatorName,
		"RUN_DATE": formatRunDate(run.CreateAt, creator),
	}
}

// formatRunDate formats a run's creation time as YYYY-MM-DD in the creator's timezone, falling
// back to UTC when the creator or their timezone is unknown. A zero createAt (a preflight check
// before the run exists) uses the current time.
func formatRunDate(createAt int64, creator *model.User) string {
	if createAt == 0 {
		createAt = model.GetMillis()
	}
	loc := time.UTC
	if creator != nil {
		if tz, err := timeutils.GetUserTimezone(creator); err == nil {
			loc = tz
		}
	}
	return time.UnixMilli(createAt).In(loc).Format(time.DateOnly)
}

// resolveUserDisplayName resolves a user ID to a display name, falling back to the raw ID.
// Honors PrivacySettings.ShowFullName: when false, returns the username instead of the full/nickname name.
func (s *PlaybookRunServiceImpl) resolveUserDisplayName(userID string) string {
	user, err := s.pluginAPI.User.Get(userID)
	if err != nil {
		user = nil
	}
	return s.userDisplayName(userID, user)
}

// userDisplayName formats a fetched user's display name, falling back to userID when user is nil.
func (s *PlaybookRunServiceImpl) userDisplayName(userID string, user *model.User) string {
	if user == nil {
		return userID
	}
	nameFormat := model.ShowNicknameFullName
	if showFullName := s.pluginAPI.Configuration.GetConfig().PrivacySettings.ShowFullName; showFullName != nil && !*showFullName {
		nameFormat = model.ShowUsername
	}
	displayName := model.SanitizeUnicode(user.GetDisplayName(nameFormat))
	if displayName == "" {
		return user.Username
	}
	return displayName
}

// makeRunNameFormatFunc returns a FormatFunc that resolves user-type fields to display names.
// The returned closure caches lookups and is NOT safe for concurrent use — create one per invocation.
func (s *PlaybookRunServiceImpl) makeRunNameFormatFunc() FormatFunc {
	userCache := map[string]string{}
	return func(field *PropertyField, raw json.RawMessage) (string, bool) {
		if field == nil {
			return "", true
		}
		switch field.Type {
		case model.PropertyFieldTypeUser:
			var userID string
			if err := json.Unmarshal(raw, &userID); err != nil || userID == "" {
				return DefaultFormatPropertyValue(field, raw)
			}
			if cached, ok := userCache[userID]; ok {
				return cached, false
			}
			name := s.resolveUserDisplayName(userID)
			userCache[userID] = name
			return name, false

		case model.PropertyFieldTypeMultiuser:
			var userIDs []string
			if err := json.Unmarshal(raw, &userIDs); err != nil || len(userIDs) == 0 {
				return DefaultFormatPropertyValue(field, raw)
			}
			var names []string
			for _, uid := range userIDs {
				if cached, ok := userCache[uid]; ok {
					names = append(names, cached)
					continue
				}
				name := s.resolveUserDisplayName(uid)
				userCache[uid] = name
				names = append(names, name)
			}
			return strings.Join(names, ", "), false

		default:
			return DefaultFormatPropertyValue(field, raw)
		}
	}
}

// translateOptionIDs remaps playbook-scoped option IDs to run-scoped IDs using the provided mapping.
// Handles both single-option (JSON string) and multi-option (JSON array) values.
func translateOptionIDs(raw json.RawMessage, optionMappings map[string]string) (json.RawMessage, error) {
	if len(optionMappings) == 0 {
		return raw, nil
	}
	// Try single string (select field)
	var single string
	if err := json.Unmarshal(raw, &single); err == nil {
		if mapped, ok := optionMappings[single]; ok {
			b, err := json.Marshal(mapped)
			if err != nil {
				return nil, errors.Wrap(err, "failed to marshal translated option ID")
			}
			return b, nil
		}
		// Not a select option ID (e.g. user-type field passing a user ID) — pass through unchanged.
		return raw, nil
	}
	// Try array of strings (multiselect field)
	var multi []string
	if err := json.Unmarshal(raw, &multi); err == nil {
		translated := make([]string, 0, len(multi))
		var dropped []string
		for _, id := range multi {
			if mapped, ok := optionMappings[id]; ok {
				translated = append(translated, mapped)
			} else {
				dropped = append(dropped, id)
			}
		}
		if len(dropped) > 0 {
			logrus.WithField("option_ids", dropped).Warn("translateOptionIDs: option IDs not found in mapping, dropping from multiselect value")
		}
		b, err := json.Marshal(translated)
		if err != nil {
			return nil, errors.Wrap(err, "failed to marshal translated option IDs")
		}
		return b, nil
	}
	return raw, nil
}

// resolveMessageForRun resolves {FieldName}/{SEQ}/{OWNER}/{CREATOR}/{RUN_DATE} placeholders in msg for the given run.
func (s *PlaybookRunServiceImpl) resolveMessageForRun(msg string, run *PlaybookRun) string {
	if msg == "" || run == nil || !strings.Contains(msg, "{") {
		return msg
	}
	return s.resolveAttributePlaceholders(msg, run)
}

// resolveAttributePlaceholders replaces {FieldName} and system tokens in msg using the run's property values and metadata.
// Unknown tokens are left as-is. Uses run.PropertyFields/PropertyValues populated by GetPlaybookRun.
func (s *PlaybookRunServiceImpl) resolveAttributePlaceholders(msg string, run *PlaybookRun) string {
	if msg == "" || run == nil {
		return msg
	}

	values := run.PropertyValues

	valuesMap := make(map[string]json.RawMessage, len(values))
	for _, v := range values {
		valuesMap[v.FieldID] = v.Value
	}

	resolved, _ := s.resolveRunTemplate(msg, run, run.SequentialID, run.PropertyFields, valuesMap)
	// Strip {SEQ} from legacy runs (no sequential ID) rather than leaving the placeholder verbatim.
	// Also clean up any orphaned separator left by the removal (e.g. "{SEQ} - title" → "title").
	if run.SequentialID == "" {
		resolved = seqTokenRegex.ReplaceAllString(resolved, "")
		resolved = strings.TrimSpace(resolved)
		if strings.HasPrefix(resolved, "- ") {
			resolved = strings.TrimSpace(resolved[2:])
		}
		if strings.HasSuffix(resolved, " -") {
			resolved = strings.TrimSpace(resolved[:len(resolved)-2])
		}
	}
	return resolved
}

// maxChannelSlugLength is the maximum byte length for a channel slug before appending
// random collision-avoidance bits (5 chars: "-XXXX"). 59 + 5 = 64 = ChannelNameMaxLength.
const maxChannelSlugLength = 59

func truncateRunes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max])
}
