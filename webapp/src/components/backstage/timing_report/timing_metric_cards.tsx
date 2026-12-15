// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React from 'react';
import {useIntl} from 'react-intl';
import styled from 'styled-components';
import {Tag} from '@mattermost/compass-ui/components/tag';

import {TimingReportMetric} from 'src/types/timing_metrics';
import {humanizeMillis} from 'src/components/backstage/playbook_runs/playbook_run/rhs_info_waiting_time';

const NONE = '—';
const GOOD_HIT_RATE = 0.8;

interface Props {
    metrics: TimingReportMetric[];
}

const TimingMetricCards = ({metrics}: Props) => (
    <Cards data-testid='timing-metric-cards'>
        {metrics.map((metric) => (
            <MetricCard
                key={metric.key}
                metric={metric}
            />
        ))}
    </Cards>
);

const MetricCard = ({metric}: {metric: TimingReportMetric}) => {
    const {formatMessage, formatNumber} = useIntl();
    const percent = (value: number) => (value < 0 ? NONE : formatNumber(value, {style: 'percent', maximumFractionDigits: 0}));
    const duration = (value: number) => (metric.measured_count ? humanizeMillis(value) : NONE);

    let hitRateTone: 'good' | 'bad' | undefined;
    if (metric.hit_rate >= 0) {
        hitRateTone = metric.hit_rate >= GOOD_HIT_RATE ? 'good' : 'bad';
    }

    return (
        <Card data-testid='timing-metric-card'>
            <CardHeader>
                <CardTitle title={metric.name}>{metric.name}</CardTitle>
                {metric.industry_name && (
                    <Tag
                        label={metric.industry_name}
                        type='info'
                        size='x-small'
                        casing='all-caps'
                    />
                )}
            </CardHeader>
            <Stats>
                <Stat>
                    <StatLabel>{formatMessage({defaultMessage: 'Median'})}</StatLabel>
                    <StatValue data-testid='timing-card-median'>{duration(metric.median_millis)}</StatValue>
                </Stat>
                <Stat>
                    <StatLabel>{formatMessage({defaultMessage: 'p90'})}</StatLabel>
                    <StatValue data-testid='timing-card-p90'>{duration(metric.p90_millis)}</StatValue>
                </Stat>
                <Stat>
                    <StatLabel>{formatMessage({defaultMessage: 'Hit rate'})}</StatLabel>
                    <StatValue
                        data-testid='timing-card-hit-rate'
                        $tone={hitRateTone}
                    >
                        {percent(metric.hit_rate)}
                    </StatValue>
                </Stat>
                <Stat>
                    <StatLabel>{formatMessage({defaultMessage: 'Never completed'})}</StatLabel>
                    <StatValue
                        data-testid='timing-card-never-completed'
                        $tone={metric.not_reached_count > 0 ? 'bad' : undefined}
                    >
                        {percent(metric.not_reached_rate)}
                    </StatValue>
                </Stat>
            </Stats>
            <Footer>
                {[
                    metric.target_millis ? formatMessage({defaultMessage: 'Target {target}'}, {target: humanizeMillis(metric.target_millis)}) : null,
                    formatMessage({defaultMessage: '{count, plural, one {# run measured} other {# runs measured}}'}, {count: metric.measured_count}),
                    metric.in_progress_count ? formatMessage({defaultMessage: '{count, number} in progress'}, {count: metric.in_progress_count}) : null,
                    metric.reopened_count ? formatMessage({defaultMessage: '{count, number} reopened'}, {count: metric.reopened_count}) : null,
                ].filter(Boolean).join(' · ')}
            </Footer>
        </Card>
    );
};

const Cards = styled.div`
    display: grid;
    gap: var(--spacing-m);
    grid-template-columns: repeat(auto-fill, minmax(280px, 1fr));
`;

const Card = styled.div`
    display: flex;
    flex-direction: column;
    padding: var(--spacing-l);
    border: 1px solid rgba(var(--center-channel-color-rgb), 0.08);
    border-radius: var(--radius-l);
    background: var(--center-channel-bg);
    box-shadow: var(--elevation-1);
    gap: var(--spacing-m);
`;

const CardHeader = styled.div`
    display: flex;
    align-items: center;
    gap: var(--spacing-xs);
`;

const CardTitle = styled.div`
    overflow: hidden;
    color: var(--center-channel-color);
    font-size: var(--font-size-200);
    font-weight: var(--font-weight-semibold);
    line-height: var(--line-height-200);
    text-overflow: ellipsis;
    white-space: nowrap;
`;

const Stats = styled.div`
    display: grid;
    gap: var(--spacing-s) var(--spacing-m);
    grid-template-columns: repeat(auto-fit, minmax(96px, 1fr));
`;

const Stat = styled.div`
    display: flex;
    flex-direction: column;
    gap: var(--spacing-xxxs);
`;

const StatLabel = styled.div`
    color: rgba(var(--center-channel-color-rgb), 0.64);
    font-size: var(--font-size-75);
    line-height: var(--line-height-75);
    white-space: nowrap;
`;

const StatValue = styled.div<{$tone?: 'good' | 'bad'}>`
    color: ${({$tone}) => {
        if ($tone === 'good') {
            return 'var(--color-success)';
        }
        if ($tone === 'bad') {
            return 'var(--color-danger)';
        }
        return 'var(--center-channel-color)';
    }};
    font-size: var(--font-size-300);
    font-weight: var(--font-weight-semibold);
    line-height: var(--line-height-300);
`;

const Footer = styled.div`
    color: rgba(var(--center-channel-color-rgb), 0.64);
    font-size: var(--font-size-75);
    line-height: var(--line-height-75);
`;

export default TimingMetricCards;
