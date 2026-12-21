// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package app

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
	"gopkg.in/guregu/null.v4"
)

// Playbook represents a desired business outcome, from which playbook runs are started to solve
// a specific instance.
// The tag export supports the export/import feature. If the field makes sense for export, the value should be
// the JSON name of the item in the export format. If the field should not be exported the value should be "-".
// Fields should be exported if they are not server specific like InvitedUserIDs or are tracking metadata like CreateAt.
type Playbook struct {
	ID                                      string                 `json:"id" export:"-"`
	Title                                   string                 `json:"title" export:"title"`
	Description                             string                 `json:"description" export:"description"`
	Public                                  bool                   `json:"public" export:"-"`
	TeamID                                  string                 `json:"team_id" export:"-"`
	CreatePublicPlaybookRun                 bool                   `json:"create_public_playbook_run" export:"-"`
	CreateAt                                int64                  `json:"create_at" export:"-"`
	UpdateAt                                int64                  `json:"update_at" export:"-"`
	DeleteAt                                int64                  `json:"delete_at" export:"-"`
	NumStages                               int64                  `json:"num_stages" export:"-"`
	NumSteps                                int64                  `json:"num_steps" export:"-"`
	NumRuns                                 int64                  `json:"num_runs" export:"-"`
	NumActions                              int64                  `json:"num_actions" export:"-"`
	LastRunAt                               int64                  `json:"last_run_at" export:"-"`
	Checklists                              []Checklist            `json:"checklists" export:"-"`
	Members                                 []PlaybookMember       `json:"members" export:"-"`
	ReminderMessageTemplate                 string                 `json:"reminder_message_template" export:"reminder_message_template"`
	ReminderTimerDefaultSeconds             int64                  `json:"reminder_timer_default_seconds" export:"reminder_timer_default_seconds"`
	StatusUpdateEnabled                     bool                   `json:"status_update_enabled" export:"status_update_enabled"`
	InvitedUserIDs                          []string               `json:"invited_user_ids" export:"-"`
	InvitedGroupIDs                         []string               `json:"invited_group_ids" export:"-"`
	InviteUsersEnabled                      bool                   `json:"invite_users_enabled" export:"-"`
	DefaultOwnerID                          string                 `json:"default_owner_id" export:"-"`
	DefaultOwnerEnabled                     bool                   `json:"default_owner_enabled" export:"-"`
	BroadcastChannelIDs                     []string               `json:"broadcast_channel_ids" export:"-"`
	WebhookOnCreationURLs                   []string               `json:"webhook_on_creation_urls" export:"-"`
	WebhookOnCreationEnabled                bool                   `json:"webhook_on_creation_enabled" export:"-"`
	MessageOnJoin                           string                 `json:"message_on_join" export:"message_on_join"`
	MessageOnJoinEnabled                    bool                   `json:"message_on_join_enabled" export:"message_on_join_enabled"`
	RetrospectiveReminderIntervalSeconds    int64                  `json:"retrospective_reminder_interval_seconds" export:"retrospective_reminder_interval_seconds"`
	RetrospectiveTemplate                   string                 `json:"retrospective_template" export:"retrospective_template"`
	RetrospectiveEnabled                    bool                   `json:"retrospective_enabled" export:"retrospective_enabled"`
	WebhookOnStatusUpdateURLs               []string               `json:"webhook_on_status_update_urls" export:"-"`
	SignalAnyKeywords                       []string               `json:"signal_any_keywords" export:"signal_any_keywords"`
	SignalAnyKeywordsEnabled                bool                   `json:"signal_any_keywords_enabled" export:"signal_any_keywords_enabled"`
	CategorizeChannelEnabled                bool                   `json:"categorize_channel_enabled" export:"categorize_channel_enabled"`
	CategoryName                            string                 `json:"category_name" export:"category_name"`
	RunSummaryTemplateEnabled               bool                   `json:"run_summary_template_enabled" export:"run_summary_template_enabled"`
	RunSummaryTemplate                      string                 `json:"run_summary_template" export:"run_summary_template"`
	ChannelNameTemplate                     string                 `json:"channel_name_template" export:"channel_name_template"`
	ChannelNameTemplateLocked               bool                   `json:"channel_name_template_locked" export:"channel_name_template_locked"`
	DefaultPlaybookAdminRole                string                 `json:"default_playbook_admin_role" export:"-"`
	DefaultPlaybookMemberRole               string                 `json:"default_playbook_member_role" export:"-"`
	DefaultRunAdminRole                     string                 `json:"default_run_admin_role" export:"-"`
	DefaultRunMemberRole                    string                 `json:"default_run_member_role" export:"-"`
	Metrics                                 []PlaybookMetricConfig `json:"metrics" export:"metrics"`
	ActiveRuns                              int64                  `json:"active_runs" export:"-"`
	CreateChannelMemberOnNewParticipant     bool                   `json:"create_channel_member_on_new_participant" export:"create_channel_member_on_new_participant"`
	RemoveChannelMemberOnRemovedParticipant bool                   `json:"remove_channel_member_on_removed_participant" export:"remove_channel_member_on_removed_participant"`

	// ChannelID is the identifier of the channel that would be -potentially- linked
	// to any new run of this playbook
	ChannelID string `json:"channel_id" export:"channel_id"`

	// ChannelMode is the playbook>run>channel flow used
	ChannelMode ChannelPlaybookMode `json:"channel_mode" export:"channel_mode"`

	RunNumberPrefix string `json:"run_number_prefix" export:"run_number_prefix"`
	// NextRunNumber is a server-managed counter. It is write-ignored on API input and must never be set by callers.
	NextRunNumber int64 `json:"-" export:"-"`
	AdminOnlyEdit bool  `json:"admin_only_edit" export:"-"`

	OwnerGroupOnlyActions bool `json:"owner_group_only_actions" export:"owner_group_only_actions"`

	NewChannelOnly bool `json:"new_channel_only" export:"new_channel_only"`

	AutoArchiveChannel bool `json:"auto_archive_channel" export:"auto_archive_channel"`

	// PhasesEnabled shows a phase timeline on the run page. The phases are the run's task lists
	// when UseChecklistsAsPhases is set, and CustomPhases otherwise.
	PhasesEnabled bool `json:"phases_enabled" export:"phases_enabled"`

	// UseChecklistsAsPhases makes each task list of a run a phase, moved by its tasks. It implies
	// PhasesEnabled.
	UseChecklistsAsPhases bool `json:"use_checklists_as_phases" export:"use_checklists_as_phases"`

	// CustomPhases are the phases of a run when phases are enabled without task lists. Kept while
	// the playbook uses task lists, so switching back finds them.
	CustomPhases []CustomPhase `json:"custom_phases" export:"custom_phases"`

	// PlaybookType is PlaybookTypeOperational or PlaybookTypeExercise. Exercise runs are left
	// out of timing reports by default.
	PlaybookType string `json:"playbook_type" export:"playbook_type"`

	TimingMetrics []TimingMetric `json:"timing_metrics" export:"timing_metrics"`

	// DisabledTaskStates are the OptionalTaskStates people cannot move this playbook's tasks to.
	DisabledTaskStates []string `json:"disabled_task_states" export:"disabled_task_states"`

	// Deprecated: preserved for backwards compatibility with v1.27
	BroadcastEnabled             bool `json:"broadcast_enabled" export:"-"`
	WebhookOnStatusUpdateEnabled bool `json:"webhook_on_status_update_enabled" export:"-"`

	// IsFavorite is populated on list responses when requested; not persisted on the playbook row.
	IsFavorite bool `json:"is_favorite" export:"-"`
}

const (
	PlaybookRoleMember = "playbook_member"
	PlaybookRoleAdmin  = "playbook_admin"
)

const (
	MetricTypeDuration = "metric_duration"
	MetricTypeCurrency = "metric_currency"
	MetricTypeInteger  = "metric_integer"
)

const MaxMetricsPerPlaybook = 4

// ValidateMetricType returns an error unless metricType is one of the supported metric types.
func ValidateMetricType(metricType string) error {
	switch metricType {
	case MetricTypeDuration, MetricTypeCurrency, MetricTypeInteger:
		return nil
	}
	return errors.Errorf("unknown metric type: %q", metricType)
}

type PlaybookMember struct {
	UserID      string   `json:"user_id"`
	Roles       []string `json:"roles"`
	SchemeRoles []string `json:"scheme_roles"`
}

// PlaybookSchemeRoles holds the playbook role names a team's scheme assigns. Teams without a
// scheme fall back to the built-in PlaybookRoleAdmin/PlaybookRoleMember.
type PlaybookSchemeRoles struct {
	AdminRole  string
	MemberRole string
}

type PlaybookMetricConfig struct {
	ID          string   `json:"id" export:"-"`
	PlaybookID  string   `json:"playbook_id" export:"-"`
	Title       string   `json:"title" export:"title"`
	Description string   `json:"description" export:"description"`
	Type        string   `json:"type" export:"type"`
	Target      null.Int `json:"target" export:"target"`
}

func (pm PlaybookMember) Clone() PlaybookMember {
	newPlaybookMember := pm
	if len(pm.Roles) != 0 {
		newPlaybookMember.Roles = append([]string(nil), pm.Roles...)
	}
	if len(pm.SchemeRoles) != 0 {
		newPlaybookMember.SchemeRoles = append([]string(nil), pm.SchemeRoles...)
	}
	return newPlaybookMember
}

func (p Playbook) Clone() Playbook {
	newPlaybook := p
	var newChecklists []Checklist
	for _, c := range p.Checklists {
		newChecklists = append(newChecklists, c.Clone())
	}
	newPlaybook.Checklists = newChecklists
	newPlaybook.Metrics = append([]PlaybookMetricConfig(nil), p.Metrics...)
	newPlaybook.TimingMetrics = append([]TimingMetric(nil), p.TimingMetrics...)
	newPlaybook.DisabledTaskStates = append([]string(nil), p.DisabledTaskStates...)
	if p.CustomPhases != nil {
		newPlaybook.CustomPhases = append([]CustomPhase{}, p.CustomPhases...)
	}
	var newMembers []PlaybookMember
	for _, m := range p.Members {
		newMembers = append(newMembers, m.Clone())
	}
	newPlaybook.Members = newMembers
	if len(p.InvitedUserIDs) != 0 {
		newPlaybook.InvitedUserIDs = append([]string(nil), p.InvitedUserIDs...)
	}
	if len(p.InvitedGroupIDs) != 0 {
		newPlaybook.InvitedGroupIDs = append([]string(nil), p.InvitedGroupIDs...)
	}
	if len(p.SignalAnyKeywords) != 0 {
		newPlaybook.SignalAnyKeywords = append([]string(nil), p.SignalAnyKeywords...)
	}
	if len(p.BroadcastChannelIDs) != 0 {
		newPlaybook.BroadcastChannelIDs = append([]string(nil), p.BroadcastChannelIDs...)
	}
	if len(p.WebhookOnCreationURLs) != 0 {
		newPlaybook.WebhookOnCreationURLs = append([]string(nil), p.WebhookOnCreationURLs...)
	}
	if len(p.WebhookOnStatusUpdateURLs) != 0 {
		newPlaybook.WebhookOnStatusUpdateURLs = append([]string(nil), p.WebhookOnStatusUpdateURLs...)
	}
	return newPlaybook
}

func (p *Playbook) SwapConditionIDs(conditionMapping map[string]*Condition) {
	for i := range p.Checklists {
		for j := range p.Checklists[i].Items {
			item := &p.Checklists[i].Items[j]
			if item.ConditionID != "" {
				if newCondition, exists := conditionMapping[item.ConditionID]; exists {
					item.ConditionID = newCondition.ID
					item.ConditionAction = ConditionActionHidden
				}
			}
		}
	}
}

func (p Playbook) MarshalJSON() ([]byte, error) {
	type Alias Playbook

	old := Alias(p.Clone())
	// replace nils with empty slices for the frontend
	if old.Checklists == nil {
		old.Checklists = []Checklist{}
	}
	for j, cl := range old.Checklists {
		if cl.Items == nil {
			old.Checklists[j].Items = []ChecklistItem{}
		}
		// Always compute ItemsOrder fresh to prevent data inconsistency
		old.Checklists[j].ItemsOrder = p.Checklists[j].GetItemsOrder()
	}
	if old.Members == nil {
		old.Members = []PlaybookMember{}
	}
	if old.CustomPhases == nil {
		old.CustomPhases = []CustomPhase{}
	}
	if old.Metrics == nil {
		old.Metrics = []PlaybookMetricConfig{}
	}
	if old.InvitedUserIDs == nil {
		old.InvitedUserIDs = []string{}
	}
	if old.InvitedGroupIDs == nil {
		old.InvitedGroupIDs = []string{}
	}
	if old.SignalAnyKeywords == nil {
		old.SignalAnyKeywords = []string{}
	}
	if old.BroadcastChannelIDs == nil {
		old.BroadcastChannelIDs = []string{}
	}
	if old.WebhookOnCreationURLs == nil {
		old.WebhookOnCreationURLs = []string{}
	}
	if old.WebhookOnStatusUpdateURLs == nil {
		old.WebhookOnStatusUpdateURLs = []string{}
	}

	return json.Marshal(old)
}

func (p Playbook) GetRunChannelID() string {
	if p.ChannelMode == PlaybookRunLinkExistingChannel {
		return p.ChannelID
	}
	return ""
}

// ChecklistCommon allows access on common fields of Checklist and api.UpdateChecklist
type ChecklistCommon interface {
	GetItems() []ChecklistItemCommon
}

// MaxChecklistJSONLength is the maximum checklist JSON stored for a playbook.
// sqlstore.maxJSONLength must stay equal to this value.
const MaxChecklistJSONLength = 256 * 1024

// Checklist represents a checklist in a playbook.
type Checklist struct {
	// ID is the identifier of the checklist.
	ID string `json:"id" export:"-"`

	// Title is the name of the checklist.
	Title string `json:"title" export:"title"`

	// Items is an array of all the items in the checklist.
	Items []ChecklistItem `json:"items" export:"-"`

	// ItemsOrder is the sort order of the checklist items
	ItemsOrder []string `json:"items_order" export:"-"`

	// UpdateAt is when this checklist was last modified
	UpdateAt int64 `json:"update_at" export:"-"`
}

func (c Checklist) GetItems() []ChecklistItemCommon {
	items := make([]ChecklistItemCommon, len(c.Items))
	for i := range c.Items {
		items[i] = &c.Items[i]
	}
	return items
}

func (c Checklist) GetItemsOrder() []string {
	if len(c.Items) == 0 {
		return nil
	}
	itemsOrder := make([]string, len(c.Items))
	for i, item := range c.Items {
		itemsOrder[i] = item.ID
	}
	return itemsOrder
}

func (c Checklist) Clone() Checklist {
	newChecklist := c
	newChecklist.Items = append([]ChecklistItem(nil), c.Items...)
	// Don't copy ItemsOrder - always compute fresh to prevent data inconsistency
	newChecklist.ItemsOrder = nil
	return newChecklist
}

// ChecklistItemCommon allows access on common fields of ChecklistItem and api.UpdateChecklistItem
type ChecklistItemCommon interface {
	GetAssigneeID() string

	SetAssigneeModified(modified int64)
	SetState(state string)
	SetStateModified(modified int64)
	SetCommandLastRun(lastRun int64)
	ClearRequirementValues()
}

// ChecklistItem represents an item in a checklist.
type ChecklistItem struct {
	// ID is the identifier of the checklist item. Runs keep the playbook's item IDs, which is
	// what binds timing metrics to tasks.
	ID string `json:"id" export:"id"`

	// Title is the content of the checklist item.
	Title string `json:"title" export:"title"`

	// State is the state of the checklist item: "closed" if it's checked, "skipped" if it has
	// been skipped, the empty string otherwise.
	State string `json:"state" export:"-"`

	// StateModified is the timestamp, in milliseconds since epoch, of the last time the item's
	// state was modified. 0 if it was never modified.
	StateModified int64 `json:"state_modified" export:"-"`

	// BlockedReason explains why the item is blocked. Only set while State is "blocked".
	BlockedReason string `json:"blocked_reason,omitempty" export:"-"`

	// BlockedByUserIDs are the users the item is waiting on. Only set while State is "blocked".
	BlockedByUserIDs []string `json:"blocked_by_user_ids,omitempty" export:"-"`

	// BlockHandback is set while the item is blocked and was assigned to the first user it is
	// blocked by. Unblocking restores this assignment.
	BlockHandback *BlockHandback `json:"block_handback,omitempty" export:"-"`

	// AssigneeID is the identifier of the user to whom this item is assigned.
	AssigneeID string `json:"assignee_id" export:"-"`

	// AssigneeModified is the timestamp, in milliseconds since epoch, of the last time the item's
	// assignee was modified. 0 if it was never modified.
	AssigneeModified int64 `json:"assignee_modified" export:"-"`
	// AssigneeType determines how the assignee is resolved. Empty string means a specific user (AssigneeID).
	AssigneeType string `json:"assignee_type" export:"assignee_type"`
	// AssigneePropertyFieldID is the property field whose value is used when AssigneeType == AssigneeTypePropertyUser.
	AssigneePropertyFieldID string `json:"assignee_property_field_id" export:"assignee_property_field_id"`

	// AssigneeOnlyComplete, when true and an assignee is set, restricts checking/unchecking
	// this item to the assignee. Anyone may still change the assignee.
	AssigneeOnlyComplete bool `json:"assignee_only_complete" export:"assignee_only_complete"`

	// Command, if not empty, is the slash command that can be run as part of this item.
	Command string `json:"command" export:"command"`

	// CommandLastRun is the timestamp, in milliseconds since epoch, of the last time the item's
	// slash command was run. 0 if it was never run.
	CommandLastRun int64 `json:"command_last_run" export:"-"`

	// AIPrompt, if not empty, is a request for an AI agent that can be sent as part of this item.
	// It may contain the same {variables} as run name templates.
	AIPrompt string `json:"ai_prompt" export:"ai_prompt"`

	// Description is a string with the markdown content of the long description of the item.
	Description string `json:"description" export:"description"`

	// LastSkipped is the timestamp, in milliseconds since epoch, of the last time the item
	// was skipped. 0 if it was never skipped.
	LastSkipped int64 `json:"delete_at" export:"-"`

	// DueDate is the timestamp, in milliseconds since epoch. indicates relative or absolute due date
	// of the checklist item. 0 if not set.
	// Playbook can have only relative timstamp, run can have only absolute timestamp.
	DueDate int64 `json:"due_date" export:"due_date"`

	// TaskActions is an array of all the task actions associated with this task.
	TaskActions []TaskAction `json:"task_actions" export:"-"`

	// Requirements are fields that must be filled when checking off this task in a run.
	Requirements []TaskRequirement `json:"requirements" export:"requirements"`

	// UpdateAt is when this checklist item was last modified
	UpdateAt int64 `json:"update_at" export:"-"`

	// ConditionID is the ID of the condition that created this checklist item, if any
	ConditionID string `json:"condition_id" export:"condition_id"`

	// ConditionAction is a string that represents the action created as a result of a condition. For now, '' or 'hidden'
	ConditionAction ConditionAction `json:"condition_action" export:"condition_action"`

	// ConditionReason is a string representation of the condition.
	ConditionReason string `json:"condition_reason" export:"-"`
}

const (
	// MaxTaskRequirementLabelLength is the max length for a requirement label.
	MaxTaskRequirementLabelLength = 128
	// MaxTaskRequirementValueLength is the max length for a filled requirement value.
	MaxTaskRequirementValueLength = 1024
	// MaxTaskRequirementsPerItem is the max number of requirements on a single checklist item.
	MaxTaskRequirementsPerItem = 20
)

// TaskRequirement is a labeled field that must be completed when checking off a task.
type TaskRequirement struct {
	ID    string `json:"id" export:"id"`
	Label string `json:"label" export:"label"`
	Value string `json:"value" export:"-"`
}

// ValidateTaskRequirements checks count and character limits for requirement labels/values.
func ValidateTaskRequirements(requirements []TaskRequirement) error {
	if len(requirements) > MaxTaskRequirementsPerItem {
		return errors.Errorf("checklist item cannot have more than %d requirements", MaxTaskRequirementsPerItem)
	}
	for _, req := range requirements {
		if utf8.RuneCountInString(req.Label) > MaxTaskRequirementLabelLength {
			return errors.Errorf("requirement label exceeds maximum length of %d characters", MaxTaskRequirementLabelLength)
		}
		if utf8.RuneCountInString(req.Value) > MaxTaskRequirementValueLength {
			return errors.Errorf("requirement value exceeds maximum length of %d characters", MaxTaskRequirementValueLength)
		}
	}
	return nil
}

// MaxChecklistItemTitleLength bounds a checklist item title, which timeline events embed.
const MaxChecklistItemTitleLength = 1024

// ErrChecklistItemTitleTooLong is returned when a checklist item title exceeds MaxChecklistItemTitleLength.
var ErrChecklistItemTitleTooLong = errors.Errorf("checklist item title exceeds maximum length of %d characters", MaxChecklistItemTitleLength)

func ValidateChecklistItemTitle(title string) error {
	if utf8.RuneCountInString(title) > MaxChecklistItemTitleLength {
		return ErrChecklistItemTitleTooLong
	}
	return nil
}

const (
	MaxPlaybookTitleLength       = 1024
	MaxPlaybookDescriptionLength = 65535
)

func ValidatePlaybookTitle(title string) error {
	if utf8.RuneCountInString(title) > MaxPlaybookTitleLength {
		return errors.Errorf("playbook title exceeds maximum length of %d characters", MaxPlaybookTitleLength)
	}
	return nil
}

func ValidatePlaybookDescription(description string) error {
	if utf8.RuneCountInString(description) > MaxPlaybookDescriptionLength {
		return errors.Errorf("playbook description exceeds maximum length of %d characters", MaxPlaybookDescriptionLength)
	}
	return nil
}

func (ci *ChecklistItem) GetAssigneeID() string {
	return ci.AssigneeID
}

func (ci *ChecklistItem) SetAssigneeModified(modified int64) {
	ci.AssigneeModified = modified
	ci.UpdateAt = modified
}

func (ci *ChecklistItem) SetState(state string) {
	ci.State = state
	ci.UpdateAt = model.GetMillis()
}

func (ci *ChecklistItem) SetStateModified(modified int64) {
	ci.StateModified = modified
	ci.UpdateAt = modified
}

func (ci *ChecklistItem) SetCommandLastRun(lastRun int64) {
	ci.CommandLastRun = lastRun
	ci.UpdateAt = lastRun
}

func (ci *ChecklistItem) ClearRequirementValues() {
	for i := range ci.Requirements {
		ci.Requirements[i].Value = ""
	}
}

type GetPlaybooksResults struct {
	TotalCount int        `json:"total_count"`
	PageCount  int        `json:"page_count"`
	HasMore    bool       `json:"has_more"`
	Items      []Playbook `json:"items"`
}

// MarshalJSON customizes the JSON marshalling for GetPlaybooksResults by rendering a nil Items as
// an empty slice instead.
func (r GetPlaybooksResults) MarshalJSON() ([]byte, error) {
	type Alias GetPlaybooksResults

	if r.Items == nil {
		r.Items = []Playbook{}
	}

	aux := &struct {
		*Alias
	}{
		Alias: (*Alias)(&r),
	}

	return json.Marshal(aux)
}

// PlaybookService is the playbook service for managing playbooks
// userID is the user initiating the event.
type PlaybookService interface {
	// Get retrieves a playbook. Returns ErrNotFound if not found.
	Get(id string) (Playbook, error)

	// Create creates a new playbook
	Create(playbook Playbook, userID string) (string, error)

	// Import imports a playbook, optionally including properties and conditions.
	Import(data PlaybookImportData, userID string) (string, error)

	// GetPlaybookConditionsForExport retrieves all conditions for a playbook for export purposes.
	GetPlaybookConditionsForExport(playbookID string) ([]Condition, error)

	// GetActivePlaybooks retrieves all active playbooks
	GetActivePlaybooks() ([]Playbook, error)

	// GetPlaybooksForTeam retrieves all playbooks on the specified team given the provided options
	GetPlaybooksForTeam(requesterInfo RequesterInfo, teamID string, opts PlaybookFilterOptions) (GetPlaybooksResults, error)

	// Update updates a playbook
	Update(playbook Playbook, userID string) error

	// SetChecklistItemAIPrompt sets the AI prompt of the checklist item with the given ID
	SetChecklistItemAIPrompt(playbookID, itemID, prompt, userID string) error

	// Archive archives a playbook
	Archive(playbook Playbook, userID string) error

	// Restores an archived playbook
	Restore(playbook Playbook, userID string) error

	// AutoFollow method lets user auto-follow all runs of a specific playbook
	AutoFollow(playbookID, userID string) error

	// AutoUnfollow method lets user to not auto-follow the newly created playbook runs
	AutoUnfollow(playbookID, userID string) error

	// GetAutoFollows returns list of users who auto-follows a playbook
	GetAutoFollows(playbookID string) ([]string, error)

	// Duplicate duplicates a playbook
	Duplicate(playbook Playbook, userID string) (string, error)

	// Get top playbooks for teams
	GetTopPlaybooksForTeam(teamID, userID string, opts *InsightsOpts) (*PlaybooksInsightsList, error)

	// Get top playbooks for users
	GetTopPlaybooksForUser(teamID, userID string, opts *InsightsOpts) (*PlaybooksInsightsList, error)

	// AddPlaybookMember adds a user as a member to a playbook. userID is the acting user.
	AddPlaybookMember(playbookID, memberID, userID string) error

	// RemovePlaybookMember removes a user from a playbook. userID is the acting user.
	RemovePlaybookMember(playbookID, memberID, userID string) error

	// CreatePropertyField creates a property field for a playbook and bumps the playbook's updated_at
	CreatePropertyField(playbookID string, propertyField PropertyField) (*PropertyField, error)

	// UpdatePropertyField updates a property field for a playbook and bumps the playbook's updated_at
	UpdatePropertyField(playbookID string, propertyField PropertyField) (*PropertyField, error)

	// DeletePropertyField deletes a property field for a playbook and bumps the playbook's updated_at
	DeletePropertyField(playbookID, propertyID string) error

	// ReorderPropertyFields reorders property fields for a playbook and bumps the playbook's updated_at
	ReorderPropertyFields(playbookID, fieldID string, targetPosition int) ([]PropertyField, error)

	// IncrementRunNumber atomically increments NextRunNumber on the playbook and returns the allocated number.
	IncrementRunNumber(playbookID string) (int64, error)

	// UpdateChannelNameTemplateIfUnchanged updates the channel name template only if it still equals oldTemplate.
	// Returns true if the row was updated, false if a concurrent edit changed the value first.
	UpdateChannelNameTemplateIfUnchanged(playbookID, oldTemplate, newTemplate string) (bool, error)

	// GetChecklistsJSON returns the playbook's ChecklistsJSON text exactly as stored.
	GetChecklistsJSON(playbookID string) ([]byte, error)

	// UpdateChecklistsIfUnchanged updates checklist JSON only when the stored text still equals oldChecklistsJSON.
	// Returns false when a concurrent edit won or the playbook is gone. oldChecklistsJSON must be the bytes from GetChecklistsJSON.
	UpdateChecklistsIfUnchanged(playbookID string, oldChecklistsJSON, newChecklistsJSON []byte) (bool, error)

	// RenamePropertyField updates a property field. When the name changes, {oldName} in checklist
	// slash commands is rewritten with a compare-and-set. The bool is true only when that rewrite
	// was stored. A lost compare-and-set or a checklist over the size limit returns false and the
	// rename still proceeds. A failed rename reverts a rewrite that landed.
	RenamePropertyField(playbookID, oldName string, propertyField PropertyField) (*PropertyField, bool, error)

	// UpdateRunNumberPrefix updates only the run number prefix for a playbook.
	UpdateRunNumberPrefix(playbookID, prefix, userID string) error

	// UpdateChannelNameTemplate updates only the channel name template for a playbook.
	UpdateChannelNameTemplate(playbookID, template, userID string) error

	// UpdateChannelNameTemplateLocked updates only the channel name template lock
	// setting for a playbook.
	UpdateChannelNameTemplateLocked(playbookID string, locked bool, userID string) error

	// GraphqlUpdate applies a partial field update using a setmap (same path as the
	// GraphQL updatePlaybook mutation and PATCH /playbooks/{id}). userID is the
	// acting user and is recorded on the audit record.
	GraphqlUpdate(id string, setmap map[string]interface{}, userID string) error

	// ValidateRunNumberPrefixUnique returns ErrDuplicateEntry if prefix is already used by
	// another active playbook on the team. Pass excludeID of the playbook being updated.
	ValidateRunNumberPrefixUnique(teamID, prefix, excludeID string) error

	// GetTeamPlaybookSchemeRoles returns the playbook role names the team's scheme assigns,
	// falling back to the built-in roles when the team has no scheme.
	GetTeamPlaybookSchemeRoles(teamID string) (PlaybookSchemeRoles, error)
}

// PlaybookStore is an interface for storing playbooks
type PlaybookStore interface {
	// Get retrieves a playbook
	Get(id string) (Playbook, error)

	// Create creates a new playbook
	Create(playbook Playbook) (string, error)

	// GetActivePlaybooks retrieves all active playbooks
	GetActivePlaybooks() ([]Playbook, error)

	// GetPlaybooksForTeam retrieves all playbooks on the specified team
	GetPlaybooksForTeam(requesterInfo RequesterInfo, teamID string, opts PlaybookFilterOptions) (GetPlaybooksResults, error)

	// GetPlaybooksWithKeywords retrieves all playbooks with keywords enabled
	GetPlaybooksWithKeywords(opts PlaybookFilterOptions) ([]Playbook, error)

	// GetTimeLastUpdated retrieves time last playbook was updated at.
	// Passed argument determines whether to include playbooks with
	// SignalAnyKeywordsEnabled flag or not.
	GetTimeLastUpdated(onlyPlaybooksWithKeywordsEnabled bool) (int64, error)

	// GetPlaybookIDsForUser retrieves playbooks user can access
	GetPlaybookIDsForUser(userID, teamID string) ([]string, error)

	// Update updates a playbook
	Update(playbook Playbook) error

	// GraphqlUpdate taking a setmap for graphql
	GraphqlUpdate(id string, setmap map[string]interface{}) error

	// Archive archives a playbook
	Archive(id string) error

	// Restore restores a deleted playbook
	Restore(id string) error

	// AutoFollow method lets user auto-follow all runs of a specific playbook
	AutoFollow(playbookID, userID string) error

	// AutoUnfollow method lets user to not auto-follow the newly created playbook runs
	AutoUnfollow(playbookID, userID string) error

	// GetAutoFollows returns list of users who auto-follows a playbook
	GetAutoFollows(playbookID string) ([]string, error)

	// GetPlaybooksActiveTotal returns number of active playbooks
	GetPlaybooksActiveTotal() (int64, error)

	// GetMetric retrieves a metric by ID
	GetMetric(id string) (*PlaybookMetricConfig, error)

	// AddMetric adds a metric
	AddMetric(playbookID string, config PlaybookMetricConfig) error

	// UpdateMetric updates a metric
	UpdateMetric(id string, setmap map[string]interface{}) error

	// DeleteMetric deletes a metric
	DeleteMetric(id string) error

	// Get top playbooks for teams
	GetTopPlaybooksForTeam(teamID, userID string, opts *InsightsOpts) (*PlaybooksInsightsList, error)

	// Get top playbooks for users
	GetTopPlaybooksForUser(teamID, userID string, opts *InsightsOpts) (*PlaybooksInsightsList, error)

	// AddPlaybookMember adds a user as a member to a playbook
	AddPlaybookMember(id string, memberID string) error

	// RemovePlaybookMember removes a user from a playbook
	RemovePlaybookMember(id string, memberID string) error

	// BumpPlaybookUpdatedAt updates the UpdateAt timestamp for a playbook
	BumpPlaybookUpdatedAt(playbookID string) error

	// IsRunNumberPrefixUsed returns true if another active playbook in teamID already uses prefix.
	// Pass excludePlaybookID to skip the playbook being updated/restored.
	IsRunNumberPrefixUsed(teamID, prefix, excludePlaybookID string) (bool, error)

	// IncrementRunNumber atomically increments NextRunNumber on the playbook and returns the allocated number.
	IncrementRunNumber(playbookID string) (int64, error)

	// UpdateChannelNameTemplateIfUnchanged updates the channel name template only if it still equals oldTemplate.
	// Returns true if the row was updated, false if a concurrent edit changed the value first.
	UpdateChannelNameTemplateIfUnchanged(playbookID, oldTemplate, newTemplate string) (bool, error)

	// GetChecklistsJSON returns ChecklistsJSON::text for the playbook, unmodified.
	GetChecklistsJSON(playbookID string) ([]byte, error)

	// UpdateChecklistsIfUnchanged sets ChecklistsJSON when its stored text still equals oldChecklistsJSON.
	UpdateChecklistsIfUnchanged(playbookID string, oldChecklistsJSON, newChecklistsJSON []byte) (bool, error)

	// UpdateRunNumberPrefix updates only the RunNumberPrefix column for the given playbook.
	UpdateRunNumberPrefix(id, prefix string) error

	// UpdateChannelNameTemplate updates only the ChannelNameTemplate column for the given playbook.
	UpdateChannelNameTemplate(id, template string) error

	// UpdateChannelNameTemplateLocked updates only the ChannelNameTemplateLocked
	// column for the given playbook.
	UpdateChannelNameTemplateLocked(id string, templateLocked bool) error

	// GetTeamPlaybookSchemeRoles returns the playbook role names the team's scheme assigns,
	// falling back to the built-in roles when the team has no scheme.
	GetTeamPlaybookSchemeRoles(teamID string) (PlaybookSchemeRoles, error)
}

const (
	ChecklistItemStateOpen       = ""
	ChecklistItemStateInProgress = "in_progress"
	ChecklistItemStateClosed     = "closed"
	ChecklistItemStateSkipped    = "skipped"
	ChecklistItemStateBlocked    = "blocked"
)

// MaxBlockedReasonLength bounds the reason given when blocking a checklist item.
const MaxBlockedReasonLength = 500

const (
	// MaxRunNumberPrefixLength is the maximum length for a RunNumberPrefix.
	MaxRunNumberPrefixLength = 32

	// MaxChannelNameTemplateLength is the maximum length for a ChannelNameTemplate.
	MaxChannelNameTemplateLength = 1024
)

var runNumberPrefixRegex = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?$`)

// NormalizeRunNumberPrefix trims whitespace and leading/trailing hyphens from a prefix.
// Callers should normalize before storing or validating.
func NormalizeRunNumberPrefix(prefix string) string {
	return strings.Trim(strings.TrimSpace(prefix), "-")
}

// ValidateRunNumberPrefix checks that a RunNumberPrefix is alphanumeric + hyphens, max 32 chars.
// Empty string is valid (means no prefix).
func ValidateRunNumberPrefix(prefix string) error {
	prefix = strings.TrimSpace(prefix)
	if prefix == "" {
		return nil
	}
	if utf8.RuneCountInString(prefix) > MaxRunNumberPrefixLength {
		return errors.Errorf("run_number_prefix must be at most %d characters", MaxRunNumberPrefixLength)
	}
	if !runNumberPrefixRegex.MatchString(prefix) {
		return errors.New("run_number_prefix must start and end with an alphanumeric character and contain only alphanumeric characters and hyphens")
	}
	return nil
}

// ValidateChannelNameTemplate checks that a ChannelNameTemplate does not exceed the max length
// and is not whitespace-only.
func ValidateChannelNameTemplate(tmpl string) error {
	if strings.TrimSpace(tmpl) == "" && tmpl != "" {
		return errors.New("channel_name_template must not be whitespace-only")
	}
	if utf8.RuneCountInString(tmpl) > MaxChannelNameTemplateLength {
		return errors.Errorf("channel_name_template must be at most %d characters", MaxChannelNameTemplateLength)
	}
	return nil
}

const (
	AssigneeTypeSpecificUser = ""              // assigned to a specific user identified by AssigneeID
	AssigneeTypeOwner        = "owner"         // resolved to the run owner at assignment time
	AssigneeTypeCreator      = "creator"       // resolved to the run creator at assignment time
	AssigneeTypePropertyUser = "property_user" // resolved via a User-type property field
)

// IsValidAssigneeType returns true for all recognised AssigneeType values:
// AssigneeTypeSpecificUser, AssigneeTypeOwner, AssigneeTypeCreator, and AssigneeTypePropertyUser.
func IsValidAssigneeType(assigneeType string) bool {
	return assigneeType == AssigneeTypeSpecificUser ||
		assigneeType == AssigneeTypeOwner ||
		assigneeType == AssigneeTypeCreator ||
		assigneeType == AssigneeTypePropertyUser
}

func IsValidChecklistItemState(state string) bool {
	return state == ChecklistItemStateClosed ||
		state == ChecklistItemStateInProgress ||
		state == ChecklistItemStateOpen ||
		state == ChecklistItemStateSkipped ||
		state == ChecklistItemStateBlocked
}

func IsValidChecklistItemIndex(checklists []Checklist, checklistNum, itemNum int) bool {
	return checklists != nil && checklistNum >= 0 && itemNum >= 0 && checklistNum < len(checklists) && itemNum < len(checklists[checklistNum].Items)
}

// PlaybookFilterOptions specifies the parameters when getting playbooks.
type PlaybookFilterOptions struct {
	Sort               SortField
	Direction          SortDirection
	SearchTerm         string
	WithArchived       bool
	WithMembershipOnly bool //if true will return only playbooks you are a member of
	PlaybookIDs        []string

	// Pagination options.
	Page    int
	PerPage int
}

// Clone duplicates the given options.
func (o *PlaybookFilterOptions) Clone() PlaybookFilterOptions {
	return *o
}

// Validate returns a new, validated filter options or returns an error if invalid.
func (o PlaybookFilterOptions) Validate() (PlaybookFilterOptions, error) {
	options := o.Clone()

	if options.PerPage <= 0 {
		options.PerPage = PerPageDefault
	}
	if options.PerPage > PerPageDefault {
		options.PerPage = PerPageDefault
	}

	options.Sort = SortField(strings.ToLower(string(options.Sort)))
	switch options.Sort {
	case SortByID:
	case SortByTitle:
	case SortByStages:
	case SortBySteps:
	case "": // default
		options.Sort = SortByID
	default:
		return PlaybookFilterOptions{}, errors.Errorf("unsupported sort '%s'", options.Sort)
	}

	options.Direction = SortDirection(strings.ToUpper(string(options.Direction)))
	switch options.Direction {
	case DirectionAsc:
	case DirectionDesc:
	case "": //default
		options.Direction = DirectionAsc
	default:
		return PlaybookFilterOptions{}, errors.Errorf("unsupported direction '%s'", options.Direction)
	}

	return options, nil
}

func ValidateWebhookURLs(urls []string) error {
	if len(urls) > 64 {
		return errors.New("too many registered urls, limit to less than 64")
	}

	for _, webhook := range urls {
		reqURL, err := url.ParseRequestURI(webhook)
		if err != nil {
			return errors.Wrapf(err, "unable to parse webhook: %v", webhook)
		}

		if reqURL.Scheme != "http" && reqURL.Scheme != "https" {
			return fmt.Errorf("protocol in webhook URL is %s; only HTTP and HTTPS are accepted", reqURL.Scheme)
		}
	}

	return nil
}

// ValidateNewChannelOnlyMode checks that NewChannelOnly is not enabled when ChannelMode
// is set to link an existing channel.
func ValidateNewChannelOnlyMode(newChannelOnly bool, channelMode ChannelPlaybookMode) error {
	if newChannelOnly && channelMode == PlaybookRunLinkExistingChannel {
		return errors.New("this playbook requires runs to create a new channel, but the channel mode is set to link an existing channel")
	}
	return nil
}

func ValidateCategoryName(categoryName string) error {
	categoryNameLength := len(categoryName)
	if categoryNameLength > 22 {
		return errors.Errorf("invalid category name: %s (maximum length is 22 characters)", categoryName)
	}
	return nil
}

// CleanUpChecklists sets empty values for checklist fields that are not editable
func CleanUpChecklists[T ChecklistCommon](checklists []T) {
	for listIndex := range checklists {
		items := checklists[listIndex].GetItems()
		for itemIndex := range items {
			items[itemIndex].SetAssigneeModified(0)
			items[itemIndex].SetState("")
			items[itemIndex].SetStateModified(0)
			items[itemIndex].SetCommandLastRun(0)
			items[itemIndex].ClearRequirementValues()
		}
	}
}

// ValidatePreAssignment checks if invitations are enabled and if all assignees are also invited
func ValidatePreAssignment(assignees []string, invitedUsers []string, inviteUsersEnabled bool) error {
	if len(assignees) > 0 && !inviteUsersEnabled {
		return errors.New("invitations are disabled")
	}
	if !assigneesAreInvited(assignees, invitedUsers) {
		return errors.New("users missing in invite user list")
	}
	return nil
}

// GetDistinctAssignees returns a list of distinct user ids that are assignees in the given checklists
func GetDistinctAssignees[T ChecklistCommon](checklists []T) []string {
	uMap := make(map[string]bool)
	for _, cl := range checklists {
		for _, ci := range cl.GetItems() {
			if id := ci.GetAssigneeID(); id != "" && !uMap[id] {
				uMap[id] = true
			}
		}
	}
	uIDs := make([]string, 0, len(uMap))
	for k := range uMap {
		uIDs = append(uIDs, k)
	}
	return uIDs
}

func assigneesAreInvited(assignees []string, invited []string) bool {
	for _, assignee := range assignees {
		found := false
		for _, user := range invited {
			if user == assignee {
				found = true
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func removeDuplicates(a []string) []string {
	items := make(map[string]bool)
	for _, item := range a {
		if item != "" {
			items[item] = true
		}
	}
	res := make([]string, 0, len(items))
	for item := range items {
		res = append(res, item)
	}
	return res
}

func ProcessSignalAnyKeywords(keywords []string) []string {
	return removeDuplicates(keywords)
}

// models for playbooks-insights

// PlaybooksInsightsList is a response type with pagination support.
type PlaybooksInsightsList struct {
	HasNext bool               `json:"has_next"`
	Items   []*PlaybookInsight `json:"items"`
}

// PlaybookInsight gives insight into activities related to a playbook

type PlaybookInsight struct {
	// ID of the playbook
	// required: true
	PlaybookID string `json:"playbook_id"`

	// Run count of playbook
	// required: true
	NumRuns int `json:"num_runs"`

	// Title of playbook
	// required: true
	Title string `json:"title"`

	// Time the playbook was last run.
	// required: false
	LastRunAt int64 `json:"last_run_at"`
}

// ChannelPlaybookMode is a type alias to hold all possible
// modes for playbook > run > channel relation
type ChannelPlaybookMode int

const (
	PlaybookRunCreateNewChannel ChannelPlaybookMode = iota
	PlaybookRunLinkExistingChannel
)

var channelPlaybookTypes = [...]string{
	PlaybookRunCreateNewChannel:    "create_new_channel",
	PlaybookRunLinkExistingChannel: "link_existing_channel",
}

// String creates the string version of the ChannelPlaybookMode
func (cpm ChannelPlaybookMode) String() string {
	return channelPlaybookTypes[cpm]
}

// MarshalText converts a ChannelPlaybookMode to a string for serializers (including JSON)
func (cpm ChannelPlaybookMode) MarshalText() ([]byte, error) {
	return []byte(channelPlaybookTypes[cpm]), nil
}

// UnmarshalText parses a ChannelPlaybookMode from text. For deserializers (including JSON)
func (cpm *ChannelPlaybookMode) UnmarshalText(text []byte) error {
	for i, st := range channelPlaybookTypes {
		if st == string(text) {
			*cpm = ChannelPlaybookMode(i)
			return nil
		}
	}
	return fmt.Errorf("unknown ChannelPlaybookMode: %s", string(text))
}

// Scan parses a ChannelPlaybookMode back from the DB
func (cpm *ChannelPlaybookMode) Scan(src interface{}) error {
	var txt []byte
	switch v := src.(type) {
	case string: //postgres
		txt = []byte(v)
	case []byte:
		txt = v
	case nil:
	default:
		return fmt.Errorf("could not cast to string: %v", src)
	}
	if err := cpm.UnmarshalText(txt); err != nil {
		logrus.WithError(err).Warn("unknown stored channel mode, falling back to create_new_channel")
		*cpm = PlaybookRunCreateNewChannel
	}
	return nil
}

// CleanChecklistIDs cleans checklist IDs against existing checklists.
// Resets IDs that don't exist in the current playbook to empty string for regeneration.
func CleanChecklistIDs(checklists []Checklist, existingChecklists []Checklist) {
	existingByID := make(map[string]bool)
	for _, existing := range existingChecklists {
		if existing.ID != "" {
			existingByID[existing.ID] = true
		}
	}

	for i := range checklists {
		if checklists[i].ID != "" && !existingByID[checklists[i].ID] {
			checklists[i].ID = ""
		}
	}
}

// Auditable implements the model.Auditable interface for audit logging
func (p Playbook) Auditable() map[string]any {
	return map[string]any{
		"id":        p.ID,
		"title":     p.Title,
		"public":    p.Public,
		"team_id":   p.TeamID,
		"create_at": p.CreateAt,
		"update_at": p.UpdateAt,
		"delete_at": p.DeleteAt,
	}
}

// Value represents a ChannelPlaybookMode as a type writable into the DB
func (cpm ChannelPlaybookMode) Value() (driver.Value, error) {
	return cpm.MarshalText()
}
