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
import {useIntl} from 'react-intl';

import {clientFetchPlaybook, setPlaybookChecklistItemAIPrompt} from 'src/client';
import {ToastStyle} from 'src/components/backstage/toast';
import {useToaster} from 'src/components/backstage/toast_banner';

interface PlaybookAIPrompts {
    prompts: Record<string, string>;

    // ready is false until the playbook's prompts have loaded, and stays false if loading fails.
    ready: boolean;
    setPrompt: (itemID: string, prompt: string) => Promise<void>;
}

interface LoadedPrompts {
    playbookId: string;
    prompts: Record<string, string>;
    status: 'loading' | 'loaded' | 'failed';
}

const NO_PROMPTS: Record<string, string> = {};

const PlaybookAIPromptsContext = createContext<PlaybookAIPrompts | null>(null);

export const usePlaybookAIPrompts = () => useContext(PlaybookAIPromptsContext);

// The playbook editor's tasks don't carry AI prompts, so the editor reads and saves them by task ID.
export const PlaybookAIPromptsProvider = ({playbookId, children}: {playbookId: string, children: React.ReactNode}) => {
    const [state, setState] = useState<LoadedPrompts>({playbookId, prompts: {}, status: 'loading'});
    const {formatMessage} = useIntl();
    const toaster = useToaster();

    useEffect(() => {
        let cancelled = false;
        const update = (next: (current: LoadedPrompts) => LoadedPrompts) => {
            setState((current) => (current.playbookId === playbookId ? next(current) : current));
        };
        const reportLoadFailure = () => {
            update((current) => ({...current, status: 'failed'}));
            toaster.add({
                content: formatMessage({defaultMessage: "Couldn't load the tasks' AI actions."}),
                toastStyle: ToastStyle.Failure,
            });
        };

        setState({playbookId, prompts: {}, status: 'loading'});
        clientFetchPlaybook(playbookId).then((playbook) => {
            if (cancelled) {
                return;
            }
            if (!playbook) {
                reportLoadFailure();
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
            update((current) => ({...current, prompts: {...loaded, ...current.prompts}, status: 'loaded'}));
        }, () => {
            if (!cancelled) {
                reportLoadFailure();
            }
        });
        return () => {
            cancelled = true;
        };
    }, [playbookId]);

    const setPrompt = useCallback(async (itemID: string, prompt: string) => {
        await setPlaybookChecklistItemAIPrompt(playbookId, itemID, prompt);
        setState((current) => (current.playbookId === playbookId ? {...current, prompts: {...current.prompts, [itemID]: prompt}} : current));
    }, [playbookId]);

    const current = state.playbookId === playbookId;
    const prompts = current ? state.prompts : NO_PROMPTS;
    const ready = current && state.status === 'loaded';
    const value = useMemo(() => ({prompts, ready, setPrompt}), [prompts, ready, setPrompt]);

    return (
        <PlaybookAIPromptsContext.Provider value={value}>
            {children}
        </PlaybookAIPromptsContext.Provider>
    );
};
