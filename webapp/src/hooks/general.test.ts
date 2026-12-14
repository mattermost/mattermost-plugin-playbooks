// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import {act, renderHook} from '@testing-library/react';
import {getProfilesByIds, getProfilesInTeam, searchProfiles} from 'mattermost-redux/actions/users';

import {PROFILE_CHUNK_SIZE} from 'src/constants';
import * as reduxHooks from 'src/hooks/redux';

import {
    clearLocks,
    useEnsureProfile,
    useEnsureProfiles,
    useProfilesInTeam,
    useProxyState,
    useSearchProfilesForRun,
    useThing,
} from './general';

jest.mock('mattermost-redux/actions/users', () => ({
    getProfilesByIds: jest.fn(),
    getProfilesInTeam: jest.fn(),
    getProfilesInChannel: jest.fn(),
    searchProfiles: jest.fn(),
}));

describe('useEnsureProfile', () => {
    it('dispatches at most once for the same data', async () => {
        const useSelectorSpy = jest.spyOn(reduxHooks, 'useAppSelector');
        const mockSelectFn = jest.fn();
        useSelectorSpy.mockReturnValue(mockSelectFn);

        const useDispatchSpy = jest.spyOn(reduxHooks, 'useAppDispatch');
        const mockDispatchFn = jest.fn();
        useDispatchSpy.mockReturnValue(mockDispatchFn);

        const userId = 'user1';
        const {rerender} = renderHook(() => {
            useEnsureProfile(userId);
        });
        expect(mockDispatchFn).toHaveBeenCalledTimes(1);

        rerender();
        expect(mockDispatchFn).toHaveBeenCalledTimes(1);

        jest.clearAllMocks();
    });

    it('dispatches at most once for changed data', async () => {
        const useSelectorSpy = jest.spyOn(reduxHooks, 'useAppSelector');
        const mockSelectFn = jest.fn();
        useSelectorSpy.mockReturnValue(mockSelectFn);

        const useDispatchSpy = jest.spyOn(reduxHooks, 'useAppDispatch');
        const mockDispatchFn = jest.fn();
        useDispatchSpy.mockReturnValue(mockDispatchFn);

        let userId = 'user1';
        const {rerender} = renderHook(() => {
            useEnsureProfile(userId);
        });
        expect(mockDispatchFn).toHaveBeenCalledTimes(1);

        userId = 'user2';
        rerender();
        expect(mockDispatchFn).toHaveBeenCalledTimes(2);

        rerender();
        expect(mockDispatchFn).toHaveBeenCalledTimes(2);

        jest.clearAllMocks();
    });

    it('dispatches only for unknown users', async () => {
        const useSelectorSpy = jest.spyOn(reduxHooks, 'useAppSelector');
        const mockSelectFn = jest.fn((userId) => {
            if (userId === 'unknown') {
                return undefined;
            }

            return {id: userId};
        });
        useSelectorSpy.mockReturnValue(mockSelectFn);

        const useDispatchSpy = jest.spyOn(reduxHooks, 'useAppDispatch');
        const mockDispatchFn = jest.fn();
        useDispatchSpy.mockReturnValue(mockDispatchFn);

        const userId = 'unknown';
        renderHook(() => {
            useEnsureProfile(userId);
        });
        expect(mockDispatchFn).toHaveBeenCalledTimes(1);
        expect(getProfilesByIds).toHaveBeenCalledWith(['unknown']);

        jest.clearAllMocks();
    });

    it('dispatches only once for unknown users', async () => {
        const useSelectorSpy = jest.spyOn(reduxHooks, 'useAppSelector');
        const mockSelectFn = jest.fn((userId) => {
            if (userId === 'unknown') {
                return undefined;
            }

            return {id: userId};
        });
        useSelectorSpy.mockReturnValue(mockSelectFn);

        const useDispatchSpy = jest.spyOn(reduxHooks, 'useAppDispatch');
        const mockDispatchFn = jest.fn();
        useDispatchSpy.mockReturnValue(mockDispatchFn);

        const userId = 'unknown';
        const {rerender} = renderHook(() => {
            useEnsureProfile(userId);
        });
        expect(mockDispatchFn).toHaveBeenCalledTimes(1);
        expect(getProfilesByIds).toHaveBeenCalledTimes(1);
        expect(getProfilesByIds).toHaveBeenCalledWith(['unknown']);

        rerender();

        expect(mockDispatchFn).toHaveBeenCalledTimes(1);
        expect(getProfilesByIds).toHaveBeenCalledTimes(1);

        jest.clearAllMocks();
    });
});

describe('useEnsureProfiles', () => {
    it('dispatches at most once for the same data', async () => {
        const useSelectorSpy = jest.spyOn(reduxHooks, 'useAppSelector');
        const mockSelectFn = jest.fn();
        useSelectorSpy.mockReturnValue(mockSelectFn);

        const useDispatchSpy = jest.spyOn(reduxHooks, 'useAppDispatch');
        const mockDispatchFn = jest.fn();
        useDispatchSpy.mockReturnValue(mockDispatchFn);

        const userIds = ['user1', 'user2'];
        const {rerender} = renderHook(() => {
            useEnsureProfiles(userIds);
        });
        expect(mockDispatchFn).toHaveBeenCalledTimes(1);

        rerender();
        expect(mockDispatchFn).toHaveBeenCalledTimes(1);

        jest.clearAllMocks();
    });

    it('dispatches at most once for changed data', async () => {
        const useSelectorSpy = jest.spyOn(reduxHooks, 'useAppSelector');
        const mockSelectFn = jest.fn();
        useSelectorSpy.mockReturnValue(mockSelectFn);

        const useDispatchSpy = jest.spyOn(reduxHooks, 'useAppDispatch');
        const mockDispatchFn = jest.fn();
        useDispatchSpy.mockReturnValue(mockDispatchFn);

        let userIds = ['user1', 'user2'];
        const {rerender} = renderHook(() => {
            useEnsureProfiles(userIds);
        });
        expect(mockDispatchFn).toHaveBeenCalledTimes(1);

        userIds = ['user1', 'user2', 'user3'];
        rerender();
        expect(mockDispatchFn).toHaveBeenCalledTimes(2);

        rerender();
        expect(mockDispatchFn).toHaveBeenCalledTimes(2);

        jest.clearAllMocks();
    });

    it('dispatches only for unknown users', async () => {
        const useSelectorSpy = jest.spyOn(reduxHooks, 'useAppSelector');
        const mockSelectFn = jest.fn((userId) => {
            if (userId === 'unknown') {
                return undefined;
            }

            return {id: userId};
        });
        useSelectorSpy.mockReturnValue(mockSelectFn);

        const useDispatchSpy = jest.spyOn(reduxHooks, 'useAppDispatch');
        const mockDispatchFn = jest.fn();
        useDispatchSpy.mockReturnValue(mockDispatchFn);

        const userIds = ['user1', 'user2', 'unknown'];
        renderHook(() => {
            useEnsureProfiles(userIds);
        });
        expect(mockDispatchFn).toHaveBeenCalledTimes(1);
        expect(getProfilesByIds).toHaveBeenCalledWith(['unknown']);

        jest.clearAllMocks();
    });

    it('dispatches only once for unknown users', async () => {
        const useSelectorSpy = jest.spyOn(reduxHooks, 'useAppSelector');
        const mockSelectFn = jest.fn((userId) => {
            if (userId === 'unknown') {
                return undefined;
            }

            return {id: userId};
        });
        useSelectorSpy.mockReturnValue(mockSelectFn);

        const useDispatchSpy = jest.spyOn(reduxHooks, 'useAppDispatch');
        const mockDispatchFn = jest.fn();
        useDispatchSpy.mockReturnValue(mockDispatchFn);

        const userIds = ['user1', 'user2', 'unknown'];
        const {rerender} = renderHook(() => {
            useEnsureProfiles(userIds);
        });
        expect(mockDispatchFn).toHaveBeenCalledTimes(1);
        expect(getProfilesByIds).toHaveBeenCalledTimes(1);
        expect(getProfilesByIds).toHaveBeenCalledWith(['unknown']);

        rerender();

        expect(mockDispatchFn).toHaveBeenCalledTimes(1);
        expect(getProfilesByIds).toHaveBeenCalledTimes(1);

        jest.clearAllMocks();
    });
});

describe('useProfilesInTeam', () => {
    it('dispatches if no team members have been loaded', async () => {
        const useSelectorSpy = jest.spyOn(reduxHooks, 'useAppSelector');
        const profilesInCurrentTeam = [] as string[];
        const currentTeamId = 'team_id';

        let calls = 0;

        useSelectorSpy.mockImplementation(() => {
            // useProfilesInTeam calls getCurrentTeamId first, then selectProfilesInTeam.
            if (calls++ % 2 === 0) {
                return currentTeamId;
            }
            return profilesInCurrentTeam;
        });

        const useDispatchSpy = jest.spyOn(reduxHooks, 'useAppDispatch');
        const mockDispatchFn = jest.fn();
        useDispatchSpy.mockReturnValue(mockDispatchFn);

        const {rerender} = renderHook(() => {
            useProfilesInTeam();
        });
        expect(mockDispatchFn).toHaveBeenCalledTimes(1);
        expect(getProfilesInTeam).toHaveBeenCalledWith('team_id', 0, PROFILE_CHUNK_SIZE);

        rerender();
        expect(mockDispatchFn).toHaveBeenCalledTimes(1);

        jest.clearAllMocks();
        clearLocks();
    });

    it('dispatches if the current team changes', async () => {
        const useSelectorSpy = jest.spyOn(reduxHooks, 'useAppSelector');
        const profilesInCurrentTeam = [] as string[];
        let currentTeamId = 'team_id';

        let calls = 0;
        useSelectorSpy.mockImplementation(() => {
            // useProfilesInTeam calls getCurrentTeamId first, then selectProfilesInTeam.
            if (calls++ % 2 === 0) {
                return currentTeamId;
            }
            return profilesInCurrentTeam;
        });

        const useDispatchSpy = jest.spyOn(reduxHooks, 'useAppDispatch');
        const mockDispatchFn = jest.fn();
        useDispatchSpy.mockReturnValue(mockDispatchFn);

        const {rerender} = renderHook(() => {
            useProfilesInTeam();
        });
        expect(mockDispatchFn).toHaveBeenCalledTimes(1);
        expect(getProfilesInTeam).toHaveBeenCalledWith('team_id', 0, PROFILE_CHUNK_SIZE);

        rerender();
        expect(mockDispatchFn).toHaveBeenCalledTimes(1);

        currentTeamId = 'new_team_id';
        rerender();
        expect(mockDispatchFn).toHaveBeenCalledTimes(2);
        expect(getProfilesInTeam).toHaveBeenCalledWith('new_team_id', 0, PROFILE_CHUNK_SIZE);

        jest.clearAllMocks();
        clearLocks();
    });

    it('does not dispatch after loading team members', async () => {
        const useSelectorSpy = jest.spyOn(reduxHooks, 'useAppSelector');
        let profilesInCurrentTeam = [] as string[];
        const currentTeamId = 'team_id';

        let calls = 0;
        useSelectorSpy.mockImplementation(() => {
            // useProfilesInTeam calls getCurrentTeamId first, then selectProfilesInTeam.
            if (calls++ % 2 === 0) {
                return currentTeamId;
            }
            return profilesInCurrentTeam;
        });

        const useDispatchSpy = jest.spyOn(reduxHooks, 'useAppDispatch');
        const mockDispatchFn = jest.fn();
        useDispatchSpy.mockReturnValue(mockDispatchFn);

        const {rerender} = renderHook(() => {
            useProfilesInTeam();
        });
        expect(mockDispatchFn).toHaveBeenCalledTimes(1);
        expect(getProfilesInTeam).toHaveBeenCalledWith('team_id', 0, PROFILE_CHUNK_SIZE);

        profilesInCurrentTeam = ['user_1', 'user_2'];
        rerender();
        expect(mockDispatchFn).toHaveBeenCalledTimes(1);

        jest.clearAllMocks();
        clearLocks();
    });

    it('does not dispatch if team members are already loaded', async () => {
        const useSelectorSpy = jest.spyOn(reduxHooks, 'useAppSelector');
        const profilesInCurrentTeam = ['user_1', 'user_2'];
        const currentTeamId = 'team_id';

        let calls = 0;
        useSelectorSpy.mockImplementation(() => {
            // useProfilesInTeam calls getCurrentTeamId first, then selectProfilesInTeam.
            if (calls++ % 2 === 0) {
                return currentTeamId;
            }
            return profilesInCurrentTeam;
        });

        const useDispatchSpy = jest.spyOn(reduxHooks, 'useAppDispatch');
        const mockDispatchFn = jest.fn();
        useDispatchSpy.mockReturnValue(mockDispatchFn);

        const {rerender} = renderHook(() => {
            useProfilesInTeam();
        });
        expect(mockDispatchFn).toHaveBeenCalledTimes(0);

        rerender();
        expect(mockDispatchFn).toHaveBeenCalledTimes(0);

        jest.clearAllMocks();
        clearLocks();
    });

    it('does not dispatch if already fetching', async () => {
        const useSelectorSpy = jest.spyOn(reduxHooks, 'useAppSelector');
        const profilesInCurrentTeam = [] as string[];
        let currentTeamId = 'team_id';

        let calls = 0;
        useSelectorSpy.mockImplementation(() => {
            // useProfilesInTeam calls getCurrentTeamId first, then selectProfilesInTeam.
            if (calls++ % 2 === 0) {
                return currentTeamId;
            }
            return profilesInCurrentTeam;
        });

        const useDispatchSpy = jest.spyOn(reduxHooks, 'useAppDispatch');
        const mockDispatchFn = jest.fn();
        useDispatchSpy.mockReturnValue(mockDispatchFn);

        const {rerender: rerender1} = renderHook(() => {
            useProfilesInTeam();
        });
        const {rerender: rerender2} = renderHook(() => {
            useProfilesInTeam();
        });
        expect(mockDispatchFn).toHaveBeenCalledTimes(1);
        expect(getProfilesInTeam).toHaveBeenCalledWith('team_id', 0, PROFILE_CHUNK_SIZE);

        rerender1();
        rerender2();
        expect(mockDispatchFn).toHaveBeenCalledTimes(1);

        currentTeamId = 'new_team_id';
        rerender1();
        rerender2();
        expect(mockDispatchFn).toHaveBeenCalledTimes(2);
        expect(getProfilesInTeam).toHaveBeenCalledWith('new_team_id', 0, PROFILE_CHUNK_SIZE);

        jest.clearAllMocks();
        clearLocks();
    });
});

describe('useSearchProfilesForRun', () => {
    const foundUsers = [{id: 'user_far_down_the_list'}];

    afterEach(() => {
        jest.restoreAllMocks();
        jest.clearAllMocks();
    });

    it.each([
        {name: 'team run searches the run team', teamId: 'run_team', channelId: 'run_channel', expectedOptions: {team_id: 'run_team'}},
        {name: 'DM/GM run searches the channel members', teamId: '', channelId: 'dm_channel', expectedOptions: {in_channel_id: 'dm_channel'}},
        {name: 'no run context searches the current team', teamId: undefined, channelId: undefined, expectedOptions: {team_id: 'current_team'}},
    ])('$name', async ({teamId, channelId, expectedOptions}) => {
        jest.spyOn(reduxHooks, 'useAppSelector').mockReturnValue('current_team');
        jest.spyOn(reduxHooks, 'useAppDispatch').mockReturnValue(jest.fn(async () => ({data: foundUsers})) as any);

        const {result} = renderHook(() => useSearchProfilesForRun(teamId, channelId));

        await expect(result.current('far')).resolves.toEqual(foundUsers);
        expect(searchProfiles).toHaveBeenCalledWith('far', expectedOptions);
    });

    it('returns no users when the search fails', async () => {
        jest.spyOn(reduxHooks, 'useAppSelector').mockReturnValue('current_team');
        jest.spyOn(reduxHooks, 'useAppDispatch').mockReturnValue(jest.fn(async () => ({error: new Error('boom')})) as any);

        const {result} = renderHook(() => useSearchProfilesForRun('run_team'));

        await expect(result.current('far')).resolves.toEqual([]);
    });
});

describe('useThing', () => {
    it('ignores the response of a request that a newer one replaced', async () => {
        jest.spyOn(reduxHooks, 'useAppSelector').mockReturnValue(null);
        const resolvers: Array<(value: string) => void> = [];
        const fetchFunc = jest.fn(() => new Promise<string>((resolve) => resolvers.push(resolve)));

        const {result, rerender} = renderHook(({version}) => useThing('run1', fetchFunc, undefined, [version]), {initialProps: {version: 1}});
        rerender({version: 2});
        expect(fetchFunc).toHaveBeenCalledTimes(2);

        await act(async () => {
            resolvers[1]('newer');
        });
        await act(async () => {
            resolvers[0]('older');
        });

        expect(result.current[0]).toBe('newer');
        jest.restoreAllMocks();
    });
});

describe('useProxyState', () => {
    afterEach(() => {
        jest.useRealTimers();
    });

    it('updates the local value without saving and still accepts the next prop', () => {
        jest.useFakeTimers();
        const onChange = jest.fn();
        const {result, rerender} = renderHook(
            ({prop}) => useProxyState(prop, onChange, 0),
            {initialProps: {prop: {command: '{Zone}'}}},
        );

        act(() => {
            result.current[2]({command: '{Severity}'});
        });

        expect(result.current[0]).toEqual({command: '{Severity}'});
        act(() => {
            jest.runOnlyPendingTimers();
        });
        expect(onChange).not.toHaveBeenCalled();

        rerender({prop: {command: '{FromServer}'}});
        expect(result.current[0]).toEqual({command: '{FromServer}'});
    });

    it('rewrites a pending draft without letting the queued save keep the old value', () => {
        jest.useFakeTimers();
        const onChange = jest.fn();
        const {result, rerender} = renderHook(
            ({prop}) => useProxyState(prop, onChange, 0),
            {initialProps: {prop: {command: '{Zone}', title: 'old'}}},
        );

        act(() => {
            result.current[1]({command: '{Zone}', title: 'draft'});
        });
        act(() => {
            result.current[2]((current: {command: string; title: string}) => ({...current, command: '{Severity}'}));
        });

        expect(result.current[0]).toEqual({command: '{Severity}', title: 'draft'});
        rerender({prop: {command: '{Severity}', title: 'server'}});
        expect(result.current[0]).toEqual({command: '{Severity}', title: 'draft'});

        act(() => {
            jest.runOnlyPendingTimers();
        });
        expect(onChange).toHaveBeenCalledTimes(1);
        expect(onChange).toHaveBeenCalledWith({command: '{Severity}', title: 'draft'});
    });
});
