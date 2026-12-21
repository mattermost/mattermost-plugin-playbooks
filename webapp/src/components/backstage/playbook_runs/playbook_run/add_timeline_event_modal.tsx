// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React, {useEffect, useRef, useState} from 'react';
import {useIntl} from 'react-intl';
import styled from 'styled-components';
import {DateTime} from 'luxon';
import {Modal, ModalOverlay} from '@mattermost/compass-ui/components/modal';
import {Button} from '@mattermost/compass-ui/components/button';
import {TextInput} from '@mattermost/compass-ui/components/text-input';
import {TextArea} from '@mattermost/compass-ui/components/text-area';

import {clientAddTimelineEvent} from 'src/client';

const SUMMARY_MAX_LENGTH = 256;
const DETAILS_MAX_LENGTH = 4000;
const INPUT_FORMAT = "yyyy-MM-dd'T'HH:mm";

interface Props {
    playbookRunId: string;
    open: boolean;
    onClose: () => void;
}

const AddTimelineEventModal = ({playbookRunId, open, onClose}: Props) => {
    const {formatMessage} = useIntl();
    const summaryRef = useRef<HTMLInputElement>(null);
    const [eventAt, setEventAt] = useState('');
    const [summary, setSummary] = useState('');
    const [details, setDetails] = useState('');
    const [saving, setSaving] = useState(false);
    const [error, setError] = useState('');
    const activeRunId = useRef(playbookRunId);
    activeRunId.current = playbookRunId;

    useEffect(() => {
        if (open) {
            setEventAt(DateTime.now().toFormat(INPUT_FORMAT));
            setSummary('');
            setDetails('');
            setError('');
        }
    }, [open]);

    const eventAtMillis = DateTime.fromFormat(eventAt, INPUT_FORMAT).toMillis();
    const inFuture = eventAtMillis > Date.now() + (5 * 60 * 1000);
    const canSave = !saving && summary.trim() !== '' && !Number.isNaN(eventAtMillis) && !inFuture;

    const close = () => {
        if (!saving) {
            onClose();
        }
    };

    const save = async () => {
        if (!canSave) {
            return;
        }
        const runId = playbookRunId;
        setSaving(true);
        setError('');
        try {
            await clientAddTimelineEvent(runId, {event_at: eventAtMillis, summary: summary.trim(), details: details.trim()});
            if (activeRunId.current === runId) {
                onClose();
            }
        } catch {
            setError(formatMessage({defaultMessage: "Couldn't add the event. Try again."}));
        } finally {
            setSaving(false);
        }
    };

    return (
        <ModalOverlay
            open={open}
            onClose={close}
        >
            <Modal
                open={open}
                onClose={close}
                size='small'
                title={formatMessage({defaultMessage: 'Add timeline event'})}
                subtitle={formatMessage({defaultMessage: 'Record something that happened outside the channel. You can set an earlier time.'})}
                initialFocusRef={summaryRef}
                data-testid='add-timeline-event-modal'
                footer={(
                    <>
                        <Button
                            emphasis='tertiary'
                            disabled={saving}
                            onClick={close}
                        >
                            {formatMessage({defaultMessage: 'Cancel'})}
                        </Button>
                        <Button
                            data-testid='add-timeline-event-save'
                            disabled={!canSave}
                            loading={saving}
                            onClick={save}
                        >
                            {formatMessage({defaultMessage: 'Add event'})}
                        </Button>
                    </>
                )}
            >
                <Fields>
                    <TextInput
                        ref={summaryRef}
                        data-testid='add-timeline-event-summary'
                        label={formatMessage({defaultMessage: 'Summary'})}
                        value={summary}
                        maxLength={SUMMARY_MAX_LENGTH}
                        onChange={(e) => setSummary(e.target.value)}
                    />
                    <TextInput
                        data-testid='add-timeline-event-time'
                        type='datetime-local'
                        label={formatMessage({defaultMessage: 'When it happened'})}
                        value={eventAt}
                        max={DateTime.now().toFormat(INPUT_FORMAT)}
                        invalid={inFuture}
                        message={inFuture ? formatMessage({defaultMessage: "The time can't be in the future."}) : undefined}
                        messageTone={inFuture ? 'error' : undefined}
                        onChange={(e) => setEventAt(e.target.value)}
                    />
                    <TextArea
                        data-testid='add-timeline-event-details'
                        label={formatMessage({defaultMessage: 'Details (optional)'})}
                        value={details}
                        maxLength={DETAILS_MAX_LENGTH}
                        onChange={(e) => setDetails(e.target.value)}
                        invalid={Boolean(error)}
                        message={error || undefined}
                        messageTone={error ? 'error' : undefined}
                    />
                </Fields>
            </Modal>
        </ModalOverlay>
    );
};

const Fields = styled.div`
    display: flex;
    flex-direction: column;
    gap: var(--spacing-l);
`;

export default AddTimelineEventModal;
