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

import {ChecklistItemState, OptionalTaskState} from 'src/types/playbook';

import TaskStatusMenu from './task_status_menu';

const renderMenu = (state: string, disabledStates: OptionalTaskState[] = [], readOnly = false) => {
    const onSelect = jest.fn();
    render(
        <IntlProvider locale='en'>
            <TaskStatusMenu
                state={state}
                disabledStates={disabledStates}
                readOnly={readOnly}
                onSelect={onSelect}
            />
        </IntlProvider>,
    );
    return {onSelect};
};

const trigger = () => screen.getByTestId('task-status-trigger') as HTMLButtonElement;
const optionLabels = () => screen.getAllByRole('menuitemradio').map((item) => item.textContent);

describe('TaskStatusMenu', () => {
    it('shows the current status', () => {
        renderMenu(ChecklistItemState.Blocked);

        expect(trigger().textContent).toContain('Blocked');
    });

    it('reads an unknown or empty state as to do', () => {
        renderMenu('');

        expect(trigger().textContent).toContain('To do');
    });

    it('offers every status and marks the current one', () => {
        renderMenu(ChecklistItemState.InProgress);
        fireEvent.click(trigger());

        expect(optionLabels()).toEqual(['To do', 'In progress', 'Blocked', 'Done', 'Skipped']);
        expect(screen.getByTestId('task-status-option-in_progress').getAttribute('aria-checked')).toBe('true');
    });

    it('leaves out statuses the playbook turned off, but keeps the current one', () => {
        renderMenu(ChecklistItemState.Skip, [ChecklistItemState.InProgress, ChecklistItemState.Skip]);
        fireEvent.click(trigger());

        expect(optionLabels()).toEqual(['To do', 'Done', 'Skipped']);
    });

    it('keeps in progress for a blocked task even when starting is turned off', () => {
        renderMenu(ChecklistItemState.Blocked, [ChecklistItemState.InProgress, ChecklistItemState.Blocked]);
        fireEvent.click(trigger());

        expect(optionLabels()).toEqual(['To do', 'In progress', 'Blocked', 'Done', 'Skipped']);
    });

    it('only offers blocked for tasks that are to do or in progress', () => {
        renderMenu(ChecklistItemState.Closed);
        fireEvent.click(trigger());

        expect(optionLabels()).toEqual(['To do', 'In progress', 'Done', 'Skipped']);
    });

    it('moves focus through the options with the arrow keys', async () => {
        renderMenu(ChecklistItemState.InProgress);
        fireEvent.click(trigger());
        await act(async () => {
            await new Promise((resolve) => requestAnimationFrame(resolve));
        });

        expect(document.activeElement).toBe(screen.getByTestId('task-status-option-in_progress'));
        fireEvent.keyDown(document, {key: 'ArrowDown'});
        expect(document.activeElement).toBe(screen.getByTestId('task-status-option-blocked'));
        fireEvent.keyDown(document, {key: 'Home'});
        expect(document.activeElement).toBe(screen.getByTestId('task-status-option-open'));
    });

    it('leaves arrow keys alone once focus is outside the menu', async () => {
        renderMenu(ChecklistItemState.InProgress);
        fireEvent.click(trigger());
        await act(async () => {
            await new Promise((resolve) => requestAnimationFrame(resolve));
        });

        trigger().focus();
        fireEvent.keyDown(document, {key: 'ArrowDown'});
        expect(document.activeElement).toBe(trigger());
    });

    it('selects a new status and closes', () => {
        const {onSelect} = renderMenu(ChecklistItemState.Open);
        fireEvent.click(trigger());
        const option = screen.getByTestId('task-status-option-closed');
        fireEvent.mouseDown(option);
        fireEvent.click(option);

        expect(onSelect).toHaveBeenCalledWith(ChecklistItemState.Closed);
        expect(screen.queryByTestId('task-status-menu')).toBeNull();
    });

    it('does nothing when the current status is picked again', () => {
        const {onSelect} = renderMenu(ChecklistItemState.Closed);
        fireEvent.click(trigger());
        fireEvent.click(screen.getByTestId('task-status-option-closed'));

        expect(onSelect).not.toHaveBeenCalled();
    });

    it('closes on Escape', () => {
        renderMenu(ChecklistItemState.Open);
        fireEvent.click(trigger());
        fireEvent.keyDown(document, {key: 'Escape'});

        expect(screen.queryByTestId('task-status-menu')).toBeNull();
    });

    it('cannot be opened when read-only', () => {
        renderMenu(ChecklistItemState.Open, [], true);

        expect(trigger().disabled).toBe(true);
    });
});
