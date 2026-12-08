// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import {fetchPlaybookPropertyFieldsAction} from 'src/actions';
import {getPropertyFieldsByPlaybookId} from 'src/selectors';
import {PropertyField} from 'src/types/properties';

import {UseDataOptions, makeUseEntity, makeUseEntityWithStatus} from './useEntity';

const playbookAttributesOptions: UseDataOptions<PropertyField[], string> = {
    name: 'usePlaybookAttributes',
    fetch: (playbookId: string) => {
        return fetchPlaybookPropertyFieldsAction(playbookId);
    },
    selector: (state, playbookId) => {
        return getPropertyFieldsByPlaybookId(state, playbookId);
    },
};

export const usePlaybookAttributes = makeUseEntity(playbookAttributesOptions);

const usePlaybookAttributesStatus = makeUseEntityWithStatus(playbookAttributesOptions);

const NO_ATTRIBUTES: PropertyField[] = [];

export type PlaybookAttributesStatus = {
    attributes: PropertyField[] | undefined;
    loading: boolean;
};

// Like usePlaybookAttributes, but also reports whether the list is still being fetched.
// A failed fetch is reported as an empty list so callers waiting on it don't block forever.
export function usePlaybookAttributesWithStatus(playbookId: string): PlaybookAttributesStatus {
    const {entity, loading, failed} = usePlaybookAttributesStatus(playbookId);
    return {attributes: failed ? NO_ATTRIBUTES : entity, loading};
}
