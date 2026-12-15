// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import {useMemo} from 'react';
import {useIntl} from 'react-intl';

import {moveToNextPhase, setPhaseState, setRunPhase} from 'src/client';
import {useToaster} from 'src/components/backstage/toast_banner';
import {ToastStyle} from 'src/components/backstage/toast';

type PhaseActionResult = {error?: unknown} | undefined | null;

// The phase changes a person can make on a run. A change that fails says so in a toast: a conflict
// with someone else's change at the same moment, or any other refusal.
export const useRunPhaseActions = (playbookRunId: string) => {
    const {formatMessage} = useIntl();
    const {add: addToast} = useToaster();

    return useMemo(() => {
        const run = async (action: () => Promise<PhaseActionResult>) => {
            let error: unknown;
            try {
                error = (await action())?.error;
            } catch (thrown) {
                error = thrown ?? true;
            }
            if (!error) {
                return;
            }
            const conflict = (error as {status_code?: number})?.status_code === 409;
            addToast({
                content: conflict ? formatMessage({defaultMessage: 'The phases changed at the same time. Please try again.'}) : formatMessage({defaultMessage: 'Failed to change the phase. Please try again.'}),
                toastStyle: ToastStyle.Failure,
            });
        };

        return {
            setPhase: (checklistId: string) => run(() => setRunPhase(playbookRunId, checklistId)),
            moveToNext: (closeCurrent: boolean, expectedCurrentPhaseId: string) => run(() => moveToNextPhase(playbookRunId, closeCurrent, expectedCurrentPhaseId)),
            setPhaseState: (phaseId: string, state: 'done' | 'started') => run(() => setPhaseState(playbookRunId, phaseId, state)),
        };
    }, [playbookRunId, formatMessage, addToast]);
};
