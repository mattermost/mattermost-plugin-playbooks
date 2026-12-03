// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React from 'react';
import {IntlProvider} from 'react-intl';
import {render, screen} from '@testing-library/react';

import {TimingReportMetric} from 'src/types/timing_metrics';

import TimingMetricCards from './timing_metric_cards';

const MINUTE = 60 * 1000;

const metric = (overrides: Partial<TimingReportMetric> = {}): TimingReportMetric => ({
    key: 'mtta',
    name: 'Time to acknowledge',
    industry_name: 'MTTA',
    target_millis: 15 * MINUTE,
    measured_count: 4,
    met_count: 3,
    missed_count: 1,
    in_progress_count: 2,
    unmeasurable_count: 0,
    not_reached_count: 1,
    reopened_count: 1,
    median_millis: 10 * MINUTE,
    p90_millis: 20 * MINUTE,
    hit_rate: 0.75,
    not_reached_rate: 0.2,
    ...overrides,
});

const renderCards = (metrics: TimingReportMetric[]) => render(
    <IntlProvider locale='en'>
        <TimingMetricCards metrics={metrics}/>
    </IntlProvider>,
);

describe('TimingMetricCards', () => {
    it('summarizes each metric', () => {
        renderCards([metric()]);

        const card = screen.getByTestId('timing-metric-card');
        expect(card.textContent).toContain('Time to acknowledge');
        expect(card.textContent).toContain('MTTA');
        expect(screen.getByTestId('timing-card-hit-rate').textContent).toBe('75%');
        expect(screen.getByTestId('timing-card-never-completed').textContent).toBe('20%');
        expect(card.textContent).toContain('4 runs measured · 2 in progress · 1 reopened');
    });

    it('shows dashes when nothing was measured yet', () => {
        renderCards([metric({measured_count: 0, hit_rate: -1, not_reached_rate: -1})]);

        expect(screen.getByTestId('timing-card-median').textContent).toBe('—');
        expect(screen.getByTestId('timing-card-hit-rate').textContent).toBe('—');
        expect(screen.getByTestId('timing-card-never-completed').textContent).toBe('—');
    });
});
