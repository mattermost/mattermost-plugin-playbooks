// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React from 'react';
import renderer, {act} from 'react-test-renderer';

import {PlaybookAttributesStatus, usePlaybookAttributesWithStatus} from './usePlaybookAttributes';

const mockDispatch = jest.fn();
let mockAttributes: unknown;

jest.mock('react-redux', () => {
    const useSelector = (selector: (state: unknown) => unknown) => selector({});
    useSelector.withTypes = () => useSelector;
    const useDispatch = () => mockDispatch;
    useDispatch.withTypes = () => useDispatch;
    return {...jest.requireActual('react-redux'), useSelector, useDispatch};
});

jest.mock('src/selectors', () => ({
    getPropertyFieldsByPlaybookId: () => mockAttributes,
}));

jest.mock('src/actions', () => ({
    fetchPlaybookPropertyFieldsAction: (playbookId: string) => ({type: 'FETCH_PROPERTY_FIELDS', playbookId}),
}));

describe('usePlaybookAttributesWithStatus', () => {
    let result: PlaybookAttributesStatus;
    const Harness = ({playbookId}: {playbookId: string}) => {
        result = usePlaybookAttributesWithStatus(playbookId);
        return null;
    };

    beforeEach(() => {
        mockAttributes = undefined;
    });

    it('reports loading while the fetch is in flight', () => {
        mockDispatch.mockReturnValue(new Promise(() => undefined));

        act(() => {
            renderer.create(<Harness playbookId='pb-1'/>);
        });

        expect(mockDispatch).toHaveBeenCalledWith({type: 'FETCH_PROPERTY_FIELDS', playbookId: 'pb-1'});
        expect(result).toEqual({attributes: undefined, loading: true});
    });

    it('reports an empty, loaded list once the fetch fails', async () => {
        mockDispatch.mockReturnValue(Promise.reject(new Error('503')));

        await act(async () => {
            renderer.create(<Harness playbookId='pb-1'/>);
        });

        expect(result).toEqual({attributes: [], loading: false});
    });

    it('returns stored attributes without fetching', () => {
        mockAttributes = [{id: 'f1', name: 'Zone'}];

        act(() => {
            renderer.create(<Harness playbookId='pb-1'/>);
        });

        expect(mockDispatch).not.toHaveBeenCalled();
        expect(result).toEqual({attributes: mockAttributes, loading: false});
    });
});
