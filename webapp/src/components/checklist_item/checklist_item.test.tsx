// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React, {act} from 'react';
import renderer from 'react-test-renderer';
import {ClientError} from '@mattermost/client';

import {emptyChecklistItem} from 'src/types/playbook';

import HoverMenuDefault from './hover_menu';
import Command from './command';
import {ChecklistItem} from './checklist_item';

jest.mock('./task_timing', () => ({
    __esModule: true,
    default: () => null,
}));

jest.mock('./hover_menu', () => ({
    __esModule: true,
    default: jest.fn(() => null),
    HoverMenu: 'div',
}));

jest.mock('react-intl', () => {
    const reactIntl = jest.requireActual('react-intl');
    const intl = reactIntl.createIntl({locale: 'en'});
    return {
        ...reactIntl,
        useIntl: () => intl,
    };
});

jest.mock('react-use', () => ({
    useUpdateEffect: jest.fn(),
}));

jest.mock('src/hooks/playbooks', () => ({
    useUpdateRunItemTaskActions: jest.fn(() => ({updateRunTaskActions: jest.fn()})),
}));

jest.mock('src/hooks/redux', () => ({
    useAppSelector: jest.fn(() => false),
}));

jest.mock('src/client', () => ({
    setAssignee: jest.fn(async () => ({})),
    setAssigneeOnlyComplete: jest.fn(async () => ({})),
    setRoleAssignee: jest.fn(async () => ({})),
    setPropertyUserAssignee: jest.fn(async () => ({})),
    setGroupAssignee: jest.fn(async () => ({})),
    clientEditChecklistItem: jest.fn(),
    clientAddChecklistItem: jest.fn(),
    clientSetChecklistItemCommand: jest.fn(),
    setDueDate: jest.fn(async () => ({})),
    setChecklistItemState: jest.fn(),
}));

const mockToasterAdd = jest.fn();
const mockSaveButtons: {onSave?: () => Promise<boolean> | boolean; saveDisabled?: boolean} = {};
const mockTitle: {
    onSaveAndAddNew?: () => Promise<void> | void;
    disabled?: boolean;
    editingItem?: boolean;
} = {};
const mockDescription: {disabled?: boolean} = {};
jest.mock('src/components/backstage/toast_banner', () => ({
    useToaster: jest.fn(() => ({add: mockToasterAdd})),
}));

jest.mock('src/components/backstage/toast', () => ({
    ToastStyle: {Failure: 'failure'},
}));

jest.mock('src/hooks', () => ({
    useProfilesInTeam: jest.fn(() => []),
    useProfilesForRun: jest.fn(() => []),
    useGroupsInTeam: jest.fn(() => []),
}));

jest.mock('src/hooks/redux', () => ({
    useAppSelector: () => 'current-user-id',
}));

jest.mock('src/components/checklists/assignee_dropdown', () => ({
    __esModule: true,
    default: () => null,
}));

jest.mock('src/utils/condition_format', () => ({
    formatConditionExpr: jest.fn(() => ''),
}));

jest.mock('src/components/profile/profile_selector', () => ({
    __esModule: true,
    default: () => null,
}));

jest.mock('./task_actions', () => ({
    __esModule: true,
    default: () => null,
}));

jest.mock('./task_actions_modal', () => ({
    haveAtleastOneEnabledAction: jest.fn(() => false),
}));

jest.mock('./title', () => ({
    __esModule: true,
    default: (props: {onSaveAndAddNew?: () => Promise<void> | void; disabled?: boolean; editingItem?: boolean}) => {
        mockTitle.onSaveAndAddNew = props.onSaveAndAddNew;
        mockTitle.disabled = props.disabled;
        mockTitle.editingItem = props.editingItem;
        return null;
    },
}));

jest.mock('./description', () => ({
    __esModule: true,
    default: (props: {disabled?: boolean}) => {
        mockDescription.disabled = props.disabled;
        return null;
    },
}));

jest.mock('@mattermost/shared/components/tooltip', () => ({
    WithTooltip: ({children, title}: {children: React.ReactNode; title: string}) => (
        <div
            data-testid='with-tooltip'
            data-title={title}
        >
            {children}
        </div>
    ),
}));

jest.mock('./inputs', () => ({
    CancelSaveButtons: (props: {onSave: () => Promise<boolean> | boolean; saveDisabled?: boolean}) => {
        mockSaveButtons.onSave = props.onSave;
        mockSaveButtons.saveDisabled = props.saveDisabled;
        return null;
    },
    CheckBoxButton: ({disabled}: {disabled?: boolean}) => (
        <input
            data-testid='checklist-item-checkbox'
            type='checkbox'
            disabled={disabled}
        />
    ),
}));

jest.mock('./duedate', () => ({
    DueDateButton: () => null,
}));

jest.mock('./command', () => ({
    __esModule: true,
    default: jest.fn(() => null),
}));

jest.mock('./condition_indicator', () => ({
    __esModule: true,
    default: () => null,
}));

jest.mock('./checked_chip', () => ({
    __esModule: true,
    ...jest.requireActual('./checked_chip'),
    default: () => null,
}));

const MockHoverMenu = HoverMenuDefault as unknown as jest.Mock;
const MockCommand = Command as unknown as jest.Mock;

const makeItem = (overrides = {}) => ({...emptyChecklistItem(), ...overrides});

const renderItem = (overrides = {}) => renderer.create(
    <ChecklistItem
        checklistItem={makeItem()}
        checklistNum={0}
        itemNum={0}
        dragging={false}
        readOnly={false}
        collapsibleDescription={false}
        newItem={false}
        participantUserIds={[]}
        {...overrides}
    />,
);

describe('ChecklistItem › onExtraOptionSelected', () => {
    beforeEach(() => {
        MockHoverMenu.mockClear();
        mockToasterAdd.mockClear();
    });

    it('role:owner sets assignee_type=owner and clears assignee_id and assignee_property_field_id', async () => {
        const onUpdateChecklistItem = jest.fn();
        renderItem({onUpdateChecklistItem});

        const {onExtraOptionSelected} = MockHoverMenu.mock.calls[0][0];

        await act(async () => {
            await onExtraOptionSelected('role:owner');
        });

        expect(onUpdateChecklistItem).toHaveBeenCalledWith(expect.objectContaining({
            assignee_type: 'owner',
            assignee_id: '',
            assignee_property_field_id: '',
        }));
    });

    it('role:creator sets assignee_type=creator', async () => {
        const onUpdateChecklistItem = jest.fn();
        renderItem({onUpdateChecklistItem});

        const {onExtraOptionSelected} = MockHoverMenu.mock.calls[0][0];

        await act(async () => {
            await onExtraOptionSelected('role:creator');
        });

        expect(onUpdateChecklistItem).toHaveBeenCalledWith(expect.objectContaining({
            assignee_type: 'creator',
            assignee_id: '',
            assignee_property_field_id: '',
        }));
    });

    it('property_user:field-id sets assignee_type=property_user and assignee_property_field_id', async () => {
        const onUpdateChecklistItem = jest.fn();
        renderItem({onUpdateChecklistItem});

        const {onExtraOptionSelected} = MockHoverMenu.mock.calls[0][0];

        await act(async () => {
            await onExtraOptionSelected('property_user:field-abc-123');
        });

        expect(onUpdateChecklistItem).toHaveBeenCalledWith(expect.objectContaining({
            assignee_type: 'property_user',
            assignee_property_field_id: 'field-abc-123',
            assignee_id: '',
        }));
    });

    it('group:group-id sets assignee_type=group and assignee_group_id and clears user/property/lock', async () => {
        const onUpdateChecklistItem = jest.fn();
        renderItem({onUpdateChecklistItem});

        const {onExtraOptionSelected} = MockHoverMenu.mock.calls[0][0];

        await act(async () => {
            await onExtraOptionSelected('group:group-xyz');
        });

        expect(onUpdateChecklistItem).toHaveBeenCalledWith(expect.objectContaining({
            assignee_type: 'group',
            assignee_group_id: 'group-xyz',
            assignee_id: '',
            assignee_property_field_id: '',
            assignee_only_complete: false,
        }));
    });

    it('calls setGroupAssignee in run mode when a group is selected', async () => {
        const {setGroupAssignee} = jest.requireMock('src/client');
        (setGroupAssignee as jest.Mock).mockClear();

        renderItem({playbookRunId: 'run-1'});

        const {onExtraOptionSelected} = MockHoverMenu.mock.calls[0][0];

        await act(async () => {
            await onExtraOptionSelected('group:group-xyz');
        });

        expect(setGroupAssignee).toHaveBeenCalledWith('run-1', 0, 0, 'group-xyz');
    });

    it('shows failure toast when setRoleAssignee throws in run mode', async () => {
        const {setRoleAssignee} = jest.requireMock('src/client');
        (setRoleAssignee as jest.Mock).mockRejectedValueOnce(new Error('network error'));

        renderItem({playbookRunId: 'run-1'});

        const {onExtraOptionSelected} = MockHoverMenu.mock.calls[0][0];

        await act(async () => {
            await onExtraOptionSelected('role:owner');
        });

        expect(mockToasterAdd).toHaveBeenCalledWith(expect.objectContaining({
            toastStyle: 'failure',
        }));
    });
});

describe('ChecklistItem › assignee_only_complete checkbox', () => {
    const findCheckbox = (component: renderer.ReactTestRenderer) => {
        const nodes = component.root.findAll(
            (node) => node.props['data-testid'] === 'checklist-item-checkbox',
        );
        expect(nodes.length).toBeGreaterThan(0);
        return nodes[0];
    };

    it('disables checkbox for non-assignee when locked', () => {
        const component = renderItem({
            playbookRunId: 'run-1',
            checklistItem: makeItem({
                assignee_id: 'other-user',
                assignee_only_complete: true,
            }),
        });

        expect(findCheckbox(component).props.disabled).toBe(true);
        const tooltips = component.root.findAllByProps({'data-testid': 'with-tooltip'});
        expect(tooltips.some((node) => node.props['data-title'] === 'Only the assignee can complete the task')).toBe(true);
    });

    it('allows assignee to complete when locked', () => {
        const component = renderItem({
            playbookRunId: 'run-1',
            checklistItem: makeItem({
                assignee_id: 'current-user-id',
                assignee_only_complete: true,
            }),
        });

        expect(findCheckbox(component).props.disabled).toBe(false);
        expect(component.root.findAllByProps({'data-testid': 'with-tooltip'})).toHaveLength(0);
    });

    it('allows anyone when locked but unassigned', () => {
        const component = renderItem({
            playbookRunId: 'run-1',
            checklistItem: makeItem({
                assignee_id: '',
                assignee_only_complete: true,
            }),
        });

        expect(findCheckbox(component).props.disabled).toBe(false);
        expect(component.root.findAllByProps({'data-testid': 'with-tooltip'})).toHaveLength(0);
    });

    it('allows assignee edits when locked but unassigned', () => {
        MockHoverMenu.mockClear();
        renderItem({
            playbookRunId: 'run-1',
            runOwnerId: 'run-owner-id',
            checklistItem: makeItem({
                assignee_id: '',
                assignee_only_complete: true,
            }),
        });

        expect(MockHoverMenu.mock.calls[0][0].assigneeEditable).toBe(true);
        expect(MockHoverMenu.mock.calls[0][0].assigneeDisabledReason).toBeUndefined();
    });

    it('disables assignee edits for non-owner non-assignee when locked', () => {
        MockHoverMenu.mockClear();
        renderItem({
            playbookRunId: 'run-1',
            runOwnerId: 'run-owner-id',
            checklistItem: makeItem({
                assignee_id: 'other-user',
                assignee_only_complete: true,
            }),
        });

        expect(MockHoverMenu.mock.calls[0][0].assigneeEditable).toBe(false);
        expect(MockHoverMenu.mock.calls[0][0].assigneeDisabledReason).toBe(
            'Only the assignee or run owner can change the assignee',
        );
    });

    it('allows run owner to edit assignee when locked', () => {
        MockHoverMenu.mockClear();
        renderItem({
            playbookRunId: 'run-1',
            runOwnerId: 'current-user-id',
            checklistItem: makeItem({
                assignee_id: 'other-user',
                assignee_only_complete: true,
            }),
        });

        expect(MockHoverMenu.mock.calls[0][0].assigneeEditable).toBe(true);
        expect(MockHoverMenu.mock.calls[0][0].assigneeDisabledReason).toBeUndefined();
    });

    it('allows assignee to edit assignee when locked', () => {
        MockHoverMenu.mockClear();
        renderItem({
            playbookRunId: 'run-1',
            runOwnerId: 'run-owner-id',
            checklistItem: makeItem({
                assignee_id: 'current-user-id',
                assignee_only_complete: true,
            }),
        });

        expect(MockHoverMenu.mock.calls[0][0].assigneeEditable).toBe(true);
    });
});

describe('ChecklistItem › assigned while blocked', () => {
    const waitingOn = (component: renderer.ReactTestRenderer) => component.root.findAll((node) => typeof node.type === 'string' && node.props['data-testid'] === 'task-waiting-on');
    const handback = {assignee_id: 'current-user-id', assignee_type: '', assignee_property_field_id: ''};

    it('labels the blocker as the person the task is waiting on', () => {
        const component = renderItem({
            playbookRunId: 'run-1',
            checklistItem: makeItem({state: 'blocked', assignee_id: 'blocker', block_handback: handback}),
        });

        expect(waitingOn(component)).toHaveLength(1);
    });

    it('shows no label when the assignee was not changed by blocking', () => {
        const component = renderItem({
            playbookRunId: 'run-1',
            checklistItem: makeItem({state: 'blocked', assignee_id: 'blocker'}),
        });

        expect(waitingOn(component)).toHaveLength(0);
    });

    it('lets the previous assignee finish a task locked to its assignee', () => {
        const component = renderItem({
            playbookRunId: 'run-1',
            checklistItem: makeItem({state: 'blocked', assignee_id: 'blocker', assignee_only_complete: true, block_handback: handback}),
        });

        const checkbox = component.root.findAll((node) => node.props['data-testid'] === 'checklist-item-checkbox')[0];
        expect(checkbox.props.disabled).toBe(false);
    });
});

describe('ChecklistItem › command variables', () => {
    it('passes property field names through to Command', () => {
        MockCommand.mockClear();
        renderItem({
            checklistItem: makeItem({command: '/echo {Zone}'}),
            propertyFields: [{
                id: 'field-1',
                name: 'Zone',
                type: 'text',
                target_type: 'playbook',
                attrs: {visibility: 'when_set', sort_order: 0, options: null},
            }],
        });

        expect(MockCommand.mock.calls[0][0].fieldNames).toEqual(['Zone']);
    });

    it('reverts a rejected run command and shows the server message', async () => {
        const {clientSetChecklistItemCommand} = jest.requireMock('src/client');
        (clientSetChecklistItemCommand as jest.Mock).mockRejectedValueOnce(new ClientError('http://localhost', {
            message: 'variables are not allowed in the command name: {OWNER}',
            status_code: 400,
        }));
        mockToasterAdd.mockClear();
        MockCommand.mockClear();
        renderItem({
            playbookRunId: 'run-1',
            checklistItem: makeItem({command: '/echo hi'}),
        });

        await act(async () => {
            await MockCommand.mock.calls[0][0].onChangeCommand('/{OWNER} hi');
        });

        expect(mockToasterAdd).toHaveBeenCalledWith(expect.objectContaining({
            content: 'variables are not allowed in the command name: {OWNER}',
            toastStyle: 'failure',
        }));
        expect(MockCommand.mock.calls[MockCommand.mock.calls.length - 1][0].command).toBe('/echo hi');
    });

    it('keeps the task open and restores the command when saving the task is rejected', async () => {
        const {clientSetChecklistItemCommand, clientEditChecklistItem} = jest.requireMock('src/client');
        (clientSetChecklistItemCommand as jest.Mock).mockResolvedValueOnce({});
        (clientEditChecklistItem as jest.Mock).mockRejectedValueOnce(new ClientError('http://localhost', {
            message: 'variables are not allowed in the command name: {SEQ}',
            status_code: 400,
        }));
        mockToasterAdd.mockClear();
        MockCommand.mockClear();
        MockHoverMenu.mockClear();
        renderItem({
            playbookRunId: 'run-1',
            checklistItem: makeItem({command: '/echo hi', title: 'Check logs'}),
        });

        await act(async () => {
            MockHoverMenu.mock.calls[0][0].onEdit();
        });
        await act(async () => {
            await MockCommand.mock.calls[MockCommand.mock.calls.length - 1][0].onChangeCommand('/{SEQ} hello');
        });
        mockToasterAdd.mockClear();
        await act(async () => {
            await mockSaveButtons.onSave?.();
        });

        expect(clientEditChecklistItem).toHaveBeenCalledWith('run-1', 0, 0, expect.objectContaining({
            title: 'Check logs',
            command: '/{SEQ} hello',
        }));
        expect(mockToasterAdd).toHaveBeenCalledWith(expect.objectContaining({
            content: 'variables are not allowed in the command name: {SEQ}',
        }));
        expect(MockCommand.mock.calls[MockCommand.mock.calls.length - 1][0].command).toBe('/echo hi');
        expect(mockSaveButtons.onSave).toEqual(expect.any(Function));
    });
});

describe('ChecklistItem › adding a run task', () => {
    const client = () => jest.requireMock('src/client').clientAddChecklistItem as jest.Mock;

    beforeEach(() => {
        client().mockReset();
        mockToasterAdd.mockClear();
        mockSaveButtons.onSave = undefined;
        mockSaveButtons.saveDisabled = undefined;
        mockTitle.onSaveAndAddNew = undefined;
    });

    it('disables save and ignores a second click while the add is in flight', async () => {
        const resolveAdd: Array<(value?: unknown) => void> = [];
        client().mockImplementation(() => new Promise((resolve) => {
            resolveAdd[0] = resolve;
        }));
        const cancelAddingItem = jest.fn();
        renderItem({
            newItem: true,
            playbookRunId: 'run-1',
            cancelAddingItem,
            checklistItem: makeItem({title: 'Notify'}),
        });

        expect(mockSaveButtons.saveDisabled).toBe(false);
        let pending: Promise<boolean | void> = Promise.resolve();
        await act(async () => {
            pending = Promise.resolve(mockSaveButtons.onSave?.());
            await Promise.resolve();
        });

        expect(client()).toHaveBeenCalledTimes(1);
        expect(mockSaveButtons.saveDisabled).toBe(true);
        expect(mockTitle.disabled).toBe(true);
        expect(mockDescription.disabled).toBe(true);
        await act(async () => {
            await mockSaveButtons.onSave?.();
        });
        expect(client()).toHaveBeenCalledTimes(1);
        expect(cancelAddingItem).not.toHaveBeenCalled();

        await act(async () => {
            resolveAdd[0]?.();
            await pending;
        });
        expect(cancelAddingItem).toHaveBeenCalledTimes(1);
    });

    it('opens the next draft only after the add succeeds', async () => {
        const order: string[] = [];
        const resolveAdd: Array<(value?: unknown) => void> = [];
        client().mockImplementation(() => new Promise((resolve) => {
            resolveAdd[0] = resolve;
        }));
        const cancelAddingItem = jest.fn(() => {
            order.push('cancel');
        });
        const onSaveAndAddNew = jest.fn(() => {
            order.push('add-new');
        });
        renderItem({
            newItem: true,
            playbookRunId: 'run-1',
            cancelAddingItem,
            onSaveAndAddNew,
            checklistItem: makeItem({title: 'Notify'}),
        });

        let pending: Promise<void> = Promise.resolve();
        await act(async () => {
            pending = Promise.resolve(mockTitle.onSaveAndAddNew?.());
            await Promise.resolve();
        });
        expect(client()).toHaveBeenCalledTimes(1);
        expect(onSaveAndAddNew).not.toHaveBeenCalled();
        expect(cancelAddingItem).not.toHaveBeenCalled();

        await act(async () => {
            resolveAdd[0]?.();
            await pending;
        });
        expect(order).toEqual(['cancel', 'add-new']);
    });

    it('keeps the draft and skips the next task when the add is rejected', async () => {
        client().mockRejectedValueOnce(new ClientError('http://localhost', {
            message: 'variables are not allowed in the command name: {SEQ}',
            status_code: 400,
        }));
        const cancelAddingItem = jest.fn();
        const onSaveAndAddNew = jest.fn();
        renderItem({
            newItem: true,
            playbookRunId: 'run-1',
            cancelAddingItem,
            onSaveAndAddNew,
            checklistItem: makeItem({title: 'Notify', command: '/{SEQ} hello'}),
        });

        await act(async () => {
            await mockTitle.onSaveAndAddNew?.();
        });

        expect(mockToasterAdd).toHaveBeenCalledWith(expect.objectContaining({
            content: 'variables are not allowed in the command name: {SEQ}',
            toastStyle: 'failure',
        }));
        expect(cancelAddingItem).not.toHaveBeenCalled();
        expect(onSaveAndAddNew).not.toHaveBeenCalled();
        expect(mockSaveButtons.saveDisabled).toBe(false);
        expect(mockTitle.disabled).toBe(false);
        expect(mockDescription.disabled).toBe(false);
        expect(mockSaveButtons.onSave).toEqual(expect.any(Function));
    });
});

describe('ChecklistItem › editing a run task', () => {
    const client = () => jest.requireMock('src/client').clientEditChecklistItem as jest.Mock;

    beforeEach(() => {
        client().mockReset();
        mockToasterAdd.mockClear();
        MockHoverMenu.mockClear();
        mockSaveButtons.onSave = undefined;
        mockSaveButtons.saveDisabled = undefined;
        mockTitle.disabled = undefined;
        mockTitle.editingItem = undefined;
        mockDescription.disabled = undefined;
    });

    const startEditing = async () => {
        renderItem({
            playbookRunId: 'run-1',
            checklistItem: makeItem({title: 'Check logs', description: 'first', command: '/echo hi'}),
        });
        await act(async () => {
            MockHoverMenu.mock.calls[0][0].onEdit();
        });
    };

    it('disables the draft and ignores a second save while the edit is in flight', async () => {
        const resolveEdit: Array<(value?: unknown) => void> = [];
        client().mockImplementation(() => new Promise((resolve) => {
            resolveEdit[0] = resolve;
        }));
        await startEditing();

        let pending: Promise<boolean | void> = Promise.resolve();
        await act(async () => {
            pending = Promise.resolve(mockSaveButtons.onSave?.());
            await Promise.resolve();
        });

        expect(client()).toHaveBeenCalledTimes(1);
        expect(mockSaveButtons.saveDisabled).toBe(true);
        expect(mockTitle.disabled).toBe(true);
        expect(mockTitle.editingItem).toBe(true);
        expect(mockDescription.disabled).toBe(true);
        expect(MockCommand.mock.calls[MockCommand.mock.calls.length - 1][0].disabled).toBe(true);
        await act(async () => {
            await mockSaveButtons.onSave?.();
        });
        expect(client()).toHaveBeenCalledTimes(1);

        await act(async () => {
            resolveEdit[0]?.();
            await pending;
        });
        expect(mockTitle.editingItem).toBe(false);
    });

    it('clears the lock and keeps the draft when the edit is rejected', async () => {
        client().mockRejectedValueOnce(new ClientError('http://localhost', {
            message: 'variables are not allowed in the command name: {SEQ}',
            status_code: 400,
        }));
        await startEditing();
        await act(async () => {
            await MockCommand.mock.calls[MockCommand.mock.calls.length - 1][0].onChangeCommand('/{SEQ} hello');
        });
        mockToasterAdd.mockClear();

        await act(async () => {
            await mockSaveButtons.onSave?.();
        });

        expect(mockToasterAdd).toHaveBeenCalledWith(expect.objectContaining({
            content: 'variables are not allowed in the command name: {SEQ}',
            toastStyle: 'failure',
        }));
        expect(mockTitle.editingItem).toBe(true);
        expect(mockTitle.disabled).toBe(false);
        expect(mockDescription.disabled).toBe(false);
        expect(mockSaveButtons.saveDisabled).toBe(false);
        expect(mockSaveButtons.onSave).toEqual(expect.any(Function));
        expect(MockCommand.mock.calls[MockCommand.mock.calls.length - 1][0].command).toBe('/echo hi');
    });
});
