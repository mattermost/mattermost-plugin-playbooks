// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React from 'react';
import {useIntl} from 'react-intl';
import {Button} from '@mattermost/compass-ui/components/button';
import {CreationOutlineIcon} from '@mattermost/compass-icons/components';

import {getCurrentTeam} from 'mattermost-redux/selectors/entities/teams';

import {useAppSelector} from 'src/hooks/redux';
import {useAskAgent} from 'src/hooks/ask_agent';

// AskAICreatePlaybookButton drafts a request for a new playbook in the agent chat. Once the user
// describes what they need and sends it, the agent proposes the playbook and creates it.
const AskAICreatePlaybookButton = () => {
    const {formatMessage} = useIntl();
    const {agent, askAgent} = useAskAgent();
    const team = useAppSelector(getCurrentTeam);

    if (!agent || !team) {
        return null;
    }

    const onClick = () => {
        const request = formatMessage(
            {defaultMessage: 'Help me create a playbook in the {team} team (team ID {teamId}) for what I describe below. Start from the built-in playbook template that fits best, ask me anything you need, and confirm the changes with me before creating it.'},
            {team: team.display_name, teamId: team.id},
        );
        askAgent(`${request}\n\n`, team.name);
    };

    return (
        <Button
            data-testid='ask-ai-create-playbook'
            emphasis='tertiary'
            leadingIcon={<CreationOutlineIcon size={18}/>}
            onClick={onClick}
        >
            {formatMessage({defaultMessage: 'Create with AI'})}
        </Button>
    );
};

export default AskAICreatePlaybookButton;
