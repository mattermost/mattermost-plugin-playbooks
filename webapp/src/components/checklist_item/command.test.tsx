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

import {clientRunChecklistItemSlashCommand} from 'src/client';
import {runCallsSlashCommand} from 'src/utils';

import Command from './command';

jest.mock('src/webapp_globals', () => {
    const {forwardRef} = jest.requireActual('react');
    return {
        Textbox: forwardRef(({inputComponent, createMessage, suggestionListStyle, characterLimit, openWhenEmpty, onKeyPress, ...rest}: any, ref: any) => ( // eslint-disable-line @typescript-eslint/no-unused-vars
            <input
                ref={ref}
                data-testid='command-textbox'
                {...rest}
            />
        )),
    };
});

jest.mock('src/hooks/redux', () => ({
    useAppDispatch: () => jest.fn(),
}));

jest.mock('src/hooks', () => ({
    useRun: () => [{channel_id: 'channel-1', team_id: 'team-1'}],
    useTimeout: () => undefined,
}));

jest.mock('src/client', () => ({
    clientRunChecklistItemSlashCommand: jest.fn(),
}));

jest.mock('src/utils', () => ({
    ...jest.requireActual('src/utils'),
    runCallsSlashCommand: jest.fn(),
}));

jest.mock('src/components/dropdown', () => ({
    __esModule: true,
    default: ({target, children, isOpen}: {target: React.ReactNode; children: React.ReactNode; isOpen: boolean}) => (
        <div>
            {target}
            {isOpen ? children : null}
        </div>
    ),
}));

jest.mock('src/components/widgets/text_with_tooltip_when_ellipsis', () => ({
    __esModule: true,
    default: ({text}: {text: string}) => <span>{text}</span>,
}));

jest.mock('src/components/assets/loading_spinner', () => ({
    __esModule: true,
    default: () => null,
}));

const runCommand = clientRunChecklistItemSlashCommand as jest.Mock;
const runCalls = runCallsSlashCommand as jest.Mock;

const renderCommand = (command: string) => render(
    <IntlProvider locale='en'>
        <Command
            playbookRunId='run-1'
            checklistNum={0}
            itemNum={0}
            disabled={false}
            command_last_run={0}
            command={command}
            isEditing={false}
            onChangeCommand={jest.fn()}
        />
    </IntlProvider>,
);

describe('Command run button', () => {
    beforeEach(() => {
        runCommand.mockReset();
        runCalls.mockReset();
    });

    it('starts a call only after the server returns the resolved command', async () => {
        let resolveRun: (result: {trigger_id: string; command: string}) => void = () => undefined;
        runCommand.mockReturnValue(new Promise((resolve) => {
            resolveRun = resolve;
        }));
        renderCommand('/call start');

        fireEvent.click(screen.getByTestId('run'));

        expect(runCalls).not.toHaveBeenCalled();

        await act(async () => {
            resolveRun({trigger_id: 'trigger-1', command: '/call start resolved'});
        });

        expect(runCalls).toHaveBeenCalledTimes(1);
        expect(runCalls).toHaveBeenCalledWith('/call start resolved', 'channel-1', 'team-1');
    });

    it('does not start a call when the server returns null', async () => {
        runCommand.mockResolvedValue(null);
        renderCommand('/call start');

        fireEvent.click(screen.getByTestId('run'));

        await act(async () => {
            await Promise.resolve();
        });

        expect(runCalls).not.toHaveBeenCalled();
    });

    it('does not start a call for a command that is not Calls', async () => {
        runCommand.mockResolvedValue({trigger_id: '', command: '/echo hello'});
        renderCommand('/echo hello');

        fireEvent.click(screen.getByTestId('run'));

        await act(async () => {
            await Promise.resolve();
        });

        expect(runCalls).not.toHaveBeenCalled();
    });
});

describe('Command editor', () => {
    const renderEditor = (command: string, onChangeCommand: (command: string) => void) => {
        return render(
            <IntlProvider locale='en'>
                <Command
                    playbookRunId='run-1'
                    checklistNum={0}
                    itemNum={0}
                    disabled={false}
                    command_last_run={0}
                    command={command}
                    isEditing={true}
                    onChangeCommand={onChangeCommand}
                />
            </IntlProvider>,
        );
    };

    it('saves the renamed command after the popover was closed', () => {
        const onChangeCommand = jest.fn();
        const view = renderEditor('/echo {Zone}', onChangeCommand);
        view.rerender(
            <IntlProvider locale='en'>
                <Command
                    playbookRunId='run-1'
                    checklistNum={0}
                    itemNum={0}
                    disabled={false}
                    command_last_run={0}
                    command='/echo {Region}'
                    isEditing={true}
                    onChangeCommand={onChangeCommand}
                />
            </IntlProvider>,
        );

        fireEvent.click(screen.getByText('/echo {Region}'));
        expect((screen.getByTestId('command-textbox') as HTMLInputElement).value).toBe('/echo {Region}');
        fireEvent.click(screen.getByTestId('checklist-item-save-button'));

        expect(onChangeCommand).toHaveBeenCalledWith('/echo {Region}');
    });

    it('keeps a pending edit when the command prop changes', () => {
        const onChangeCommand = jest.fn();
        const view = renderEditor('/echo {Zone}', onChangeCommand);
        fireEvent.click(screen.getByText('/echo {Zone}'));
        fireEvent.change(screen.getByTestId('command-textbox'), {target: {value: '/echo {Zone} now'}});

        view.rerender(
            <IntlProvider locale='en'>
                <Command
                    playbookRunId='run-1'
                    checklistNum={0}
                    itemNum={0}
                    disabled={false}
                    command_last_run={0}
                    command='/echo {Region}'
                    isEditing={true}
                    onChangeCommand={onChangeCommand}
                />
            </IntlProvider>,
        );

        expect((screen.getByTestId('command-textbox') as HTMLInputElement).value).toBe('/echo {Zone} now');
        fireEvent.click(screen.getByTestId('checklist-item-save-button'));
        expect(onChangeCommand).toHaveBeenCalledWith('/echo {Zone} now');
    });

    it('disables save while a variable is in the command name', () => {
        const onChangeCommand = jest.fn();
        renderEditor('/echo hi', onChangeCommand);
        fireEvent.click(screen.getByText('/echo hi'));
        fireEvent.change(screen.getByTestId('command-textbox'), {
            target: {value: '/{SEQ} hello', selectionStart: '/{SEQ} hello'.length},
        });

        expect(screen.getByTestId('command-input-trigger-hint').textContent).toContain('{SEQ}');
        const save = screen.getByTestId('checklist-item-save-button') as HTMLButtonElement;
        expect(save.disabled).toBe(true);
        fireEvent.click(save);
        expect(onChangeCommand).not.toHaveBeenCalled();
    });
});
