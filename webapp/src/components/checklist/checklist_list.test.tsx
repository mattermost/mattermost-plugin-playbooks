// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React from 'react';
import renderer, {act} from 'react-test-renderer';

import {emptyChecklistItem} from 'src/types/playbook';
import {publishPropertyFieldRename} from 'src/property_field_rename';

import ChecklistList from './checklist_list';

// --- Mocks ---

jest.mock('react-intl', () => {
    const reactIntl = jest.requireActual('react-intl');
    const intl = reactIntl.createIntl({locale: 'en'});
    return {
        ...reactIntl,
        useIntl: () => intl,
    };
});

jest.mock('@hello-pangea/dnd', () => ({
    DragDropContext: ({children}: any) => children,
    Droppable: ({children}: any) => children({droppableProps: {}, innerRef: jest.fn(), placeholder: null}, {}),
    Draggable: ({children}: any) => children({draggableProps: {style: {}}, dragHandleProps: {}, innerRef: jest.fn()}, {isDragging: false}),
}));

jest.mock('@floating-ui/react', () => ({
    FloatingPortal: ({children}: any) => children,
}));

jest.mock('src/hooks/redux', () => ({
    useAppDispatch: jest.fn(() => jest.fn()),
}));

jest.mock('src/graphql/hooks', () => ({
    useUpdatePlaybook: jest.fn(() => jest.fn()),
}));

jest.mock('src/components/backstage/toast_banner', () => ({
    useToaster: () => ({add: jest.fn()}),
}));

const mockUsePlaybookAttributes = jest.fn();
const mockSetPlaybook = jest.fn();
const mockSetPlaybookLocal = jest.fn();
jest.mock('src/hooks', () => ({
    usePlaybookAttributes: (...args: any[]) => mockUsePlaybookAttributes(...args),
    useProxyState: (val: any) => [val, mockSetPlaybook, mockSetPlaybookLocal],
}));

jest.mock('src/hooks/bulk_actions', () => ({
    useBulkActions: jest.fn(() => ({
        selectedItems: new Map(),
        selectedItemKeysSet: new Set(),
        effectiveBulkMode: false,
        onItemSelect: jest.fn(),
        handleBulkAssign: jest.fn(),
        handleBulkDueDate: jest.fn(),
        handleBulkDelete: jest.fn(),
        handleBulkAddToCondition: jest.fn(),
        clearSelection: jest.fn(),
    })),
}));

jest.mock('src/hooks/conditions', () => ({
    usePlaybookConditions: jest.fn(() => ({conditions: [], createCondition: jest.fn()})),
}));

jest.mock('src/actions', () => ({
    conditionCreated: jest.fn(),
    conditionDeleted: jest.fn(),
    conditionUpdated: jest.fn(),
    playbookRunUpdated: jest.fn(),
}));

jest.mock('src/client', () => ({
    clientAddChecklist: jest.fn(),
    clientDeleteChecklist: jest.fn(),
    clientMoveChecklist: jest.fn(),
    clientMoveChecklistItem: jest.fn(),
    deletePlaybookCondition: jest.fn(),
    updatePlaybookCondition: jest.fn(),
    clientFetchPlaybook: jest.fn(() => Promise.resolve(null)),
}));

jest.mock('src/utils', () => ({
    getDistinctAssignees: jest.fn(() => []),
}));

jest.mock('./collapsible_checklist', () => ({
    __esModule: true,
    default: ({children}: any) => <div>{children}</div>,
    ChecklistInputComponent: () => null,
    TitleHelpTextWrapper: () => null,
}));

jest.mock('./multi_select_action_bar', () => ({__esModule: true, default: () => null}));

jest.mock('src/components/checklist_item/checklist_item', () => ({
    ButtonsFormat: {Compact: 'compact'},
}));

jest.mock('src/graphql/generated/graphql', () => ({
    PlaybookRunType: {ChannelChecklist: 'channel_checklist'},
    RunStatus: {Finished: 'Finished', InProgress: 'InProgress'},
}));

let capturedProps: any = null;
jest.mock('./generic_checklist', () => ({
    __esModule: true,
    default: (props: any) => {
        capturedProps = props;
        return null;
    },
    generateKeys: (titles: string[]) => titles.map((_, i) => String(i)),
}));

// --- Fixtures ---

const userField = {
    id: 'field-user-1',
    name: 'Manager',
    type: 'user',
    target_id: 'pb-1',
    target_type: 'playbook' as const,
    attrs: {visibility: 'public' as any, sort_order: 0, options: null},
    create_at: 0,
    update_at: 0,
    delete_at: 0,
};

const makeRun = (overrides = {}) => ({
    id: 'run-1',
    playbook_id: 'pb-1',
    current_status: 'InProgress',
    checklists: [{title: 'Stage 1', items: [emptyChecklistItem()]}],
    property_fields: undefined,
    ...overrides,
} as any);

const makePlaybook = (overrides = {}) => ({
    id: 'pb-1',
    delete_at: 0,
    checklists: [{title: 'Stage 1', items: [emptyChecklistItem()]}],
    ...overrides,
} as any);

let tree: renderer.ReactTestRenderer | null = null;
const renderList = (props: any = {}) => {
    tree?.unmount();
    act(() => {
        tree = renderer.create(
            <ChecklistList
                isReadOnly={false}
                checklistsCollapseState={{}}
                onChecklistCollapsedStateChange={jest.fn()}
                onEveryChecklistCollapsedStateChange={jest.fn()}
                {...props}
            />,
        );
    });
    return tree!;
};

// --- Tests ---

describe('ChecklistList propertyFields resolution', () => {
    beforeEach(() => {
        capturedProps = null;
        jest.clearAllMocks();
    });

    afterEach(() => {
        tree?.unmount();
        tree = null;
    });

    it('run mode with no run property_fields: passes empty array to GenericChecklist (never substitutes playbook fields)', () => {
        mockUsePlaybookAttributes.mockReturnValue([userField]);

        renderList({playbookRun: makeRun()});

        expect(mockUsePlaybookAttributes).toHaveBeenCalledWith('');
        expect(capturedProps?.propertyFields).toEqual([]);
    });

    it('run mode with run property_fields present: run-level fields take precedence over fetched playbook fields', () => {
        const runLevelField = {...userField, id: 'run-field-1'};
        const differentField = {...userField, id: 'playbook-field-99'};
        mockUsePlaybookAttributes.mockReturnValue([differentField]);

        renderList({playbookRun: makeRun({property_fields: [runLevelField]})});

        expect(capturedProps?.propertyFields).toEqual([runLevelField]);
    });

    it('template mode: uses playbook.id to fetch and passes result to GenericChecklist', () => {
        mockUsePlaybookAttributes.mockReturnValue([userField]);

        renderList({playbook: makePlaybook()});

        expect(mockUsePlaybookAttributes).toHaveBeenCalledWith('pb-1');
        expect(capturedProps?.propertyFields).toEqual([userField]);
    });

    it('does not save checklist commands when only the property name changes', () => {
        const zone = {...userField, id: 'field-zone', name: 'Zone'};
        const playbook = makePlaybook({
            checklists: [{
                title: 'Stage 1',
                items: [{...emptyChecklistItem(), command: '/echo {Zone}'}],
            }],
        });
        mockUsePlaybookAttributes.mockReturnValue([zone]);
        renderList({playbook});

        mockUsePlaybookAttributes.mockReturnValue([{...zone, name: 'Severity'}]);
        act(() => {
            tree?.update(
                <ChecklistList
                    playbook={playbook}
                    isReadOnly={false}
                    checklistsCollapseState={{}}
                    onChecklistCollapsedStateChange={jest.fn()}
                    onEveryChecklistCollapsedStateChange={jest.fn()}
                />,
            );
        });

        expect(mockSetPlaybook).not.toHaveBeenCalled();
    });

    it('saves a local command rewrite when the server did not, including $ in the new name', () => {
        const playbook = makePlaybook({
            checklists: [{
                title: 'Stage 1',
                items: [{...emptyChecklistItem(), command: '/echo {Zone}'}],
            }],
        });
        renderList({playbook});

        act(() => {
            publishPropertyFieldRename({
                playbookId: 'pb-1',
                fieldId: 'field-zone',
                oldName: 'Zone',
                newName: 'Cost $& x',
                commandsRewritten: false,
            });
        });

        expect(mockSetPlaybook).toHaveBeenCalledTimes(1);
        expect(mockSetPlaybook.mock.calls[0][0].checklists[0].items[0].command).toBe('/echo {Cost $& x}');
    });

    it('rewrites the local draft without saving when the server already rewrote the commands', () => {
        const playbook = makePlaybook({
            checklists: [{
                title: 'Stage 1',
                items: [{...emptyChecklistItem(), command: '/echo {Zone}'}],
            }],
        });
        renderList({playbook});

        act(() => {
            publishPropertyFieldRename({
                playbookId: 'pb-1',
                fieldId: 'field-zone',
                oldName: 'Zone',
                newName: 'Severity',
                commandsRewritten: true,
            });
        });

        expect(mockSetPlaybook).not.toHaveBeenCalled();
        expect(mockSetPlaybookLocal).toHaveBeenCalledTimes(1);
        expect(mockSetPlaybookLocal.mock.calls[0][0].checklists[0].items[0].command).toBe('/echo {Severity}');
    });

    it('does not touch the draft when the rewritten commands already match', () => {
        const playbook = makePlaybook({
            checklists: [{
                title: 'Stage 1',
                items: [{...emptyChecklistItem(), command: '/echo hi'}],
            }],
        });
        renderList({playbook});

        act(() => {
            publishPropertyFieldRename({
                playbookId: 'pb-1',
                fieldId: 'field-zone',
                oldName: 'Zone',
                newName: 'Severity',
                commandsRewritten: true,
            });
        });

        expect(mockSetPlaybook).not.toHaveBeenCalled();
        expect(mockSetPlaybookLocal).not.toHaveBeenCalled();
    });

    it('does not save a rename for a different playbook', () => {
        const playbook = makePlaybook({
            checklists: [{
                title: 'Stage 1',
                items: [{...emptyChecklistItem(), command: '/echo {Zone}'}],
            }],
        });
        renderList({playbook});

        act(() => {
            publishPropertyFieldRename({
                playbookId: 'other-playbook',
                fieldId: 'field-zone',
                oldName: 'Zone',
                newName: 'Severity',
                commandsRewritten: false,
            });
        });

        expect(mockSetPlaybook).not.toHaveBeenCalled();
    });
});
