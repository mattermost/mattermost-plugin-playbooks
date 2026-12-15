// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import {act, renderHook} from '@testing-library/react';

import {ToastStyle} from 'src/components/backstage/toast';

import {useRunPhaseActions} from './phase_actions';

const mockSetRunPhase = jest.fn();
const mockMoveToNextPhase = jest.fn();
const mockSetPhaseState = jest.fn();
const mockAddToast = jest.fn();

jest.mock('react-intl', () => {
    const reactIntl = jest.requireActual('react-intl');
    const intl = reactIntl.createIntl({locale: 'en'});
    return {
        ...reactIntl,
        useIntl: () => intl,
    };
});

jest.mock('src/client', () => ({
    setRunPhase: (...args: any[]) => mockSetRunPhase(...args),
    moveToNextPhase: (...args: any[]) => mockMoveToNextPhase(...args),
    setPhaseState: (...args: any[]) => mockSetPhaseState(...args),
}));

jest.mock('src/components/backstage/toast_banner', () => {
    const toaster = {add: (...args: any[]) => mockAddToast(...args)};
    return {useToaster: () => toaster};
});

const conflict = {error: {status_code: 409, message: 'the run\'s phases changed at the same time, try again'}};
const badRequest = {error: {status_code: 400, message: 'cannot modify a finished run'}};

const conflictToast = {content: 'The phases changed at the same time. Please try again.', toastStyle: ToastStyle.Failure};
const failureToast = {content: 'Failed to change the phase. Please try again.', toastStyle: ToastStyle.Failure};

describe('useRunPhaseActions', () => {
    beforeEach(() => {
        jest.clearAllMocks();
        mockSetRunPhase.mockResolvedValue({});
        mockMoveToNextPhase.mockResolvedValue({});
        mockSetPhaseState.mockResolvedValue({});
    });

    const actions = () => renderHook(() => useRunPhaseActions('run-1')).result.current;

    it('calls each endpoint for the run and shows nothing when it succeeds', async () => {
        const {setPhase, moveToNext, setPhaseState} = actions();

        await act(async () => {
            await setPhase('c2');
            await moveToNext(false, 'p1');
            await setPhaseState('p1', 'done');
        });

        expect(mockSetRunPhase).toHaveBeenCalledWith('run-1', 'c2');
        expect(mockMoveToNextPhase).toHaveBeenCalledWith('run-1', false, 'p1');
        expect(mockSetPhaseState).toHaveBeenCalledWith('run-1', 'p1', 'done');
        expect(mockAddToast).not.toHaveBeenCalled();
    });

    it('says the phases changed at the same time when the server answers 409', async () => {
        mockSetRunPhase.mockResolvedValue(conflict);
        mockMoveToNextPhase.mockResolvedValue(conflict);
        mockSetPhaseState.mockResolvedValue(conflict);
        const {setPhase, moveToNext, setPhaseState} = actions();

        await act(async () => {
            await setPhase('c2');
            await moveToNext(true, 'p1');
            await setPhaseState('p1', 'started');
        });

        expect(mockAddToast.mock.calls).toEqual([[conflictToast], [conflictToast], [conflictToast]]);
    });

    it('says the change failed for any other refusal', async () => {
        mockSetRunPhase.mockResolvedValue(badRequest);
        mockMoveToNextPhase.mockResolvedValue(badRequest);
        mockSetPhaseState.mockResolvedValue({error: {status_code: 403}});
        const {setPhase, moveToNext, setPhaseState} = actions();

        await act(async () => {
            await setPhase('c2');
            await moveToNext(true, 'p1');
            await setPhaseState('p1', 'done');
        });

        expect(mockAddToast.mock.calls).toEqual([[failureToast], [failureToast], [failureToast]]);
    });

    it('says the change failed when the request itself fails', async () => {
        mockMoveToNextPhase.mockRejectedValue(new Error('network down'));
        const {moveToNext} = actions();

        await act(async () => {
            await moveToNext(true, 'p1');
        });

        expect(mockAddToast).toHaveBeenCalledWith(failureToast);
    });
});
