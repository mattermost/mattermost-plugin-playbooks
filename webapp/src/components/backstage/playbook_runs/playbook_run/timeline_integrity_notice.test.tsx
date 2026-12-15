// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React from 'react';
import {IntlProvider} from 'react-intl';
import {render, screen} from '@testing-library/react';

import {TimelineVerification} from 'src/types/rhs';

import TimelineIntegrityNotice from './timeline_integrity_notice';

const verification = (overrides: Partial<TimelineVerification> = {}): TimelineVerification => ({
    valid: true,
    chained_events: 4,
    unchained_events: 0,
    deleted_events: 0,
    receipts_checked: 1,
    receipts_mismatched: 0,
    verified_at: 1,
    ...overrides,
});

const renderNotice = (result: TimelineVerification | 'error') => {
    render(
        <IntlProvider locale='en'>
            <TimelineIntegrityNotice
                result={result}
                onDismiss={jest.fn()}
            />
        </IntlProvider>,
    );
    return screen.getByTestId('timeline-integrity-notice').textContent;
};

describe('TimelineIntegrityNotice', () => {
    it('confirms an intact timeline', () => {
        const text = renderNotice(verification());

        expect(text).toContain('The timeline is intact');
        expect(text).toContain('4 events checked. 1 receipt matched.');
    });

    it('mentions events recorded before checks existed', () => {
        expect(renderNotice(verification({unchained_events: 2}))).toContain('2 older events were recorded before checks existed.');
    });

    it('does not claim the timeline is intact when nothing was checked', () => {
        const text = renderNotice(verification({chained_events: 0, receipts_checked: 0, unchained_events: 3}));

        expect(text).not.toContain('The timeline is intact');
        expect(text).toContain("There's nothing to check yet");
        expect(text).toContain("3 events were recorded before checks existed, so they can't be verified.");
    });

    it('warns when the timeline was changed', () => {
        const text = renderNotice(verification({valid: false, reason: 'an event was changed after it was recorded'}));

        expect(text).toContain('The timeline was changed after it was recorded');
        expect(text).toContain('an event was changed after it was recorded');
    });

    it('explains when the check failed', () => {
        expect(renderNotice('error')).toContain("Couldn't check the timeline");
    });
});
