// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React from 'react';
import {IntlProvider} from 'react-intl';
import {fireEvent, render, screen} from '@testing-library/react';

import AskAICreatePlaybookButton from './ask_ai_create_playbook_button';

const mockAskAgent = jest.fn();
let mockAgent: {id: string} | null = null;
jest.mock('src/hooks/ask_agent', () => ({
    useAskAgent: () => ({agent: mockAgent, askAgent: mockAskAgent}),
}));

jest.mock('mattermost-redux/selectors/entities/teams', () => ({
    getCurrentTeam: () => ({id: 'team1', name: 'acme', display_name: 'Acme'}),
}));

jest.mock('src/hooks/redux', () => ({
    useAppSelector: (selector: () => unknown) => selector(),
}));

const renderButton = () => render(
    <IntlProvider locale='en'>
        <AskAICreatePlaybookButton/>
    </IntlProvider>,
);

describe('AskAICreatePlaybookButton', () => {
    beforeEach(() => {
        jest.clearAllMocks();
    });

    it('is hidden when no agent is available', () => {
        mockAgent = null;
        renderButton();

        expect(screen.queryByTestId('ask-ai-create-playbook')).toBeNull();
    });

    it('drafts a create playbook request for the current team', () => {
        mockAgent = {id: 'bot1'};
        renderButton();

        fireEvent.click(screen.getByTestId('ask-ai-create-playbook'));

        expect(mockAskAgent).toHaveBeenCalledWith(
            expect.stringMatching(/create a playbook in the Acme team \(team ID team1\)[\s\S]*\n\n$/),
            'acme',
        );
    });
});
