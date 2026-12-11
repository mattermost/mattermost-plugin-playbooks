// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React from 'react';
import {IntlProvider} from 'react-intl';
import {fireEvent, render, screen} from '@testing-library/react';

import {ChecklistItemState, OptionalTaskState} from 'src/types/playbook';

import SectionTaskStates from './section_task_states';

const renderSection = (disabledStates: OptionalTaskState[], canEdit = true) => {
    const onChange = jest.fn();
    render(
        <IntlProvider locale='en'>
            <SectionTaskStates
                disabledStates={disabledStates}
                canEdit={canEdit}
                onChange={onChange}
            />
        </IntlProvider>,
    );
    return {onChange};
};

const switchFor = (state: OptionalTaskState) => screen.getByTestId(`task-state-switch-${state}`) as HTMLInputElement;

describe('SectionTaskStates', () => {
    it('shows each optional state as on unless it is turned off', () => {
        renderSection([ChecklistItemState.Blocked]);

        expect(switchFor(ChecklistItemState.InProgress).checked).toBe(true);
        expect(switchFor(ChecklistItemState.Blocked).checked).toBe(false);
        expect(switchFor(ChecklistItemState.Skip).checked).toBe(true);
    });

    it('turns a state off, keeping the list in a stable order', () => {
        const {onChange} = renderSection([ChecklistItemState.Skip]);

        fireEvent.click(switchFor(ChecklistItemState.InProgress));

        expect(onChange).toHaveBeenCalledWith([ChecklistItemState.InProgress, ChecklistItemState.Skip]);
    });

    it('turns a state back on', () => {
        const {onChange} = renderSection([ChecklistItemState.Blocked]);

        fireEvent.click(switchFor(ChecklistItemState.Blocked));

        expect(onChange).toHaveBeenCalledWith([]);
    });

    it('is read-only for users who cannot edit the playbook', () => {
        renderSection([], false);

        expect(switchFor(ChecklistItemState.Skip).disabled).toBe(true);
    });
});
