// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React from 'react';
import {fireEvent, render, screen} from '@testing-library/react';
import {IntlProvider} from 'react-intl';

import {Metric} from 'src/types/playbook';

import Metrics from './metrics';

jest.mock('src/hooks', () => ({useAllowPlaybookAndRunMetrics: () => true}));
jest.mock('src/components/backstage/upgrade_modal', () => () => null);
jest.mock('src/components/backstage/playbook_edit/metrics/metric_edit', () => () => null);
jest.mock('src/components/backstage/playbook_edit/metrics/metric_view', () => ({metric, deleteClick}: {metric: Metric; deleteClick: () => void}) => (
    <button
        data-testid={`delete-${metric.title}`}
        onClick={deleteClick}
    />
));
jest.mock('src/components/widgets/confirmation_modal_light', () => ({show, onConfirm}: {show: boolean; onConfirm: () => void}) => (
    (show ? (
        <button
            data-testid='confirm-delete'
            onClick={onConfirm}
        />
    ) : null)
));

const metric = (id: string): Metric => ({id, title: id, description: '', type: 'metric_integer', target: null} as unknown as Metric);

describe('Metrics', () => {
    it('deletes the displayed metric even when queued edits shifted the list', () => {
        const displayed = [metric('A'), metric('B'), metric('C')];
        let optimistic = [metric('B'), metric('C')];
        const setPlaybook = jest.fn((update) => {
            const next = update({metrics: optimistic});
            optimistic = next.metrics;
        });

        render(
            <IntlProvider locale='en'>
                <Metrics
                    playbook={{metrics: displayed} as never}
                    setPlaybook={setPlaybook}
                    curEditingMetric={null}
                    setCurEditingMetric={jest.fn()}
                    disabled={false}
                />
            </IntlProvider>,
        );

        fireEvent.click(screen.getByTestId('delete-B'));
        fireEvent.click(screen.getByTestId('confirm-delete'));

        expect(optimistic.map((m) => m.id)).toEqual(['C']);
    });
});
