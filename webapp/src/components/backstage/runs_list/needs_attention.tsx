// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React, {useEffect, useState} from 'react';
import {useIntl} from 'react-intl';
import styled from 'styled-components';
import {DateTime} from 'luxon';
import {Tag} from '@mattermost/compass-ui/components/tag';

import {fetchPlaybookRuns} from 'src/client';
import {navigateToPluginUrl} from 'src/browser_routing';
import {ChecklistItemState} from 'src/types/playbook';
import {PlaybookRun, PlaybookRunStatus} from 'src/types/playbook_run';

const MAX_CARDS = 6;
const RUNS_PER_PAGE = 100;
const REFRESH_INTERVAL_MS = 60 * 1000;

export interface AttentionItem {
    runId: string;
    runName: string;
    blockedTasks: number;
    overdueSince: number;
}

// A run needs attention when it has blocked tasks or its scheduled status update is late.
export const runsNeedingAttention = (runs: PlaybookRun[], now: number): AttentionItem[] => runs
    .map((run) => {
        const blockedTasks = run.checklists.reduce((count, checklist) => count + checklist.items.filter((item) => item.state === ChecklistItemState.Blocked && item.condition_action !== 'hidden').length, 0);
        const dueAt = run.last_status_update_at + Math.floor(run.previous_reminder / 1e6);
        const overdue = run.status_update_enabled && run.previous_reminder !== 0 && dueAt < now;
        return {runId: run.id, runName: run.name, blockedTasks, overdueSince: overdue ? dueAt : 0};
    })
    .filter((item) => item.blockedTasks > 0 || item.overdueSince > 0)
    .sort((a, b) => (b.blockedTasks - a.blockedTasks) || (a.overdueSince - b.overdueSince));

interface Props {
    teamId: string;
}

const NeedsAttention = ({teamId}: Props) => {
    const {formatMessage} = useIntl();
    const [items, setItems] = useState<AttentionItem[] | null>(null);

    useEffect(() => {
        let cancelled = false;
        let timeout: number | undefined;
        setItems(null);

        // Each refresh is scheduled after the previous one finishes, so an older load never
        // overwrites a newer one.
        const load = async () => {
            try {
                const runs: PlaybookRun[] = [];
                for (let page = 0; ; page++) {
                    // eslint-disable-next-line no-await-in-loop
                    const result = await fetchPlaybookRuns({
                        team_id: teamId,
                        page,
                        per_page: RUNS_PER_PAGE,
                        statuses: [PlaybookRunStatus.InProgress],
                        sort: 'id',
                        direction: 'asc',
                    });
                    runs.push(...result.items);
                    if (!result.has_more || cancelled) {
                        break;
                    }
                }
                if (!cancelled) {
                    setItems(runsNeedingAttention(runs, Date.now()));
                }
            } catch {
                if (!cancelled) {
                    setItems(null);
                }
            }
            if (!cancelled) {
                timeout = window.setTimeout(load, REFRESH_INTERVAL_MS);
            }
        };

        load();
        return () => {
            cancelled = true;
            window.clearTimeout(timeout);
        };
    }, [teamId]);

    if (items === null) {
        return null;
    }

    if (items.length === 0) {
        return (
            <Clear
                data-testid='needs-attention-clear'
                role='status'
            >
                <i className='icon icon-check-circle'/>
                {formatMessage({defaultMessage: 'Nothing blocked or overdue in your in-progress runs'})}
            </Clear>
        );
    }

    const hidden = items.length - MAX_CARDS;

    return (
        <Section data-testid='needs-attention'>
            <Header>
                <Title>{formatMessage({defaultMessage: 'Needs attention'})}</Title>
                <Count>{formatMessage({defaultMessage: '{count, plural, one {# run} other {# runs}}'}, {count: items.length})}</Count>
            </Header>
            <Cards>
                {items.slice(0, MAX_CARDS).map((item) => (
                    <Card
                        key={item.runId}
                        type='button'
                        data-testid='needs-attention-card'
                        $tone={item.blockedTasks > 0 ? 'danger' : 'warning'}
                        onClick={() => navigateToPluginUrl(`/runs/${item.runId}`)}
                    >
                        <RunName title={item.runName}>{item.runName}</RunName>
                        <Tags>
                            {item.blockedTasks > 0 && (
                                <Tag
                                    type='danger'
                                    size='x-small'
                                    label={formatMessage({defaultMessage: '{count, plural, one {# blocked task} other {# blocked tasks}}'}, {count: item.blockedTasks})}
                                />
                            )}
                            {item.overdueSince > 0 && (
                                <Tag
                                    type='warning'
                                    size='x-small'
                                    label={formatMessage({defaultMessage: 'Update overdue {when}'}, {when: DateTime.fromMillis(item.overdueSince).toRelative() ?? ''})}
                                />
                            )}
                        </Tags>
                    </Card>
                ))}
            </Cards>
            {hidden > 0 && (
                <More>{formatMessage({defaultMessage: 'and {count, plural, one {# more run} other {# more runs}}'}, {count: hidden})}</More>
            )}
        </Section>
    );
};

const Section = styled.section`
    display: flex;
    flex-direction: column;
    padding: var(--spacing-l) var(--spacing-l) 0;
    gap: var(--spacing-s);
`;

const Header = styled.div`
    display: flex;
    align-items: baseline;
    gap: var(--spacing-xs);
`;

const Title = styled.h3`
    margin: 0;
    color: var(--center-channel-color);
    font-size: var(--font-size-200);
    font-weight: var(--font-weight-semibold);
    line-height: var(--line-height-200);
`;

const Count = styled.span`
    color: rgba(var(--center-channel-color-rgb), 0.64);
    font-size: var(--font-size-75);
`;

const Cards = styled.div`
    display: grid;
    gap: var(--spacing-s);
    grid-template-columns: repeat(auto-fill, minmax(240px, 1fr));
`;

const Card = styled.button<{$tone: 'danger' | 'warning'}>`
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    padding: var(--spacing-m);
    border: 1px solid rgba(var(--center-channel-color-rgb), 0.08);
    border-left: 3px solid ${({$tone}) => ($tone === 'danger' ? 'var(--color-danger)' : 'var(--color-warning)')};
    border-radius: var(--radius-m);
    background: var(--center-channel-bg);
    box-shadow: var(--elevation-1);
    gap: var(--spacing-xs);
    text-align: left;
    transition: box-shadow var(--duration-quick);

    &:hover {
        box-shadow: var(--elevation-2);
    }

    &:focus-visible {
        outline: 2px solid var(--button-bg);
        outline-offset: 2px;
    }
`;

const RunName = styled.span`
    overflow: hidden;
    max-width: 100%;
    color: var(--center-channel-color);
    font-size: var(--font-size-100);
    font-weight: var(--font-weight-semibold);
    text-overflow: ellipsis;
    white-space: nowrap;
`;

const Tags = styled.div`
    display: flex;
    flex-wrap: wrap;
    gap: var(--spacing-xxs);
`;

const More = styled.div`
    color: rgba(var(--center-channel-color-rgb), 0.64);
    font-size: var(--font-size-75);
`;

const Clear = styled.div`
    display: flex;
    align-items: center;
    padding: var(--spacing-l) var(--spacing-l) 0;
    color: rgba(var(--center-channel-color-rgb), 0.64);
    font-size: var(--font-size-75);
    gap: var(--spacing-xxs);

    i {
        color: var(--color-success);
    }
`;

export default NeedsAttention;
