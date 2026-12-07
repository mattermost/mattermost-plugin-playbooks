// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import {errorText, restoreChecklistCommands} from './checklist_save';

describe('checklist save errors', () => {
    it('reads a GraphQL error ahead of the generic wrapper message', () => {
        const err = {
            message: 'Error while executing your request',
            graphQLErrors: [{message: 'variables are not allowed in the command name: {SEQ}'}],
        };

        expect(errorText(err)).toBe('variables are not allowed in the command name: {SEQ}');
    });

    it('reads the message from a REST client error', () => {
        expect(errorText(new Error('variables are not allowed in the command name: {OWNER}'))).toBe(
            'variables are not allowed in the command name: {OWNER}',
        );
    });

    it('restores rejected commands and keeps the other edits', () => {
        const previous = {
            checklists: [{
                title: 'Stage',
                items: [
                    {title: 'Check logs', command: '/echo hi'},
                    {title: 'Page', command: '/page oncall'},
                ],
            }],
        };
        const updated = {
            checklists: [{
                title: 'Stage renamed',
                items: [
                    {title: 'Check the logs', command: '/{SEQ} hello'},
                    {title: 'Page someone', command: '/page oncall'},
                ],
            }],
        };

        const restored = restoreChecklistCommands(updated, previous);

        expect(restored.checklists[0].title).toBe('Stage renamed');
        expect(restored.checklists[0].items[0]).toEqual({title: 'Check the logs', command: '/echo hi'});
        expect(restored.checklists[0].items[1]).toEqual({title: 'Page someone', command: '/page oncall'});
        expect(restoreChecklistCommands(previous, previous)).toBe(previous);
    });
});