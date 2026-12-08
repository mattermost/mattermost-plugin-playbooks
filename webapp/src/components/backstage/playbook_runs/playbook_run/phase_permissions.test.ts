// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import {PlaybookRole} from 'src/types/permissions';
import {PlaybookRun} from 'src/types/playbook_run';
import {RunStatus} from 'src/graphql/generated/graphql';

import {canSetRunPhase} from './phase_permissions';

describe('canSetRunPhase', () => {
    const run = {owner_user_id: 'owner', current_status: RunStatus.InProgress} as PlaybookRun;
    const finished = {...run, current_status: RunStatus.Finished} as PlaybookRun;
    const playbook = {
        members: [
            {user_id: 'pbadmin', roles: [], scheme_roles: [PlaybookRole.Member, PlaybookRole.Admin]},
            {user_id: 'member', roles: [], scheme_roles: [PlaybookRole.Member]},
        ],
    };

    it('lets the run owner', () => {
        expect(canSetRunPhase(run, playbook, 'owner', false)).toBe(true);
    });

    it('lets a playbook admin who does not own the run', () => {
        expect(canSetRunPhase(run, playbook, 'pbadmin', false)).toBe(true);
    });

    it('lets a system admin who is neither the run owner nor a playbook admin', () => {
        expect(canSetRunPhase(run, playbook, 'sysadmin', true)).toBe(true);
    });

    it('refuses a playbook member who is neither', () => {
        expect(canSetRunPhase(run, playbook, 'member', false)).toBe(false);
    });

    it('refuses anyone else, also while the playbook is not loaded', () => {
        expect(canSetRunPhase(run, playbook, 'outsider', false)).toBe(false);
        expect(canSetRunPhase(run, undefined, 'outsider', false)).toBe(false);
    });

    it('refuses everyone once the run is finished', () => {
        expect(canSetRunPhase(finished, playbook, 'owner', false)).toBe(false);
        expect(canSetRunPhase(finished, playbook, 'pbadmin', false)).toBe(false);
        expect(canSetRunPhase(finished, playbook, 'sysadmin', true)).toBe(false);
    });
});
