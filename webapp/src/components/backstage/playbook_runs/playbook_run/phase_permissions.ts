// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import {PlaybookRole} from 'src/types/permissions';
import {Playbook} from 'src/types/playbook';
import {PlaybookRun, playbookRunIsActive} from 'src/types/playbook_run';

// Mirrors the server check (PermissionsService.RunSetPhase): the run owner, a playbook admin or a
// system admin may change the phases. Nobody can once the run is finished.
export const canSetRunPhase = (
    run: PlaybookRun,
    playbook: Pick<Playbook, 'members'> | null | undefined,
    userId: string,
    isSystemAdmin: boolean,
): boolean => {
    if (!playbookRunIsActive(run)) {
        return false;
    }
    if (run.owner_user_id === userId || isSystemAdmin) {
        return true;
    }
    return Boolean(playbook?.members?.some((m) => m.user_id === userId && m.scheme_roles?.includes(PlaybookRole.Admin)));
};
