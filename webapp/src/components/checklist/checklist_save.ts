// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

// A save the server rejected because a variable sits in the command name.

export const commandNameRejection = 'variables are not allowed in the command name';

export function errorText(err: unknown): string {
    if (!err || typeof err !== 'object') {
        return '';
    }
    const graphQLErrors = (err as {graphQLErrors?: Array<{message?: string}>}).graphQLErrors;
    const graphQLMessage = graphQLErrors?.find((item) => item?.message)?.message;
    if (graphQLMessage) {
        return graphQLMessage;
    }
    const message = (err as {message?: unknown}).message;
    return typeof message === 'string' ? message : '';
}

export function isCommandNameRejection(message: string): boolean {
    return message.includes(commandNameRejection);
}

type CommandItem = {command?: string};
type CommandChecklist<TItem extends CommandItem> = {items: TItem[]};
type CommandPlaybook<TItem extends CommandItem, TChecklist extends CommandChecklist<TItem>> = {checklists: TChecklist[]};

// Put checklist commands back to the last saved values and keep every other edit.
// Returns the same playbook when no command changed.
export function restoreChecklistCommands<TItem extends CommandItem, TChecklist extends CommandChecklist<TItem>, TPlaybook extends CommandPlaybook<TItem, TChecklist>>(
    updated: TPlaybook,
    previous: {checklists?: Array<{items?: Array<{command?: string}>}>} | null | undefined,
): TPlaybook {
    let changed = false;
    const checklists = updated.checklists.map((checklist, checklistIndex) => {
        let itemsChanged = false;
        const items = checklist.items.map((item, itemIndex) => {
            const previousCommand = previous?.checklists?.[checklistIndex]?.items?.[itemIndex]?.command ?? '';
            if ((item.command || '') === previousCommand) {
                return item;
            }
            itemsChanged = true;
            changed = true;
            return {...item, command: previousCommand};
        });
        if (!itemsChanged) {
            return checklist;
        }
        return {...checklist, items};
    });
    if (!changed) {
        return updated;
    }
    return {...updated, checklists};
}
