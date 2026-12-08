// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import {useEffect, useRef, useState} from 'react';
import type {Action} from 'redux';
import type {ThunkAction} from 'redux-thunk';

import {GlobalState} from '@mattermost/types/store';

import {useAppDispatch, useAppSelector} from 'src/hooks/redux';

export type UseDataOptions<Entity, Identifier = string, State = GlobalState> = {
    name: string;
    fetch: (identifier: Identifier, ...fetchArgs: unknown[]) => Action | ThunkAction<unknown, State, unknown, Action>;
    selector: (state: State, identifier: Identifier) => Entity | undefined;
}

export type EntityStatus<Entity> = {
    entity: Entity | undefined;
    loading: boolean;
    failed: boolean;
};

// Like makeUseEntity, but the hook also reports whether the entity is still being fetched and
// whether the fetch failed, so callers waiting on it don't block forever.
export function makeUseEntityWithStatus<Entity, Identifier = string, State extends GlobalState = GlobalState>(options: UseDataOptions<Entity, Identifier, State>) {
    function useEntityWithStatus(identifier: Identifier, ...fetchArgs: unknown[]): EntityStatus<Entity> {
        const dispatch = useAppDispatch();
        const fetchArgsRef = useRef(fetchArgs);
        const [failedIdentifier, setFailedIdentifier] = useState<Identifier>();

        const entity = useAppSelector<State, Entity | undefined>((state) => {
            return identifier ? options.selector(state, identifier) : undefined;
        });

        const entityLoaded = Boolean(entity);
        useEffect(() => {
            if (entityLoaded || !identifier) {
                return undefined;
            }
            let cancelled = false;
            setFailedIdentifier(undefined);
            Promise.resolve(dispatch(options.fetch(identifier, ...fetchArgsRef.current))).catch(() => {
                if (!cancelled) {
                    setFailedIdentifier(identifier);
                }
            });
            return () => {
                cancelled = true;
            };
        }, [dispatch, entityLoaded, identifier]);

        const pending = !entity && Boolean(identifier);
        const failed = pending && failedIdentifier === identifier;
        return {entity, loading: pending && !failed, failed};
    }

    Object.defineProperty(useEntityWithStatus, 'name', {value: `${options.name}WithStatus`, writable: false});

    return useEntityWithStatus;
}

export function makeUseEntity<Entity, Identifier = string, State extends GlobalState = GlobalState>(options: UseDataOptions<Entity, Identifier, State>) {
    const useEntityWithStatus = makeUseEntityWithStatus(options);

    function useEntity(identifier: Identifier, ...fetchArgs: unknown[]): Entity | undefined {
        return useEntityWithStatus(identifier, ...fetchArgs).entity;
    }

    Object.defineProperty(useEntity, 'name', {value: options.name, writable: false});

    return useEntity;
}
