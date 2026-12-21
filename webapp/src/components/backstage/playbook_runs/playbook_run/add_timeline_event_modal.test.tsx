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
import {DateTime} from 'luxon';

import {clientAddTimelineEvent} from 'src/client';

import AddTimelineEventModal from './add_timeline_event_modal';

jest.mock('src/client', () => ({
    clientAddTimelineEvent: jest.fn(),
}));

const INPUT_FORMAT = "yyyy-MM-dd'T'HH:mm";

const renderModal = () => {
    const onClose = jest.fn();
    render(
        <IntlProvider locale='en'>
            <AddTimelineEventModal
                playbookRunId='run1'
                open={true}
                onClose={onClose}
            />
        </IntlProvider>,
    );
    return {onClose};
};

const saveButton = () => screen.getByTestId('add-timeline-event-save') as HTMLButtonElement;
const field = (testId: string) => screen.getByTestId(testId).closest('div')?.querySelector('input, textarea') ?? screen.getByTestId(testId);

describe('AddTimelineEventModal', () => {
    beforeEach(() => {
        jest.mocked(clientAddTimelineEvent).mockReset();
    });

    it('needs a summary', () => {
        renderModal();

        expect(saveButton().disabled).toBe(true);
    });

    it('adds a backdated event and closes', async () => {
        jest.mocked(clientAddTimelineEvent).mockResolvedValue(undefined);
        const {onClose} = renderModal();
        const earlier = DateTime.now().minus({hours: 2}).startOf('minute');

        fireEvent.change(field('add-timeline-event-summary'), {target: {value: '  Vendor confirmed the outage  '}});
        fireEvent.change(field('add-timeline-event-time'), {target: {value: earlier.toFormat(INPUT_FORMAT)}});
        fireEvent.change(field('add-timeline-event-details'), {target: {value: 'Phone call with the on-call engineer'}});
        await act(async () => {
            fireEvent.click(saveButton());
        });

        expect(clientAddTimelineEvent).toHaveBeenCalledWith('run1', {
            event_at: earlier.toMillis(),
            summary: 'Vendor confirmed the outage',
            details: 'Phone call with the on-call engineer',
        });
        expect(onClose).toHaveBeenCalled();
    });

    it("does not close another run's modal when an earlier save finishes", async () => {
        let finishSave: (() => void) | undefined;
        jest.mocked(clientAddTimelineEvent).mockReturnValue(new Promise((resolve) => {
            finishSave = () => resolve(undefined);
        }));
        const onClose = jest.fn();
        const modal = (runId: string) => (
            <IntlProvider locale='en'>
                <AddTimelineEventModal
                    playbookRunId={runId}
                    open={true}
                    onClose={onClose}
                />
            </IntlProvider>
        );
        const {rerender} = render(modal('run1'));

        fireEvent.change(field('add-timeline-event-summary'), {target: {value: 'Vendor confirmed the outage'}});
        await act(async () => {
            fireEvent.click(saveButton());
        });
        rerender(modal('run2'));
        await act(async () => {
            finishSave?.();
        });

        expect(clientAddTimelineEvent).toHaveBeenCalledWith('run1', expect.anything());
        expect(onClose).not.toHaveBeenCalled();
    });

    it('does not allow a time in the future', () => {
        renderModal();

        fireEvent.change(field('add-timeline-event-summary'), {target: {value: 'Later'}});
        fireEvent.change(field('add-timeline-event-time'), {target: {value: DateTime.now().plus({hours: 1}).toFormat(INPUT_FORMAT)}});

        expect(saveButton().disabled).toBe(true);
        expect(screen.getByText("The time can't be in the future.")).toBeTruthy();
    });

    it('stays open and explains when adding fails', async () => {
        jest.mocked(clientAddTimelineEvent).mockRejectedValue(new Error('boom'));
        const {onClose} = renderModal();

        fireEvent.change(field('add-timeline-event-summary'), {target: {value: 'Something happened'}});
        await act(async () => {
            fireEvent.click(saveButton());
        });

        expect(onClose).not.toHaveBeenCalled();
        expect(screen.getByText("Couldn't add the event. Try again.")).toBeTruthy();
    });
});
