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

let mockState: Record<string, unknown> = {};
const mockDispatch = jest.fn();
jest.mock('src/hooks/redux', () => ({
    useAppDispatch: () => mockDispatch,
    useAppSelector: (selector: (state: unknown) => unknown) => selector(mockState),
}));

jest.mock('react-redux', () => ({
    ...jest.requireActual('react-redux'),
    useStore: () => ({getState: () => mockState}),
}));

jest.mock('mattermost-redux/selectors/entities/preferences', () => ({
    get: (state: {preferredAgent?: string}) => state.preferredAgent ?? '',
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
        mockState = {};
    });

    const agentsPanel = {plugins: {components: {RightHandSidebarComponent: [
        {id: 'pb-rhs', pluginId: 'playbooks'},
        {id: 'ai-rhs', pluginId: 'mattermost-ai'},
    ]}}};

    it('opens the Agents chat panel with the draft when the panel is available', async () => {
        mockState = agentsPanel;
        jest.mocked(fetchAIAgents).mockResolvedValue([agent]);
        jest.mocked(saveChannelDraft).mockResolvedValue({} as never);
        await renderItem();

        await act(async () => {
            fireEvent.click(screen.getByTestId('ask-ai-report'));
        });

        expect(saveChannelDraft).toHaveBeenCalledWith('me', 'dm1', expect.stringContaining('run ID run1'));
        expect(mockDispatch).toHaveBeenCalledWith(expect.objectContaining({
            type: 'SET_GLOBAL_ITEM',
            data: expect.objectContaining({name: 'draft_dm1', value: expect.objectContaining({channelId: 'dm1', show: true})}),
        }));
        expect(mockDispatch).toHaveBeenCalledWith({type: 'UPDATE_RHS_STATE', state: 'plugin', pluggableId: 'ai-rhs'});
        expect(mockDispatch).toHaveBeenCalledWith({type: 'AI_RHS_SET_TAB', tab: 'new'});
        expect(navigateToUrl).not.toHaveBeenCalled();
    });

    it('keeps an unsent draft in the DM and copies the request instead', async () => {
        mockState = {...agentsPanel, storage: {storage: {draft_dm1: {value: {message: 'my half-written question'}}}}};
        jest.mocked(fetchAIAgents).mockResolvedValue([agent]);
        await renderItem();

        await act(async () => {
            fireEvent.click(screen.getByTestId('ask-ai-report'));
        });

        expect(saveChannelDraft).not.toHaveBeenCalled();
        expect(copyToClipboard).toHaveBeenCalledWith(expect.stringContaining('run ID run1'));
        expect(mockAddToast).toHaveBeenCalled();
        expect(mockDispatch).not.toHaveBeenCalledWith(expect.objectContaining({type: 'SET_GLOBAL_ITEM'}));
        expect(mockDispatch).toHaveBeenCalledWith({type: 'UPDATE_RHS_STATE', state: 'plugin', pluggableId: 'ai-rhs'});
    });

    it('treats a file still uploading as an unsent draft', async () => {
        mockState = {...agentsPanel, storage: {storage: {draft_dm1: {value: {message: '', fileInfos: [], uploadsInProgress: ['client-file-1']}}}}};
        jest.mocked(fetchAIAgents).mockResolvedValue([agent]);
        await renderItem();

        await act(async () => {
            fireEvent.click(screen.getByTestId('ask-ai-report'));
        });

        expect(saveChannelDraft).not.toHaveBeenCalled();
        expect(copyToClipboard).toHaveBeenCalled();
    });

    it("drafts to the user's selected agent, then the default one", async () => {
        const other = {id: 'bot2', username: 'other', displayName: 'Other', dmChannelID: 'dm2'};
        const fallback = {id: 'bot3', username: 'fallback', displayName: 'Fallback', dmChannelID: 'dm3', isDefault: true};
        jest.mocked(fetchAIAgents).mockResolvedValue([agent, other, fallback]);
        jest.mocked(saveChannelDraft).mockResolvedValue({} as never);

        mockState = {...agentsPanel, preferredAgent: 'bot2'};
        await renderItem();
        await act(async () => {
            fireEvent.click(screen.getByTestId('ask-ai-report'));
        });
        expect(saveChannelDraft).toHaveBeenLastCalledWith('me', 'dm2', expect.any(String));

        mockState = {...agentsPanel, preferredAgent: 'gone'};
        await renderItem();
        await act(async () => {
            fireEvent.click(screen.getAllByTestId('ask-ai-report')[1]);
        });
        expect(saveChannelDraft).toHaveBeenLastCalledWith('me', 'dm3', expect.any(String));
    });

    it('opens the DM without saving to the panel when the draft fails', async () => {
        mockState = agentsPanel;
        jest.mocked(fetchAIAgents).mockResolvedValue([agent]);
        jest.mocked(saveChannelDraft).mockRejectedValue(new Error('drafts off'));
        await renderItem();

        await act(async () => {
            fireEvent.click(screen.getByTestId('ask-ai-report'));
        });

        expect(mockDispatch).not.toHaveBeenCalled();
        expect(navigateToUrl).toHaveBeenCalledWith('/acme/messages/@ai');
    });

    it('is hidden without an agent', async () => {
        jest.mocked(fetchAIAgents).mockRejectedValue(new Error('plugin not installed'));
        await renderItem();

        expect(screen.queryByTestId('ask-ai-report')).toBeNull();
    });

    it("drafts a request in the agent's DM and opens the DM without the Agents panel", async () => {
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
