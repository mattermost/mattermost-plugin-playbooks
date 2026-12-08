// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React from 'react';
import {act, render, renderHook} from '@testing-library/react';

import {fetchPlaybookRuns} from 'src/client';
import {PlaybookRun, RunStatus} from 'src/types/playbook_run';

import RHSWrapped, {useFilteredSortedRuns} from './rhs_main';
import {FilterType} from './rhs_run_list';

jest.mock('src/client', () => ({fetchPlaybookRuns: jest.fn()}));

let mockChannelID = 'channel_a';
jest.mock('mattermost-redux/selectors/entities/channels', () => ({getCurrentChannelId: () => mockChannelID}));
jest.mock('mattermost-redux/selectors/entities/teams', () => ({getCurrentTeam: () => ({id: 'team_1', name: 'team'})}));
jest.mock('src/hooks/redux', () => ({
    useAppDispatch: () => jest.fn(),
    useAppSelector: (selector: () => unknown) => selector(),
}));
jest.mock('src/hooks', () => ({usePlaybooksCrud: () => ({isLoading: false})}));
jest.mock('src/actions', () => ({setRHSOpen: jest.fn(() => ({type: 'noop'}))}));
jest.mock('src/browser_routing', () => ({navigateToChannel: jest.fn()}));
jest.mock('src/components/backstage/toast_banner', () => ({
    ToastProvider: ({children}: {children: React.ReactNode}) => <>{children}</>,
}));
jest.mock('src/components/assets/loading_spinner', () => () => null);
jest.mock('./rhs_home', () => () => <div data-testid='rhs-home'/>);
jest.mock('src/components/rhs/rhs_run_details', () => ({runID}: {runID: string}) => (
    <div data-testid='rhs-run-details'>{runID}</div>
));
jest.mock('./rhs_run_list', () => ({
    __esModule: true,
    FilterType: {InProgress: 'InProgress', Finished: 'Finished'},
    default: () => <div data-testid='rhs-run-list'/>,
}));

const mockFetch = fetchPlaybookRuns as jest.MockedFunction<typeof fetchPlaybookRuns>;

const run = (id: string, channelID: string) => ({
    id,
    name: id,
    participant_ids: [],
    owner_user_id: 'user',
    playbook_id: '',
    channel_id: channelID,
    team_id: 'team_1',
    current_status: RunStatus.InProgress,
    create_at: 1,
    update_at: 1,
}) as unknown as PlaybookRun;

const page = (items: PlaybookRun[], hasMore = false) => ({
    items,
    total_count: items.length,
    page_count: 1,
    has_more: hasMore,
});

const deferred = <T, >() => {
    let resolve: (value: T) => void = () => undefined;
    const promise = new Promise<T>((r) => {
        resolve = r;
    });
    return {promise, resolve};
};

const flush = () => act(async () => {
    await Promise.resolve();
});

describe('RHS auto-select', () => {
    beforeEach(() => {
        mockChannelID = 'channel_a';
        mockFetch.mockReset();
    });

    it('opens the single in-progress run after switching from an empty channel', async () => {
        const channelB = deferred<ReturnType<typeof page>>();
        mockFetch.mockImplementation(async (params) => {
            if (params.channel_id === 'channel_b' && params.statuses?.[0] === RunStatus.InProgress) {
                return channelB.promise as never;
            }
            return page([]) as never;
        });

        const {findByTestId, rerender, queryByTestId} = render(<RHSWrapped/>);
        await findByTestId('rhs-run-list');

        mockChannelID = 'channel_b';
        rerender(<RHSWrapped/>);
        await flush();

        await act(async () => {
            channelB.resolve(page([run('run_b', 'channel_b')]));
        });

        expect((await findByTestId('rhs-run-details')).textContent).toBe('run_b');
        expect(queryByTestId('rhs-run-list')).toBeNull();
    });

    it('shows the home view when no channel is selected', async () => {
        mockChannelID = '';

        const {findByTestId} = render(<RHSWrapped/>);

        expect(await findByTestId('rhs-home')).toBeTruthy();
        expect(mockFetch).not.toHaveBeenCalled();
    });
});

describe('useFilteredSortedRuns', () => {
    beforeEach(() => {
        mockFetch.mockReset();
    });

    it('ignores "show more" while a sort change replaces the first page', async () => {
        mockFetch.mockImplementation(async (params) => page([run(`run_${params.page}`, 'channel_a')], true) as never);

        const {result, rerender} = renderHook(
            ({sort}) => useFilteredSortedRuns('channel_a', {sort, direction: 'DESC', filter: FilterType.InProgress}),
            {initialProps: {sort: 'create_at'}},
        );
        await flush();
        await act(async () => {
            await result.current.getMoreInProgress();
        });
        expect(result.current.runsInProgress?.map((r) => r.id)).toEqual(['run_0', 'run_1']);

        const replacement = deferred<ReturnType<typeof page>>();
        mockFetch.mockImplementation(async (params) => {
            if (params.page === 0) {
                return replacement.promise as never;
            }
            return page([run(`run_${params.page}`, 'channel_a')], true) as never;
        });
        rerender({sort: 'name'});
        await flush();

        await act(async () => {
            await result.current.getMoreInProgress();
        });
        expect(mockFetch).not.toHaveBeenCalledWith(expect.objectContaining({page: 2}));

        await act(async () => {
            replacement.resolve(page([run('sorted_0', 'channel_a')], true));
        });
        await flush();
        expect(result.current.runsInProgress?.map((r) => r.id)).toEqual(['sorted_0']);
    });
});
