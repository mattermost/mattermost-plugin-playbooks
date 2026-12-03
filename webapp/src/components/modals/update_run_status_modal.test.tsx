// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React from 'react';
import renderer, {act} from 'react-test-renderer';

import {useEnsureProfiles, useRun} from 'src/hooks/general';
import {formatSequentialID} from 'src/utils/template_utils';

import {computeStatusMessagePreview, useStatusMessagePreview} from './update_run_status_modal';

const mockState = {
    entities: {
        users: {
            currentUserId: 'viewer-id',
            profiles: {
                'viewer-id': {id: 'viewer-id', timezone: {useAutomaticTimezone: 'false', manualTimezone: 'Asia/Tokyo', automaticTimezone: ''}},
                'reporter-id': {id: 'reporter-id', timezone: {useAutomaticTimezone: 'false', manualTimezone: 'America/Los_Angeles', automaticTimezone: ''}},

                // No useAutomaticTimezone key: the server uses automaticTimezone.
                'auto-reporter-id': {id: 'auto-reporter-id', timezone: {manualTimezone: 'Asia/Tokyo', automaticTimezone: 'America/Los_Angeles'}},
            },
        },
    },
};

jest.mock('react-redux', () => {
    const useSelector = (selector: (state: unknown) => unknown) => selector(mockState);
    useSelector.withTypes = () => useSelector;
    const useDispatch = () => jest.fn();
    useDispatch.withTypes = () => useDispatch;
    return {...jest.requireActual('react-redux'), useSelector, useDispatch};
});

jest.mock('src/hooks/general', () => ({
    useRun: jest.fn(),
    useUserDisplayNameMap: () => ({}),
    useEnsureProfiles: jest.fn(),
}));

const mockUseRun = useRun as jest.Mock;
const mockUseEnsureProfiles = useEnsureProfiles as jest.Mock;

const SEQ_3 = formatSequentialID('INC', 3);

const makeRun = (overrides: Record<string, unknown> = {}) => ({
    id: 'run-1',
    name: SEQ_3,
    owner_user_id: 'owner-id',
    reporter_user_id: 'reporter-id',
    sequential_id: SEQ_3,
    run_number: 3,
    property_fields: [],
    property_values: [],
    ...overrides,
} as any);

const userMap: Record<string, string> = {
    'owner-id': 'Alice',
    'reporter-id': 'Bob',
    'user-zone-mgr': 'Charlie',
};

describe('computeStatusMessagePreview', () => {
    it('returns empty string when message has no template tokens', () => {
        expect(computeStatusMessagePreview('Everything is on track.', makeRun(), userMap)).toBe('');
    });

    it('returns empty string when {unknown} token does not match any known token or field', () => {
        expect(computeStatusMessagePreview('Update for {John}', makeRun(), userMap)).toBe('');
    });

    it('returns empty string for empty braces {}', () => {
        expect(computeStatusMessagePreview('Result: {}', makeRun(), userMap)).toBe('');
    });

    it('resolves {OWNER} to display name', () => {
        expect(computeStatusMessagePreview('Posted by {OWNER}', makeRun(), userMap))
            .toBe('Posted by Alice');
    });

    it('resolves {CREATOR} to display name', () => {
        expect(computeStatusMessagePreview('Created by {CREATOR}', makeRun(), userMap))
            .toBe('Created by Bob');
    });

    it('resolves {SEQ} to sequential_id', () => {
        expect(computeStatusMessagePreview('[{SEQ}] status update', makeRun(), userMap))
            .toBe(`[${SEQ_3}] status update`);
    });

    it('resolves {SEQ} to run_number string when sequential_id is absent', () => {
        const run = makeRun({sequential_id: '', run_number: 7});
        expect(computeStatusMessagePreview('[{SEQ}] update', run, userMap)).toBe('[7] update');
    });

    it('resolves a custom text property field by name', () => {
        const run = makeRun({
            property_fields: [{id: 'field-zone', name: 'Zone', type: 'text', attrs: {}}],
            property_values: [{id: 'pv-1', field_id: 'field-zone', value: 'Alpha', create_at: 0, update_at: 0, delete_at: 0}],
        });
        expect(computeStatusMessagePreview('{Zone} zone update', run, userMap))
            .toBe('Alpha zone update');
    });

    it('resolves a user-type property field to display name via userMap', () => {
        const run = makeRun({
            property_fields: [{id: 'field-mgr', name: 'Manager', type: 'user', attrs: {}}],
            property_values: [{id: 'pv-2', field_id: 'field-mgr', value: 'user-zone-mgr', create_at: 0, update_at: 0, delete_at: 0}],
        });
        expect(computeStatusMessagePreview('Manager: {Manager}', run, userMap))
            .toBe('Manager: Charlie');
    });

    it('leaves user-type field as raw ID when user is not in userMap', () => {
        const run = makeRun({
            property_fields: [{id: 'field-mgr', name: 'Manager', type: 'user', attrs: {}}],
            property_values: [{id: 'pv-2', field_id: 'field-mgr', value: 'unknown-user-id', create_at: 0, update_at: 0, delete_at: 0}],
        });
        const result = computeStatusMessagePreview('Manager: {Manager}', run, {});
        expect(result).toBe('Manager: unknown-user-id');
    });

    it('resolves all tokens in a combined template', () => {
        const run = makeRun({
            property_fields: [{id: 'field-zone', name: 'Zone', type: 'text', attrs: {}}],
            property_values: [{id: 'pv-1', field_id: 'field-zone', value: 'Alpha', create_at: 0, update_at: 0, delete_at: 0}],
        });
        expect(computeStatusMessagePreview('[{SEQ}] {Zone} zone update. Owner: {OWNER}. Created by: {CREATOR}.', run, userMap))
            .toBe(`[${SEQ_3}] Alpha zone update. Owner: Alice. Created by: Bob.`);
    });

    it('returns empty string when message is partially resolved but mixed unknown tokens leave it unchanged', () => {
        // {OWNER} resolves but {foo} stays — overall the message changes, so preview is shown
        const result = computeStatusMessagePreview('By {OWNER} re: {foo}', makeRun(), userMap);
        expect(result).toBe('By Alice re: {foo}');
        expect(result).not.toBe('');
    });

    it('falls back to user ID when owner is not in userMap', () => {
        expect(computeStatusMessagePreview('Owner: {OWNER}', makeRun(), {}))
            .toBe('Owner: owner-id');
    });

    it('token matching is case-insensitive for system tokens', () => {
        expect(computeStatusMessagePreview('By {owner}', makeRun(), userMap)).toBe('By Alice');
        expect(computeStatusMessagePreview('By {Owner}', makeRun(), userMap)).toBe('By Alice');
    });

    describe('{RUN_DATE}', () => {
        // 2001-02-03 05:30 UTC is still 2001-02-02 in America/Los_Angeles, and far enough
        // from today that resolving with the current time instead of create_at cannot match.
        const createAt = Date.UTC(2001, 1, 3, 5, 30);

        it('resolves to the run creation date in the creator timezone', () => {
            const run = makeRun({create_at: createAt});
            expect(computeStatusMessagePreview('Started {run_date}', run, userMap, 'America/Los_Angeles'))
                .toBe('Started 2001-02-02');
        });

        it('uses UTC when the creator timezone is unknown', () => {
            const run = makeRun({create_at: createAt});
            expect(computeStatusMessagePreview('Started {RUN_DATE}', run, userMap)).toBe('Started 2001-02-03');
        });

        it('uses a run attribute with the same name instead of the date', () => {
            const run = makeRun({
                create_at: createAt,
                property_fields: [{id: 'field-rd', name: 'Run_Date', type: 'text', attrs: {}}],
                property_values: [{id: 'pv-rd', field_id: 'field-rd', value: 'Q4 freeze', create_at: 0, update_at: 0, delete_at: 0}],
            });
            expect(computeStatusMessagePreview('Started {RUN_DATE}', run, userMap, 'America/Los_Angeles'))
                .toBe('Started Q4 freeze');
        });
    });
});

describe('useStatusMessagePreview', () => {
    const PreviewHarness = ({message}: {message: string}) => <span>{useStatusMessagePreview('run-1', message)}</span>;

    it("resolves {RUN_DATE} in the run creator's timezone, not the viewer's", () => {
        mockUseRun.mockReturnValue([makeRun({create_at: Date.UTC(2001, 1, 3, 5, 30)})]);

        let component: renderer.ReactTestRenderer;
        act(() => {
            component = renderer.create(<PreviewHarness message='Started {RUN_DATE}'/>);
        });

        expect(component!.toJSON()).toMatchObject({children: ['Started 2001-02-02']});
        expect(mockUseEnsureProfiles).toHaveBeenCalledWith(['reporter-id']);
    });

    it('uses the automatic timezone when the creator has no useAutomaticTimezone setting, like the server', () => {
        mockUseRun.mockReturnValue([makeRun({reporter_user_id: 'auto-reporter-id', create_at: Date.UTC(2001, 1, 3, 5, 30)})]);

        let component: renderer.ReactTestRenderer;
        act(() => {
            component = renderer.create(<PreviewHarness message='Started {RUN_DATE}'/>);
        });

        expect(component!.toJSON()).toMatchObject({children: ['Started 2001-02-02']});
    });
});
