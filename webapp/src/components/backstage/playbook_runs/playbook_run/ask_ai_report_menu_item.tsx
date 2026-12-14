// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React from 'react';
import {FormattedMessage, useIntl} from 'react-intl';
import {CreationOutlineIcon} from '@mattermost/compass-icons/components';

import {getCurrentTeam, getTeam} from 'mattermost-redux/selectors/entities/teams';
import {GlobalState} from '@mattermost/types/store';

import {useAppSelector} from 'src/hooks/redux';
import {useAskAgent} from 'src/hooks/ask_agent';
import {getSiteUrl} from 'src/client';
import {PlaybookRun} from 'src/types/playbook_run';
import {StyledDropdownMenuItem} from 'src/components/backstage/shared';

// AskAIReportMenuItem drafts a request for the run's report in the agent DM. Once the user sends
// it, the agent builds the report with the Playbooks tools.
const AskAIReportMenuItem = ({playbookRun}: {playbookRun: PlaybookRun}) => {
    const {formatMessage} = useIntl();
    const {agent, askAgent} = useAskAgent();
    const team = useAppSelector((state: GlobalState) => (
        playbookRun.team_id ? getTeam(state, playbookRun.team_id) : getCurrentTeam(state)
    ));

    if (!agent || !team) {
        return null;
    }

    const onClick = () => askAgent(
        formatMessage(
            {defaultMessage: 'Help me prepare a report for the run "{name}" ({url}, run ID {id}). Ask me who it is for, then choose a report template and sections and export it.'},
            {name: playbookRun.name, url: `${getSiteUrl()}/playbooks/runs/${playbookRun.id}`, id: playbookRun.id},
        ),
        team.name,
    );

    return (
        <StyledDropdownMenuItem
            onClick={onClick}
            data-testid='ask-ai-report'
        >
            <CreationOutlineIcon size={18}/>
            <FormattedMessage defaultMessage='Ask AI to prepare a report'/>
        </StyledDropdownMenuItem>
    );
};

export default AskAIReportMenuItem;
