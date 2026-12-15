// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import {useCallback, useEffect, useState} from 'react';
import {useIntl} from 'react-intl';
import {useStore} from 'react-redux';
import {Client4} from 'mattermost-redux/client';
import {getCurrentUserId} from 'mattermost-redux/selectors/entities/users';
import {get as getPreference} from 'mattermost-redux/selectors/entities/preferences';
import {GlobalState} from '@mattermost/types/store';

import {useAppDispatch, useAppSelector} from 'src/hooks/redux';
import {AIAgent, fetchAIAgents, saveChannelDraft} from 'src/client';
import {navigateToUrl} from 'src/browser_routing';
import {copyToClipboard} from 'src/utils';
import {useToaster} from 'src/components/backstage/toast_banner';
import {ToastStyle} from 'src/components/backstage/toast';

const AGENTS_PLUGIN_ID = 'mattermost-ai';

let agentsRequest: Promise<AIAgent[]> | null = null;

// The Agents plugin may not be installed, so a failed lookup means there is no agent.
const loadAgents = () => {
    if (!agentsRequest) {
        agentsRequest = fetchAIAgents().catch(() => {
            agentsRequest = null;
            return [];
        });
    }
    return agentsRequest;
};

export const resetAIAgentsForTesting = () => {
    agentsRequest = null;
};

// Same order the Agents chat panel uses, so the draft lands in the DM the panel shows.
const pickAgent = (agents: AIAgent[], preferredId: string) => (
    agents.find((a) => a.id === preferredId) ?? agents.find((a) => a.isDefault) ?? agents[0] ?? null
);

type DraftState = {storage?: {storage?: Record<string, {value?: {message?: string, fileInfos?: unknown[], uploadsInProgress?: unknown[]}}>}};

const hasUnsentDraft = (state: GlobalState, channelId: string) => {
    const draft = (state as GlobalState & DraftState).storage?.storage?.[`draft_${channelId}`]?.value;
    return Boolean(draft?.message?.trim() || draft?.fileInfos?.length || draft?.uploadsInProgress?.length);
};

type PluginsState = {plugins?: {components?: {RightHandSidebarComponent?: Array<{id: string, pluginId: string}>}}};

const selectAgentsRHSId = (state: GlobalState) => {
    const panels = (state as GlobalState & PluginsState).plugins?.components?.RightHandSidebarComponent;
    return panels?.find((c) => c.pluginId === AGENTS_PLUGIN_ID)?.id;
};

// useAskAgent finds the user's agent in the Agents plugin. askAgent saves the message as a draft in
// the user's DM with it and opens the Agents chat panel on a new chat, so the user can review or
// complete the message before sending. An unsent draft already in that DM is kept and the message is
// copied instead. Without the panel it opens the DM.
export const useAskAgent = () => {
    const {formatMessage} = useIntl();
    const {add: addToast} = useToaster();
    const dispatch = useAppDispatch();
    const store = useStore<GlobalState>();
    const currentUserId = useAppSelector(getCurrentUserId);
    const preferredAgentId = useAppSelector((state) => getPreference(state, 'agents', 'selected_agent', ''));
    const agentsRHSId = useAppSelector(selectAgentsRHSId);
    const [agents, setAgents] = useState<AIAgent[]>([]);

    useEffect(() => {
        let cancelled = false;
        loadAgents().then((list) => {
            if (!cancelled) {
                setAgents(list);
            }
        });
        return () => {
            cancelled = true;
        };
    }, []);

    const agent = pickAgent(agents, preferredAgentId);

    const askAgent = useCallback(async (message: string, teamName: string) => {
        if (!agent) {
            return;
        }
        let ready = false;
        try {
            const channelId = agent.dmChannelID || (await Client4.createDirectChannel([currentUserId, agent.id])).id;
            if (hasUnsentDraft(store.getState(), channelId)) {
                copyToClipboard(message);
                addToast({
                    content: formatMessage({defaultMessage: 'You have an unsent message to the agent, so this request is copied. Paste it when ready.'}),
                    toastStyle: ToastStyle.Informational,
                });
            } else {
                await saveChannelDraft(currentUserId, channelId, message);

                // The composer reads the local draft, which the server's draft event may not have updated yet.
                const now = Date.now();
                dispatch({
                    type: 'SET_GLOBAL_ITEM',
                    data: {
                        name: `draft_${channelId}`,
                        value: {message, fileInfos: [], uploadsInProgress: [], channelId, rootId: '', createAt: now, updateAt: now, show: true},
                        timestamp: new Date(),
                    },
                });
            }
            ready = true;
        } catch {
            copyToClipboard(message);
            addToast({
                content: formatMessage({defaultMessage: "Couldn't prepare the message. It's copied, so paste it to the agent."}),
                toastStyle: ToastStyle.Failure,
            });
        }

        if (ready && agentsRHSId) {
            dispatch({type: 'UPDATE_RHS_STATE', state: 'plugin', pluggableId: agentsRHSId});
            dispatch({type: 'AI_RHS_SET_TAB', tab: 'new'});
            return;
        }
        navigateToUrl(`/${teamName}/messages/@${agent.username}`);
    }, [agent, agentsRHSId, currentUserId, dispatch, store, addToast, formatMessage]);

    return {agent, askAgent};
};
