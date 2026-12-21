// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React from 'react';
import {act, render, screen} from '@testing-library/react';
import {IntlProvider} from 'react-intl';

import {clientFetchPlaybooks, fetchPlaybookRuns} from 'src/client';

import PlaybooksSidebar from './playbooks_sidebar';
import {SidebarGroup} from './sidebar';

let mockTeamID = 'team_a';
jest.mock('src/hooks/redux', () => ({useAppSelector: () => mockTeamID}));
jest.mock('src/hooks', () => ({
    ReservedCategory: {Favorite: 'Favorite', Runs: 'Runs', Playbooks: 'Playbooks'},
    useReservedCategoryTitleMapper: () => (name: string) => name,
}));
jest.mock('src/client', () => ({
    fetchPlaybookRuns: jest.fn(),
    clientFetchPlaybooks: jest.fn(),
}));
jest.mock('src/components/backstage/lhs_navigation', () => ({subscribeLHSRefresh: () => () => undefined}));
jest.mock('src/components/backstage/lhs_playbook_dot_menu', () => ({LHSPlaybookDotMenu: () => null}));
jest.mock('src/components/backstage/lhs_run_dot_menu', () => ({LHSRunDotMenu: () => null}));
jest.mock('src/performance_telemetry', () => ({mark: jest.fn(), Mark: {}}));
jest.mock('./create_playbook_dropdown', () => () => null);
jest.mock('./sidebar', () => ({
    __esModule: true,
    default: ({groups}: {groups: SidebarGroup[]}) => (
        <ul>
            {groups.flatMap((group) => group.items).map((item) => (
                <li key={item.id}>{item.display_name}</li>
            ))}
        </ul>
    ),
}));

const mockRuns = fetchPlaybookRuns as jest.MockedFunction<typeof fetchPlaybookRuns>;
const mockPlaybooks = clientFetchPlaybooks as jest.MockedFunction<typeof clientFetchPlaybooks>;

const playbooksFor = (title: string) => ({
    items: [{id: `${title}_id`, title, public: true, team_id: mockTeamID}],
    total_count: 1,
    page_count: 1,
    has_more: false,
});

const renderSidebar = () => render(
    <IntlProvider locale='en'>
        <PlaybooksSidebar/>
    </IntlProvider>,
);

describe('PlaybooksSidebar', () => {
    it('does not show the previous team while the new team loads', async () => {
        mockRuns.mockResolvedValue({items: [], total_count: 0, page_count: 0, has_more: false} as never);
        mockPlaybooks.mockResolvedValueOnce(playbooksFor('Team A playbook') as never);

        const {rerender} = renderSidebar();
        expect(await screen.findByText('Team A playbook')).toBeTruthy();

        let resolveTeamB: (value: unknown) => void = () => undefined;
        mockPlaybooks.mockReturnValueOnce(new Promise((resolve) => {
            resolveTeamB = resolve;
        }) as never);
        mockTeamID = 'team_b';
        rerender(
            <IntlProvider locale='en'>
                <PlaybooksSidebar/>
            </IntlProvider>,
        );

        expect(screen.queryByText('Team A playbook')).toBeNull();

        await act(async () => {
            resolveTeamB(playbooksFor('Team B playbook'));
        });
        expect(await screen.findByText('Team B playbook')).toBeTruthy();
    });
});
