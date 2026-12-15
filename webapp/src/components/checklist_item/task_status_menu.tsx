// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React, {useEffect, useRef, useState} from 'react';
import {useIntl} from 'react-intl';
import styled from 'styled-components';
import {Tag, TagType} from '@mattermost/compass-ui/components/tag';
import {PopoverMenu} from '@mattermost/compass-ui/components/popover-menu';
import {MenuItem} from '@mattermost/compass-ui/components/menu-item';
import {useAnchoredPopupPortal} from '@mattermost/compass-ui/hooks/use-anchored-popup-portal';
import {useOutsideClose} from '@mattermost/compass-ui/hooks/use-outside-close';

import {ChecklistItemState, OptionalTaskState, isTaskStateDisabled} from 'src/types/playbook';

const STATES = [
    ChecklistItemState.Open,
    ChecklistItemState.InProgress,
    ChecklistItemState.Blocked,
    ChecklistItemState.Closed,
    ChecklistItemState.Skip,
];

const TAG_TYPES: Record<ChecklistItemState, TagType> = {
    [ChecklistItemState.Open]: 'default',
    [ChecklistItemState.InProgress]: 'info',
    [ChecklistItemState.Blocked]: 'danger',
    [ChecklistItemState.Closed]: 'success',
    [ChecklistItemState.Skip]: 'default',
};

// Known states in display order; anything else from the server reads as open.
const toState = (state: string): ChecklistItemState => (STATES.includes(state as ChecklistItemState) ? state as ChecklistItemState : ChecklistItemState.Open);

interface Props {
    state: string;
    disabledStates?: OptionalTaskState[] | null;
    readOnly?: boolean;
    readOnlyReason?: string;
    onSelect: (state: ChecklistItemState) => void;
    onOpenChange?: (open: boolean) => void;
}

const TaskStatusMenu = ({state, disabledStates, readOnly, readOnlyReason, onSelect, onOpenChange}: Props) => {
    const {formatMessage} = useIntl();
    const [open, setOpen] = useState(false);
    const anchorRef = useRef<HTMLButtonElement>(null);
    const current = toState(state);

    const labels: Record<ChecklistItemState, string> = {
        [ChecklistItemState.Open]: formatMessage({defaultMessage: 'To do'}),
        [ChecklistItemState.InProgress]: formatMessage({defaultMessage: 'In progress'}),
        [ChecklistItemState.Blocked]: formatMessage({defaultMessage: 'Blocked'}),
        [ChecklistItemState.Closed]: formatMessage({defaultMessage: 'Done'}),
        [ChecklistItemState.Skip]: formatMessage({defaultMessage: 'Skipped'}),
    };

    const setMenuOpen = (next: boolean) => {
        setOpen(next);
        onOpenChange?.(next);
    };

    const {renderPortal, portalRef, style} = useAnchoredPopupPortal(anchorRef, open, {preferredHeight: 220, side: 'auto', gap: 4});
    useOutsideClose(anchorRef, open, () => setMenuOpen(false), portalRef);

    useEffect(() => {
        if (!open) {
            return undefined;
        }
        const menuItems = () => Array.from(portalRef.current?.querySelectorAll<HTMLElement>('[role="menuitemradio"]') ?? []);
        const focusFrame = requestAnimationFrame(() => {
            const items = menuItems();
            (items.find((item) => item.getAttribute('aria-checked') === 'true') ?? items[0])?.focus();
        });
        const onKeyDown = (e: KeyboardEvent) => {
            if (e.key === 'Escape') {
                setOpen(false);
                onOpenChange?.(false);
                anchorRef.current?.focus();
                return;
            }
            const items = menuItems();
            const focusInMenu = Boolean(portalRef.current?.contains(document.activeElement));
            if (!focusInMenu || !items.length || !['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(e.key)) {
                return;
            }
            e.preventDefault();
            const index = items.indexOf(document.activeElement as HTMLElement);
            let next = 0;
            if (e.key === 'End') {
                next = items.length - 1;
            } else if (e.key === 'ArrowDown') {
                next = (index + 1) % items.length;
            } else if (e.key === 'ArrowUp') {
                next = index <= 0 ? items.length - 1 : index - 1;
            }
            items[next].focus();
        };
        document.addEventListener('keydown', onKeyDown);
        return () => {
            cancelAnimationFrame(focusFrame);
            document.removeEventListener('keydown', onKeyDown);
        };
    }, [open, onOpenChange, portalRef]);

    const isAllowed = (s: ChecklistItemState) => {
        if (s === current) {
            return true;
        }
        if (s === ChecklistItemState.Blocked && current !== ChecklistItemState.Open && current !== ChecklistItemState.InProgress) {
            return false;
        }

        // Unblocking stays possible so a task never gets stuck.
        if (s === ChecklistItemState.InProgress && current === ChecklistItemState.Blocked) {
            return true;
        }
        return !isTaskStateDisabled(disabledStates, s);
    };
    const choices = STATES.filter(isAllowed);

    return (
        <>
            <Trigger
                ref={anchorRef}
                type='button'
                data-testid='task-status-trigger'
                aria-haspopup='menu'
                aria-expanded={open}
                aria-label={formatMessage({defaultMessage: 'Task status: {status}'}, {status: labels[current]})}
                title={readOnly ? readOnlyReason : undefined}
                disabled={readOnly}
                onClick={(e) => {
                    e.stopPropagation();
                    setMenuOpen(!open);
                }}
            >
                <Tag
                    label={labels[current]}
                    type={TAG_TYPES[current]}
                    size='x-small'
                />
                {!readOnly && <i className='icon icon-chevron-down icon-12'/>}
            </Trigger>
            {open && renderPortal(
                <div
                    ref={portalRef}
                    style={style}
                >
                    <PopoverMenu
                        open={open}
                        role='menu'
                        data-testid='task-status-menu'
                    >
                        {choices.map((choice) => (
                            <MenuItem
                                key={choice || 'open'}
                                role='menuitemradio'
                                aria-checked={choice === current}
                                data-testid={`task-status-option-${choice || 'open'}`}
                                label={labels[choice]}
                                active={choice === current}
                                leadingElement={false}
                                trailingElement={choice === current}
                                onClick={() => {
                                    setMenuOpen(false);
                                    anchorRef.current?.focus();
                                    if (choice !== current) {
                                        onSelect(choice);
                                    }
                                }}
                            />
                        ))}
                    </PopoverMenu>
                </div>,
            )}
        </>
    );
};

const Trigger = styled.button`
    display: inline-flex;
    flex-shrink: 0;
    align-items: center;
    padding: 0 var(--spacing-xxxs);
    border: none;
    border-radius: var(--radius-s);
    background: transparent;
    color: rgba(var(--center-channel-color-rgb), 0.56);
    gap: var(--spacing-xxxs);

    &:hover:not(:disabled) {
        background: rgba(var(--center-channel-color-rgb), 0.08);
    }

    &:focus-visible {
        outline: 2px solid var(--button-bg);
    }

    &:disabled {
        cursor: default;
    }
`;

export default TaskStatusMenu;
