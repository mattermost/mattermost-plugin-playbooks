// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React from 'react';
import {IntlProvider} from 'react-intl';
import {
    act,
    fireEvent,
    render,
    screen,
} from '@testing-library/react';

import {PropertyFieldType} from 'src/types/properties';

import PlaybookProperties from './playbook_properties';

const mockDispatch = jest.fn();
const mockRefetch = jest.fn();

jest.mock('src/hooks/redux', () => ({useAppDispatch: () => mockDispatch}));
jest.mock('src/hooks/playbooks', () => ({
    usePlaybook: () => [{id: 'pb-1', delete_at: 0}, {loading: false, error: null, refetch: mockRefetch}],
}));
jest.mock('src/hooks', () => ({usePlaybookAttributes: () => mockProperties}));
jest.mock('src/components/backstage/toast_banner', () => ({useToaster: () => ({add: jest.fn()})}));
jest.mock('src/actions', () => ({
    addPlaybookPropertyFieldAction: jest.fn(() => 'add-action'),
    deletePlaybookPropertyFieldAction: jest.fn(() => 'delete-action'),
    updatePlaybookPropertyFieldAction: jest.fn(() => 'update-action'),
    reorderPlaybookPropertyFieldsAction: jest.fn(() => 'reorder-action'),
}));

let mockNextName = 'Severity';

jest.mock('./property_name_input', () => ({
    __esModule: true,
    default: ({field, updateField}: {field: {name: string}; updateField: (field: unknown) => void}) => (
        <button
            data-testid='rename-field'
            onClick={() => updateField({...field, name: mockNextName})}
        />
    ),
}));
jest.mock('./property_values_input', () => () => null);
jest.mock('./property_type_selector', () => () => null);
jest.mock('./property_dot_menu', () => () => null);
jest.mock('./empty_state', () => ({__esModule: true, default: () => null}));
jest.mock('src/components/widgets/generic_modal', () => ({__esModule: true, default: () => null}));
jest.mock('@mattermost/compass-icons/components', () => ({
    AccountOutlineIcon: () => null,
    ChevronDownCircleOutlineIcon: () => null,
    FormatListBulletedIcon: () => null,
    LinkVariantIcon: () => null,
    MenuVariantIcon: () => null,
}));
jest.mock('@hello-pangea/dnd', () => ({
    DragDropContext: ({children}: {children: React.ReactNode}) => <>{children}</>,
    Droppable: ({children}: {children: (provided: any) => React.ReactNode}) => (
        <>{children({droppableProps: {}, innerRef: () => null, placeholder: null})}</>
    ),
    Draggable: ({children}: {children: (provided: any) => React.ReactNode}) => (
        <>{children({draggableProps: {}, dragHandleProps: {}, innerRef: () => null})}</>
    ),
}));

const mockProperties = [{
    id: 'prop-1',
    name: 'Zone',
    type: PropertyFieldType.Text,
    attrs: {visibility: 'when_set', sort_order: 0, options: null},
}];

const renderProperties = () => render(
    <IntlProvider locale='en'>
        <PlaybookProperties
            playbookID='pb-1'
            canEdit={true}
        />
    </IntlProvider>,
);

describe('PlaybookProperties rename', () => {
    beforeEach(() => {
        jest.clearAllMocks();
        mockDispatch.mockResolvedValue(undefined);
        mockRefetch.mockResolvedValue({});
        mockNextName = 'Severity';
    });

    it('refetches the playbook after a field is renamed', async () => {
        renderProperties();

        await act(async () => {
            fireEvent.click(screen.getByTestId('rename-field'));
        });

        expect(mockDispatch).toHaveBeenCalled();
        expect(mockRefetch).toHaveBeenCalledTimes(1);
    });

    it('does not refetch when the field name is unchanged', async () => {
        mockNextName = 'Zone';
        renderProperties();

        await act(async () => {
            fireEvent.click(screen.getByTestId('rename-field'));
        });

        expect(mockDispatch).toHaveBeenCalled();
        expect(mockRefetch).not.toHaveBeenCalled();
    });
});
