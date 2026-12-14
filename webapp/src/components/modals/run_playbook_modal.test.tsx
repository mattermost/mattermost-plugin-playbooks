// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

/* eslint-disable formatjs/no-literal-string-in-jsx */

import React, {act} from 'react';
import renderer from 'react-test-renderer';

// Mock heavy external dependencies
jest.mock('src/graphql_client', () => ({
    getPlaybooksGraphQLClient: jest.fn(() => ({})),
}));

jest.mock('@apollo/client', () => ({
    ApolloProvider: ({children}: {children: React.ReactNode}) => <>{children}</>,
}));

jest.mock('react-intl', () => {
    const reactIntl = jest.requireActual('react-intl');
    const intl = reactIntl.createIntl({locale: 'en', defaultLocale: 'en'});

    // Extract plain text from a defaultMessage that may be a pre-compiled AST (array of
    // {type, value} nodes produced by the formatjs babel plugin with ast:true) or a plain string.
    const extractText = (defaultMessage: any): string => {
        if (typeof defaultMessage === 'string') {
            return defaultMessage;
        }
        if (Array.isArray(defaultMessage)) {
            return defaultMessage.map((node: any) => (typeof node === 'object' && node !== null ? String(node.value ?? '') : String(node))).join('');
        }
        return '';
    };

    return {
        ...reactIntl,
        useIntl: () => intl,
        FormattedMessage: ({defaultMessage}: {defaultMessage: any}) => <span>{extractText(defaultMessage)}</span>,
    };
});

jest.mock('react-redux', () => {
    const mockDispatch = jest.fn(() => jest.fn());
    const mockSelector = jest.fn(() => 'mock-user-id');
    const mockStore = jest.fn(() => ({getState: () => ({}), subscribe: () => jest.fn(), dispatch: jest.fn()}));
    (mockDispatch as any).withTypes = () => mockDispatch;
    (mockSelector as any).withTypes = () => mockSelector;
    return {useDispatch: mockDispatch, useSelector: mockSelector, useStore: mockStore};
});

jest.mock('src/graphql/hooks', () => ({}));

jest.mock('src/client', () => ({
    createPlaybookRun: jest.fn(),
}));

jest.mock('src/hooks', () => ({
    useCanCreatePlaybooksInTeam: jest.fn(() => false),
    usePlaybook: jest.fn(),
    usePlaybookAttributes: jest.fn(() => null),

    // Mirrors the real hook from the usePlaybookAttributes mock: undefined means still fetching.
    usePlaybookAttributesWithStatus: jest.fn(),
}));

jest.mock('src/hooks/crud', () => ({
    usePlaybook: jest.fn().mockReturnValue([undefined]),
}));

jest.mock('src/hooks/general', () => ({
    useSearchProfilesForRun: () => async () => [],
    useProfilesInTeam: jest.fn(() => []),
    useUserDisplayNameMap: jest.fn(() => ({})),
    useEnsureProfiles: jest.fn(),
}));

jest.mock('mattermost-redux/selectors/entities/users', () => ({
    getCurrentUserId: jest.fn(),
    getUser: jest.fn(() => undefined),
}));

jest.mock('mattermost-redux/actions/users', () => ({
    getProfilesByIds: jest.fn(() => ({type: 'MOCK_GET_PROFILES_BY_IDS'})),
}));

jest.mock('mattermost-redux/selectors/entities/channels', () => ({
    getCurrentChannelId: jest.fn(),
}));

jest.mock('mattermost-redux/selectors/entities/preferences', () => ({
    getTeammateNameDisplaySetting: jest.fn(),
}));

jest.mock('mattermost-redux/utils/user_utils', () => ({
    displayUsername: jest.fn((user: any) => user?.username ?? ''),
}));

jest.mock('src/components/profile/profile', () => ({
    __esModule: true,
    default: ({userId}: {userId: string}) => <span data-testid={`profile-${userId}`}/>,
}));

jest.mock('src/components/profile/profile_selector', () => ({
    __esModule: true,
    default: (props: any) => (
        <div
            data-testid={props['data-testid'] || 'profile-selector'}
            onClick={() => props.onSelectedChange?.({id: 'user-abc', username: 'jdoe'})}
        />
    ),
}));

jest.mock('src/actions', () => ({
    displayPlaybookCreateModal: jest.fn(() => ({type: 'MOCK_ACTION'})),
}));

jest.mock('src/components/widgets/generic_modal', () => ({
    __esModule: true,
    default: ({children, isConfirmDisabled, handleConfirm, confirmButtonText}: any) => (
        <div data-testid='generic-modal'>
            <button
                data-testid='confirm-button'
                disabled={isConfirmDisabled}
                onClick={handleConfirm}
            >
                {confirmButtonText}
            </button>
            {children}
        </div>
    ),
    InlineLabel: ({children}: any) => <label>{children}</label>,
    ModalSideheading: ({children}: any) => <span>{children}</span>,
}));

jest.mock('src/components/backstage/playbook_edit/automation/channel_access', () => ({
    ButtonLabel: ({children}: any) => <div>{children}</div>,
    StyledChannelSelector: () => <div data-testid='channel-selector'/>,
    VerticalSplit: ({children}: any) => <div>{children}</div>,
}));

jest.mock('src/components/backstage/playbook_edit/automation/clear_indicator', () => ({
    __esModule: true,
    default: () => null,
}));

jest.mock('src/components/backstage/playbook_edit/automation/menu_list', () => ({
    __esModule: true,
    default: () => null,
}));

jest.mock('src/components/backstage/styles', () => ({
    HorizontalSpacer: () => <div/>,
    RadioInput: (props: any) => (
        <input
            type='radio'
            {...props}
        />
    ),
    InfoLine: ({children}: any) => <div>{children}</div>,
    StyledSelect: (props: any) => (
        <select
            data-testid={props['data-testid']}
            onChange={(e: any) => {
                if (props.isMulti) {
                    const values = Array.from(e.target.selectedOptions || [], (opt: any) => ({value: opt.value}));
                    props.onChange?.(values);
                } else {
                    props.onChange?.(e.target.value ? {value: e.target.value} : null);
                }
            }}
        >
            <option value=''>{'Select...'}</option>
            {(props.options || []).map((opt: any) => (
                <option
                    key={opt.value}
                    value={opt.value}
                >{opt.label}</option>
            ))}
        </select>
    ),
}));

jest.mock('src/components/playbooks_selector', () => ({
    __esModule: true,
    default: ({onSelectPlaybook}: {onSelectPlaybook?: (id: string) => void}) => (
        <div
            data-testid='playbooks-selector'
            data-on-select-playbook={typeof onSelectPlaybook}
            onClick={() => onSelectPlaybook?.('playbook-selected')}
        />
    ),
}));

jest.mock('src/components/assets/inputs', () => {
    // eslint-disable-next-line @typescript-eslint/no-require-imports, global-require
    const ReactMock = require('react');
    return {
        BaseInput: ReactMock.forwardRef((props: any, ref: any) => (
            <input
                ref={ref}
                data-testid={props['data-testid'] || 'base-input'}
                {...props}
            />
        )),
        BaseTextArea: (props: any) => (
            <textarea
                data-testid='base-textarea'
                {...props}
            />
        ),
    };
});

jest.mock('@mattermost/compass-icons/components', () => ({
    ArrowLeftIcon: () => <svg data-testid='arrow-left-icon'/>,
    CloseIcon: () => <svg data-testid='close-icon'/>,
}));

import {useSelector} from 'react-redux';
import {getCurrentUserId} from 'mattermost-redux/selectors/entities/users';
import {getCurrentChannelId} from 'mattermost-redux/selectors/entities/channels';
import {getTeammateNameDisplaySetting} from 'mattermost-redux/selectors/entities/preferences';
import {displayUsername} from 'mattermost-redux/utils/user_utils';

import {usePlaybook, usePlaybookAttributes, usePlaybookAttributesWithStatus} from 'src/hooks';
import {usePlaybook as useRestPlaybook} from 'src/hooks/crud';
import {createPlaybookRun} from 'src/client';
import {useUserDisplayNameMap} from 'src/hooks/general';
import {findNodeByTestId} from 'src/utils/test_helpers';
import {getCurrentUserRunDateTimezone} from 'src/utils/template_utils';
import {RUN_NAME_MAX_LENGTH} from 'src/constants';
import {isEnterpriseLicensedOrDevelopment} from 'src/license';
import ConditionalTooltip from 'src/components/widgets/conditional_tooltip';

import {RunPlaybookModal} from './run_playbook_modal';

const mockUseSelector = useSelector as unknown as jest.Mock;
const mockUseUserDisplayNameMap = useUserDisplayNameMap as jest.Mock;
const mockDisplayUsername = displayUsername as jest.Mock;

const mockUsePlaybook = usePlaybook as jest.Mock;
const mockUseRestPlaybook = useRestPlaybook as jest.Mock;
const mockUsePlaybookAttributes = usePlaybookAttributes as jest.Mock;
const mockUsePlaybookAttributesWithStatus = usePlaybookAttributesWithStatus as jest.Mock;

// Derives the real hook's result from the usePlaybookAttributes mock: undefined means still fetching.
const deriveAttributesStatus = (playbookId: string) => {
    const attributes = mockUsePlaybookAttributes(playbookId);
    return {attributes: attributes ?? undefined, loading: attributes === undefined};
};
const mockCreatePlaybookRun = createPlaybookRun as jest.Mock;

// Base playbook fixture
const basePlaybook = {
    id: 'playbook-1',
    title: 'My Playbook',
    description: '',
    team_id: 'team-1',
    create_public_playbook_run: false,
    delete_at: 0,
    run_summary_template_enabled: false,
    run_summary_template: '',
    public: true,
    default_owner_id: '',
    default_owner_enabled: false,
    num_stages: 0,
    num_steps: 0,
    num_runs: 0,
    num_actions: 0,
    last_run_at: 0,
    members: [],
    default_playbook_member_role: '',
    active_runs: 0,
    checklists: [],
    channel_name_template: '',
    channel_mode: 'create_new_channel',
    channel_id: '',
    retrospective_enabled: false,
    propertyFields: [],
    run_number_prefix: '',
    next_run_number: 1,
};

const defaultProps = {
    playbookId: 'playbook-1',
    triggerChannelId: 'channel-1',
    teamId: 'team-1',
    onRunCreated: jest.fn(),
    onHide: jest.fn(),
};

const toJson = (component: renderer.ReactTestRenderer) => JSON.stringify(component.toJSON());

describe('RunPlaybookModal — template mode', () => {
    beforeEach(() => {
        jest.clearAllMocks();
        mockUsePlaybookAttributesWithStatus.mockImplementation(deriveAttributesStatus);
        mockUseSelector.mockImplementation((sel: (state: unknown) => unknown) => {
            if (sel === getCurrentUserId) {
                return 'mock-user-id';
            }
            if (sel === getCurrentChannelId) {
                return '';
            }
            if (sel === getTeammateNameDisplaySetting) {
                return 0;
            }
            return 'mock-user-id';
        });

        // Default to override-not-allowed (locked) so this describe block's tests exercise the
        // "template is authoritative, name is read-only" behavior. Tests for the override-allowed
        // (default product) behavior live in their own describe block below with their own mock.
        //
        // Mock implementation echoes back whatever id was queried (matching the real hook, which
        // returns data keyed by id) instead of a fixed literal — the component now guards against
        // a stale restPlaybook by comparing its id to the currently selected playbook, so a mock
        // that ignores the id argument would look "stale" forever and the modal would spin.
        mockUseRestPlaybook.mockImplementation((id: string) => [{channel_name_template_locked: true, id}]);
    });

    const playbookWithTemplate = {
        ...basePlaybook,
        channel_name_template: '{Severity} - Incident',
        propertyFields: [
            {
                id: 'field-sev',
                name: 'Severity',
                type: 'text',
                group_id: 'playbook-1',
                attrs: {visibility: 'always', sort_order: 1, options: null},
            },
        ],
    };

    describe('name field behavior', () => {
        beforeEach(() => {
            mockUsePlaybook.mockReturnValue([playbookWithTemplate, {isFetching: false, error: undefined}]);

            // Severity must be loaded as a known property field so its token resolves in the
            // preview and its input renders below the run-name field.
            mockUsePlaybookAttributes.mockReturnValue(playbookWithTemplate.propertyFields);
        });

        it('still shows the run name input when template is set', () => {
            const component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            expect(toJson(component)).toContain('run-name-input');
        });

        it('marks name field as read-only when template is set', () => {
            const component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            expect(toJson(component)).toContain('"$readOnly":true');
        });

        it('wraps the read-only name field in an explanatory tooltip when template is set', () => {
            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            });

            const tooltip = component!.root.findByType(ConditionalTooltip);
            expect(tooltip.props.show).toBe(true);
            expect(tooltip.props.id).toBe('run-name-readonly-tooltip');
            expect(tooltip.props.content).toContain('channel name template');
        });

        it('exposes the read-only reason to screen readers via aria-describedby', () => {
            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            });

            const tree = component!.toJSON();
            const nameInput = findNodeByTestId(tree, 'run-name-input');
            expect(nameInput.props['aria-describedby']).toBe('run-name-readonly-desc');

            const description = findNodeByTestId(tree, 'run-name-readonly-desc');
            expect(description.props.id).toBe('run-name-readonly-desc');
            expect(JSON.stringify(description)).toContain('channel name template');
        });

        it('reinitializes same-id playbook refetches when template fields change', () => {
            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            });

            let nameInput = findNodeByTestId(component!.toJSON(), 'run-name-input');
            expect(nameInput.props.value).toBe('{Severity} - Incident');

            mockUsePlaybook.mockReturnValue([{
                ...playbookWithTemplate,
                channel_name_template: '{Severity} - Updated Incident',
            }, {isFetching: false, error: undefined}]);

            act(() => {
                component!.update(<RunPlaybookModal {...defaultProps}/>);
            });

            nameInput = findNodeByTestId(component!.toJSON(), 'run-name-input');
            expect(nameInput.props.value).toBe('{Severity} - Updated Incident');
        });
    });

    describe('name field behavior — override allowed (default)', () => {
        beforeEach(() => {
            mockUsePlaybook.mockReturnValue([playbookWithTemplate, {isFetching: false, error: undefined}]);
            mockUsePlaybookAttributes.mockReturnValue(playbookWithTemplate.propertyFields);
            mockUseRestPlaybook.mockImplementation((id: string) => [{channel_name_template_locked: false, id}]);
        });

        it('shows the run name input as editable, not read-only', () => {
            const component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            const nameInput = findNodeByTestId(component.toJSON(), 'run-name-input');
            expect(nameInput.props.readOnly).toBe(false);
            expect(nameInput.props.$readOnly).toBe(false);
        });

        it('prefills the name field with the raw template, editable, as a suggestion', () => {
            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            });
            const nameInput = findNodeByTestId(component!.toJSON(), 'run-name-input');
            expect(nameInput.props.value).toBe('{Severity} - Incident');
        });

        it('requires an explicit name and disables submit when cleared, even with required fields filled', () => {
            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            });

            const fieldInput = findNodeByTestId(component!.toJSON(), 'property-field-field-sev');
            act(() => {
                fieldInput.props.onChange({target: {value: 'Critical'}});
            });

            const nameInput = findNodeByTestId(component!.toJSON(), 'run-name-input');
            act(() => {
                nameInput.props.onChange({target: {value: ''}});
            });

            const btn = findNodeByTestId(component!.toJSON(), 'confirm-button');
            expect(btn.props.disabled).toBe(true);
        });

        it('enables submit right away with the prefilled template name, once required fields are filled', () => {
            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            });

            const fieldInput = findNodeByTestId(component!.toJSON(), 'property-field-field-sev');
            act(() => {
                fieldInput.props.onChange({target: {value: 'Critical'}});
            });

            const btn = findNodeByTestId(component!.toJSON(), 'confirm-button');
            expect(btn.props.disabled).toBe(false);
        });

        it('submits the user-typed name instead of the raw template', async () => {
            mockCreatePlaybookRun.mockResolvedValue({id: 'run-1', channel_id: 'ch-1'});

            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            });

            const fieldInput = findNodeByTestId(component!.toJSON(), 'property-field-field-sev');
            act(() => {
                fieldInput.props.onChange({target: {value: 'Critical'}});
            });

            const nameInput = findNodeByTestId(component!.toJSON(), 'run-name-input');
            act(() => {
                nameInput.props.onChange({target: {value: 'My Custom Run Name'}});
            });

            const btn = findNodeByTestId(component!.toJSON(), 'confirm-button');
            expect(btn.props.disabled).toBe(false);

            await act(async () => {
                btn.props.onClick();
            });

            expect(mockCreatePlaybookRun).toHaveBeenCalledTimes(1);
            const args = mockCreatePlaybookRun.mock.calls[0];

            // args: playbookId, userId, teamId, name, ...
            expect(args[3]).toBe('My Custom Run Name');
        });

        it('shows no preview while the typed name has no token', () => {
            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            });

            const nameInput = findNodeByTestId(component!.toJSON(), 'run-name-input');
            act(() => {
                nameInput.props.onChange({target: {value: 'Just a plain name'}});
            });

            expect(findNodeByTestId(component!.toJSON(), 'run-name-preview')).toBeNull();
        });

        it('shows a live preview reflecting a token typed into the name, resolved from a filled property field', () => {
            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            });

            const fieldInput = findNodeByTestId(component!.toJSON(), 'property-field-field-sev');
            act(() => {
                fieldInput.props.onChange({target: {value: 'Critical'}});
            });

            const nameInput = findNodeByTestId(component!.toJSON(), 'run-name-input');
            act(() => {
                nameInput.props.onChange({target: {value: 'Release {Severity} rollout'}});
            });

            const preview = findNodeByTestId(component!.toJSON(), 'run-name-preview');
            expect(preview).not.toBeNull();
            expect(JSON.stringify(preview)).toContain('Release Critical rollout');
        });
    });

    describe('name field behavior — locked template', () => {
        beforeEach(() => {
            mockUseRestPlaybook.mockImplementation((id: string) => [{channel_name_template_locked: true, id}]);
        });

        it('is read-only for a literal template with no placeholder', () => {
            const pb = {...basePlaybook, channel_name_template: 'Incident War Room'};
            mockUsePlaybook.mockReturnValue([pb, {isFetching: false, error: undefined}]);

            const component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            const nameInput = findNodeByTestId(component.toJSON(), 'run-name-input');
            expect(nameInput.props.readOnly).toBe(true);
        });

        it('is read-only when the template only references an unrecognized placeholder', () => {
            const pb = {...basePlaybook, channel_name_template: '{notARealVariable}'};
            mockUsePlaybook.mockReturnValue([pb, {isFetching: false, error: undefined}]);
            mockUsePlaybookAttributes.mockReturnValue([]);

            const component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            const nameInput = findNodeByTestId(component.toJSON(), 'run-name-input');
            expect(nameInput.props.readOnly).toBe(true);
        });
    });

    describe('restPlaybook loading state', () => {
        it('shows the loading spinner instead of an editable field while restPlaybook is still loading', () => {
            const pb = {...basePlaybook, channel_name_template: 'Incident War Room'};
            mockUsePlaybook.mockReturnValue([pb, {isFetching: false, error: undefined}]);

            // Simulate the pending-fetch window: restPlaybook is still undefined even though the
            // GraphQL playbook has already resolved.
            mockUseRestPlaybook.mockReturnValue([undefined, {isFetching: true}]);

            const component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            const tree = component.toJSON();

            expect(findNodeByTestId(tree, 'run-name-input')).toBeNull();
            expect(JSON.stringify(tree)).toContain('Loading playbook details');
        });

        it('shows the read-only, locked field once restPlaybook resolves', () => {
            const pb = {...basePlaybook, channel_name_template: 'Incident War Room'};
            mockUsePlaybook.mockReturnValue([pb, {isFetching: false, error: undefined}]);
            mockUseRestPlaybook.mockImplementation((id: string) => [{channel_name_template_locked: true, id}]);

            const component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            const nameInput = findNodeByTestId(component.toJSON(), 'run-name-input');
            expect(nameInput).not.toBeNull();
            expect(nameInput.props.readOnly).toBe(true);
        });
    });

    describe('property field inputs', () => {
        beforeEach(() => {
            mockUsePlaybook.mockReturnValue([playbookWithTemplate, {isFetching: false, error: undefined}]);
            mockUsePlaybookAttributes.mockReturnValue(playbookWithTemplate.propertyFields);
        });

        it('shows property field inputs for template-referenced fields', () => {
            const component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            const json = toJson(component);
            expect(json).toContain('Severity');
            expect(json).toContain('property-field-field-sev');
        });

        it('does not show required indicator (*) on template-referenced fields', () => {
            const component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            const json = toJson(component);

            // The field label contains "Severity" but no "*" marker (all shown fields are required)
            expect(json).toContain('Severity');
            expect(json).not.toContain('"*"');
        });

        it('does not show property fields when no template is set', () => {
            mockUsePlaybook.mockReturnValue([basePlaybook, {isFetching: false, error: undefined}]);
            const component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            expect(toJson(component)).not.toContain('property-field-');
        });

        it('does not show property fields when template only uses {SEQ}', () => {
            // beforeEach still returns the Severity field from usePlaybookAttributes.
            // This test verifies the modal's own filter: only fields referenced in the
            // template are shown, so Severity is hidden for a system-token-only template.
            const pb = {...basePlaybook, channel_name_template: '{SEQ}-run', propertyFields: playbookWithTemplate.propertyFields};
            mockUsePlaybook.mockReturnValue([pb, {isFetching: false, error: undefined}]);
            const component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            expect(toJson(component)).not.toContain('property-field-field-sev');
        });

        it('does not show property fields when template only uses system tokens', () => {
            // Same as above: usePlaybookAttributes still returns fields; modal filters them out.
            const pb = {...basePlaybook, channel_name_template: '{SEQ}-{OWNER}-{CREATOR}', propertyFields: playbookWithTemplate.propertyFields};
            mockUsePlaybook.mockReturnValue([pb, {isFetching: false, error: undefined}]);
            const component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            expect(toJson(component)).not.toContain('property-field-field-sev');
        });
    });

    describe('select field inputs', () => {
        const playbookWithSelect = {
            ...basePlaybook,
            channel_name_template: '{Region} - Incident',
            propertyFields: [
                {
                    id: 'field-region',
                    name: 'Region',
                    type: 'select',
                    group_id: 'playbook-1',
                    attrs: {
                        visibility: 'always',
                        sort_order: 1,
                        options: [
                            {id: 'opt-us', name: 'US', color: null},
                            {id: 'opt-eu', name: 'EU', color: null},
                        ],
                    },
                },
            ],
        };

        it('renders a select dropdown for select-type fields', () => {
            mockUsePlaybook.mockReturnValue([playbookWithSelect, {isFetching: false, error: undefined}]);
            mockUsePlaybookAttributes.mockReturnValue(playbookWithSelect.propertyFields);
            const component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            const json = toJson(component);
            expect(json).toContain('property-field-field-region');
            expect(json).toContain('US');
            expect(json).toContain('EU');
        });
    });

    describe('name preview', () => {
        beforeEach(() => {
            mockUsePlaybook.mockReturnValue([playbookWithTemplate, {isFetching: false, error: undefined}]);

            // Severity must be loaded as a known property field so its token actually resolves
            // in the preview — the preview shows whenever the run-name field contains a {token},
            // whether the template is locked or not.
            mockUsePlaybookAttributes.mockReturnValue(playbookWithTemplate.propertyFields);
        });

        it('shows name preview when template is set', () => {
            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            });

            // Preview shows with unresolved placeholders initially
            expect(toJson(component!)).toContain('run-name-preview');
        });

        it('does not show name preview when no template', () => {
            mockUsePlaybook.mockReturnValue([basePlaybook, {isFetching: false, error: undefined}]);
            const component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            expect(toJson(component)).not.toContain('run-name-preview');
        });

        it('preview is a div (read-only), not an input', () => {
            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            });
            const tree = component!.toJSON();
            const preview = findNodeByTestId(tree, 'run-name-preview');
            expect(preview).not.toBeNull();
            expect(preview.type).toBe('div');
        });

        it('resolves {OWNER} to the owner display name when profile is loaded', () => {
            const pb = {
                ...basePlaybook,
                channel_name_template: '{SEQ} - by {OWNER}',
                propertyFields: [],
                run_number_prefix: 'INC',
            };
            mockUsePlaybook.mockReturnValue([pb, {isFetching: false, error: undefined}]);

            // useSelector returns 'mock-user-id' for getCurrentUserId
            mockUseUserDisplayNameMap.mockReturnValue({'mock-user-id': 'Jane Doe'});
            mockDisplayUsername.mockReturnValue('Jane Doe');

            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            });
            const tree = component!.toJSON();
            const preview = findNodeByTestId(tree, 'run-name-preview');
            expect(preview).not.toBeNull();
            expect(JSON.stringify(preview)).toContain('Jane Doe');
        });

        it('falls back to placeholder when owner profile is not loaded', () => {
            const pb = {
                ...basePlaybook,
                channel_name_template: 'by {OWNER}',
                propertyFields: [],
            };
            mockUsePlaybook.mockReturnValue([pb, {isFetching: false, error: undefined}]);
            mockUseUserDisplayNameMap.mockReturnValue({});

            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            });
            const tree = component!.toJSON();
            const preview = findNodeByTestId(tree, 'run-name-preview');
            expect(JSON.stringify(preview)).toContain("Owner's name");
        });
    });

    describe('{RUN_DATE}', () => {
        // 2001-02-03 05:30 UTC is still 2001-02-02 in America/Los_Angeles.
        const now = Date.UTC(2001, 1, 3, 5, 30);
        const runDateField = {
            id: 'field-rd',
            name: 'Run_Date',
            type: 'text',
            group_id: 'playbook-1',
            attrs: {visibility: 'always', sort_order: 1, options: null},
        };
        const runDatePlaybook = {
            ...basePlaybook,
            channel_name_template: '{SEQ} - {RUN_DATE}',
            run_number_prefix: 'INC',
        };

        let dateNowSpy: jest.SpyInstance;

        beforeEach(() => {
            dateNowSpy = jest.spyOn(Date, 'now').mockReturnValue(now);
            const defaultSelector = mockUseSelector.getMockImplementation()!;
            mockUseSelector.mockImplementation((sel: (state: unknown) => unknown) => (
                sel === getCurrentUserRunDateTimezone ? 'America/Los_Angeles' : defaultSelector(sel)
            ));
        });

        afterEach(() => {
            dateNowSpy.mockRestore();
        });

        const renderPreview = () => {
            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            });
            return {
                json: toJson(component!),
                preview: JSON.stringify(findNodeByTestId(component!.toJSON(), 'run-name-preview')),
            };
        };

        it("previews today's date in the current user's timezone", () => {
            mockUsePlaybook.mockReturnValue([runDatePlaybook, {isFetching: false, error: undefined}]);
            mockUsePlaybookAttributes.mockReturnValue([]);

            const {preview} = renderPreview();

            expect(preview).toContain('2001-02-02');
            expect(preview).not.toContain('{RUN_DATE}');
        });

        it('asks for the value of an attribute named like the token instead of using the date', () => {
            mockUsePlaybook.mockReturnValue([{...runDatePlaybook, propertyFields: [runDateField]}, {isFetching: false, error: undefined}]);
            mockUsePlaybookAttributes.mockReturnValue([runDateField]);

            const {json, preview} = renderPreview();

            expect(json).toContain('property-field-field-rd');
            expect(preview).not.toContain('2001-02-0');
        });

        it('offers an optional input for an attribute named like the token when it is typed into an edited name', () => {
            const unlockedPlaybook = {...basePlaybook, channel_name_template: 'Run', propertyFields: [runDateField]};
            mockUsePlaybook.mockReturnValue([unlockedPlaybook, {isFetching: false, error: undefined}]);
            mockUsePlaybookAttributes.mockReturnValue([runDateField]);
            mockUseRestPlaybook.mockImplementation((id: string) => [{channel_name_template_locked: false, id}]);

            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            });
            expect(toJson(component!)).not.toContain('property-field-field-rd');

            act(() => {
                findNodeByTestId(component!.toJSON(), 'run-name-input').props.onChange({target: {value: 'Run {RUN_DATE}'}});
            });

            expect(toJson(component!)).toContain('property-field-field-rd');
            expect(findNodeByTestId(component!.toJSON(), 'confirm-button').props.disabled).toBe(false);
        });

        it('requires the value of an attribute named like the token when the locked template uses it', () => {
            mockUsePlaybook.mockReturnValue([{...runDatePlaybook, propertyFields: [runDateField]}, {isFetching: false, error: undefined}]);
            mockUsePlaybookAttributes.mockReturnValue([runDateField]);

            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            });
            expect(findNodeByTestId(component!.toJSON(), 'confirm-button').props.disabled).toBe(true);

            act(() => {
                findNodeByTestId(component!.toJSON(), 'property-field-field-rd').props.onChange({target: {value: 'Sprint 12'}});
            });
            expect(findNodeByTestId(component!.toJSON(), 'confirm-button').props.disabled).toBe(false);
        });

        it('asks for an attribute whose name has surrounding whitespace and enables Start run once it is filled', () => {
            const paddedField = {...runDateField, id: 'field-pad', name: ' Project '};
            mockUsePlaybook.mockReturnValue([{...runDatePlaybook, channel_name_template: '{Project}', propertyFields: [paddedField]}, {isFetching: false, error: undefined}]);
            mockUsePlaybookAttributes.mockReturnValue([paddedField]);

            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            });
            expect(findNodeByTestId(component!.toJSON(), 'confirm-button').props.disabled).toBe(true);

            act(() => {
                findNodeByTestId(component!.toJSON(), 'property-field-field-pad').props.onChange({target: {value: 'Apollo'}});
            });
            expect(findNodeByTestId(component!.toJSON(), 'confirm-button').props.disabled).toBe(false);
        });

        it('does not wait for attributes for a template using only tokens attributes cannot override', () => {
            mockUsePlaybook.mockReturnValue([{...runDatePlaybook, channel_name_template: '{SEQ} - {OWNER} - Incident'}, {isFetching: false, error: undefined}]);
            mockUsePlaybookAttributes.mockReturnValue(undefined);

            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            });

            expect(findNodeByTestId(component!.toJSON(), 'confirm-button').props.disabled).toBe(false);
        });

        it('enables Start run once the attribute fetch has failed', () => {
            mockUsePlaybook.mockReturnValue([runDatePlaybook, {isFetching: false, error: undefined}]);
            mockUsePlaybookAttributesWithStatus.mockReturnValue({attributes: [], loading: false});

            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            });

            expect(findNodeByTestId(component!.toJSON(), 'confirm-button').props.disabled).toBe(false);
            expect(JSON.stringify(findNodeByTestId(component!.toJSON(), 'run-name-preview'))).toContain('2001-02-02');
        });

        it('keeps Start run disabled until attributes load for a template using only system tokens', () => {
            mockUsePlaybook.mockReturnValue([runDatePlaybook, {isFetching: false, error: undefined}]);
            mockUsePlaybookAttributes.mockReturnValue(undefined);

            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            });

            expect(findNodeByTestId(component!.toJSON(), 'confirm-button').props.disabled).toBe(true);
        });

        it('does not wait for attributes when attributes are not licensed', () => {
            mockUsePlaybook.mockReturnValue([runDatePlaybook, {isFetching: false, error: undefined}]);
            mockUsePlaybookAttributes.mockReturnValue(undefined);
            const defaultSelector = mockUseSelector.getMockImplementation()!;
            mockUseSelector.mockImplementation((sel: (state: unknown) => unknown) => (
                sel === isEnterpriseLicensedOrDevelopment ? false : defaultSelector(sel)
            ));

            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            });

            expect(findNodeByTestId(component!.toJSON(), 'confirm-button').props.disabled).toBe(false);
        });
    });

    describe('form validation', () => {
        it('disables submit when required property field is empty', () => {
            mockUsePlaybook.mockReturnValue([playbookWithTemplate, {isFetching: false, error: undefined}]);
            mockUsePlaybookAttributes.mockReturnValue(playbookWithTemplate.propertyFields);
            const component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            const tree = component.toJSON();
            const btn = findNodeByTestId(tree, 'confirm-button');
            expect(btn).not.toBeNull();
            expect(btn.props.disabled).toBe(true);
        });

        it('enables submit when name is empty but template exists and fields are filled', () => {
            mockUsePlaybook.mockReturnValue([playbookWithTemplate, {isFetching: false, error: undefined}]);
            mockUsePlaybookAttributes.mockReturnValue(playbookWithTemplate.propertyFields);
            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            });

            // Simulate typing into the property field
            const tree = component!.toJSON();
            const fieldInput = findNodeByTestId(tree, 'property-field-field-sev');
            expect(fieldInput).not.toBeNull();

            // Type a value into the text field
            act(() => {
                fieldInput.props.onChange({target: {value: 'P1'}});
            });

            const updatedTree = component!.toJSON();
            const btn = findNodeByTestId(updatedTree, 'confirm-button');

            // With template set, name can be empty — only property fields matter
            expect(btn.props.disabled).toBe(false);
        });

        it('disables submit when no template and name is empty', () => {
            mockUsePlaybook.mockReturnValue([basePlaybook, {isFetching: false, error: undefined}]);
            const component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            const tree = component.toJSON();
            const btn = findNodeByTestId(tree, 'confirm-button');
            expect(btn.props.disabled).toBe(true);
        });
    });

    describe('submit with property values', () => {
        it('passes property_values to createPlaybookRun on submit', async () => {
            mockUsePlaybook.mockReturnValue([playbookWithTemplate, {isFetching: false, error: undefined}]);
            mockUsePlaybookAttributes.mockReturnValue(playbookWithTemplate.propertyFields);
            mockCreatePlaybookRun.mockResolvedValue({id: 'run-1', channel_id: 'ch-1'});

            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            });

            // Fill property field
            const tree = component!.toJSON();
            const fieldInput = findNodeByTestId(tree, 'property-field-field-sev');
            act(() => {
                fieldInput.props.onChange({target: {value: 'Critical'}});
            });

            // Click submit
            const updatedTree = component!.toJSON();
            const btn = findNodeByTestId(updatedTree, 'confirm-button');
            await act(async () => {
                btn.props.onClick();
            });

            expect(mockCreatePlaybookRun).toHaveBeenCalledTimes(1);
            const args = mockCreatePlaybookRun.mock.calls[0];

            // args: playbookId, userId, teamId, name, summary, channelId, createPublicRun, propertyValues
            expect(args[0]).toBe('playbook-1');
            expect(args[7]).toEqual({'field-sev': 'Critical'});
        });

        it('does not pass property_values when no fields are filled', async () => {
            const pbNoFields = {...basePlaybook, channel_mode: 'create_new_channel'};
            mockUsePlaybook.mockReturnValue([pbNoFields, {isFetching: false, error: undefined}]);
            mockCreatePlaybookRun.mockResolvedValue({id: 'run-1', channel_id: 'ch-1'});

            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            });

            // Type a run name (required since no template)
            const tree = component!.toJSON();
            const nameInput = findNodeByTestId(tree, 'run-name-input');
            act(() => {
                nameInput.props.onChange({target: {value: 'My Run'}});
            });

            // Submit
            const updatedTree = component!.toJSON();
            const btn = findNodeByTestId(updatedTree, 'confirm-button');
            await act(async () => {
                btn.props.onClick();
            });

            expect(mockCreatePlaybookRun).toHaveBeenCalledWith(
                'playbook-1', 'mock-user-id', 'team-1', 'My Run', '', undefined, false, undefined,
            );
        });
    });

    describe('user field preview resolution', () => {
        const playbookWithUserField = {
            ...basePlaybook,
            channel_name_template: '{Manager} Incident',
            propertyFields: [
                {
                    id: 'field-mgr',
                    name: 'Manager',
                    type: 'user',
                    group_id: 'playbook-1',
                    attrs: {visibility: 'always', sort_order: 1, options: null},
                },
            ],
        };

        beforeEach(() => {
            mockUsePlaybook.mockReturnValue([playbookWithUserField, {isFetching: false, error: undefined}]);
            mockUsePlaybookAttributes.mockReturnValue(playbookWithUserField.propertyFields);

            // Provide a profile so the userMap can resolve the selected user ID
            mockUseUserDisplayNameMap.mockReturnValue({'user-abc': 'Jane Doe'});
            mockDisplayUsername.mockReturnValue('Jane Doe');
        });

        it('preview shows user display name after user is selected', () => {
            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            });

            // Click the profile selector — the mock calls onSelectedChange({id: 'user-abc', username: 'jdoe'})
            const tree = component!.toJSON();
            const profileSelector = findNodeByTestId(tree, 'property-field-field-mgr');
            expect(profileSelector).not.toBeNull();

            act(() => {
                profileSelector.props.onClick();
            });

            // The preview should now show "Jane Doe Incident" (resolved via userMap), not "user-abc Incident"
            const updatedTree = component!.toJSON();
            const preview = findNodeByTestId(updatedTree, 'run-name-preview');
            expect(preview).not.toBeNull();
            const previewText = JSON.stringify(preview);
            expect(previewText).toContain('Jane Doe');
            expect(previewText).not.toContain('user-abc');
        });

        it('preview resolves display name via picker even when user is not in the team profile list', () => {
            // Profile list is empty — userMap has no entries, but onUserKnown
            // captures the display name from the UserProfile returned by the picker.
            mockUseUserDisplayNameMap.mockReturnValue({});

            // displayUsername returns the same 'Jane Doe' (from beforeEach), which is what
            // handleUserKnown will call when storing the picked user's display name.

            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            });

            const tree = component!.toJSON();
            const profileSelector = findNodeByTestId(tree, 'property-field-field-mgr');
            act(() => {
                profileSelector.props.onClick();
            });

            const updatedTree = component!.toJSON();
            const preview = findNodeByTestId(updatedTree, 'run-name-preview');
            const previewText = JSON.stringify(preview);

            // The picker's onSelectedChange supplies the full UserProfile so the
            // display name is resolved even without the team profile list.
            expect(previewText).not.toContain('user-abc');
            expect(previewText).toContain('Jane Doe');
        });
    });

    describe('channel_name_template', () => {
        it('also extracts fields from channel_name_template', () => {
            const pb = {
                ...basePlaybook,
                channel_name_template: '{Team}-channel',
                propertyFields: [
                    {
                        id: 'field-team',
                        name: 'Team',
                        type: 'text',
                        group_id: 'playbook-1',
                        attrs: {visibility: 'always', sort_order: 1, options: null},
                    },
                ],
            };
            mockUsePlaybook.mockReturnValue([pb, {isFetching: false, error: undefined}]);
            mockUsePlaybookAttributes.mockReturnValue(pb.propertyFields);
            const component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            const json = toJson(component);
            expect(json).toContain('property-field-field-team');
        });
    });

    describe('playbook switching resets property values', () => {
        it('clears property values when selected playbook changes', () => {
            mockUsePlaybook.mockReturnValue([playbookWithTemplate, {isFetching: false, error: undefined}]);

            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...{...defaultProps, playbookId: undefined}}/>);
            });

            // The modal starts on 'select-playbook' step since playbookId is undefined
            const json = toJson(component!);
            expect(json).toContain('playbooks-selector');
        });
    });

    describe('namePreviewTooLong', () => {
        it('shows error and disables confirm button when resolved name exceeds the max length', () => {
            // Includes {SEQ} so the run name contains a token and the resolved preview is
            // computed and checked against the length limit (locked is set in the outer
            // beforeEach; this describe block doesn't need the checkbox, just the resolution).
            const longTemplate = 'A'.repeat(RUN_NAME_MAX_LENGTH + 1) + '{SEQ}';
            const pbLongName = {
                ...basePlaybook,
                channel_name_template: longTemplate,
                propertyFields: [],
            };
            mockUsePlaybook.mockReturnValue([pbLongName, {isFetching: false, error: undefined}]);

            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            });
            const json = toJson(component!);

            expect(json).toContain('Shorten the field values used in the template');

            const tree = component!.toJSON();
            const btn = findNodeByTestId(tree, 'confirm-button');
            expect(btn).not.toBeNull();
            expect(btn.props.disabled).toBe(true);
        });

        it('shows unlocked copy when override is allowed and the resolved preview is too long', () => {
            // The raw typed name is short (freeNameValid would pass on its own), but the property
            // value it references is long enough that the resolved preview exceeds the limit —
            // this must still block submission, since the resolved name is what the backend receives
            // as the run name and it must fit within RUN_NAME_MAX_LENGTH.
            mockUsePlaybook.mockReturnValue([playbookWithTemplate, {isFetching: false, error: undefined}]);
            mockUsePlaybookAttributes.mockReturnValue(playbookWithTemplate.propertyFields);
            mockUseRestPlaybook.mockImplementation((id: string) => [{channel_name_template_locked: false, id}]);

            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            });

            const fieldInput = findNodeByTestId(component!.toJSON(), 'property-field-field-sev');
            act(() => {
                fieldInput.props.onChange({target: {value: 'A'.repeat(RUN_NAME_MAX_LENGTH + 1)}});
            });

            const nameInput = findNodeByTestId(component!.toJSON(), 'run-name-input');
            act(() => {
                nameInput.props.onChange({target: {value: '{Severity}'}});
            });

            const json = toJson(component!);
            expect(json).toContain('Shorten the name or use fewer fields');

            const btn = findNodeByTestId(component!.toJSON(), 'confirm-button');
            expect(btn.props.disabled).toBe(true);
        });

        it('accepts a resolved preview of exactly 100 chars when override is allowed', () => {
            mockUsePlaybook.mockReturnValue([playbookWithTemplate, {isFetching: false, error: undefined}]);
            mockUsePlaybookAttributes.mockReturnValue(playbookWithTemplate.propertyFields);
            mockUseRestPlaybook.mockImplementation((id: string) => [{channel_name_template_locked: false, id}]);

            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            });

            act(() => {
                findNodeByTestId(component!.toJSON(), 'property-field-field-sev').props.onChange({target: {value: 'A'.repeat(100)}});
            });
            act(() => {
                findNodeByTestId(component!.toJSON(), 'run-name-input').props.onChange({target: {value: '{Severity}'}});
            });

            expect(findNodeByTestId(component!.toJSON(), 'run-name-preview-error')).toBeNull();
            expect(findNodeByTestId(component!.toJSON(), 'confirm-button').props.disabled).toBe(false);
        });

        it('shows error and disables confirm button for a locked literal template with no token that exceeds the max length', () => {
            // No {token} at all — the raw template text IS the final resolved value. Locked is
            // set in the outer beforeEach.
            const longLiteralTemplate = 'A'.repeat(RUN_NAME_MAX_LENGTH + 1);
            const pbLongLiteral = {
                ...basePlaybook,
                channel_name_template: longLiteralTemplate,
                propertyFields: [],
            };
            mockUsePlaybook.mockReturnValue([pbLongLiteral, {isFetching: false, error: undefined}]);

            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            });
            const json = toJson(component!);

            expect(json).toContain('The resolved run name exceeds the 100-character limit.');

            const btn = findNodeByTestId(component!.toJSON(), 'confirm-button');
            expect(btn).not.toBeNull();
            expect(btn.props.disabled).toBe(true);
        });

        it('accepts a locked literal template of exactly 100 chars', () => {
            const pbMaxLiteral = {
                ...basePlaybook,
                channel_name_template: 'A'.repeat(100),
                propertyFields: [],
            };
            mockUsePlaybook.mockReturnValue([pbMaxLiteral, {isFetching: false, error: undefined}]);

            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            });

            expect(findNodeByTestId(component!.toJSON(), 'run-name-preview-error')).toBeNull();
            expect(findNodeByTestId(component!.toJSON(), 'confirm-button').props.disabled).toBe(false);
        });
    });

    describe('handleSelectPlaybook callback', () => {
        it('transitions from select-playbook step to run-details step when a playbook is selected', () => {
            mockUsePlaybook.mockReturnValue([basePlaybook, {isFetching: false, error: undefined}]);

            // Start without a playbookId so the modal opens on the select-playbook step
            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...{...defaultProps, playbookId: undefined}}/>);
            });

            // Confirm we are on the select-playbook step
            expect(toJson(component!)).toContain('playbooks-selector');

            // Simulate selecting a playbook via the forwarded onSelectPlaybook callback
            const tree = component!.toJSON();
            const selector = findNodeByTestId(tree, 'playbooks-selector');
            expect(selector).not.toBeNull();

            act(() => {
                selector.props.onClick();
            });

            // After selection the modal should switch to the run-details step (run-name-input visible)
            expect(toJson(component!)).toContain('run-name-input');
            expect(toJson(component!)).not.toContain('playbooks-selector');
        });

        it('resets property values when a new playbook is selected', () => {
            // altPlaybook has the same template token so the field stays rendered after switching,
            // letting us verify the value was cleared (not just hidden).
            const altPlaybook = {
                ...basePlaybook,
                id: 'playbook-2',
                channel_name_template: '{Severity} - Alt Incident',
                propertyFields: playbookWithTemplate.propertyFields,
            };

            mockUsePlaybook.mockReturnValue([playbookWithTemplate, {isFetching: false, error: undefined}]);
            mockUsePlaybookAttributes.mockReturnValue(playbookWithTemplate.propertyFields);

            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            });

            // Populate the property field
            const fieldInput = findNodeByTestId(component!.toJSON(), 'property-field-field-sev');
            expect(fieldInput).not.toBeNull();
            act(() => {
                fieldInput.props.onChange({target: {value: 'Critical'}});
            });

            // Confirm button enabled after filling required field
            expect(findNodeByTestId(component!.toJSON(), 'confirm-button').props.disabled).toBe(false);

            // Switch to a different playbook — changing playbook.id triggers the useEffect reset
            mockUsePlaybook.mockReturnValue([altPlaybook, {isFetching: false, error: undefined}]);
            act(() => {
                component.update(<RunPlaybookModal {...defaultProps}/>);
            });

            // Property field still rendered (same template token) but value cleared by the reset
            const resetField = findNodeByTestId(component!.toJSON(), 'property-field-field-sev');
            expect(resetField).not.toBeNull();
            expect(resetField.props.value).toBe('');

            // Confirm button disabled because the required field is now empty
            expect(findNodeByTestId(component!.toJSON(), 'confirm-button').props.disabled).toBe(true);
        });
    });
});

describe('RunPlaybookModal — no template (free-text mode)', () => {
    beforeEach(() => {
        jest.clearAllMocks();
        mockUsePlaybookAttributesWithStatus.mockImplementation(deriveAttributesStatus);
        mockUseSelector.mockImplementation((sel: (state: unknown) => unknown) => {
            if (sel === getCurrentUserId) {
                return 'mock-user-id';
            }
            if (sel === getCurrentChannelId) {
                return '';
            }
            if (sel === getTeammateNameDisplaySetting) {
                return 0;
            }
            return 'mock-user-id';
        });
        mockUsePlaybook.mockReturnValue([basePlaybook, {isFetching: false, error: undefined}]);
        mockUseRestPlaybook.mockImplementation((id: string) => [{channel_name_template_locked: false, id}]);
    });

    it('shows the free-text run name input', () => {
        const component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
        expect(toJson(component)).toContain('run-name-input');
    });

    it('does not show name preview', () => {
        const component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
        expect(toJson(component)).not.toContain('run-name-preview');
    });

    it('does not show property field inputs', () => {
        const component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
        expect(toJson(component)).not.toContain('property-field-');
    });

    it('does not mark name as optional', () => {
        const component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
        expect(toJson(component)).not.toContain('optional');
    });

    it('does not wrap the editable name field in a tooltip', () => {
        let component: renderer.ReactTestRenderer;
        act(() => {
            component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
        });

        const tooltip = component!.root.findByType(ConditionalTooltip);
        expect(tooltip.props.show).toBe(false);
    });

    it('does not set aria-describedby or a hidden description on the editable name field', () => {
        const component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
        const tree = component.toJSON();

        const nameInput = findNodeByTestId(tree, 'run-name-input');
        expect(nameInput.props['aria-describedby']).toBeUndefined();
        expect(toJson(component)).not.toContain('run-name-readonly-desc');
    });

    describe('run name length limit', () => {
        const typeRunName = (component: renderer.ReactTestRenderer, value: string) => {
            const nameInput = findNodeByTestId(component.toJSON(), 'run-name-input');
            act(() => {
                nameInput.props.onChange({target: {value}});
            });
        };

        const renderModal = () => {
            let component: renderer.ReactTestRenderer;
            act(() => {
                component = renderer.create(<RunPlaybookModal {...defaultProps}/>);
            });
            return component!;
        };

        it.each([
            ['a 67-char name built from a prefix, ticket key and title', 'Technical Escalation: [INC-1234] Database connection pool exhausted'],
            ['a name of exactly 100 chars', 'a'.repeat(100)],
            ['a name of exactly 100 code points outside the BMP', '😀'.repeat(100)],
        ])('accepts %s', (_, name) => {
            const component = renderModal();
            typeRunName(component, name);

            expect(findNodeByTestId(component.toJSON(), 'run-name-error')).toBeNull();
            expect(findNodeByTestId(component.toJSON(), 'confirm-button').props.disabled).toBe(false);
        });

        it('rejects a 101-char name with an error and clears it once shortened to 100', () => {
            const component = renderModal();

            typeRunName(component, 'a'.repeat(101));
            const error = findNodeByTestId(component.toJSON(), 'run-name-error');
            expect(error.children).toEqual(['The run name should not exceed 100 characters']);
            expect(findNodeByTestId(component.toJSON(), 'confirm-button').props.disabled).toBe(true);

            typeRunName(component, 'a'.repeat(100));
            expect(findNodeByTestId(component.toJSON(), 'run-name-error')).toBeNull();
            expect(findNodeByTestId(component.toJSON(), 'confirm-button').props.disabled).toBe(false);
        });

        it('submits the full 100-char name to the server', async () => {
            mockCreatePlaybookRun.mockResolvedValue({id: 'run-1', channel_id: 'channel-new'});
            const name = 'a'.repeat(100);
            const component = renderModal();
            typeRunName(component, name);

            await act(async () => {
                findNodeByTestId(component.toJSON(), 'confirm-button').props.onClick();
            });

            expect(mockCreatePlaybookRun).toHaveBeenCalledTimes(1);
            expect(mockCreatePlaybookRun.mock.calls[0][3]).toBe(name);
        });
    });
});
