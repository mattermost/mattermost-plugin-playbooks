// Copyright (c) 2015-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

// Covers finding team members in a run's user picker when the team has more members than the
// first page of profiles the picker loads up front (MM-61534).

import {expect, test} from '@playwright/test';

import {loginAsAdmin} from '../helpers/auth';
import {uniqueSuffix} from '../helpers/client';
import {archivePlaybook, createPlaybook} from '../helpers/playbook';
import {createRun, getRun} from '../helpers/run';
import {addUsersToTeam, createTeam} from '../helpers/team';
import {type SeededUser, createUser, getCurrentUser} from '../helpers/user';
import {PlaybookRunPage} from '../pages/playbook_run_page';

const baseURL = process.env.MM_SERVICESETTINGS_SITEURL || 'http://localhost:8065';

// The picker loads the first 200 team members, ordered by username.
const FIRST_PAGE_SIZE = 200;
const SEED_BATCH_SIZE = 25;

test.describe('run user picker', () => {
    let teamId: string;
    let teamName: string;
    let target: SeededUser;
    const createdPlaybookIds: string[] = [];

    test.beforeAll(async ({browser}) => {
        test.setTimeout(180_000);
        const context = await browser.newContext({baseURL});
        const page = await context.newPage();

        await loginAsAdmin(page);
        const team = await createTeam(page, 'pb-user-picker');
        teamId = team.id;
        teamName = team.name;

        // Fill the first page with members whose usernames sort before the target's.
        const fillerIds: string[] = [];
        for (let created = 0; created < FIRST_PAGE_SIZE; created += SEED_BATCH_SIZE) {
            const batch = await Promise.all(
                Array.from({length: SEED_BATCH_SIZE}, () => createUser(page, 'pb-picker-filler')),
            );
            fillerIds.push(...batch.map((user) => user.id));
        }
        target = await createUser(page, 'zz-pb-picker-target');
        await addUsersToTeam(page, teamId, [...fillerIds, target.id]);

        await context.close();
    });

    test.afterAll(async ({browser}) => {
        const context = await browser.newContext({baseURL});
        const page = await context.newPage();
        await loginAsAdmin(page);
        for (const playbookId of createdPlaybookIds) {
            await archivePlaybook(page, playbookId);
        }
        await context.close();
    });

    /**
     * @objective A team member beyond the first page of loaded profiles can be found and made run owner.
     */
    test('finds and assigns an owner outside the first page of team members', {tag: '@playbooks'}, async ({page}) => {
        const runPage = new PlaybookRunPage(page);

        // # Start a run in the large team, owned by the admin
        await loginAsAdmin(page);
        const admin = await getCurrentUser(page);
        const playbook = await createPlaybook(page, teamId, `PW User Picker ${uniqueSuffix()}`, {
            checklists: [{title: 'Triage', items: [{title: 'Investigate'}]}],
        });
        createdPlaybookIds.push(playbook.id);
        const run = await createRun(page, {
            name: `PW User Picker Run ${uniqueSuffix()}`,
            ownerUserId: admin.id,
            teamId,
            playbookId: playbook.id,
        });
        await runPage.goto(teamName, run.id);

        // # Open the owner picker and search for the target user
        const ownerField = page.getByTestId('runinfo-owner');
        await ownerField.getByTestId('assignee-profile-selector').click();
        await page.locator('.playbook-react-select input').pressSequentially(target.username);

        // * The target user is offered even though it was not in the preloaded page
        const targetOption = page.locator('.playbook-react-select__option').filter({hasText: `@${target.username}`});
        await expect(targetOption).toBeVisible();

        // # Pick the target user
        await targetOption.click();

        // * The run's owner changes to the target user
        await expect.poll(async () => (await getRun(page, run.id)).owner_user_id).toBe(target.id);
        await expect(ownerField).toContainText(target.username);
    });
});
