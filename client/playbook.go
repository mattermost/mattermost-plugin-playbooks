// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package client

import (
	"fmt"

	"gopkg.in/guregu/null.v4"
)

// PlaybookUpdateOptions are the fields that can be partially updated via PATCH /playbooks/{id}.
// Omitted (nil) fields are left unchanged. Mirrors GraphQL PlaybookUpdates plus the existing
// REST-only fields (run_number_prefix and channel name template lock/template).
type PlaybookUpdateOptions struct {
	Title                                   *string                    `json:"title,omitempty"`
	Description                             *string                    `json:"description,omitempty"`
	Public                                  *bool                      `json:"public,omitempty"`
	CreatePublicPlaybookRun                 *bool                      `json:"create_public_playbook_run,omitempty"`
	ReminderMessageTemplate                 *string                    `json:"reminder_message_template,omitempty"`
	ReminderTimerDefaultSeconds             *int64                     `json:"reminder_timer_default_seconds,omitempty"`
	StatusUpdateEnabled                     *bool                      `json:"status_update_enabled,omitempty"`
	InvitedUserIDs                          *[]string                  `json:"invited_user_ids,omitempty"`
	InvitedGroupIDs                         *[]string                  `json:"invited_group_ids,omitempty"`
	InviteUsersEnabled                      *bool                      `json:"invite_users_enabled,omitempty"`
	DefaultOwnerID                          *string                    `json:"default_owner_id,omitempty"`
	DefaultOwnerEnabled                     *bool                      `json:"default_owner_enabled,omitempty"`
	BroadcastChannelIDs                     *[]string                  `json:"broadcast_channel_ids,omitempty"`
	BroadcastEnabled                        *bool                      `json:"broadcast_enabled,omitempty"`
	WebhookOnCreationURLs                   *[]string                  `json:"webhook_on_creation_urls,omitempty"`
	WebhookOnCreationEnabled                *bool                      `json:"webhook_on_creation_enabled,omitempty"`
	MessageOnJoin                           *string                    `json:"message_on_join,omitempty"`
	MessageOnJoinEnabled                    *bool                      `json:"message_on_join_enabled,omitempty"`
	RetrospectiveReminderIntervalSeconds    *int64                     `json:"retrospective_reminder_interval_seconds,omitempty"`
	RetrospectiveTemplate                   *string                    `json:"retrospective_template,omitempty"`
	RetrospectiveEnabled                    *bool                      `json:"retrospective_enabled,omitempty"`
	WebhookOnStatusUpdateURLs               *[]string                  `json:"webhook_on_status_update_urls,omitempty"`
	WebhookOnStatusUpdateEnabled            *bool                      `json:"webhook_on_status_update_enabled,omitempty"`
	SignalAnyKeywords                       *[]string                  `json:"signal_any_keywords,omitempty"`
	SignalAnyKeywordsEnabled                *bool                      `json:"signal_any_keywords_enabled,omitempty"`
	CategorizeChannelEnabled                *bool                      `json:"categorize_channel_enabled,omitempty"`
	CategoryName                            *string                    `json:"category_name,omitempty"`
	RunSummaryTemplateEnabled               *bool                      `json:"run_summary_template_enabled,omitempty"`
	RunSummaryTemplate                      *string                    `json:"run_summary_template,omitempty"`
	ChannelNameTemplate                     *string                    `json:"channel_name_template,omitempty"`
	ChannelNameTemplateLocked               *bool                      `json:"channel_name_template_locked,omitempty"`
	CreateChannelMemberOnNewParticipant     *bool                      `json:"create_channel_member_on_new_participant,omitempty"`
	RemoveChannelMemberOnRemovedParticipant *bool                      `json:"remove_channel_member_on_removed_participant,omitempty"`
	ChannelID                               *string                    `json:"channel_id,omitempty"`
	ChannelMode                             *string                    `json:"channel_mode,omitempty"`
	RunNumberPrefix                         *string                    `json:"run_number_prefix,omitempty"`
	Checklists                              *[]PlaybookChecklistUpdate `json:"checklists,omitempty"`
}

// PlaybookChecklistUpdate is a checklist payload for PATCH /playbooks/{id}.
type PlaybookChecklistUpdate struct {
	Title string                        `json:"title"`
	Items []PlaybookChecklistItemUpdate `json:"items"`
}

// PlaybookChecklistItemUpdate is a checklist item payload for PATCH /playbooks/{id}.
type PlaybookChecklistItemUpdate struct {
	ID                      *string            `json:"id,omitempty"`
	Title                   string             `json:"title"`
	State                   string             `json:"state"`
	StateModified           float64            `json:"state_modified"`
	AssigneeID              string             `json:"assignee_id"`
	AssigneeModified        float64            `json:"assignee_modified"`
	AssigneeType            *string            `json:"assignee_type"`
	AssigneePropertyFieldID *string            `json:"assignee_property_field_id"`
	AssigneeOnlyComplete    *bool              `json:"assignee_only_complete"`
	Command                 string             `json:"command"`
	CommandLastRun          float64            `json:"command_last_run"`
	Description             string             `json:"description"`
	LastSkipped             float64            `json:"delete_at"`
	DueDate                 float64            `json:"due_date"`
	TaskActions             *[]TaskAction      `json:"task_actions"`
	ConditionID             string             `json:"condition_id"`
	Requirements            *[]TaskRequirement `json:"requirements"`
}

// Playbook represents the planning before a playbook run is initiated.
type Playbook struct {
	ID                                      string                 `json:"id"`
	Title                                   string                 `json:"title"`
	Description                             string                 `json:"description"`
	Public                                  bool                   `json:"public"`
	TeamID                                  string                 `json:"team_id"`
	CreatePublicPlaybookRun                 bool                   `json:"create_public_playbook_run"`
	CreateAt                                int64                  `json:"create_at"`
	DeleteAt                                int64                  `json:"delete_at"`
	NumStages                               int64                  `json:"num_stages"`
	NumSteps                                int64                  `json:"num_steps"`
	Checklists                              []Checklist            `json:"checklists"`
	Members                                 []PlaybookMember       `json:"members"`
	ReminderMessageTemplate                 string                 `json:"reminder_message_template"`
	ReminderTimerDefaultSeconds             int64                  `json:"reminder_timer_default_seconds"`
	InvitedUserIDs                          []string               `json:"invited_user_ids"`
	InvitedGroupIDs                         []string               `json:"invited_group_ids"`
	InviteUsersEnabled                      bool                   `json:"invite_users_enabled"`
	DefaultOwnerID                          string                 `json:"default_owner_id"`
	DefaultOwnerEnabled                     bool                   `json:"default_owner_enabled"`
	BroadcastChannelIDs                     []string               `json:"broadcast_channel_ids"`
	BroadcastEnabled                        bool                   `json:"broadcast_enabled"`
	WebhookOnCreationURLs                   []string               `json:"webhook_on_creation_urls"`
	WebhookOnCreationEnabled                bool                   `json:"webhook_on_creation_enabled"`
	Metrics                                 []PlaybookMetricConfig `json:"metrics"`
	CreateChannelMemberOnNewParticipant     bool                   `json:"create_channel_member_on_new_participant"`
	RemoveChannelMemberOnRemovedParticipant bool                   `json:"remove_channel_member_on_removed_participant"`
	ChannelID                               string                 `json:"channel_id" export:"channel_id"`
	ChannelMode                             ChannelPlaybookMode    `json:"channel_mode" export:"channel_mode"`
	RunNumberPrefix                         string                 `json:"run_number_prefix"`
	AdminOnlyEdit                           bool                   `json:"admin_only_edit"`
	OwnerGroupOnlyActions                   bool                   `json:"owner_group_only_actions"`
	NewChannelOnly                          bool                   `json:"new_channel_only"`
	AutoArchiveChannel                      bool                   `json:"auto_archive_channel"`
	IsFavorite                              bool                   `json:"is_favorite"`
}

type PlaybookMember struct {
	UserID      string   `json:"user_id"`
	Roles       []string `json:"roles"`
	SchemeRoles []string `json:"scheme_roles"`
}

const (
	MetricTypeDuration = "metric_duration"
	MetricTypeCurrency = "metric_currency"
	MetricTypeInteger  = "metric_integer"
)

// Checklist represents a checklist in a playbook
type Checklist struct {
	ID       string          `json:"id"`
	Title    string          `json:"title"`
	Items    []ChecklistItem `json:"items"`
	UpdateAt int64           `json:"update_at"`
}

// ChecklistItem represents an item in a checklist
type ChecklistItem struct {
	ID                      string            `json:"id"`
	Title                   string            `json:"title"`
	State                   string            `json:"state"`
	StateModified           int64             `json:"state_modified"`
	AssigneeID              string            `json:"assignee_id"`
	AssigneeModified        int64             `json:"assignee_modified"`
	AssigneeType            string            `json:"assignee_type"`
	AssigneePropertyFieldID string            `json:"assignee_property_field_id"`
	AssigneeGroupID         string            `json:"assignee_group_id"`
	AssigneeOnlyComplete    bool              `json:"assignee_only_complete"`
	Command                 string            `json:"command"`
	CommandLastRun          int64             `json:"command_last_run"`
	Description             string            `json:"description"`
	LastSkipped             int64             `json:"delete_at"`
	DueDate                 int64             `json:"due_date"`
	TaskActions             []TaskAction      `json:"task_actions"`
	Requirements            []TaskRequirement `json:"requirements"`
	ConditionID             string            `json:"condition_id"`
	ConditionAction         string            `json:"condition_action"`
	ConditionReason         string            `json:"condition_reason"`
	UpdateAt                int64             `json:"update_at"`
}

// TaskRequirement is a labeled field that must be completed when checking off a task.
type TaskRequirement struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Value string `json:"value"`
}

// TaskAction represents a task action in an item
type TaskAction struct {
	Trigger TriggerAction   `json:"trigger"`
	Actions []TriggerAction `json:"actions"`
}

// TriggerAction represents a trigger or action in a Task Action
type TriggerAction struct {
	Type    string `json:"type"`
	Payload string `json:"payload"`
}

// PlaybookCreateOptions specifies the parameters for PlaybooksService.Create method.
type PlaybookCreateOptions struct {
	Title                                   string                 `json:"title"`
	Description                             string                 `json:"description"`
	TeamID                                  string                 `json:"team_id"`
	Public                                  bool                   `json:"public"`
	CreatePublicPlaybookRun                 bool                   `json:"create_public_playbook_run"`
	Checklists                              []Checklist            `json:"checklists"`
	Members                                 []PlaybookMember       `json:"members"`
	BroadcastChannelID                      string                 `json:"broadcast_channel_id"`
	ReminderMessageTemplate                 string                 `json:"reminder_message_template"`
	ReminderTimerDefaultSeconds             int64                  `json:"reminder_timer_default_seconds"`
	InvitedUserIDs                          []string               `json:"invited_user_ids"`
	InvitedGroupIDs                         []string               `json:"invited_group_ids"`
	InviteUsersEnabled                      bool                   `json:"invite_users_enabled"`
	DefaultOwnerID                          string                 `json:"default_owner_id"`
	DefaultOwnerEnabled                     bool                   `json:"default_owner_enabled"`
	BroadcastChannelIDs                     []string               `json:"broadcast_channel_ids"`
	BroadcastEnabled                        bool                   `json:"broadcast_enabled"`
	Metrics                                 []PlaybookMetricConfig `json:"metrics"`
	CreateChannelMemberOnNewParticipant     bool                   `json:"create_channel_member_on_new_participant"`
	RemoveChannelMemberOnRemovedParticipant bool                   `json:"remove_channel_member_on_removed_participant"`
	ChannelID                               string                 `json:"channel_id" export:"channel_id"`
	ChannelMode                             ChannelPlaybookMode    `json:"channel_mode" export:"channel_mode"`
	RunNumberPrefix                         string                 `json:"run_number_prefix"`
	AdminOnlyEdit                           bool                   `json:"admin_only_edit"`
	OwnerGroupOnlyActions                   bool                   `json:"owner_group_only_actions"`
	NewChannelOnly                          bool                   `json:"new_channel_only"`
	AutoArchiveChannel                      bool                   `json:"auto_archive_channel"`
}

type PlaybookMetricConfig struct {
	ID          string   `json:"id"`
	PlaybookID  string   `json:"playbook_id"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Type        string   `json:"type"`
	Target      null.Int `json:"target"`
}

// PlaybookListOptions specifies the optional parameters to the
// PlaybooksService.List method.
type PlaybookListOptions struct {
	Sort               Sort          `url:"sort,omitempty"`
	Direction          SortDirection `url:"direction,omitempty"`
	SearchTeam         string        `url:"search_term,omitempty"`
	WithArchived       bool          `url:"with_archived,omitempty"`
	WithMembershipOnly bool          `url:"with_membership_only,omitempty"`
	IncludeFavorite    bool          `url:"include_favorite,omitempty"`
}

type GetPlaybooksResults struct {
	TotalCount int        `json:"total_count"`
	PageCount  int        `json:"page_count"`
	HasMore    bool       `json:"has_more"`
	Items      []Playbook `json:"items"`
}

type PlaybookStats struct {
	RunsInProgress                int        `json:"runs_in_progress"`
	ParticipantsActive            int        `json:"participants_active"`
	RunsFinishedPrev30Days        int        `json:"runs_finished_prev_30_days"`
	RunsFinishedPercentageChange  int        `json:"runs_finished_percentage_change"`
	RunsStartedPerWeek            []int      `json:"runs_started_per_week"`
	RunsStartedPerWeekTimes       [][]int64  `json:"runs_started_per_week_times"`
	ActiveRunsPerDay              []int      `json:"active_runs_per_day"`
	ActiveRunsPerDayTimes         [][]int64  `json:"active_runs_per_day_times"`
	ActiveParticipantsPerDay      []int      `json:"active_participants_per_day"`
	ActiveParticipantsPerDayTimes [][]int64  `json:"active_participants_per_day_times"`
	MetricOverallAverage          []null.Int `json:"metric_overall_average"`
	MetricRollingAverage          []null.Int `json:"metric_rolling_average"`
	MetricRollingAverageChange    []null.Int `json:"metric_rolling_average_change"`
	MetricValueRange              [][]int64  `json:"metric_value_range"`
	MetricRollingValues           [][]int64  `json:"metric_rolling_values"`
	LastXRunNames                 []string   `json:"last_x_run_names"`
}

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
