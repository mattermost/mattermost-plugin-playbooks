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

import {fetchPlaybookRuns} from 'src/client';
import {navigateToPluginUrl} from 'src/browser_routing';
import {ChecklistItemState, emptyChecklistItem} from 'src/types/playbook';
import {PlaybookRun} from 'src/types/playbook_run';

import NeedsAttention, {runsNeedingAttention} from './needs_attention';

jest.mock('src/client', () => ({
    fetchPlaybookRuns: jest.fn(),
}));

jest.mock('src/browser_routing', () => ({
    navigateToPluginUrl: jest.fn(),
}));

const HOUR = 60 * 60 * 1000;
const NOW = 100 * HOUR;

const run = (id: string, overrides: Partial<PlaybookRun> = {}, blocked = 0): PlaybookRun => ({
    id,
    name: `Run ${id}`,
    status_update_enabled: true,
    previous_reminder: 0,
    last_status_update_at: NOW - HOUR,
    checklists: [{
        title: 'Tasks',
        items: [
            ...Array.from({length: blocked}, () => ({...emptyChecklistItem(), state: ChecklistItemState.Blocked})),
            {...emptyChecklistItem(), state: ChecklistItemState.Open},
        ],
    }],
    ...overrides,
} as PlaybookRun);

const overdue = {previous_reminder: 30 * 60 * 1e9, last_status_update_at: NOW - (2 * HOUR)};

describe('runsNeedingAttention', () => {
    it('lists runs with blocked tasks or a late status update, blocked first', () => {
        const items = runsNeedingAttention([
            run('fine'),
            run('late', overdue),
            run('blocked', {}, 2),
        ], NOW);

        expect(items.map((item) => item.runId)).toEqual(['blocked', 'late']);
        expect(items[0].blockedTasks).toBe(2);
        expect(items[1].overdueSince).toBe(NOW - (1.5 * HOUR));
    });

    it('does not count blocked tasks hidden by a condition', () => {
        const hidden = run('hidden', {}, 1);
        hidden.checklists[0].items[0].condition_action = 'hidden';
        const partlyHidden = run('partly', {}, 2);
        partlyHidden.checklists[0].items[0].condition_action = 'hidden';

        const items = runsNeedingAttention([hidden, partlyHidden], NOW);

        expect(items.map((item) => item.runId)).toEqual(['partly']);
        expect(items[0].blockedTasks).toBe(1);
    });

    it('ignores late updates when status updates are off or none is scheduled', () => {
        expect(runsNeedingAttention([
            run('off', {...overdue, status_update_enabled: false}),
            run('unscheduled', {last_status_update_at: NOW - (48 * HOUR)}),
        ], NOW)).toEqual([]);
    });
});

describe('NeedsAttention', () => {
    beforeEach(() => {
        jest.mocked(fetchPlaybookRuns).mockReset();
    });

    const renderStrip = async (runs: PlaybookRun[]) => {
        jest.mocked(fetchPlaybookRuns).mockResolvedValue({items: runs, total_count: runs.length, page_count: 1, has_more: false});
        await act(async () => {
            render(
                <IntlProvider locale='en'>
                    <NeedsAttention teamId='team1'/>
                </IntlProvider>,
            );
        });
    };

    it('says when nothing needs attention', async () => {
        await renderStrip([run('fine')]);

        expect(screen.getByTestId('needs-attention-clear')).toBeTruthy();
    });

    it('shows a card per run and opens the run', async () => {
        await renderStrip([run('blocked', {}, 1)]);

        const card = screen.getByTestId('needs-attention-card');
        expect(card.textContent).toContain('Run blocked');
        expect(card.textContent).toContain('1 blocked task');

        fireEvent.click(card);
        expect(navigateToPluginUrl).toHaveBeenCalledWith('/runs/blocked');
    });

    it('only checks in-progress runs of the team', async () => {
        await renderStrip([]);

        expect(jest.mocked(fetchPlaybookRuns).mock.calls[0][0]).toMatchObject({team_id: 'team1', statuses: ['InProgress']});
    });

    it('checks every page before saying nothing needs attention', async () => {
        jest.mocked(fetchPlaybookRuns)
            .mockResolvedValueOnce({items: [run('fine')], total_count: 2, page_count: 2, has_more: true})
            .mockResolvedValueOnce({items: [run('blocked', {}, 1)], total_count: 2, page_count: 2, has_more: false});
        await act(async () => {
            render(
                <IntlProvider locale='en'>
                    <NeedsAttention teamId='team1'/>
                </IntlProvider>,
            );
        });

        expect(jest.mocked(fetchPlaybookRuns).mock.calls.map((call) => call[0].page)).toEqual([0, 1]);
        expect(jest.mocked(fetchPlaybookRuns).mock.calls[0][0]).toMatchObject({sort: 'id'});
        expect(screen.getByTestId('needs-attention-card').textContent).toContain('Run blocked');
    });

    it('shows nothing when the runs cannot be fetched', async () => {
        jest.mocked(fetchPlaybookRuns).mockRejectedValue(new Error('failed'));
        await act(async () => {
            render(
                <IntlProvider locale='en'>
                    <NeedsAttention teamId='team1'/>
                </IntlProvider>,
            );
        });

        expect(screen.queryByTestId('needs-attention-clear')).toBeNull();
        expect(screen.queryByTestId('needs-attention')).toBeNull();
    });
});
