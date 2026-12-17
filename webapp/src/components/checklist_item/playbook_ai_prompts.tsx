// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React, {
    createContext,
    useCallback,
    useContext,
    useEffect,
    useMemo,
    useState,
} from 'react';

import {clientFetchPlaybook, setPlaybookChecklistItemAIPrompt} from 'src/client';

interface PlaybookAIPrompts {
    prompts: Record<string, string>;
    setPrompt: (itemID: string, prompt: string) => Promise<void>;
}

const PlaybookAIPromptsContext = createContext<PlaybookAIPrompts | null>(null);

export const usePlaybookAIPrompts = () => useContext(PlaybookAIPromptsContext);

// The playbook editor loads tasks over GraphQL, which doesn't carry AI prompts, so the editor
// reads and saves them over REST by task ID.
export const PlaybookAIPromptsProvider = ({playbookId, children}: {playbookId: string, children: React.ReactNode}) => {
    const [prompts, setPrompts] = useState<Record<string, string>>({});

    useEffect(() => {
        let cancelled = false;
        clientFetchPlaybook(playbookId).then((playbook) => {
            if (cancelled || !playbook) {
                return;
            }
            const loaded: Record<string, string> = {};
            for (const checklist of playbook.checklists) {
                for (const item of checklist.items) {
                    if (item.id && item.ai_prompt) {
                        loaded[item.id] = item.ai_prompt;
                    }
                }
            }
            setPrompts(loaded);
        }, () => null);
        return () => {
            cancelled = true;
        };
    }, [playbookId]);

    const setPrompt = useCallback(async (itemID: string, prompt: string) => {
        await setPlaybookChecklistItemAIPrompt(playbookId, itemID, prompt);
        setPrompts((current) => ({...current, [itemID]: prompt}));
    }, [playbookId]);

    const value = useMemo(() => ({prompts, setPrompt}), [prompts, setPrompt]);

    return (
        <PlaybookAIPromptsContext.Provider value={value}>
            {children}
        </PlaybookAIPromptsContext.Provider>
    );
};
