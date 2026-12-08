// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

// The rename request and the checklist editor do not share React state.
// The request publishes the server result; the checklist editor subscribes.

export type PropertyFieldRenameResult = {
    playbookId: string;
    fieldId: string;
    oldName: string;
    newName: string;
    commandsRewritten: boolean;
};

type RenameListener = (result: PropertyFieldRenameResult) => void;

const listeners = new Set<RenameListener>();

export function publishPropertyFieldRename(result: PropertyFieldRenameResult) {
    listeners.forEach((listener) => listener(result));
}

export function subscribePropertyFieldRenames(listener: RenameListener): () => void {
    listeners.add(listener);
    return () => {
        listeners.delete(listener);
    };
}
