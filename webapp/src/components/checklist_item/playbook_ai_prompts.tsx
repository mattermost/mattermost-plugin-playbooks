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
    loadFailed: boolean;
    setPrompt: (itemID: string, prompt: string) => Promise<void>;
}

const PlaybookAIPromptsContext = createContext<PlaybookAIPrompts | null>(null);

export const usePlaybookAIPrompts = () => useContext(PlaybookAIPromptsContext);

// The playbook editor's tasks don't carry AI prompts, so the editor reads and saves them by task ID.
export const PlaybookAIPromptsProvider = ({playbookId, children}: {playbookId: string, children: React.ReactNode}) => {
    const [prompts, setPrompts] = useState<Record<string, string>>({});
    const [loadFailed, setLoadFailed] = useState(false);
    const {formatMessage} = useIntl();
    const toaster = useToaster();

    useEffect(() => {
        let cancelled = false;
        const reportLoadFailure = () => {
            setLoadFailed(true);
            toaster.add({
                content: formatMessage({defaultMessage: "Couldn't load the tasks' AI actions."}),
                toastStyle: ToastStyle.Failure,
            });
        };
        setLoadFailed(false);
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
            setPrompts((saved) => ({...loaded, ...saved}));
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
        setPrompts((current) => ({...current, [itemID]: prompt}));
    }, [playbookId]);

    const value = useMemo(() => ({prompts, loadFailed, setPrompt}), [prompts, loadFailed, setPrompt]);

    return (
        <PlaybookAIPromptsContext.Provider value={value}>
            {children}
        </PlaybookAIPromptsContext.Provider>
    );
};
