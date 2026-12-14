// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React from 'react';
import {IntlProvider} from 'react-intl';
import {
    act,
    fireEvent,
    render,
    screen,
} from '@testing-library/react';

import {Client4} from 'mattermost-redux/client';

import {fetchAIAgents, saveChannelDraft} from 'src/client';
import {navigateToUrl} from 'src/browser_routing';
import {copyToClipboard} from 'src/utils';
import {PlaybookRun} from 'src/types/playbook_run';

import {resetAIAgentsForTesting} from 'src/hooks/ask_agent';

import AskAIReportMenuItem from './ask_ai_report_menu_item';

jest.mock('src/client', () => ({
    fetchAIAgents: jest.fn(),
    saveChannelDraft: jest.fn(),
    getSiteUrl: () => 'http://mm.test',
}));

jest.mock('mattermost-redux/client', () => ({
    Client4: {createDirectChannel: jest.fn()},
}));

jest.mock('mattermost-redux/selectors/entities/users', () => ({
    getCurrentUserId: () => 'me',
}));

jest.mock('mattermost-redux/selectors/entities/teams', () => ({
    getTeam: () => ({name: 'acme'}),
    getCurrentTeam: () => ({name: 'acme'}),
}));

jest.mock('src/hooks/redux', () => ({
    useAppSelector: (selector: (state: unknown) => unknown) => selector({}),
}));

jest.mock('src/browser_routing', () => ({
    navigateToUrl: jest.fn(),
}));

jest.mock('src/utils', () => ({
    copyToClipboard: jest.fn(),
}));

const mockAddToast = jest.fn();
jest.mock('src/components/backstage/toast_banner', () => ({
    useToaster: () => ({add: mockAddToast}),
}));

jest.mock('src/components/backstage/shared', () => ({
    StyledDropdownMenuItem: ({children, onClick, ...rest}: {children: React.ReactNode, onClick: () => void}) => (
        <button
            type='button'
            onClick={onClick}
            {...rest}
        >
            {children}
        </button>
    ),
}));

const run = {id: 'run1', name: 'Suspicious logins', team_id: 'team1'} as PlaybookRun;
const agent = {id: 'bot1', username: 'ai', displayName: 'AI', dmChannelID: 'dm1'};

const renderItem = async () => {
    await act(async () => {
        render(
            <IntlProvider locale='en'>
                <AskAIReportMenuItem playbookRun={run}/>
            </IntlProvider>,
        );
    });
};

describe('AskAIReportMenuItem', () => {
    beforeEach(() => {
        jest.clearAllMocks();
        resetAIAgentsForTesting();
    });

    it('is hidden without an agent', async () => {
        jest.mocked(fetchAIAgents).mockRejectedValue(new Error('plugin not installed'));
        await renderItem();

        expect(screen.queryByTestId('ask-ai-report')).toBeNull();
    });

    it("drafts a request in the agent's DM and opens it", async () => {
        jest.mocked(fetchAIAgents).mockResolvedValue([agent]);
        jest.mocked(saveChannelDraft).mockResolvedValue({} as never);
        await renderItem();

        await act(async () => {
            fireEvent.click(screen.getByTestId('ask-ai-report'));
        });

        expect(saveChannelDraft).toHaveBeenCalledWith('me', 'dm1', expect.stringContaining('run ID run1'));
        expect(jest.mocked(saveChannelDraft).mock.calls[0][2]).toContain('http://mm.test/playbooks/runs/run1');
        expect(navigateToUrl).toHaveBeenCalledWith('/acme/messages/@ai');
        expect(Client4.createDirectChannel).not.toHaveBeenCalled();
    });

    it('opens the DM first when there is none yet', async () => {
        jest.mocked(fetchAIAgents).mockResolvedValue([{...agent, dmChannelID: ''}]);
        jest.mocked(Client4.createDirectChannel).mockResolvedValue({id: 'new-dm'} as never);
        await renderItem();

        await act(async () => {
            fireEvent.click(screen.getByTestId('ask-ai-report'));
        });

        expect(Client4.createDirectChannel).toHaveBeenCalledWith(['me', 'bot1']);
        expect(saveChannelDraft).toHaveBeenCalledWith('me', 'new-dm', expect.any(String));
    });

    it('copies the request when the draft cannot be saved', async () => {
        jest.mocked(fetchAIAgents).mockResolvedValue([agent]);
        jest.mocked(saveChannelDraft).mockRejectedValue(new Error('drafts off'));
        await renderItem();

        await act(async () => {
            fireEvent.click(screen.getByTestId('ask-ai-report'));
        });

        expect(copyToClipboard).toHaveBeenCalledWith(expect.stringContaining('run ID run1'));
        expect(mockAddToast).toHaveBeenCalled();
        expect(navigateToUrl).toHaveBeenCalledWith('/acme/messages/@ai');
    });
});
