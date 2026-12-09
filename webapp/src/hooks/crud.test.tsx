// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import {act, renderHook, waitFor} from '@testing-library/react';

import {subscribeLHSRefresh} from 'src/components/backstage/lhs_navigation';

import {useEditPlaybook} from './crud';

const mockClientFetchPlaybook = jest.fn();
const mockSavePlaybook = jest.fn();
jest.mock('src/client', () => ({
    ...jest.requireActual('src/client'),
    clientFetchPlaybook: (...args: unknown[]) => mockClientFetchPlaybook(...args),
    savePlaybook: (...args: unknown[]) => mockSavePlaybook(...args),
}));

describe('useEditPlaybook', () => {
    const playbook = {id: 'playbook-1', title: 'Playbook', public: true, invited_user_ids: []};

    beforeEach(() => {
        mockClientFetchPlaybook.mockResolvedValue(playbook);
        mockSavePlaybook.mockResolvedValue({id: playbook.id});
    });

    it('refreshes the LHS after a successful public change', async () => {
        const lhsListener = jest.fn();
        const unsubscribe = subscribeLHSRefresh(lhsListener);
        const callback = jest.fn();

        const {result} = renderHook(() => useEditPlaybook(playbook.id, callback));
        await waitFor(() => expect(result.current[0]).toBeTruthy());

        await act(async () => {
            result.current[1]({public: false});
        });

        await waitFor(() => expect(callback).toHaveBeenCalledTimes(1));
        expect(mockSavePlaybook).toHaveBeenCalledWith(expect.objectContaining({public: false}));
        expect(lhsListener).toHaveBeenCalledTimes(1);

        unsubscribe();
    });

    it('does not refresh the LHS when title and visibility are unchanged', async () => {
        const lhsListener = jest.fn();
        const unsubscribe = subscribeLHSRefresh(lhsListener);
        const callback = jest.fn();

        const {result} = renderHook(() => useEditPlaybook(playbook.id, callback));
        await waitFor(() => expect(result.current[0]).toBeTruthy());

        await act(async () => {
            result.current[1]({...playbook, invited_user_ids: ['user-2']} as never);
        });

        await waitFor(() => expect(callback).toHaveBeenCalledTimes(1));
        expect(lhsListener).not.toHaveBeenCalled();

        unsubscribe();
    });
});
