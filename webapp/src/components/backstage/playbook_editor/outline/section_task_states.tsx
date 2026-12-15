// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React from 'react';
import {useIntl} from 'react-intl';
import styled from 'styled-components';
import {Switch} from '@mattermost/compass-ui/components/switch';

import {ChecklistItemState, OPTIONAL_TASK_STATES, OptionalTaskState} from 'src/types/playbook';

interface Props {
    disabledStates: OptionalTaskState[];
    canEdit: boolean;
    onChange: (disabledStates: OptionalTaskState[]) => void;
}

const SectionTaskStates = ({disabledStates, canEdit, onChange}: Props) => {
    const {formatMessage} = useIntl();

    const labels: Record<OptionalTaskState, {title: string, description: string}> = {
        [ChecklistItemState.InProgress]: {
            title: formatMessage({defaultMessage: 'Start'}),
            description: formatMessage({defaultMessage: 'Tasks can be marked as started before they are done.'}),
        },
        [ChecklistItemState.Blocked]: {
            title: formatMessage({defaultMessage: 'Blocked'}),
            description: formatMessage({defaultMessage: 'Tasks can be marked as blocked, with a reason.'}),
        },
        [ChecklistItemState.Skip]: {
            title: formatMessage({defaultMessage: 'Skip'}),
            description: formatMessage({defaultMessage: 'Tasks and task lists can be skipped.'}),
        },
    };

    const toggle = (state: OptionalTaskState, enabled: boolean) => {
        const next = enabled ? disabledStates.filter((s) => s !== state) : [...disabledStates, state];
        onChange(OPTIONAL_TASK_STATES.filter((s) => next.includes(s)));
    };

    return (
        <Rows>
            {OPTIONAL_TASK_STATES.map((state) => (
                <Switch
                    key={state}
                    data-testid={`task-state-switch-${state}`}
                    checked={!disabledStates.includes(state)}
                    disabled={!canEdit}
                    secondaryLabel={labels[state].description}
                    onChange={(e) => toggle(state, e.target.checked)}
                >
                    {labels[state].title}
                </Switch>
            ))}
        </Rows>
    );
};

const Rows = styled.div`
    display: flex;
    flex-direction: column;
    gap: var(--spacing-m);
`;

export default SectionTaskStates;
