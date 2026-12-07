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
    default: ({target}: {target: React.ReactNode}) => <div>{target}</div>,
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
