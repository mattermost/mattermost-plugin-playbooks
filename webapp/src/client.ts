// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import {AnyAction, Dispatch} from 'redux';
import qs from 'qs';

import {GetStateFunc} from 'mattermost-redux/types/actions';
import {IntegrationTypes} from 'mattermost-redux/action_types';
import {Client4} from 'mattermost-redux/client';
import {ClientError} from '@mattermost/client';
import {getCurrentChannel} from 'mattermost-redux/selectors/entities/channels';

import {
    FetchPlaybookRunsParams,
    FetchPlaybookRunsReturn,
    Metadata,
    PlaybookRun,
    RunMetricData,
    StatusPostComplete,
} from 'src/types/playbook_run';

import {setTriggerId} from 'src/actions';
import {OwnerInfo} from 'src/types/backstage';
import {
    Checklist,
    ChecklistItem,
    ChecklistItemState,
    DraftPlaybookWithChecklist,
    FetchPlaybooksParams,
    FetchPlaybooksReturn,
    Playbook,
    PlaybookWithChecklist,
    TaskAction,
    TaskRequirement,
} from 'src/types/playbook';
import {AdminNotificationType} from 'src/constants';
import {ChannelAction} from 'src/types/channel_actions';
import {TimelineEvent, TimelineVerification} from 'src/types/rhs';
import {EmptyPlaybookStats, PlaybookStats, SiteStats} from 'src/types/stats';

import manifest from './manifest';
import {GlobalSettings, globalSettingsSetDefaults} from './types/settings';
import {RunTiming} from './types/run_timing';
import {PlaybookType, TimingMetric, TimingReport} from './types/timing_metrics';
import {Category} from './types/category';
import {InsightsResponse} from './types/insights';
import {Condition} from './types/conditions';
import {PropertyField, PropertyFieldInput, PropertyValue} from './types/properties';

let siteURL = '';
let basePath = '';
let apiUrl = `${basePath}/plugins/${manifest.id}/api/v0`;

export const setSiteUrl = (url?: string): void => {
    if (url) {
        basePath = new URL(url).pathname.replace(/\/+$/, '');
        siteURL = url;
    } else {
        basePath = '';
        siteURL = '';
    }

    apiUrl = `${basePath}/plugins/${manifest.id}/api/v0`;
};

export const getSiteUrl = (): string => {
    return siteURL;
};

export const getApiUrl = (): string => {
    return apiUrl;
};

export async function fetchPlaybookRuns(params: FetchPlaybookRunsParams) {
    const queryParams = qs.stringify(params, {addQueryPrefix: true, indices: false});

    let data = await doGet(`${apiUrl}/runs${queryParams}`);
    if (!data) {
        data = {items: [], total_count: 0, page_count: 0, has_more: false} as FetchPlaybookRunsReturn;
    }

    return data as FetchPlaybookRunsReturn;
}

export async function fetchPlaybookRun(id: string) {
    const data = await doGet(`${apiUrl}/runs/${id}`);

    return data as PlaybookRun;
}

export async function addRunParticipants(runId: string, userIds: string[], forceAddToChannel = false): Promise<PlaybookRun> {
    const data = await doPost(`${apiUrl}/runs/${runId}/participants`, JSON.stringify({
        user_ids: userIds,
        force_add_to_channel: forceAddToChannel,
    }));
    return data as PlaybookRun;
}

export async function removeRunParticipants(runId: string, userIds: string[]): Promise<PlaybookRun> {
    const {data} = await doFetchWithResponse<PlaybookRun>(`${apiUrl}/runs/${runId}/participants`, {
        method: 'DELETE',
        body: JSON.stringify({user_ids: userIds}),
    });
    return data as PlaybookRun;
}

/** Partial run update using the GraphQL RunUpdates field names; maps to PATCH /runs/{id}. */
export type RunUpdateFields = {
    name?: string | null;
    summary?: string | null;
    channelID?: string | null;
    createChannelMemberOnNewParticipant?: boolean | null;
    removeChannelMemberOnRemovedParticipant?: boolean | null;
    statusUpdateBroadcastChannelsEnabled?: boolean | null;
    statusUpdateBroadcastWebhooksEnabled?: boolean | null;
    broadcastChannelIDs?: string[] | null;
    webhookOnStatusUpdateURLs?: string[] | null;
};

export async function updatePlaybookRun(runId: string, updates: RunUpdateFields): Promise<PlaybookRun> {
    const body: Record<string, unknown> = {};
    if (updates.name !== undefined) {
        body.name = updates.name;
    }
    if (updates.summary !== undefined) {
        body.summary = updates.summary;
    }
    if (updates.channelID !== undefined) {
        body.channel_id = updates.channelID;
    }
    if (updates.createChannelMemberOnNewParticipant !== undefined) {
        body.create_channel_member_on_new_participant = updates.createChannelMemberOnNewParticipant;
    }
    if (updates.removeChannelMemberOnRemovedParticipant !== undefined) {
        body.remove_channel_member_on_removed_participant = updates.removeChannelMemberOnRemovedParticipant;
    }
    if (updates.statusUpdateBroadcastChannelsEnabled !== undefined) {
        body.status_update_broadcast_channels_enabled = updates.statusUpdateBroadcastChannelsEnabled;
    }
    if (updates.statusUpdateBroadcastWebhooksEnabled !== undefined) {
        body.status_update_broadcast_webhooks_enabled = updates.statusUpdateBroadcastWebhooksEnabled;
    }
    if (updates.broadcastChannelIDs !== undefined) {
        body.broadcast_channel_ids = updates.broadcastChannelIDs;
    }
    if (updates.webhookOnStatusUpdateURLs !== undefined) {
        body.webhook_on_status_update_urls = updates.webhookOnStatusUpdateURLs;
    }

    const {data} = await doFetchWithResponse<PlaybookRun>(`${apiUrl}/runs/${runId}`, {
        method: 'PATCH',
        body: JSON.stringify(body),
    });
    return data as PlaybookRun;
}

export async function fetchPlaybookRunStatusUpdates(id: string) {
    return doGet<StatusPostComplete[]>(`${apiUrl}/runs/${id}/status-updates`);
}

export async function createPlaybookRun(
    playbook_id: string,
    owner_user_id: string,
    team_id: string,
    name: string,
    summary: string,
    channel_id?: string,
    create_public_run?: boolean,
    property_values?: Record<string, string | number | boolean | null | string[]>
) {
    const run = await doPost(`${apiUrl}/runs`, JSON.stringify({
        owner_user_id,
        team_id,
        name,
        summary,
        playbook_id,
        channel_id,
        create_public_run,
        property_values,
    }));
    return run as PlaybookRun;
}

export async function postStatusUpdate(
    playbookRunId: string,
    payload: {
        message: string,
        reminder?: number,
        finishRun: boolean,
    },
    ids: {
        user_id: string,
        channel_id: string,
        team_id: string,
    },
) {
    const base = {
        type: 'dialog_submission',
        callback_id: '',
        state: '',
        cancelled: false,
    };

    const body = JSON.stringify({
        ...base,
        ...ids,
        submission: {
            ...payload,
            reminder: payload.reminder?.toFixed() ?? '',
            finish_run: payload.finishRun,
        },
    });

    try {
        const data = await doPost(`${apiUrl}/runs/${playbookRunId}/update-status-dialog`, body);
        return data;
    } catch (error) {
        return {error};
    }
}

export async function fetchPlaybookRunMetadata(id: string) {
    const data = await doGet<Metadata>(`${apiUrl}/runs/${id}/metadata`);

    return data;
}

export async function fetchRunTiming(id: string) {
    return doGet<RunTiming>(`${apiUrl}/runs/${id}/timing`);
}

export interface TimingReportQuery {
    team_id?: string;
    playbook_id?: string;
    include_exercises?: boolean;
    started_gte?: number;
}

export async function fetchTimingReport(query: TimingReportQuery) {
    const params = qs.stringify(query, {addQueryPrefix: true, skipNulls: true});
    return doGet<TimingReport>(`${apiUrl}/runs/timing-report${params}`);
}

export async function updatePlaybookTiming(playbookId: string, playbookType: PlaybookType, timingMetrics: TimingMetric[]) {
    return doPut<{playbook_type: PlaybookType, timing_metrics: TimingMetric[]}>(
        `${apiUrl}/playbooks/${playbookId}/timing`,
        JSON.stringify({playbook_type: playbookType, timing_metrics: timingMetrics}),
    );
}

export async function fetchPlaybookRunByChannel(channelId: string) {
    const data = await doGet(`${apiUrl}/runs/channel/${channelId}`);

    return data as PlaybookRun;
}

export async function fetchPlaybookRunsForChannelByUser(channelId: string) {
    const data = await doGet(`${apiUrl}/runs/channel/${channelId}/runs`);

    return data as PlaybookRun[];
}

export async function fetchCheckAndSendMessageOnJoin(channelId: string) {
    const data = await doGet(`${apiUrl}/actions/channels/${channelId}/check-and-send-message-on-join`);
    return Boolean(data.viewed);
}

export function fetchPlaybookRunChannels(teamID: string, userID: string) {
    return doGet(`${apiUrl}/runs/channels?team_id=${teamID}&participant_id=${userID}`);
}

export async function clientExecuteCommand(dispatch: Dispatch<AnyAction>, getState: GetStateFunc, command: string, teamId: string) {
    let currentChannel = getCurrentChannel(getState());

    // Default to town square if there is no current channel (i.e., if Mattermost has not yet loaded)
    // or in a different team.
    if (!currentChannel || currentChannel.team_id !== teamId) {
        currentChannel = await Client4.getChannelByName(teamId, 'town-square');
    }

    const args = {
        channel_id: currentChannel?.id,
        team_id: teamId,
    };

    try {
        const data = await Client4.executeCommand(command, args);
        dispatch(setTriggerId(data?.trigger_id));
    } catch (error) {
        console.error(error); //eslint-disable-line no-console
    }
}

export async function clientRunChecklistItemSlashCommand(dispatch: Dispatch, playbookRunId: string, checklistNumber: number, itemNumber: number): Promise<{trigger_id: string; command: string} | null> {
    try {
        const data = await doPost(`${apiUrl}/runs/${playbookRunId}/checklists/${checklistNumber}/item/${itemNumber}/run`);
        if (data?.trigger_id) {
            dispatch({type: IntegrationTypes.RECEIVED_DIALOG_TRIGGER_ID, data: data.trigger_id});
        }
        return {trigger_id: data?.trigger_id || '', command: data?.command || ''};
    } catch (error) {
        console.error(error); //eslint-disable-line no-console
        return null;
    }
}

export function clientFetchPlaybooks(teamID: string, params: FetchPlaybooksParams) {
    const queryParams = qs.stringify({
        team_id: teamID,
        ...params,
    }, {addQueryPrefix: true});
    return doGet<FetchPlaybooksReturn>(`${apiUrl}/playbooks${queryParams}`);
}

export const clientHasPlaybooks = async (teamID: string): Promise<boolean> => {
    const result = await clientFetchPlaybooks(teamID, {
        page: 0,
        per_page: 1,
    }) as FetchPlaybooksReturn;

    return result.items?.length > 0;
};

export function clientFetchPlaybook(playbookID: string) {
    return doGet<PlaybookWithChecklist>(`${apiUrl}/playbooks/${playbookID}`);
}

export async function savePlaybook(playbook: PlaybookWithChecklist | DraftPlaybookWithChecklist) {
    if (!playbook.id) {
        const data = await doPost(`${apiUrl}/playbooks`, JSON.stringify(playbook));
        return data;
    }

    await doFetchWithoutResponse(`${apiUrl}/playbooks/${playbook.id}`, {
        method: 'PUT',
        body: JSON.stringify(playbook),
    });
    return {id: playbook.id};
}

export async function archivePlaybook(playbookId: Playbook['id']) {
    const {data} = await doFetchWithTextResponse(`${apiUrl}/playbooks/${playbookId}`, {
        method: 'DELETE',
    });
    return data;
}

/** Partial playbook update using GraphQL PlaybookUpdates field names; maps to PATCH /playbooks/{id}. */
export type PlaybookUpdateFields = {
    title?: string | null;
    description?: string | null;
    public?: boolean | null;
    createPublicPlaybookRun?: boolean | null;
    reminderMessageTemplate?: string | null;
    reminderTimerDefaultSeconds?: number | null;
    statusUpdateEnabled?: boolean | null;
    invitedUserIDs?: string[] | null;
    invitedGroupIDs?: string[] | null;
    inviteUsersEnabled?: boolean | null;
    defaultOwnerID?: string | null;
    defaultOwnerEnabled?: boolean | null;
    broadcastChannelIDs?: string[] | null;
    broadcastEnabled?: boolean | null;
    webhookOnCreationURLs?: string[] | null;
    webhookOnCreationEnabled?: boolean | null;
    messageOnJoin?: string | null;
    messageOnJoinEnabled?: boolean | null;
    retrospectiveReminderIntervalSeconds?: number | null;
    retrospectiveTemplate?: string | null;
    retrospectiveEnabled?: boolean | null;
    webhookOnStatusUpdateURLs?: string[] | null;
    webhookOnStatusUpdateEnabled?: boolean | null;
    signalAnyKeywords?: string[] | null;
    signalAnyKeywordsEnabled?: boolean | null;
    categorizeChannelEnabled?: boolean | null;
    categoryName?: string | null;
    runSummaryTemplateEnabled?: boolean | null;
    runSummaryTemplate?: string | null;
    channelNameTemplate?: string | null;
    channelNameTemplateLocked?: boolean | null;
    createChannelMemberOnNewParticipant?: boolean | null;
    removeChannelMemberOnRemovedParticipant?: boolean | null;
    channelId?: string | null;
    channelMode?: string | null;

    /** GraphQL PlaybookUpdates checklist shape (camelCase item fields). Converted to snake_case for REST. */
    checklists?: PlaybookChecklistUpdateFields[] | null;
};

/** Checklist update using GraphQL ChecklistUpdates field names. */
export type PlaybookChecklistUpdateFields = {
    title: string;
    items: PlaybookChecklistItemUpdateFields[];
};

/** Checklist item update using GraphQL ChecklistItemUpdates field names. */
export type PlaybookChecklistItemUpdateFields = {
    id?: string;
    title: string;
    description?: string;
    state?: string;
    stateModified?: number;
    assigneeID?: string;
    assigneeModified?: number;
    assigneeType?: string | null;
    assigneePropertyFieldID?: string | null;
    assigneeOnlyComplete?: boolean | null;
    command?: string;
    commandLastRun?: number;
    dueDate?: number;
    taskActions?: TaskAction[] | null;
    conditionID?: string;
    requirements?: TaskRequirement[] | null;
};

const playbookUpdateFieldMap: Record<Exclude<keyof PlaybookUpdateFields, 'checklists'>, string> = {
    title: 'title',
    description: 'description',
    public: 'public',
    createPublicPlaybookRun: 'create_public_playbook_run',
    reminderMessageTemplate: 'reminder_message_template',
    reminderTimerDefaultSeconds: 'reminder_timer_default_seconds',
    statusUpdateEnabled: 'status_update_enabled',
    invitedUserIDs: 'invited_user_ids',
    invitedGroupIDs: 'invited_group_ids',
    inviteUsersEnabled: 'invite_users_enabled',
    defaultOwnerID: 'default_owner_id',
    defaultOwnerEnabled: 'default_owner_enabled',
    broadcastChannelIDs: 'broadcast_channel_ids',
    broadcastEnabled: 'broadcast_enabled',
    webhookOnCreationURLs: 'webhook_on_creation_urls',
    webhookOnCreationEnabled: 'webhook_on_creation_enabled',
    messageOnJoin: 'message_on_join',
    messageOnJoinEnabled: 'message_on_join_enabled',
    retrospectiveReminderIntervalSeconds: 'retrospective_reminder_interval_seconds',
    retrospectiveTemplate: 'retrospective_template',
    retrospectiveEnabled: 'retrospective_enabled',
    webhookOnStatusUpdateURLs: 'webhook_on_status_update_urls',
    webhookOnStatusUpdateEnabled: 'webhook_on_status_update_enabled',
    signalAnyKeywords: 'signal_any_keywords',
    signalAnyKeywordsEnabled: 'signal_any_keywords_enabled',
    categorizeChannelEnabled: 'categorize_channel_enabled',
    categoryName: 'category_name',
    runSummaryTemplateEnabled: 'run_summary_template_enabled',
    runSummaryTemplate: 'run_summary_template',
    channelNameTemplate: 'channel_name_template',
    channelNameTemplateLocked: 'channel_name_template_locked',
    createChannelMemberOnNewParticipant: 'create_channel_member_on_new_participant',
    removeChannelMemberOnRemovedParticipant: 'remove_channel_member_on_removed_participant',
    channelId: 'channel_id',
    channelMode: 'channel_mode',
};

function toRestPlaybookChecklists(checklists: PlaybookChecklistUpdateFields[]) {
    return checklists.map((checklist) => ({
        title: checklist.title,
        items: (checklist.items || []).map((item) => ({
            id: item.id ?? '',
            title: item.title,
            description: item.description ?? '',
            state: item.state ?? '',
            state_modified: item.stateModified ?? 0,
            assignee_id: item.assigneeID ?? '',
            assignee_modified: item.assigneeModified ?? 0,
            assignee_type: item.assigneeType ?? '',
            assignee_property_field_id: item.assigneePropertyFieldID ?? '',
            assignee_only_complete: Boolean(item.assigneeOnlyComplete),
            command: item.command ?? '',
            command_last_run: item.commandLastRun ?? 0,
            due_date: item.dueDate ?? 0,
            task_actions: item.taskActions ?? [],
            condition_id: item.conditionID ?? '',
            requirements: item.requirements ?? [],
        })),
    }));
}

export async function updatePlaybook(playbookId: string, updates: PlaybookUpdateFields): Promise<PlaybookWithChecklist> {
    const body: Record<string, unknown> = {};
    (Object.keys(playbookUpdateFieldMap) as Array<keyof typeof playbookUpdateFieldMap>).forEach((key) => {
        if (updates[key] !== undefined) {
            body[playbookUpdateFieldMap[key]] = updates[key];
        }
    });
    if (updates.checklists !== undefined) {
        body.checklists = updates.checklists === null ? null : toRestPlaybookChecklists(updates.checklists);
    }

    const {data} = await doFetchWithResponse<PlaybookWithChecklist>(`${apiUrl}/playbooks/${playbookId}`, {
        method: 'PATCH',
        body: JSON.stringify(body),
    });
    return data as PlaybookWithChecklist;
}

export async function updatePlaybookRunNumberPrefix(playbookId: Playbook['id'], runNumberPrefix: string) {
    await doFetchWithoutResponse(`${apiUrl}/playbooks/${playbookId}`, {
        method: 'PATCH',
        body: JSON.stringify({run_number_prefix: runNumberPrefix}),
    });
}

export async function updatePlaybookChannelNameTemplate(playbookId: Playbook['id'], channelNameTemplate: string) {
    await doFetchWithoutResponse(`${apiUrl}/playbooks/${playbookId}`, {
        method: 'PATCH',
        body: JSON.stringify({channel_name_template: channelNameTemplate}),
    });
}

export async function updatePlaybookChannelNameTemplateLocked(playbookId: Playbook['id'], locked: boolean) {
    await doFetchWithoutResponse(`${apiUrl}/playbooks/${playbookId}`, {
        method: 'PATCH',
        body: JSON.stringify({channel_name_template_locked: locked}),
    });
}

export async function restorePlaybook(playbookId: Playbook['id']) {
    const {data} = await doFetchWithTextResponse(`${apiUrl}/playbooks/${playbookId}/restore`, {
        method: 'PUT',
    });
    return data;
}

export async function importFile(file: any, teamId: string) {
    const data = await doPost(`${apiUrl}/playbooks/import?team_id=${teamId}`, file);
    return data;
}

export async function duplicatePlaybook(playbookId: Playbook['id']) {
    const {id} = await doPost(`${apiUrl}/playbooks/${playbookId}/duplicate`, '');
    return id;
}

export async function fetchOwnersInTeam(teamId: string): Promise<OwnerInfo[]> {
    const queryParams = qs.stringify({team_id: teamId}, {addQueryPrefix: true});

    let data = await doGet(`${apiUrl}/runs/owners${queryParams}`);
    if (!data) {
        data = [];
    }
    return data as OwnerInfo[];
}

export async function finishRun(playbookRunId: string) {
    try {
        return await doPut(`${apiUrl}/runs/${playbookRunId}/finish`);
    } catch (error) {
        return {error};
    }
}

export async function restoreRun(playbookRunId: string) {
    try {
        return await doPut(`${apiUrl}/runs/${playbookRunId}/restore`);
    } catch (error) {
        return {error};
    }
}

export async function toggleRunStatusUpdates(playbookRunId: string, status_enabled: boolean) {
    try {
        return await doPut(`${apiUrl}/runs/${playbookRunId}/status-update-enabled`, JSON.stringify({status_enabled}));
    } catch (error) {
        return {error};
    }
}

export async function toggleRunRetrospective(playbookRunId: string, retrospective_enabled: boolean) {
    try {
        return await doPut(`${apiUrl}/runs/${playbookRunId}/retrospective-enabled`, JSON.stringify({retrospective_enabled}));
    } catch (error) {
        return {error};
    }
}

export async function setOwner(playbookRunId: string, ownerId: string) {
    const body = `{"owner_id": "${ownerId}"}`;
    try {
        const data = await doPost(`${apiUrl}/runs/${playbookRunId}/owner`, body);
        return data;
    } catch (error) {
        return {error};
    }
}

// Moves a run with phases of its own to the next phase, finishing the one it leaves unless asked not to.
// The server refuses the move (409) when expectedCurrentPhaseId is no longer the current phase.
export async function moveToNextPhase(playbookRunId: string, closeCurrent: boolean, expectedCurrentPhaseId: string) {
    try {
        const body = {close_current: closeCurrent, expected_current_phase_id: expectedCurrentPhaseId};
        return await doPost(`${apiUrl}/runs/${playbookRunId}/phases/move`, JSON.stringify(body));
    } catch (error) {
        return {error};
    }
}

// Marks a phase of a run with phases of its own done ("done"), or reopens it ("started").
export async function setPhaseState(playbookRunId: string, phaseId: string, state: 'done' | 'started') {
    try {
        return await doPut(`${apiUrl}/runs/${playbookRunId}/phases/${phaseId}/state`, JSON.stringify({state}));
    } catch (error) {
        return {error};
    }
}

export async function setRunPhase(playbookRunId: string, checklistId: string) {
    try {
        return await doPut(`${apiUrl}/runs/${playbookRunId}/phase`, JSON.stringify({checklist_id: checklistId}));
    } catch (error) {
        return {error};
    }
}

async function putAssignee(playbookRunId: string, checklistNum: number, itemNum: number, body: Record<string, unknown>) {
    try {
        return await doPut(`${apiUrl}/runs/${playbookRunId}/checklists/${checklistNum}/item/${itemNum}/assignee`, JSON.stringify(body));
    } catch (error) {
        return {error};
    }
}

export async function setAssignee(playbookRunId: string, checklistNum: number, itemNum: number, assigneeId?: string) {
    return putAssignee(playbookRunId, checklistNum, itemNum, {assignee_id: assigneeId});
}

export async function setRoleAssignee(playbookRunId: string, checklistNum: number, itemNum: number, assigneeType: string) {
    return putAssignee(playbookRunId, checklistNum, itemNum, {assignee_type: assigneeType});
}

export async function setPropertyUserAssignee(
    playbookRunId: string,
    checklistNum: number,
    itemNum: number,
    propertyFieldId: string,
) {
    return putAssignee(playbookRunId, checklistNum, itemNum, {
        assignee_property_field_id: propertyFieldId,
    });
}

export async function setAssigneeOnlyComplete(
    playbookRunId: string,
    checklistNum: number,
    itemNum: number,
    assigneeOnlyComplete: boolean,
) {
    const body = JSON.stringify({assignee_only_complete: assigneeOnlyComplete});
    try {
        return await doPut(`${apiUrl}/runs/${playbookRunId}/checklists/${checklistNum}/item/${itemNum}/assignee_only_complete`, body);
    } catch (error) {
        return {error};
    }
}

export async function setChecklistItemTaskActions(
    playbookRunId: string,
    checklistNum: number,
    itemNum: number,
    taskActions: TaskAction[],
) {
    await doFetchWithoutResponse(`${apiUrl}/runs/${playbookRunId}/checklists/${checklistNum}/item/${itemNum}/task_actions`, {
        method: 'PUT',
        body: JSON.stringify({task_actions: taskActions}),
    });
}

export async function setDueDate(playbookRunId: string, checklistNum: number, itemNum: number, date?: number) {
    const body = JSON.stringify({due_date: date});
    try {
        return await doPut(`${apiUrl}/runs/${playbookRunId}/checklists/${checklistNum}/item/${itemNum}/duedate`, body);
    } catch (error) {
        return {error};
    }
}

export async function setChecklistItemState(
    playbookRunID: string,
    checklistNum: number,
    itemNum: number,
    newState: ChecklistItemState,
    itemID?: string,
    requirementValues?: Record<string, string>,
    blockedReason?: string,
    blockedByUserIds?: string[],
) {
    // Include item ID in request body when available (for incremental updates)
    const body = JSON.stringify({
        new_state: newState,
        ...(itemID && {item_id: itemID}),
        ...(requirementValues && {requirement_values: requirementValues}),
        ...(blockedReason && {blocked_reason: blockedReason}),
        ...(blockedByUserIds?.length && {blocked_by_user_ids: blockedByUserIds}),
    });
    try {
        return await doPut<void>(`${apiUrl}/runs/${playbookRunID}/checklists/${checklistNum}/item/${itemNum}/state`, body);
    } catch (error) {
        return {error: error as ClientError};
    }
}

export async function clientDuplicateChecklistItem(playbookRunID: string, checklistNum: number, itemNum: number) {
    await doFetchWithoutResponse(`${apiUrl}/runs/${playbookRunID}/checklists/${checklistNum}/item/${itemNum}/duplicate`, {
        method: 'post',
        body: '',
    });
}

export async function clientDeleteChecklistItem(playbookRunID: string, checklistNum: number, itemNum: number) {
    await doFetchWithoutResponse(`${apiUrl}/runs/${playbookRunID}/checklists/${checklistNum}/item/${itemNum}`, {
        method: 'delete',
        body: '',
    });
}

export async function clientSkipChecklist(playbookRunID: string, checklistNum: number) {
    await doFetchWithoutResponse(`${apiUrl}/runs/${playbookRunID}/checklists/${checklistNum}/skip`, {
        method: 'PUT',
        body: '',
    });
}

export async function clientRestoreChecklist(playbookRunID: string, checklistNum: number) {
    await doFetchWithoutResponse(`${apiUrl}/runs/${playbookRunID}/checklists/${checklistNum}/restore`, {
        method: 'PUT',
        body: '',
    });
}

interface ChecklistItemUpdate {
    title?: string
    command: string
    description?: string
}

export async function clientEditChecklistItem(playbookRunID: string, checklistNum: number, itemNum: number, itemUpdate: ChecklistItemUpdate) {
    const data = await doPut(`${apiUrl}/runs/${playbookRunID}/checklists/${checklistNum}/item/${itemNum}`,
        JSON.stringify({
            title: itemUpdate.title,
            command: itemUpdate.command,
            description: itemUpdate.description,
        }));

    return data;
}

export async function clientAddChecklistItem(playbookRunID: string, checklistNum: number, item: ChecklistItem) {
    const data = await doPost(`${apiUrl}/runs/${playbookRunID}/checklists/${checklistNum}/add`,
        JSON.stringify(item)
    );

    return data;
}

export async function clientSetChecklistItemCommand(playbookRunID: string, checklistNum: number, itemNum: number, command: string) {
    const data = await doPut(`${apiUrl}/runs/${playbookRunID}/checklists/${checklistNum}/item/${itemNum}/command`,
        JSON.stringify({
            command,
        }));

    return data;
}

export function clientSetChecklistItemAIPrompt(playbookRunID: string, checklistNum: number, itemNum: number, prompt: string) {
    return doPut(`${apiUrl}/runs/${playbookRunID}/checklists/${checklistNum}/item/${itemNum}/ai_prompt`, JSON.stringify({ai_prompt: prompt}));
}

export async function fetchChecklistItemAIPrompt(playbookRunID: string, checklistNum: number, itemNum: number) {
    const data = await doGet<{prompt: string}>(`${apiUrl}/runs/${playbookRunID}/checklists/${checklistNum}/item/${itemNum}/ai_prompt`);
    return data?.prompt ?? '';
}

export function setPlaybookChecklistItemAIPrompt(playbookID: string, itemID: string, prompt: string) {
    return doPut(`${apiUrl}/playbooks/${playbookID}/checklist_items/${itemID}/ai_prompt`, JSON.stringify({ai_prompt: prompt}));
}

export async function clientAddChecklist(playbookRunID: string, checklist: Omit<Checklist, 'id'>) {
    const data = await doPost(`${apiUrl}/runs/${playbookRunID}/checklists`,
        JSON.stringify(checklist),
    );

    return data;
}

export async function clientDuplicateChecklist(playbookRunID: string, checklistNum: number): Promise<void> {
    await doFetchWithoutResponse(`${apiUrl}/runs/${playbookRunID}/checklists/${checklistNum}/duplicate`, {
        method: 'post',
        body: '',
    });
}

export async function clientDeleteChecklist(playbookRunID: string, checklistNum: number): Promise<void> {
    await doFetchWithoutResponse(`${apiUrl}/runs/${playbookRunID}/checklists/${checklistNum}`, {
        method: 'delete',
        body: '',
    });
}

export async function clientRenameChecklist(playbookRunID: string, checklistNum: number, newTitle: string) {
    const data = await doPut(`${apiUrl}/runs/${playbookRunID}/checklists/${checklistNum}/rename`,
        JSON.stringify({
            title: newTitle,
        }),
    );

    return data;
}

export async function clientMoveChecklist(playbookRunID: string, sourceChecklistIdx: number, destChecklistIdx: number) {
    const data = await doPost(`${apiUrl}/runs/${playbookRunID}/checklists/move`,
        JSON.stringify({
            source_checklist_idx: sourceChecklistIdx,
            dest_checklist_idx: destChecklistIdx,
        }),
    );

    return data;
}

export async function clientMoveChecklistItem(playbookRunID: string, sourceChecklistIdx: number, sourceItemIdx: number, destChecklistIdx: number, destItemIdx: number) {
    const data = await doPost(`${apiUrl}/runs/${playbookRunID}/checklists/move-item`,
        JSON.stringify({
            source_checklist_idx: sourceChecklistIdx,
            source_item_idx: sourceItemIdx,
            dest_checklist_idx: destChecklistIdx,
            dest_item_idx: destItemIdx,
        }),
    );

    return data;
}

export async function clientRemoveTimelineEvent(playbookRunID: string, entryID: string) {
    await doFetchWithoutResponse(`${apiUrl}/runs/${playbookRunID}/timeline/${entryID}`, {
        method: 'delete',
        body: '',
    });
}

export async function clientAddTimelineEvent(playbookRunID: string, event: {event_at: number, summary: string, details: string}) {
    return doPost<TimelineEvent>(`${apiUrl}/runs/${playbookRunID}/timeline`, JSON.stringify(event));
}

export async function clientVerifyTimeline(playbookRunID: string) {
    return doGet<TimelineVerification>(`${apiUrl}/runs/${playbookRunID}/timeline/verify`);
}

// fetchSiteStats collect the stats we want to expose in system console
export async function fetchSiteStats(): Promise<SiteStats | null> {
    const data = await doGet(`${apiUrl}/stats/site`);
    if (!data) {
        return null;
    }
    return data as SiteStats;
}

export async function fetchPlaybookStats(playbookID: string): Promise<PlaybookStats> {
    const data = await doGet(`${apiUrl}/stats/playbook?playbook_id=${playbookID}`);
    if (!data) {
        return EmptyPlaybookStats;
    }

    return data as PlaybookStats;
}

export async function fetchGlobalSettings(): Promise<GlobalSettings> {
    const data = await doGet(`${apiUrl}/settings`);
    if (!data) {
        return globalSettingsSetDefaults({});
    }

    return globalSettingsSetDefaults(data);
}

export async function updateRetrospective(playbookRunID: string, updatedText: string, metrics: RunMetricData[]) {
    const data = await doPost(`${apiUrl}/runs/${playbookRunID}/retrospective`,
        JSON.stringify({
            retrospective: updatedText,
            metrics,
        }));
    return data;
}

export async function publishRetrospective(playbookRunID: string, currentText: string, metrics: RunMetricData[]) {
    const data = await doPost(`${apiUrl}/runs/${playbookRunID}/retrospective/publish`,
        JSON.stringify({
            retrospective: currentText,
            metrics,
        }));
    return data;
}

export async function noRetrospective(playbookRunID: string) {
    await doFetchWithoutResponse(`${apiUrl}/runs/${playbookRunID}/no-retrospective-button`, {
        method: 'POST',
    });
}

export function exportChannelUrl(channelId: string) {
    const exportPluginUrl = '/plugins/com.mattermost.plugin-channel-export/api/v1';

    const queryParams = qs.stringify({
        channel_id: channelId,
        format: 'csv',
    }, {addQueryPrefix: true});

    return `${exportPluginUrl}/export${queryParams}`;
}

export const postMessageToAdmins = async (messageType: AdminNotificationType) => {
    const body = `{"message_type": "${messageType}"}`;
    try {
        const response = await doPost(`${apiUrl}/bot/notify-admins`, body);
        return {data: response};
    } catch (e) {
        return {error: e.message};
    }
};

export const notifyConnect = async () => {
    await doFetchWithoutResponse(`${apiUrl}/bot/connect`, {
        method: 'GET',
        headers: {
            'X-Timezone-Offset': -new Date().getTimezoneOffset() / 60,
        },
    });
};

export const followPlaybookRun = async (playbookRunId: string) => {
    await doFetchWithoutResponse(`${apiUrl}/runs/${playbookRunId}/followers`, {
        method: 'PUT',
    });
};

export const unfollowPlaybookRun = async (playbookRunId: string) => {
    await doFetchWithoutResponse(`${apiUrl}/runs/${playbookRunId}/followers`, {
        method: 'DELETE',
    });
};

export const autoFollowPlaybook = async (playbookId: string, userId: string) => {
    await doFetchWithoutResponse(`${apiUrl}/playbooks/${playbookId}/autofollows/${userId}`, {
        method: 'PUT',
    });
};

export const addPlaybookMember = async (playbookId: string, userId: string) => {
    await doFetchWithoutResponse(`${apiUrl}/playbooks/${playbookId}/members/${userId}`, {
        method: 'PUT',
    });
};

export const removePlaybookMember = async (playbookId: string, userId: string) => {
    await doFetchWithoutResponse(`${apiUrl}/playbooks/${playbookId}/members/${userId}`, {
        method: 'DELETE',
    });
};

export const autoUnfollowPlaybook = async (playbookId: string, userId: string) => {
    await doFetchWithoutResponse(`${apiUrl}/playbooks/${playbookId}/autofollows/${userId}`, {
        method: 'DELETE',
    });
};

export async function clientFetchPlaybookFollowers(playbookId: string): Promise<string[]> {
    const data = await doGet<string[]>(`${apiUrl}/playbooks/${playbookId}/autofollows`);

    if (!data) {
        return [];
    }

    return data;
}

export const resetReminder = async (playbookRunId: string, newReminderSeconds: number) => {
    await doFetchWithoutResponse(`${apiUrl}/runs/${playbookRunId}/reminder`, {
        method: 'POST',
        body: JSON.stringify({
            new_reminder_seconds: newReminderSeconds,
        }),
    });
};

export const fetchChannelActions = async (channelID: string, triggerType?: string): Promise<ChannelAction[]> => {
    const queryParams = triggerType ? `?trigger_type=${triggerType}` : '';
    const data = await doGet(`${apiUrl}/actions/channels/${channelID}${queryParams}`);
    if (!data) {
        return [];
    }

    return data;
};

export const saveChannelAction = async (action: ChannelAction): Promise<string> => {
    if (!action.id) {
        const data = await doPost(`${apiUrl}/actions/channels/${action.channel_id}`, JSON.stringify(action));
        return data.id;
    }

    await doFetchWithoutResponse(`${apiUrl}/actions/channels/${action.channel_id}/${action.id}`, {
        method: 'PUT',
        body: JSON.stringify(action),
    });
    return action.id;
};

export const requestUpdate = async (playbookRunId: string) => {
    try {
        return await doPost(`${apiUrl}/runs/${playbookRunId}/request-update`);
    } catch (error) {
        return {error};
    }
};

export const requestJoinChannel = async (playbookRunId: string) => {
    try {
        return await doPost(`${apiUrl}/runs/${playbookRunId}/request-join-channel`);
    } catch (error) {
        return {error};
    }
};

export const isFavoriteItem = async (teamID: string, itemID: string, itemType: string) => {
    const data = await doGet<void>(`${apiUrl}/my_categories/favorites?team_id=${teamID}&item_id=${itemID}&type=${itemType}`);
    return Boolean(data);
};

export const setRunFavorite = async (playbookRunId: string, favorite: boolean) => {
    await doFetchWithoutResponse(`${apiUrl}/runs/${playbookRunId}/favorite`, {
        method: favorite ? 'PUT' : 'DELETE',
    });
};

export const setPlaybookFavorite = async (playbookId: string, favorite: boolean) => {
    await doFetchWithoutResponse(`${apiUrl}/playbooks/${playbookId}/favorite`, {
        method: favorite ? 'PUT' : 'DELETE',
    });
};

export const fetchMyCategories = async (teamID: string): Promise<Category[]> => {
    const queryParams = `?team_id=${teamID}`;
    const data = await doGet(`${apiUrl}/my_categories${queryParams}`);
    if (!data) {
        return [];
    }

    return data;
};

export const setCategoryCollapsed = async (categoryID: string, collapsed: boolean) => {
    try {
        return await doPut(`${apiUrl}/my_categories/${categoryID}/collapse`, collapsed);
    } catch (error) {
        return {error};
    }
};

export const doGet = async <TData = any>(url: string) => {
    const {data} = await doFetchWithResponse<TData>(url, {method: 'get'});

    return data;
};

export const doPost = async <TData = any>(url: string, body: any = undefined) => {
    const {data} = await doFetchWithResponse<TData>(url, {
        method: 'POST',
        body,
    });

    return data;
};

export const doPut = async <TData = any>(url: string, body: any = undefined) => {
    const {data} = await doFetchWithResponse<TData>(url, {
        method: 'PUT',
        body,
    });

    return data;
};

const parseErrorResponse = async (response: Response): Promise<string> => {
    let errorMessage = '';
    const contentType = response.headers.get('content-type');
    if (contentType && contentType.includes('application/json')) {
        try {
            const errorData = await response.json();
            errorMessage = errorData.error || '';
        } catch {
            errorMessage = '';
        }
    } else {
        try {
            errorMessage = await response.text();
        } catch {
            errorMessage = '';
        }
    }
    return errorMessage;
};

export const doFetchWithResponse = async <TData = any>(url: string, options = {}) => {
    const response = await fetch(url, Client4.getOptions(options));
    let data;
    if (response.ok) {
        const contentType = response.headers.get('content-type');
        if (contentType?.includes('application/json')) {
            data = await response.json() as TData;
        }

        return {
            response,
            data,
        };
    }

    const errorMessage = await parseErrorResponse(response);

    throw new ClientError(Client4.url, {
        message: errorMessage,
        status_code: response.status,
        url,
    });
};

export const doFetchWithTextResponse = async <TData extends string>(url: string, options = {}) => {
    const response = await fetch(url, Client4.getOptions(options));

    let data;
    if (response.ok) {
        data = await response.text() as TData;

        return {
            response,
            data,
        };
    }

    const errorMessage = await parseErrorResponse(response);

    throw new ClientError(Client4.url, {
        message: errorMessage,
        status_code: response.status,
        url,
    });
};

export const doFetchWithoutResponse = async (url: string, options = {}) => {
    const response = await fetch(url, Client4.getOptions(options));

    if (response.ok) {
        return;
    }

    const errorMessage = await parseErrorResponse(response);

    throw new ClientError(Client4.url, {
        message: errorMessage,
        status_code: response.status,
        url,
    });
};

export const playbookExportProps = (playbook: {id: string, title: string}) => {
    const href = `${apiUrl}/playbooks/${playbook.id}/export`;
    const filename = playbook.title.split(/\s+/).join('_').toLowerCase() + '_playbook.json';
    return [href, filename];
};

export type ReportSections = {
    executiveSummary?: boolean;
    timeline?: boolean;
    statusUpdates?: boolean;
    checklists?: boolean;
    retrospective?: boolean;
    transcript?: boolean;
    timing?: boolean;
    integrity?: boolean;
};

// ReportTemplate is an admin-configured report layout; sections lists its section keys in order.
export type ReportTemplate = {
    id: string;
    name: string;
    default: boolean;
    sections: string[];
};

export const fetchReportTemplates = () => doGet<ReportTemplate[]>(`${apiUrl}/reports/templates`);

// AIAgent is an agent bot of the Agents plugin. The default agent comes first.
export type AIAgent = {
    id: string;
    username: string;
    displayName: string;
    dmChannelID: string;
    isDefault?: boolean;
};

export const fetchAIAgents = async (): Promise<AIAgent[]> => {
    const data = await doGet<{bots?: AIAgent[]}>(`${getSiteUrl()}/plugins/mattermost-ai/ai_bots`);
    return data?.bots ?? [];
};

// saveChannelDraft stores a draft that appears in the channel's message box, ready to send.
export const saveChannelDraft = (userId: string, channelId: string, message: string) => {
    const now = Date.now();
    return Client4.upsertDraft({
        create_at: now,
        update_at: now,
        delete_at: 0,
        user_id: userId,
        channel_id: channelId,
        root_id: '',
        message,
        props: {},
        file_ids: [],
    }, '');
};

export class ReportExportError extends Error {
    status: number;
    requestId: string | null;

    constructor(status: number, message: string, requestId: string | null) {
        super(message);
        this.name = 'ReportExportError';
        this.status = status;
        this.requestId = requestId;
    }
}

// ReportFormat is what the user picks. PDF is the HTML report, printed by the browser.
export type ReportFormat = 'md' | 'html' | 'pdf';

export type ReportExport = {
    content: string;
    filename: string;
    truncated: boolean;
};

const SECTION_KEY_TO_PARAM: Record<keyof ReportSections, string> = {
    executiveSummary: 'summary',
    timeline: 'timeline',
    statusUpdates: 'updates',
    checklists: 'tasks',
    retrospective: 'retro',
    transcript: 'transcript',
    timing: 'timing',
    integrity: 'integrity',
};

export const reportSectionParam = (key: keyof ReportSections) => SECTION_KEY_TO_PARAM[key];

const sectionsToQueryString = (sections: ReportSections): string => {
    const keys = Object.keys(sections) as (keyof ReportSections)[];
    return keys
        .filter((k) => sections[k])
        .map((k) => SECTION_KEY_TO_PARAM[k])
        .join(',');
};

const parseFilenameFromDisposition = (disposition: string | null, fallback: string): string => {
    if (!disposition) {
        return fallback;
    }
    const match = (/filename\*?=(?:UTF-8'')?["']?([^"';]+)["']?/i).exec(disposition);
    return match?.[1] ? decodeURIComponent(match[1]) : fallback;
};

export type TranscriptMode = 'threaded' | 'chronological';

// RunReportOptions are the run report's transcript layout and time zone.
export type RunReportOptions = {
    transcriptMode?: TranscriptMode;

    // timeZone is the IANA time zone the report's times are shown in; empty means the user's own.
    timeZone?: string;

    // template is a report template ID; empty means the default template, if any.
    template?: string;
};

export const exportRunReport = async (runID: string, format: ReportFormat, sections: ReportSections, {transcriptMode, timeZone, template}: RunReportOptions = {}): Promise<ReportExport> => {
    const serverFormat = format === 'md' ? 'md' : 'html';
    const params = new URLSearchParams({format: serverFormat});
    const list = sectionsToQueryString(sections);
    if (list) {
        params.set('sections', list);
    }
    if (transcriptMode && transcriptMode !== 'threaded') {
        params.set('transcript_mode', transcriptMode);
    }
    if (timeZone) {
        params.set('time_zone', timeZone);
    }
    if (template) {
        params.set('template', template);
    }

    // The intent is recorded in the server's audit log for HTML exports.
    const headers: Record<string, string> = serverFormat === 'html' ? {'X-Playbooks-Export-Intent': format === 'pdf' ? 'print' : 'download'} : {};
    const resp = await fetch(`${apiUrl}/runs/${runID}/report?${params}`, Client4.getOptions({method: 'GET', headers}));
    if (!resp.ok) {
        const message = (await parseErrorResponse(resp)) || resp.statusText;
        throw new ReportExportError(resp.status, message, resp.headers.get('X-Request-ID'));
    }
    return {
        content: await resp.text(),
        filename: parseFilenameFromDisposition(resp.headers.get('Content-Disposition'), `report.${serverFormat}`),
        truncated: resp.headers.get('X-Playbooks-Report-Truncated') === 'true',
    };
};

// saveReport downloads the report, or for PDF opens the browser's print dialog on it.
export function saveReport(report: ReportExport, format: ReportFormat): void {
    if (format === 'pdf') {
        printReport(report);
    } else {
        downloadReport(report);
    }
}

// Revoking the object URL synchronously after click() can cancel the download in some browsers.
const REVOKE_OBJECT_URL_DELAY_MS = 40 * 1000;

function downloadReport({content, filename}: ReportExport) {
    const href = URL.createObjectURL(new Blob([content]));
    const link = document.createElement('a');
    link.href = href;
    link.download = filename;
    document.body.appendChild(link);
    link.click();
    link.remove();
    setTimeout(() => URL.revokeObjectURL(href), REVOKE_OBJECT_URL_DELAY_MS);
}

// The frame and the page title of the last print, cleaned up on the next one in case afterprint
// never fired.
let printFrame: HTMLIFrameElement | undefined;
let pageTitle: string | undefined;

function endPrint() {
    printFrame?.remove();
    printFrame = undefined;
    if (pageTitle !== undefined) {
        document.title = pageTitle;
        pageTitle = undefined;
    }
}

// printReport prints the HTML report from a hidden iframe, so popup blockers can't interfere.
// The report is static HTML with no scripts, so the iframe gets only what print() needs: same
// origin so this page can call print() on it, and modals so the print dialog may open.
// Chrome suggests the PDF file name from the page title, so the title is the report's file
// name while printing.
function printReport({content, filename}: ReportExport) {
    endPrint();
    const frame = document.createElement('iframe');
    printFrame = frame;
    frame.setAttribute('sandbox', 'allow-modals allow-same-origin');
    frame.setAttribute('aria-hidden', 'true');
    frame.style.cssText = 'position: fixed; right: 0; bottom: 0; width: 0; height: 0; border: 0;';
    frame.addEventListener('load', () => {
        frame.contentWindow?.addEventListener('afterprint', endPrint);
        pageTitle = document.title;
        document.title = filename.replace(/\.[^.]*$/, '');
        frame.contentWindow?.print();
    }, {once: true});
    frame.srcdoc = content;
    document.body.appendChild(frame);
}

export async function getMyTopPlaybooks(timeRange: string, page: number, perPage: number, teamId: string): Promise<InsightsResponse | null> {
    const queryParams = qs.stringify({
        time_range: timeRange,
        page,
        per_page: perPage,
        team_id: teamId,
    }, {addQueryPrefix: true});

    const data = await doGet(`${apiUrl}/playbooks/insights/user/me${queryParams}`);
    if (!data) {
        return null;
    }
    return data as InsightsResponse;
}

export async function getTeamTopPlaybooks(timeRange: string, page: number, perPage: number, teamId: string): Promise<InsightsResponse | null> {
    const queryParams = qs.stringify({
        time_range: timeRange,
        page,
        per_page: perPage,
    }, {addQueryPrefix: true});

    const data = await doGet(`${apiUrl}/playbooks/insights/teams/${teamId}${queryParams}`);
    if (!data) {
        return null;
    }
    return data as InsightsResponse;
}

// Condition API functions

export interface GetConditionsResult {
    total_count: number;
    page_count: number;
    has_more: boolean;
    items: Condition[];
}

export async function getPlaybookConditions(playbookId: string, page = 0, perPage = 0): Promise<GetConditionsResult | null> {
    const queryParams = qs.stringify({
        page,
        per_page: perPage,
    }, {addQueryPrefix: true});

    const data = await doGet(`${apiUrl}/playbooks/${playbookId}/conditions${queryParams}`);
    if (!data) {
        return null;
    }
    return data as GetConditionsResult;
}

export async function getRunConditions(runId: string, page = 0, perPage = 0): Promise<GetConditionsResult | null> {
    const queryParams = qs.stringify({
        page,
        per_page: perPage,
    }, {addQueryPrefix: true});

    const data = await doGet(`${apiUrl}/runs/${runId}/conditions${queryParams}`);
    if (!data) {
        return null;
    }
    return data as GetConditionsResult;
}

export async function createPlaybookCondition(playbookId: string, condition: Omit<Condition, 'id' | 'create_at' | 'update_at' | 'delete_at'>): Promise<Condition> {
    const body = JSON.stringify(condition);
    const result = await doPost<Condition>(`${apiUrl}/playbooks/${playbookId}/conditions`, body);
    if (!result) {
        throw new Error('Failed to create playbook condition');
    }
    return result;
}

export async function updatePlaybookCondition(playbookId: string, conditionId: string, condition: Condition): Promise<Condition> {
    const body = JSON.stringify(condition);
    const result = await doPut<Condition>(`${apiUrl}/playbooks/${playbookId}/conditions/${conditionId}`, body);
    if (!result) {
        throw new Error('Failed to update playbook condition');
    }
    return result;
}

export async function deletePlaybookCondition(playbookId: string, conditionId: string): Promise<void> {
    await doFetchWithoutResponse(`${apiUrl}/playbooks/${playbookId}/conditions/${conditionId}`, {
        method: 'DELETE',
    });
}

export async function fetchPlaybookPropertyFields(playbookId: string, updatedSince?: number): Promise<PropertyField[]> {
    let url = `${apiUrl}/playbooks/${playbookId}/property_fields`;
    if (updatedSince) {
        url += `?updated_since=${updatedSince}`;
    }
    const data = await doGet<PropertyField[]>(url);
    if (!data) {
        return [];
    }
    return data;
}

export async function setRunPropertyValue(runId: string, propertyFieldId: string, value: unknown) {
    return doPut<PropertyValue>(`${apiUrl}/runs/${runId}/property_fields/${propertyFieldId}/value`, JSON.stringify({value}));
}

export async function createPlaybookPropertyField(playbookId: string, propertyField: PropertyFieldInput): Promise<PropertyField> {
    const url = `${apiUrl}/playbooks/${playbookId}/property_fields`;
    const data = await doPost<PropertyField>(url, JSON.stringify(propertyField));
    if (!data) {
        throw new Error('Failed to create playbook property field');
    }
    return data;
}

export type PropertyFieldUpdate = PropertyField & {
    commands_rewritten: boolean;
};

export async function updatePlaybookPropertyField(playbookId: string, fieldId: string, propertyField: PropertyFieldInput): Promise<PropertyFieldUpdate> {
    const url = `${apiUrl}/playbooks/${playbookId}/property_fields/${fieldId}`;
    const data = await doPut<PropertyFieldUpdate>(url, JSON.stringify(propertyField));
    if (!data) {
        throw new Error('Failed to update playbook property field');
    }
    return data;
}

export async function deletePlaybookPropertyField(playbookId: string, fieldId: string): Promise<void> {
    const url = `${apiUrl}/playbooks/${playbookId}/property_fields/${fieldId}`;
    await doFetchWithoutResponse(url, {
        method: 'DELETE',
    });
}

export async function reorderPlaybookPropertyFields(playbookId: string, fieldId: string, targetPosition: number): Promise<PropertyField[]> {
    const url = `${apiUrl}/playbooks/${playbookId}/property_fields/reorder`;
    const data = await doPost<PropertyField[]>(url, JSON.stringify({
        field_id: fieldId,
        target_position: targetPosition,
    }));
    if (!data) {
        return [];
    }
    return data;
}
