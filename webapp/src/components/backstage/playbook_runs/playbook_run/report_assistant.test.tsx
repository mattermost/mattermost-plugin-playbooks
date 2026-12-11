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

import {askReportAssistant, fetchReportTemplates} from 'src/client';
import {PlaybookRun} from 'src/types/playbook_run';

import ReportAssistant from './report_assistant';

const mockExport = jest.fn();
let mockReportsEnabled = true;

jest.mock('src/client', () => ({
    askReportAssistant: jest.fn(),
    fetchReportTemplates: jest.fn(),
    reportSectionsFromParams: (params: string[]) => ({timing: params.includes('timing'), integrity: params.includes('integrity')}),
}));

jest.mock('src/components/export_options_modal', () => ({
    useReportExport: () => mockExport,
}));

jest.mock('src/components/formatted_markdown', () => ({value}: {value: string}) => <span>{value}</span>);

jest.mock('src/hooks/redux', () => ({
    useAppSelector: () => mockReportsEnabled,
}));

jest.mock('src/selectors', () => ({
    selectReportsEnabled: jest.fn(),
}));

const run = {id: 'run1'} as PlaybookRun;

const renderAssistant = () => render(
    <IntlProvider locale='en'>
        <ReportAssistant playbookRun={run}/>
    </IntlProvider>,
);

const input = () => screen.getByLabelText('Message the report assistant') as HTMLTextAreaElement;

describe('ReportAssistant', () => {
    beforeEach(() => {
        mockReportsEnabled = true;
        mockExport.mockReset();
        jest.mocked(askReportAssistant).mockReset();
        jest.mocked(fetchReportTemplates).mockResolvedValue([{id: 'board', name: 'Board report', default: true, sections: []}]);
    });

    it('is hidden when reports are disabled', () => {
        mockReportsEnabled = false;
        renderAssistant();
        expect(screen.queryByTestId('report-assistant-toggle')).toBeNull();
    });

    it('sends the conversation and exports the suggested report', async () => {
        jest.mocked(askReportAssistant).mockResolvedValue({
            reply: 'Use the board template.',
            suggestion: {template: 'board', sections: ['summary', 'timing', 'integrity'], format: 'pdf', transcript_mode: 'threaded'},
            agent: {id: 'bot1', display_name: 'Incident Assistant', username: 'incident-bot'},
        });
        renderAssistant();

        await act(async () => {
            fireEvent.click(screen.getByTestId('report-assistant-toggle'));
        });
        fireEvent.change(input(), {target: {value: 'What should I send to the board?'}});
        await act(async () => {
            fireEvent.keyDown(input(), {key: 'Enter'});
        });

        expect(askReportAssistant).toHaveBeenCalledWith('run1', [{role: 'user', message: 'What should I send to the board?'}]);
        expect(screen.getByText('Use the board template.')).toBeTruthy();
        expect(screen.getByText('Incident Assistant')).toBeTruthy();
        expect(screen.getByText('Board report')).toBeTruthy();
        expect(screen.getByText('Executive summary, Timing, Timeline integrity')).toBeTruthy();

        await act(async () => {
            fireEvent.click(screen.getByText('Export report'));
        });
        expect(mockExport).toHaveBeenCalledWith('run1', {timing: true, integrity: true}, 'pdf', {template: 'board', transcriptMode: 'threaded'});
    });

    it('keeps the message and shows the error when the agent fails', async () => {
        jest.mocked(askReportAssistant).mockRejectedValue(new Error('No AI agent is set up for you.'));
        renderAssistant();

        await act(async () => {
            fireEvent.click(screen.getByTestId('report-assistant-toggle'));
        });
        await act(async () => {
            fireEvent.click(screen.getByText('What should I send to the board?'));
        });

        expect(screen.getByText('No AI agent is set up for you.')).toBeTruthy();
        expect(input().value).toBe('What should I send to the board?');
        expect(screen.queryByTestId('report-assistant-suggestion')).toBeNull();
    });
});
