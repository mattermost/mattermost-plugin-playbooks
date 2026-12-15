// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import {PropertyField, PropertyValue} from 'src/types/properties';

import {TimelineEvent} from 'src/types/rhs';
import {Checklist, ChecklistItem, OptionalTaskState} from 'src/types/playbook';
import {TimingMetric} from 'src/types/timing_metrics';

/** Matches the server run type strings and the former GraphQL PlaybookRunType enum. */
export const PlaybookRunType = {
    ChannelChecklist: 'channelChecklist',
    Playbook: 'playbook',
} as const;
export type PlaybookRunType = (typeof PlaybookRunType)[keyof typeof PlaybookRunType];

/** Matches the server CurrentStatus strings and the former GraphQL RunStatus enum. */
export const RunStatus = {
    Finished: 'Finished',
    InProgress: 'InProgress',
} as const;
export type RunStatus = (typeof RunStatus)[keyof typeof RunStatus];

/** Alias kept for call sites that already use PlaybookRunStatus. */
export const PlaybookRunStatus = RunStatus;
export type PlaybookRunStatus = RunStatus;

export interface PlaybookRun {
    id: string;
    name: string;
    summary: string;
    summary_modified_at: number;
    owner_user_id: string;
    reporter_user_id: string;
    team_id: string;
    channel_id: string;
    create_at: number;
    update_at: number;
    end_at: number;
    post_id: string;
    playbook_id: string;
    checklists: Checklist[];
    status_posts: StatusPost[];
    current_status: RunStatus;
    last_status_update_at: number;
    reminder_post_id: string;
    reminder_message_template: string;
    reminder_timer_default_seconds: number;
    status_update_enabled: boolean;
    use_checklists_as_phases?: boolean;

    /** Set when the run has phases of its own, moved by people, instead of its task lists. */
    custom_phases?: Array<{id: string, title: string}>;

    /** Computed by the server when use_checklists_as_phases is set. */
    phases?: RunPhase[];

    /** Set once a person took over the current phase; phases then never move on their own. */
    phase_override?: PhaseOverride;
    broadcast_channel_ids: string[];
    status_update_broadcast_webhooks_enabled: boolean;
    webhook_on_status_update_urls: string[];

    /** Whether run updates should be broadcasted to channels */
    status_update_broadcast_channels_enabled: boolean;

    /** Previous reminder timer as nanoseconds */
    previous_reminder: number;
    timeline_events: TimelineEvent[];
    retrospective: string;
    retrospective_published_at: number;
    retrospective_was_canceled: boolean;
    retrospective_reminder_interval_seconds: number;
    retrospective_enabled: boolean;
    participant_ids: string[];
    metrics_data: RunMetricData[];
    timing_metrics?: TimingMetric[];
    exercise?: boolean;
    disabled_task_states?: OptionalTaskState[] | null;

    /** Whether a channel member should be created when a new participant joins the run */
    create_channel_member_on_new_participant: boolean;

    /** Whether a channel member should be removed when an existing participant leaves the run */
    remove_channel_member_on_removed_participant: boolean;

    /** The sort order of the checklists */
    items_order: string[];

    type: PlaybookRunType;
    run_number: number;
    sequential_id: string;

    /** Property fields associated with this run (only included when requested) */
    property_fields?: PropertyField[];

    /** Property values for this run (only included when requested) */
    property_values?: PropertyValue[];

    /** Computed server-side; hidden items excluded, skipped items included. */
    task_total?: number;

    /** Computed server-side; closed or skipped counts as completed. */
    task_completed?: number;

    /** Populated on list responses when include_favorite is requested. */
    is_favorite?: boolean;

    /** Populated on list responses when include_followers is requested. */
    followers?: string[];

    /** Populated on list responses when include_playbook_title is requested. */
    playbook_title?: string;
}

export interface PlaybookRunConnection extends Partial<PlaybookRun> {
    team_id: string;
    channel_id: string;
}

export interface StatusPost {
    id: string;
    create_at: number;
    delete_at: number;
}

export interface StatusPostComplete {
    id: string;
    create_at: number;
    delete_at: number;
    message: string;
    author_user_name: string;
}

export interface Metadata {
    channel_name: string;
    channel_display_name: string;
    team_name: string;
    num_participants: number;
    total_posts: number;
    followers: string[];
}

export interface FetchPlaybookRunsReturn {
    total_count: number;
    page_count: number;
    has_more: boolean;
    items: PlaybookRun[];
}

export interface RunMetricData {
    metric_config_id: string;
    value: number | null;
}

export function playbookRunIsActive(playbookRun: PlaybookRun): boolean {
    return playbookRun.current_status === RunStatus.InProgress;
}

export interface FetchPlaybookRunsParams {
    page: number;
    per_page: number;
    team_id?: string;
    sort?: string;
    direction?: string;
    statuses?: string[];
    types?: string[];
    owner_user_id?: string;
    participant_id?: string;
    participant_or_follower_id?: string;
    search_term?: string;
    playbook_id?: string;
    channel_id?: string;
    active_gte?: number;
    active_lt?: number;
    started_gte?: number;
    started_lt?: number;
    include_favorites?: boolean;
    skip_extras?: boolean;
    skip_checklists?: boolean;
    include_favorite?: boolean;
    include_followers?: boolean;
    include_playbook_title?: boolean;
    omit_ended?: boolean;
}

export interface FetchPlaybookRunsParamsTime {
    active_gte?: number;
    active_lt?: number;
    started_gte?: number;
    started_lt?: number;
}

export const DefaultFetchPlaybookRunsParamsTime: FetchPlaybookRunsParamsTime = {
    active_gte: 0,
    active_lt: 0,
    started_gte: 0,
    started_lt: 0,
};

export const fetchParamsTimeEqual = (a: FetchPlaybookRunsParams, b: FetchPlaybookRunsParamsTime) => {
    return Boolean(a.active_gte === b.active_gte &&
        a.active_lt === b.active_lt &&
        a.started_gte === b.started_gte &&
        a.started_lt === b.started_lt);
};

// PlaybookRunChecklistItem annotates ChecklistsItem with properties that associate it with the
// containing playbook run.
export interface PlaybookRunChecklistItem extends ChecklistItem {
    item_num: number;
    playbook_run_id: string;
    playbook_run_name: string;
    playbook_run_owner_user_id: string;
    playbook_run_participant_user_ids: string[];
    playbook_run_create_at: number;
    playbook_run_team_id: string;
    playbook_run_channel_id: string;
    checklist_title: string;
    checklist_num: number;
}

export function isRun(run: undefined | null | PlaybookRun | PlaybookRunConnection): run is PlaybookRun {
    if (run) {
        const {id} = run;
        return id != null && id.length > 0;
    }
    return false;
}

export interface PhaseOverride {
    checklist_id: string;
    set_by: string;
    set_at: number;
}

export type PhaseStatus = 'not_started' | 'started' | 'done' | 'blocked' | 'skipped';

export interface RunPhase {
    checklist_id: string;
    title: string;
    status: PhaseStatus;

    /** Where the run is: the furthest phase with work started, or the one up next. At most one. */
    current: boolean;

    /** Visible tasks not yet closed or skipped, and all visible tasks. */
    tasks_open: number;
    tasks_total: number;

    /** Epoch millis of the phase's first activity; 0 when it has not started. */
    started_at: number;

    /** Epoch millis when the phase was done; 0 while it is still active. */
    ended_at: number;
}
