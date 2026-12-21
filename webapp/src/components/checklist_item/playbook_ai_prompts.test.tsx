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

const mockAddToast = jest.fn();
jest.mock('src/components/backstage/toast_banner', () => ({
    useToaster: () => ({add: mockAddToast}),
}));

jest.mock('react-intl', () => ({
    useIntl: () => ({formatMessage: ({defaultMessage}: {defaultMessage: string}) => defaultMessage}),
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

    it('keeps a prompt saved before the load finished', async () => {
        let resolveLoad: (playbook: unknown) => void = () => null;
        jest.mocked(clientFetchPlaybook).mockReturnValue(new Promise((resolve) => {
            resolveLoad = resolve;
        }) as never);
        jest.mocked(setPlaybookChecklistItemAIPrompt).mockResolvedValue(undefined);

        render(
            <PlaybookAIPromptsProvider playbookId='pb1'>
                <Probe/>
            </PlaybookAIPromptsProvider>,
        );
        expect(current?.ready).toBe(false);
        await act(async () => {
            await current?.setPrompt('a', 'Newer request');
        });
        await act(async () => {
            resolveLoad({checklists: [{items: [{id: 'a', ai_prompt: 'Older request'}, {id: 'b', ai_prompt: 'Other'}]}]});
        });

        expect(current?.prompts).toEqual({a: 'Newer request', b: 'Other'});
        expect(current?.ready).toBe(true);
    });

    it('reports a failed load', async () => {
        jest.mocked(clientFetchPlaybook).mockRejectedValue(new Error('boom'));

        await act(async () => {
            render(
                <PlaybookAIPromptsProvider playbookId='pb1'>
                    <Probe/>
                </PlaybookAIPromptsProvider>,
            );
        });

        expect(current?.ready).toBe(false);
        expect(mockAddToast).toHaveBeenCalled();
    });

    it("doesn't carry prompts over from another playbook", async () => {
        jest.mocked(clientFetchPlaybook).mockImplementation(async (id: string) => ({
            checklists: [{items: [{id: 'a', ai_prompt: `Request in ${id}`}]}],
        }) as never);

        let view: ReturnType<typeof render> | undefined;
        await act(async () => {
            view = render(
                <PlaybookAIPromptsProvider playbookId='pb1'>
                    <Probe/>
                </PlaybookAIPromptsProvider>,
            );
        });
        expect(current?.prompts).toEqual({a: 'Request in pb1'});

        await act(async () => {
            view?.rerender(
                <PlaybookAIPromptsProvider playbookId='pb2'>
                    <Probe/>
                </PlaybookAIPromptsProvider>,
            );
        });
        expect(current?.prompts).toEqual({a: 'Request in pb2'});
        expect(current?.ready).toBe(true);
    });
});
