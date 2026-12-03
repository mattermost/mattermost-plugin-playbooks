// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import {useEffect, useState} from 'react';

import {fetchPlaybookPropertyFieldsAction} from 'src/actions';
import {getPropertyFieldsByPlaybookId} from 'src/selectors';
import {PropertyField} from 'src/types/properties';

import {useAppDispatch, useAppSelector} from './redux';
import {makeUseEntity} from './useEntity';

export const usePlaybookAttributes = makeUseEntity<PropertyField[], string>({
    name: 'usePlaybookAttributes',
    fetch: (playbookId: string) => {
        return fetchPlaybookPropertyFieldsAction(playbookId);
    },
    selector: (state, playbookId) => {
        return getPropertyFieldsByPlaybookId(state, playbookId);
    },
});

const NO_ATTRIBUTES: PropertyField[] = [];

export type PlaybookAttributesStatus = {
    attributes: PropertyField[] | undefined;
    loading: boolean;
};

// Like usePlaybookAttributes, but also reports whether the list is still being fetched.
// A failed fetch is reported as an empty list so callers waiting on it don't block forever.
export function usePlaybookAttributesWithStatus(playbookId: string): PlaybookAttributesStatus {
    const dispatch = useAppDispatch();
    const attributes = useAppSelector((state) => (playbookId ? getPropertyFieldsByPlaybookId(state, playbookId) : undefined));
    const [failedPlaybookId, setFailedPlaybookId] = useState<string>();

    const loaded = Boolean(attributes);
    useEffect(() => {
        if (loaded || !playbookId) {
            return undefined;
        }
        let cancelled = false;
        setFailedPlaybookId(undefined);
        Promise.resolve(dispatch(fetchPlaybookPropertyFieldsAction(playbookId))).catch(() => {
            if (!cancelled) {
                setFailedPlaybookId(playbookId);
            }
        });
        return () => {
            cancelled = true;
        };
    }, [dispatch, loaded, playbookId]);

    if (attributes || !playbookId) {
        return {attributes, loading: false};
    }
    if (failedPlaybookId === playbookId) {
        return {attributes: NO_ATTRIBUTES, loading: false};
    }
    return {attributes: undefined, loading: true};
}
