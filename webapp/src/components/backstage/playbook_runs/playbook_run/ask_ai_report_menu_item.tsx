// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React, {useEffect, useState} from 'react';
import {FormattedMessage, useIntl} from 'react-intl';
import {CreationOutlineIcon} from '@mattermost/compass-icons/components';

import {getCurrentUserId} from 'mattermost-redux/selectors/entities/users';
import {getCurrentTeam, getTeam} from 'mattermost-redux/selectors/entities/teams';
import {GlobalState} from '@mattermost/types/store';
import {Client4} from 'mattermost-redux/client';

import {useAppSelector} from 'src/hooks/redux';
import {
    AIAgent,
    fetchAIAgents,
    getSiteUrl,
    saveChannelDraft,
} from 'src/client';
import {navigateToUrl} from 'src/browser_routing';
import {copyToClipboard} from 'src/utils';
import {PlaybookRun} from 'src/types/playbook_run';
import {StyledDropdownMenuItem} from 'src/components/backstage/shared';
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

const useDefaultAgent = () => {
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
    return agent;
};

// AskAIReportMenuItem opens a DM with the default agent with a draft asking for the run's
// report. The user sends it, and the agent builds the report with the Playbooks tools.
const AskAIReportMenuItem = ({playbookRun}: {playbookRun: PlaybookRun}) => {
    const {formatMessage} = useIntl();
    const {add: addToast} = useToaster();
    const agent = useDefaultAgent();
    const currentUserId = useAppSelector(getCurrentUserId);
    const team = useAppSelector((state: GlobalState) => (
        playbookRun.team_id ? getTeam(state, playbookRun.team_id) : getCurrentTeam(state)
    ));

    if (!agent || !team) {
        return null;
    }

    const askAgent = async () => {
        const message = formatMessage(
            {defaultMessage: 'Help me prepare a report for the run "{name}" ({url}, run ID {id}). Ask me who it is for, then choose a report template and sections and export it.'},
            {name: playbookRun.name, url: `${getSiteUrl()}/playbooks/runs/${playbookRun.id}`, id: playbookRun.id},
        );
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
        navigateToUrl(`/${team.name}/messages/@${agent.username}`);
    };

    return (
        <StyledDropdownMenuItem
            onClick={askAgent}
            data-testid='ask-ai-report'
        >
            <CreationOutlineIcon size={18}/>
            <FormattedMessage defaultMessage='Ask AI to prepare a report'/>
        </StyledDropdownMenuItem>
    );
};

export default AskAIReportMenuItem;
