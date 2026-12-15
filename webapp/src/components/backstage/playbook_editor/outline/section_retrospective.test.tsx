// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React from 'react';
import renderer from 'react-test-renderer';
import {IntlProvider} from 'react-intl';
import {waitFor} from '@testing-library/react';

import SectionRetrospective from './section_retrospective';

const renderWithIntl = (element: React.ReactElement) => renderer.create(
    <IntlProvider locale='en'>{element}</IntlProvider>,
);

const mockUseAllowRetrospectiveAccess = jest.fn().mockReturnValue(true);

jest.mock('src/hooks', () => ({
    useAllowRetrospectiveAccess: (...args: any[]) => mockUseAllowRetrospectiveAccess(...args),
    usePlaybookAttributes: () => [],
}));

jest.mock('src/hooks/playbooks', () => ({
    useUpdatePlaybook: () => jest.fn(),
}));

const mockSavePlaybook = jest.fn();
const mockClientFetchPlaybook = jest.fn();

jest.mock('src/client', () => ({
    savePlaybook: (...args: any[]) => mockSavePlaybook(...args),
    clientFetchPlaybook: (...args: any[]) => mockClientFetchPlaybook(...args),
}));

let mockMetricsProps: any;
let metricsProps: {setPlaybook: (update: any) => Promise<void>} | null = null;

jest.mock('src/components/backstage/playbook_edit/metrics/metrics', () => ({
    __esModule: true,
    default: (props: any) => {
        mockMetricsProps = props;
        metricsProps = props;
        return <div data-testid='retrospective-metrics'/>;
    },
}));

jest.mock('src/components/markdown_edit', () => ({
    __esModule: true,
    default: () => <div data-testid='markdown-edit'/>,
}));

jest.mock('src/components/backstage/playbook_editor/outline/inputs/retrospective_interval_selector', () => ({
    __esModule: true,
    default: () => <div data-testid='retrospective-interval-selector'/>,
}));

const makePlaybook = (overrides: Record<string, unknown> = {}): any => ({
    id: 'playbook-1',
    retrospective_enabled: true,
    retrospective_reminder_interval_seconds: 86400,
    retrospective_template: '',
    delete_at: 0,
    checklists: [],
    ...overrides,
});

beforeEach(() => {
    mockUseAllowRetrospectiveAccess.mockReturnValue(true);
});

describe('SectionRetrospective', () => {
    it('renders null when retrospective access is denied', () => {
        mockUseAllowRetrospectiveAccess.mockReturnValue(false);
        const playbook = makePlaybook();

        const tree = renderWithIntl(
            <SectionRetrospective
                playbook={playbook}
                refetch={jest.fn()}
            />,
        ).toJSON();

        expect(tree).toBeNull();
    });

    it('renders the placeholder and no input controls when retrospective_enabled is false', () => {
        const playbook = makePlaybook({retrospective_enabled: false});

        const tree = renderWithIntl(
            <SectionRetrospective
                playbook={playbook}
                refetch={jest.fn()}
            />,
        ).toJSON();

        const treeStr = JSON.stringify(tree);
        expect(treeStr).toContain('A retrospective is not expected.');
        expect(treeStr).not.toContain('retrospective-interval-selector');
        expect(treeStr).not.toContain('retrospective-metrics');
        expect(treeStr).not.toContain('markdown-edit');
        expect(treeStr).not.toContain('Retrospective template');
    });

    it('renders input controls when retrospective_enabled is true', () => {
        const playbook = makePlaybook({retrospective_enabled: true});

        const tree = renderWithIntl(
            <SectionRetrospective
                playbook={playbook}
                refetch={jest.fn()}
            />,
        ).toJSON();

        const treeStr = JSON.stringify(tree);
        expect(treeStr).not.toContain('A retrospective is not expected.');
        expect(treeStr).toContain('retrospective-interval-selector');
        expect(treeStr).toContain('retrospective-metrics');
        expect(treeStr).toContain('markdown-edit');
    });

    it('does not persist a rejected metric edit with the next save', async () => {
        const mockSave = mockSavePlaybook;
        mockSave.mockReset();
        const playbook = makePlaybook({
            metrics: [
                {id: 'metric-a', title: 'A'},
                {id: 'metric-b', title: 'B'},
            ],
        });

        renderWithIntl(
            <SectionRetrospective
                playbook={playbook}
                refetch={jest.fn()}
            />,
        );

        mockSave.mockRejectedValueOnce(new Error('rejected'));
        await expect(mockMetricsProps.setPlaybook((pb: any) => ({
            ...pb,
            metrics: [{...pb.metrics[0], title: 'Renamed'}, pb.metrics[1]],
        }))).rejects.toThrow('rejected');

        mockSave.mockResolvedValueOnce(undefined);
        await mockMetricsProps.setPlaybook((pb: any) => ({...pb, metrics: pb.metrics.slice(0, 1)}));

        expect(mockSave).toHaveBeenCalledTimes(2);
        expect(mockSave.mock.calls[1][0].metrics).toEqual([{id: 'metric-a', title: 'A'}]);
    });

    it('does not persist a rejected metric edit with a save queued behind it', async () => {
        const mockSave = mockSavePlaybook;
        mockSave.mockReset();
        const playbook = makePlaybook({
            metrics: [
                {id: 'metric-a', title: 'A'},
                {id: 'metric-b', title: 'B'},
            ],
        });

        renderWithIntl(
            <SectionRetrospective
                playbook={playbook}
                refetch={jest.fn()}
            />,
        );

        let rejectRename: (err: Error) => void = () => undefined;
        mockSave.mockImplementationOnce(() => new Promise((_, reject) => {
            rejectRename = reject;
        }));
        mockSave.mockResolvedValueOnce(undefined);

        const rename = mockMetricsProps.setPlaybook((pb: any) => ({
            ...pb,
            metrics: [{...pb.metrics[0], title: 'Renamed'}, pb.metrics[1]],
        }));
        const remove = mockMetricsProps.setPlaybook((pb: any) => ({
            ...pb,
            metrics: pb.metrics.filter((m: any) => m.id !== 'metric-b'),
        }));

        await waitFor(() => expect(mockSave).toHaveBeenCalledTimes(1));
        rejectRename(new Error('rejected'));
        await expect(rename).rejects.toThrow('rejected');
        await remove;

        expect(mockSave).toHaveBeenCalledTimes(2);
        expect(mockSave.mock.calls[1][0].metrics).toEqual([{id: 'metric-a', title: 'A'}]);

        mockSave.mockResolvedValueOnce(undefined);
        await mockMetricsProps.setPlaybook((pb: any) => pb);
        expect(mockSave.mock.calls[2][0].metrics).toEqual([{id: 'metric-a', title: 'A'}]);
    });
});

describe('SectionRetrospective metric saves', () => {
    beforeEach(() => {
        metricsProps = null;
        mockSavePlaybook.mockReset().mockResolvedValue({});
        mockClientFetchPlaybook.mockReset().mockResolvedValue({
            id: 'playbook-1',
            auto_archive_channel: true,
            phases_enabled: true,
            use_checklists_as_phases: false,
            custom_phases: [{id: 'p1', title: 'Stale'}],
        });
    });

    const renderSection = (refetch = jest.fn()) => {
        renderWithIntl(
            <SectionRetrospective
                playbook={makePlaybook({metrics: []})}
                refetch={refetch}
            />,
        );
        return refetch;
    };

    it('saves the metrics on top of the REST playbook, leaving the phase settings out', async () => {
        const refetch = renderSection();
        const metric = {id: 'm1', title: 'Time to resolve', type: 'metric_duration'};

        await renderer.act(async () => {
            await metricsProps!.setPlaybook((current: any) => ({...current, metrics: [metric]}));
        });

        expect(mockSavePlaybook).toHaveBeenCalledTimes(1);
        const saved = mockSavePlaybook.mock.calls[0][0];
        expect(saved.metrics).toEqual([metric]);
        expect(saved.auto_archive_channel).toBe(true);
        expect(saved).not.toHaveProperty('phases_enabled');
        expect(saved).not.toHaveProperty('use_checklists_as_phases');
        expect(saved).not.toHaveProperty('custom_phases');
        expect(refetch).toHaveBeenCalledTimes(1);
    });

    it('runs the updater before anything is awaited', async () => {
        renderSection();
        const updater = jest.fn((current: any) => ({...current, metrics: []}));

        const pending = metricsProps!.setPlaybook(updater);

        expect(updater).toHaveBeenCalledTimes(1);
        expect(mockSavePlaybook).not.toHaveBeenCalled();

        await pending;
        expect(mockClientFetchPlaybook).toHaveBeenCalledTimes(1);
        expect(mockSavePlaybook).toHaveBeenCalledTimes(1);
    });
});
