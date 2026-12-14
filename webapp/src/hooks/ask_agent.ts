// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import {useCallback, useEffect, useState} from 'react';
import {useIntl} from 'react-intl';
import {Client4} from 'mattermost-redux/client';
import {getCurrentUserId} from 'mattermost-redux/selectors/entities/users';

import {useAppSelector} from 'src/hooks/redux';
import {AIAgent, fetchAIAgents, saveChannelDraft} from 'src/client';
import {navigateToUrl} from 'src/browser_routing';
import {copyToClipboard} from 'src/utils';
import {useToaster} from 'src/components/backstage/toast_banner';
import {ToastStyle} from 'src/components/backstage/toast';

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

// useAskAgent finds the default agent of the Agents plugin. askAgent opens the user's DM with it,
// with the message saved as a draft so the user can review or complete it before sending.
export const useAskAgent = () => {
    const {formatMessage} = useIntl();
    const {add: addToast} = useToaster();
    const currentUserId = useAppSelector(getCurrentUserId);
    const [agent, setAgent] = useState<AIAgent | null>(null);

    useEffect(() => {
        let cancelled = false;
        loadAgents().then((agents) => {
            if (!cancelled) {
                setAgent(agents[0] ?? null);
            }
        });
        return () => {
            cancelled = true;
        };
    }, []);

    const askAgent = useCallback(async (message: string, teamName: string) => {
        if (!agent) {
            return;
        }
        try {
            const channelId = agent.dmChannelID || (await Client4.createDirectChannel([currentUserId, agent.id])).id;
            await saveChannelDraft(currentUserId, channelId, message);
        } catch {
            copyToClipboard(message);
            addToast({
                content: formatMessage({defaultMessage: "Couldn't prepare the message. It's copied, so paste it to the agent."}),
                toastStyle: ToastStyle.Failure,
            });
        }
        navigateToUrl(`/${teamName}/messages/@${agent.username}`);
    }, [agent, currentUserId, addToast, formatMessage]);

    return {agent, askAgent};
};
