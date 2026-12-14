// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React, {
    useEffect,
    useMemo,
    useRef,
    useState,
} from 'react';
import {useStore} from 'react-redux';

import {useIntl} from 'react-intl';
import ReactSelect, {
    ActionTypes,
    ControlProps,
    InputActionMeta,
    StylesConfig,
} from 'react-select';
import {debounce} from 'lodash';

import {getCurrentUserId, makeGetProfilesByIdsAndUsernames} from 'mattermost-redux/selectors/entities/users';
import {GlobalState} from '@mattermost/types/store';
import {UserProfile} from '@mattermost/types/users';

import {Placement} from '@floating-ui/react';

import {useUpdateEffect} from 'react-use';

import styled, {css} from 'styled-components';

import {useAppSelector} from 'src/hooks/redux';

import Profile from 'src/components/profile/profile';
import ProfileButton from 'src/components/profile/profile_button';

import {FilterButton} from 'src/components/backstage/styles';

import Dropdown from 'src/components/dropdown';

const SEARCH_DEBOUNCE_MS = 200;

export interface Option {
    value: string;
    label: JSX.Element | string;
    user: UserProfile;
}

export interface ExtraOption {
    value: string;
    label: JSX.Element | string;
    isExtraOption: true;
}

export interface ExtraSection {
    label: string;
    options: ExtraOption[];
}

type AnyOption = Option | ExtraOption;

interface ActionObj {
    action: ActionTypes;
}

interface UserGroup {
    defaultLabel: string;
    subsetLabel: string;
    subsetUserIds: string[];
}

interface Props {
    testId?: string
    selectedUserId?: string;
    placeholder: React.ReactNode;
    placeholderButtonClass?: string;
    profileButtonClass?: string;
    onlyPlaceholder?: boolean;
    enableEdit: boolean;
    onEditDisabledClick?: () => void
    isClearable?: boolean;
    customControl?: (props: ControlProps<Option, boolean>) => React.ReactElement;
    controlledOpenToggle?: boolean;
    withoutProfilePic?: boolean;
    defaultValue?: string;
    selfIsFirstOption?: boolean;
    onSelectedChange?: (user?: UserProfile) => void;
    customControlProps?: any;
    placement?: Placement;
    className?: string;
    customDropdownArrow?: React.ReactNode;
    onOpenChange?: (isOpen: boolean) => void;

    /**
     * Handler for getting the main user group.
     */
    getAllUsers: () => Promise<UserProfile[]>;

    /**
     * Server-side search run as the user types. Matches are added to the options, so users
     * missing from getAllUsers (which typically returns only the first page) can still be found.
     */
    searchUsers?: (term: string) => Promise<UserProfile[]>;

    /**
     * When passed, two user groups will be shown in the dropdown
     * - one with subsetLabel with all the users that are in the subsetUserIds
     * - one with defaultLabel and the rest of the users
     */
    userGroups?: UserGroup;
    extraSections?: ExtraSection[];
    onExtraOptionSelected?: (value: string) => void;
    assignedDisplay?: React.ReactNode;
    dropdownContainerStyles?: ReturnType<typeof css>;
}

export default function ProfileSelector(props: Props) {
    const currentUserId = useAppSelector(getCurrentUserId);
    const {formatMessage} = useIntl();

    const [isOpen, setOpen] = useState(false);
    const toggleOpen = () => {
        if (!isOpen) {
            fetchUsers();
        }
        setOpen(!isOpen);
    };

    // props.userGroups?.subsetUserIds are not guaranteed to be in the page returned by props.getAllUsers
    // but they're expected to be at redux
    const getProfiles = makeGetProfilesByIdsAndUsernames();
    const store = useStore<GlobalState>();
    const usersInSubset = getProfiles(store.getState(), {allUserIds: props.userGroups?.subsetUserIds || [], allUsernames: []});

    useUpdateEffect(() => {
        props.onOpenChange?.(isOpen);
    }, [isOpen]);

    // Allow the parent component to control the open state -- only after mounting.
    const [oldOpenToggle, setOldOpenToggle] = useState(props.controlledOpenToggle);
    useEffect(() => {
        if (props.controlledOpenToggle !== undefined && props.controlledOpenToggle !== oldOpenToggle) {
            setOpen(!isOpen);
            setOldOpenToggle(props.controlledOpenToggle);
        }
    }, [props.controlledOpenToggle]);

    const [userInSubsetOptions, setUserInSubsetOptions] = useState<Option[]>([]);
    const [userNotInSubsetOptions, setUserNotInSubsetOptions] = useState<Option[]>([]);

    const [searchedUsers, setSearchedUsers] = useState<UserProfile[]>([]);
    const latestSearchTerm = useRef('');
    const searchUsersRef = useRef(props.searchUsers);
    searchUsersRef.current = props.searchUsers;

    const debouncedSearch = useMemo(() => debounce(async (term: string) => {
        const users = await searchUsersRef.current?.(term) ?? [];
        if (term === latestSearchTerm.current) {
            setSearchedUsers(users);
        }
    }, SEARCH_DEBOUNCE_MS), []);

    useEffect(() => () => debouncedSearch.cancel(), [debouncedSearch]);

    useUpdateEffect(() => {
        if (!isOpen) {
            debouncedSearch.cancel();
            latestSearchTerm.current = '';
            setSearchedUsers([]);
        }
    }, [isOpen]);

    const onInputChange = (term: string, {action}: InputActionMeta) => {
        if (action !== 'input-change' || !props.searchUsers) {
            return;
        }
        const trimmed = term.trim();
        latestSearchTerm.current = trimmed;
        if (!trimmed) {
            debouncedSearch.cancel();
            setSearchedUsers([]);
            return;
        }
        debouncedSearch(trimmed);
    };

    const nameAsText = (userName: string, firstName: string, lastName: string, nickName: string): string => {
        return '@' + userName + getUserDescription(firstName, lastName, nickName);
    };

    const needsSuffix = (userId: string) => {
        return props.selfIsFirstOption && userId === currentUserId;
    };

    const userToOption = (user: UserProfile) => {
        return {
            value: nameAsText(user.username, user.first_name, user.last_name, user.nickname),
            label: (
                <Profile
                    userId={user.id}
                    nameFormatter={needsSuffix(user.id) ? formatProfileName(' (assign to me)') : formatProfileName('')}
                />
            ),
            user,
        } as Option;
    };

    async function fetchUsers() {
        const subsetUserIds = props.userGroups?.subsetUserIds || [];
        const allUsers = await props.getAllUsers();
        const usersNotInSubset = allUsers.filter((user) => !subsetUserIds.find((userId) => userId === user.id));

        const optionNotInSubsetGroup = usersNotInSubset.map((user: UserProfile) => userToOption(user));
        const optionSubsetGroup = usersInSubset.map((user: UserProfile) => userToOption(user));

        if (props.selfIsFirstOption) {
            const idx = optionSubsetGroup.findIndex((elem) => elem.user.id === currentUserId);
            if (idx > 0) {
                const currentUser = optionSubsetGroup.splice(idx, 1);
                optionSubsetGroup.unshift(currentUser[0]);
            }
        }

        setUserNotInSubsetOptions(optionNotInSubsetGroup);
        setUserInSubsetOptions(optionSubsetGroup);
    }

    // Fill in the userOptions on mount.
    useEffect(() => {
        fetchUsers();
    }, []);

    const [selected, setSelected] = useState<Option | null>(null);

    // Whenever the selectedUserId changes we have to set the selected, but we can only do this once we
    // have userOptions
    useEffect(() => {
        if (userInSubsetOptions.length === 0) {
            return;
        }
        const user = userInSubsetOptions.find((option: Option) => option.user.id === props.selectedUserId);
        if (user) {
            setSelected(user);
        } else {
            setSelected(null);
        }
    }, [userInSubsetOptions, props.selectedUserId]);

    const onSelectedChange = async (value: AnyOption | undefined, action: ActionObj) => {
        if (action.action === 'clear') {
            return;
        }
        toggleOpen();
        if (value && 'isExtraOption' in value && value.isExtraOption) {
            props.onExtraOptionSelected?.(value.value);
            return;
        }
        const userOption = value as Option | undefined;
        if (userOption?.user.id === selected?.user.id) {
            return;
        }
        if (props.onSelectedChange) {
            props.onSelectedChange(userOption?.user);
        }
    };

    const dropdownArrow = props.customDropdownArrow ? props.customDropdownArrow : (
        <i className={'icon-chevron-down icon--small ml-2'}/>
    );

    let target;
    if (props.assignedDisplay) {
        target = (
            <button
                onClick={(e) => {
                    e.stopPropagation();
                    if (props.enableEdit) {
                        toggleOpen();
                    }
                }}
                disabled={!props.enableEdit}
                className={props.profileButtonClass || 'Assigned-button'}
            >
                {props.assignedDisplay}
                {props.enableEdit && dropdownArrow}
            </button>
        );
    } else if (props.selectedUserId) {
        target = (
            <ProfileButton
                enableEdit={props.enableEdit}
                userId={props.selectedUserId}
                withoutProfilePic={props.withoutProfilePic}
                profileButtonClass={props.profileButtonClass}
                onClick={props.enableEdit ? toggleOpen : () => null}
                customDropdownArrow={props.customDropdownArrow}
            />
        );
    } else if (props.placeholderButtonClass) {
        target = (
            <button
                onClick={() => {
                    if (props.enableEdit) {
                        toggleOpen();
                    }
                }}
                disabled={!props.enableEdit}
                className={props.placeholderButtonClass}
            >
                {props.placeholder}
                {selected !== null && dropdownArrow}
            </button>
        );
    } else {
        target = (
            <FilterButton
                $active={isOpen}
                onClick={() => {
                    if (props.enableEdit) {
                        toggleOpen();
                    }
                }}
            >
                {selected === null ? props.placeholder : selected.label}
                {selected !== null && dropdownArrow}
            </FilterButton>
        );
    }

    if (props.onlyPlaceholder) {
        target = (
            <div>
                {props.placeholder}
            </div>
        );
    }
    const targetWrapped = (
        <div
            data-testid={props.testId}
            onClick={props.enableEdit ? toggleOpen : props.onEditDisabledClick}
            className={props.className}
        >
            {target}
        </div>
    );

    const noDropdown = {DropdownIndicator: null, IndicatorSeparator: null};
    const components = props.customControl ? {
        ...noDropdown,
        Control: props.customControl,
    } : noDropdown;

    const loadedUserIds = new Set([...userInSubsetOptions, ...userNotInSubsetOptions].map((option) => option.user.id));
    const subsetUserIdSet = new Set(props.userGroups?.subsetUserIds || []);
    const newSearchedUsers = searchedUsers.filter((user) => !loadedUserIds.has(user.id));
    const inSubsetOptions = [
        ...userInSubsetOptions,
        ...newSearchedUsers.filter((user) => subsetUserIdSet.has(user.id)).map(userToOption),
    ];
    const notInSubsetOptions = [
        ...userNotInSubsetOptions,
        ...newSearchedUsers.filter((user) => !subsetUserIdSet.has(user.id)).map(userToOption),
    ];

    const getSelectOptions = () => {
        const getUserOptions = () => {
            if (!props.userGroups) {
                return notInSubsetOptions;
            }
            if (notInSubsetOptions.length === 0) {
                return inSubsetOptions;
            }
            return [
                {label: props.userGroups?.subsetLabel, options: inSubsetOptions},
                {label: props.userGroups?.defaultLabel, options: notInSubsetOptions},
            ];
        };

        if (!props.extraSections || props.extraSections.length === 0) {
            return getUserOptions();
        }

        // getUserOptions returns grouped sections only when props.userGroups is set AND
        // both subset and non-subset lists are non-empty. Normalize to grouped for merging.
        const userOptions = getUserOptions();
        const isGrouped = props.userGroups && notInSubsetOptions.length > 0;
        const userSections = isGrouped ?
            userOptions as Array<{label: string; options: Option[]}> :
            [{label: '', options: userOptions as Option[]}];
        return [...props.extraSections, ...userSections];
    };

    return (
        <Dropdown
            target={targetWrapped}
            placement={props.placement}
            isOpen={isOpen}
            onOpenChange={setOpen}
            containerStyles={props.dropdownContainerStyles}
        >
            <ReactSelect
                autoFocus={true}
                backspaceRemovesValue={false}
                components={components}
                controlShouldRenderValue={false}
                hideSelectedOptions={false}
                isClearable={props.isClearable}
                menuIsOpen={true}
                options={getSelectOptions()}
                placeholder={formatMessage({defaultMessage: 'Search'})}
                styles={selectStyles}
                tabSelectsValue={false}
                value={selected}
                onChange={(option, action) => onSelectedChange(option as AnyOption, action as ActionObj)}
                onInputChange={onInputChange}
                classNamePrefix='playbook-react-select'
                className='playbook-react-select'
                {...props.customControlProps}
            />
        </Dropdown>
    );
}

// styles for the select component
const selectStyles: StylesConfig<Option, boolean> = {
    control: (provided, state) => ({
        ...provided,
        minWidth: 240,
        margin: 8,
        backgroundColor: 'var(--center-channel-bg)',
        border: 'none',
        borderRadius: '4px',
        boxShadow: state.isFocused ?
            'inset 0 0 0 2px var(--button-bg)' :
            'inset 0 0 0 1px rgba(var(--center-channel-color-rgb), 0.16)',
        '&:hover': {
            boxShadow: state.isFocused ?
                'inset 0 0 0 2px var(--button-bg)' :
                'inset 0 0 0 1px rgba(var(--center-channel-color-rgb), 0.24)',
        },
    }),
    input: (provided) => ({
        ...provided,
        color: 'var(--center-channel-color)',
        margin: 0,
    }),
    placeholder: (provided) => ({
        ...provided,
        color: 'rgba(var(--center-channel-color-rgb), 0.56)',
    }),
    menu: () => ({boxShadow: 'none'}),
    option: (provided, state) => {
        const hoverColor = 'rgba(20, 93, 191, 0.08)';
        const bgHover = state.isFocused ? hoverColor : 'transparent';
        return {
            ...provided,
            backgroundColor: state.isSelected ? hoverColor : bgHover,
            color: 'unset',
        };
    },
    groupHeading: (provided) => ({
        ...provided,
        fontWeight: 600,
    }),
};

const getFullName = (firstName: string, lastName: string): string => {
    return (firstName + ' ' + lastName).trim();
};

const getUserDescription = (firstName: string, lastName: string, nickName: string): string => {
    if ((firstName || lastName) && nickName) {
        return ` ${getFullName(firstName, lastName)} (${nickName})`;
    } else if (nickName) {
        return ` (${nickName})`;
    } else if (firstName || lastName) {
        return ` ${getFullName(firstName, lastName)}`;
    }

    return '';
};

export const formatProfileName = (descriptionSuffix: string) => {
    return (preferredName: string, userName: string, firstName: string, lastName: string, nickName: string) => {
        const name = '@' + userName;
        const description = getUserDescription(firstName, lastName, nickName) + descriptionSuffix;
        return (
            <>
                <span>{name}</span>
                {description && <Description className={'description'}>{description}</Description>}
            </>
        );
    };
};

const Description = styled.span`
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
`;
