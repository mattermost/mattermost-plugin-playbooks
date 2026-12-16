// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React from 'react';
import {useIntl} from 'react-intl';
import {SectionNotice} from '@mattermost/compass-ui/components/section-notice';

import {TimelineVerification} from 'src/types/rhs';

interface Props {
    result: TimelineVerification | 'error';
    onDismiss: () => void;
}

const TimelineIntegrityNotice = ({result, onDismiss}: Props) => {
    const {formatMessage} = useIntl();

    if (result === 'error') {
        return (
            <SectionNotice
                data-testid='timeline-integrity-notice'
                type='warning'
                title={formatMessage({defaultMessage: "Couldn't check the timeline"})}
                description={formatMessage({defaultMessage: 'Try again in a moment.'})}
                onDismiss={onDismiss}
            />
        );
    }

    if (!result.valid) {
        return (
            <SectionNotice
                data-testid='timeline-integrity-notice'
                type='danger'
                title={formatMessage({defaultMessage: 'The timeline was changed after it was recorded'})}
                description={result.reason}
                onDismiss={onDismiss}
            />
        );
    }

    if (result.chained_events === 0 && result.receipts_checked === 0) {
        return (
            <SectionNotice
                data-testid='timeline-integrity-notice'
                type='info'
                title={formatMessage({defaultMessage: "There's nothing to check yet"})}
                description={result.unchained_events > 0 ? formatMessage(
                    {defaultMessage: "{count, plural, one {# event was recorded before checks existed, so it can't be verified.} other {# events were recorded before checks existed, so they can't be verified.}}"},
                    {count: result.unchained_events},
                ) : undefined}
                onDismiss={onDismiss}
            />
        );
    }

    const description = [
        formatMessage({defaultMessage: '{count, plural, one {# event checked.} other {# events checked.}}'}, {count: result.chained_events}),
        formatMessage({defaultMessage: '{count, plural, one {# receipt matched.} other {# receipts matched.}}'}, {count: result.receipts_checked}),
    ];
    if (result.unchained_events > 0) {
        description.push(formatMessage(
            {defaultMessage: '{count, plural, one {# older event was} other {# older events were}} recorded before checks existed.'},
            {count: result.unchained_events},
        ));
    }

    return (
        <SectionNotice
            data-testid='timeline-integrity-notice'
            type='success'
            title={formatMessage({defaultMessage: 'The timeline is intact'})}
            description={description.join(' ')}
            onDismiss={onDismiss}
        />
    );
};

export default TimelineIntegrityNotice;
