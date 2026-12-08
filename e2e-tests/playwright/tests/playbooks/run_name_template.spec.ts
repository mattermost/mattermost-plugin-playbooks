// Copyright (c) 2015-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

// Covers the {RUN_DATE} system token in a locked run name template.

import {expect, test} from '@playwright/test';

import {loginAs, loginAsAdmin} from '../helpers/auth';
import {readJsonOrThrow, requestedWith} from '../helpers/client';
import {createPlaybook} from '../helpers/playbook';
import {addUserToTeam, createTeam} from '../helpers/team';
import {type SeededUser, createUser} from '../helpers/user';
import {PlaybookEditorPage} from '../pages/playbook_editor_page';

const baseURL = process.env.MM_SERVICESETTINGS_SITEURL || 'http://localhost:8065';

// UTC+14, so the creator's date differs from the server's UTC date for most of the day.
const creatorTimezone = 'Pacific/Kiritimati';

interface Run {
    name: string;
    sequential_id: string;
    create_at: number;
}

function dateInTimezone(epochMs: number, timeZone: string): string {
    return new Intl.DateTimeFormat('en-CA', {timeZone, year: 'numeric', month: '2-digit', day: '2-digit'}).format(new Date(epochMs));
}

test.describe('run name template', () => {
    let teamName: string;
    let teamId: string;
    let user: SeededUser;

    test.beforeAll(async ({browser}) => {
        const context = await browser.newContext({baseURL});
        const page = await context.newPage();

        await loginAsAdmin(page);
        const team = await createTeam(page, 'pb-run-date');
        user = await createUser(page, 'pb-run-date-user');
        await addUserToTeam(page, team.id, user.id);
        const patchResponse = await page.request.put(`/api/v4/users/${user.id}/patch`, {
            ...requestedWith,
            data: {timezone: {useAutomaticTimezone: 'false', manualTimezone: creatorTimezone, automaticTimezone: ''}},
        });
        await readJsonOrThrow(patchResponse, 'Unable to set user timezone');
        teamName = team.name;
        teamId = team.id;

        await context.close();
    });

    /**
     * @objective A locked "{SEQ} - {RUN_DATE}" template names the run with its creation date in the creator's timezone.
     */
    test('resolves {RUN_DATE} from the run modal', {tag: '@playbooks'}, async ({page}) => {
        const editor = new PlaybookEditorPage(page);

        // # Log in as the user and seed a playbook with a locked {SEQ} - {RUN_DATE} template
        await loginAs(page, user.username, user.password);
        const playbook = await createPlaybook(page, teamId, `Run Date ${Date.now()}`);
        const patchResponse = await page.request.patch(`/plugins/playbooks/api/v0/playbooks/${playbook.id}`, {
            ...requestedWith,
            data: {
                run_number_prefix: 'RD',
                channel_name_template: '{SEQ} - {RUN_DATE}',
                channel_name_template_locked: true,
            },
        });
        expect(patchResponse.status()).toBe(204);

        // # Open the run modal from the playbook editor
        await editor.goto(teamName, playbook.id);
        const startedAround = Date.now();
        await page.getByRole('button', {name: 'Run', exact: true}).click();
        const modal = page.getByRole('dialog');

        // * The name preview shows today's date in the creator's timezone (either side of midnight)
        const previewDates = new Set([dateInTimezone(startedAround, creatorTimezone), dateInTimezone(Date.now(), creatorTimezone)]);
        await expect(modal.getByText(new RegExp(`Preview: RD-N - (${[...previewDates].join('|')})$`))).toBeVisible();

        // # Start the run
        await modal.getByRole('button', {name: 'Start run'}).click();
        await page.waitForURL(/\/playbooks\/runs\/[a-z0-9]+/);
        const runId = new URL(page.url()).pathname.split('/').pop();

        // * The run is named from its creation time in the creator's timezone
        const run = await readJsonOrThrow<Run>(
            await page.request.get(`/plugins/playbooks/api/v0/runs/${runId}`, requestedWith),
            'Unable to fetch created run',
        );
        const expectedName = `RD-00001 - ${dateInTimezone(run.create_at, creatorTimezone)}`;
        expect(run.name).toBe(expectedName);
        await expect(page.getByText(expectedName).first()).toBeVisible();
    });
});
