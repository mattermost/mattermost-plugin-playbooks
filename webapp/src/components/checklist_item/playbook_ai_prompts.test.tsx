// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React from 'react';
import {act, render} from '@testing-library/react';

import {clientFetchPlaybook, setPlaybookChecklistItemAIPrompt} from 'src/client';

import {PlaybookAIPromptsProvider, usePlaybookAIPrompts} from './playbook_ai_prompts';

jest.mock('src/client', () => ({
    clientFetchPlaybook: jest.fn(),
    setPlaybookChecklistItemAIPrompt: jest.fn(),
}));

let current: ReturnType<typeof usePlaybookAIPrompts> = null;
const Probe = () => {
    current = usePlaybookAIPrompts();
    return null;
};

describe('PlaybookAIPromptsProvider', () => {
    it('loads prompts by task ID and keeps a saved prompt', async () => {
        jest.mocked(clientFetchPlaybook).mockResolvedValue({
            checklists: [{items: [{id: 'a', ai_prompt: 'Summarize {SEQ}'}, {id: 'b', ai_prompt: ''}]}],
        } as never);
        jest.mocked(setPlaybookChecklistItemAIPrompt).mockResolvedValue(undefined);

        await act(async () => {
            render(
                <PlaybookAIPromptsProvider playbookId='pb1'>
                    <Probe/>
                </PlaybookAIPromptsProvider>,
            );
        });

        expect(clientFetchPlaybook).toHaveBeenCalledWith('pb1');
        expect(current?.prompts).toEqual({a: 'Summarize {SEQ}'});

        await act(async () => {
            await current?.setPrompt('b', 'Draft an update');
        });

        expect(setPlaybookChecklistItemAIPrompt).toHaveBeenCalledWith('pb1', 'b', 'Draft an update');
        expect(current?.prompts).toEqual({a: 'Summarize {SEQ}', b: 'Draft an update'});
    });
});
