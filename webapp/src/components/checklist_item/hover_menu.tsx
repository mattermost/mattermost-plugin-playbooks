// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React from 'react';
import styled from 'styled-components';
import {useIntl} from 'react-intl';
import {UserProfile} from '@mattermost/types/users';

import {
    DotMenuIcon,
    DropdownIcon,
    DropdownIconRed,
    StyledDotMenuButton,
    StyledDropdownMenu,
    StyledDropdownMenuItem,
    StyledDropdownMenuItemRed,
} from 'src/components/checklist/collapsible_checklist_hover_menu';
import DotMenu from 'src/components/dot_menu';
import {ChecklistHoverMenuButton} from 'src/components/rhs/rhs_shared';
import {ChecklistItemState, OptionalTaskState, isTaskStateDisabled} from 'src/types/playbook';
import {DateTimeOption} from 'src/components/datetime_selector';
import {Mode} from 'src/components/datetime_input';
import {PropertyField} from 'src/types/properties';
import {formatConditionExpr} from 'src/utils/condition_format';

import {clientDuplicateChecklistItem} from 'src/client';
import {Condition} from 'src/types/conditions';

import AssignTo, {RoleOption} from './assign_to';
import {DueDateHoverMenuButton} from './duedate';

export interface Props {
    playbookRunId?: string;
    participantUserIds: string[];
    teamId?: string;
    channelId?: string;
    checklistNum: number;
    itemNum: number;
    isSkipped: boolean;
    isEditing: boolean;
    onEdit: () => void;
    onChange?: (item: ChecklistItemState) => void;
    description: string;
    showDescription: boolean;
    toggleDescription: () => void;
    assignee_id: string;
    assignee_type?: string;
    assignee_only_complete?: boolean;
    onAssigneeChange: (user?: UserProfile) => void;
    onExtraOptionSelected?: (value: string) => void;
    onAssigneeOnlyCompleteChange?: (value: boolean) => void;
    assigneeEditable?: boolean;
    assigneeDisabledReason?: string;
    roleOptions?: RoleOption[];
    runOwnerId?: string;
    runCreatorId?: string;
    due_date: number;
    onDueDateChange: (value?: DateTimeOption | undefined | null) => void;
    onDuplicateChecklistItem?: () => void;
    onDeleteChecklistItem?: () => void;
    onItemOpenChange?: (isOpen: boolean) => void;
    onAddConditional?: () => void;
    hasCondition?: boolean;
    onRemoveFromCondition?: () => void;
    onAssignToCondition?: (conditionId: string) => void;
    availableConditions?: Condition[];
    propertyFields?: PropertyField[];
    isChannelChecklist?: boolean;
    onAddRequirement?: () => void;
    hasRequirements?: boolean;
    requirementsDisabledReason?: string;
    itemState?: ChecklistItemState | string;
    onBlock?: () => void;
    disabledTaskStates?: OptionalTaskState[] | null;
}

const ChecklistItemHoverMenu = (props: Props) => {
    const {formatMessage} = useIntl();

    if (props.isEditing) {
        return null;
    }

    const inRun = props.playbookRunId !== undefined && !props.isChannelChecklist;
    const isOpen = props.itemState === ChecklistItemState.Open;
    const isBlocked = props.itemState === ChecklistItemState.Blocked;
    const canStart = inRun && isOpen && !isTaskStateDisabled(props.disabledTaskStates, ChecklistItemState.InProgress);
    const canBlock = inRun && (isOpen || props.itemState === ChecklistItemState.InProgress) && !isTaskStateDisabled(props.disabledTaskStates, ChecklistItemState.Blocked);
    const canSkip = props.isSkipped || !isTaskStateDisabled(props.disabledTaskStates, ChecklistItemState.Skip);

    return (
        <HoverMenu>
            {canStart &&
                <ChecklistHoverMenuButton
                    data-testid='hover-menu-start-button'
                    title={formatMessage({defaultMessage: 'Start task'})}
                    className={'icon-play-outline icon-12 btn-icon'}
                    onClick={() => props.onChange?.(ChecklistItemState.InProgress)}
                />
            }
            {props.description !== '' &&
                <ToggleDescriptionButton
                    title={formatMessage({defaultMessage: 'Toggle description'})}
                    className={'icon icon-chevron-up'}
                    $showDescription={props.showDescription}
                    onClick={props.toggleDescription}
                />
            }
            {!props.isSkipped &&
                <AssignTo
                    participantUserIds={props.participantUserIds}
                    assignee_id={props.assignee_id}
                    assignee_type={props.assignee_type}
                    assignee_only_complete={props.assignee_only_complete}
                    editable={props.assigneeEditable ?? true}
                    disabledReason={props.assigneeDisabledReason}
                    inHoverMenu={true}
                    onSelectedChange={props.onAssigneeChange}
                    onExtraOptionSelected={props.onExtraOptionSelected}
                    onAssigneeOnlyCompleteChange={props.onAssigneeOnlyCompleteChange}
                    roleOptions={props.roleOptions}
                    runOwnerUserId={props.runOwnerId}
                    runCreatorUserId={props.runCreatorId}
                    placement={'bottom-end'}
                    onOpenChange={props.onItemOpenChange}
                    teamId={props.teamId}
                    channelId={props.channelId}
                />
            }
            {!props.isSkipped &&
                <DueDateHoverMenuButton
                    date={props.due_date}
                    mode={props.playbookRunId ? Mode.DateTimeValue : Mode.DurationValue}
                    onSelectedChange={props.onDueDateChange}
                    placement={'bottom-end'}
                    onOpenChange={props.onItemOpenChange}
                    editable={props.isEditing}
                />
            }
            <ChecklistHoverMenuButton
                data-testid='hover-menu-edit-button'
                title={formatMessage({defaultMessage: 'Edit'})}
                className={'icon-pencil-outline icon-12 btn-icon'}
                onClick={() => {
                    props.onEdit();
                }}
            />
            <DotMenu
                icon={<DotMenuIcon/>}
                dotMenuButton={DotMenuButton}
                dropdownMenu={StyledDropdownMenu}
                placement='bottom-end'
                title={formatMessage({defaultMessage: 'More'})}
                onOpenChange={props.onItemOpenChange}
                focusManager={{returnFocus: false}}
            >
                <StyledDropdownMenuItem
                    onClick={() => {
                        if (props.playbookRunId) {
                            clientDuplicateChecklistItem(props.playbookRunId, props.checklistNum, props.itemNum);
                        } else {
                            props.onDuplicateChecklistItem?.();
                        }
                    }}
                >
                    <DropdownIcon className='icon-content-copy icon-16'/>
                    {formatMessage({defaultMessage: 'Duplicate task'})}
                </StyledDropdownMenuItem>
                {props.playbookRunId === undefined && !props.hasCondition && props.onAddConditional &&
                    <StyledDropdownMenuItem
                        data-testid='task-menu-add-condition'
                        onClick={() => props.onAddConditional?.()}
                    >
                        <DropdownIcon className='icon-source-branch icon-16'/>
                        {formatMessage({defaultMessage: 'Add condition'})}
                        <BetaBadge>{formatMessage({defaultMessage: 'BETA'})}</BetaBadge>
                    </StyledDropdownMenuItem>
                }
                {props.playbookRunId === undefined && props.onAddRequirement &&
                    <StyledDropdownMenuItem
                        data-testid='task-menu-add-requirement'
                        disabledAltText={props.requirementsDisabledReason}
                        disabled={Boolean(props.requirementsDisabledReason)}
                        onClick={() => props.onAddRequirement?.()}
                    >
                        <DropdownIcon className='icon-check-circle-outline icon-16'/>
                        {props.hasRequirements ? formatMessage({defaultMessage: 'Edit requirements'}) : formatMessage({defaultMessage: 'Add a requirement'})}
                    </StyledDropdownMenuItem>
                }
                {props.playbookRunId === undefined && props.hasCondition && props.onRemoveFromCondition &&
                    <StyledDropdownMenuItem
                        data-testid='task-menu-remove-condition'
                        onClick={() => props.onRemoveFromCondition?.()}
                    >
                        <DropdownIcon className='icon-exit-to-app icon-16'/>
                        {formatMessage({defaultMessage: 'Remove from condition'})}
                    </StyledDropdownMenuItem>
                }
                {props.playbookRunId === undefined && props.availableConditions && props.availableConditions.length > 0 && props.onAssignToCondition && (
                    <>
                        <StyledDropdownMenuItem
                            as='div'
                            data-testid='task-menu-assign-condition-header'
                            style={{padding: '8px 16px', opacity: 0.6, fontSize: '12px', fontWeight: 600}}
                        >
                            {props.hasCondition ? formatMessage({defaultMessage: 'Move to condition:'}) : formatMessage({defaultMessage: 'Assign to condition:'})}
                        </StyledDropdownMenuItem>
                        {props.availableConditions.map((condition) => {
                            // Format the condition with propertyFields if available, otherwise show ID
                            const displayText = props.propertyFields && props.propertyFields.length > 0 ? formatConditionExpr(
                                condition.condition_expr,
                                props.propertyFields,
                                formatMessage({defaultMessage: 'is'}),
                                formatMessage({defaultMessage: 'is not'}),
                                formatMessage({defaultMessage: 'AND'}),
                                formatMessage({defaultMessage: 'OR'})
                            ) : `ID: ${condition.id.substring(0, 8)}...`;

                            return (
                                <StyledDropdownMenuItem
                                    key={condition.id}
                                    data-testid={`task-menu-assign-condition-${condition.id}`}
                                    onClick={() => props.onAssignToCondition?.(condition.id)}
                                >
                                    <DropdownIcon className='icon-source-branch icon-16'/>
                                    <ConditionTextWrapper>
                                        {displayText}
                                    </ConditionTextWrapper>
                                </StyledDropdownMenuItem>
                            );
                        })}
                    </>
                )}
                {canStart &&
                    <StyledDropdownMenuItem
                        data-testid='task-menu-start'
                        onClick={() => props.onChange?.(ChecklistItemState.InProgress)}
                    >
                        <DropdownIcon className='icon-play-outline icon-16'/>
                        {formatMessage({defaultMessage: 'Start task'})}
                    </StyledDropdownMenuItem>
                }
                {canBlock &&
                    <StyledDropdownMenuItem
                        data-testid='task-menu-block'
                        onClick={() => props.onBlock?.()}
                    >
                        <DropdownIcon className='icon-alert-outline icon-16'/>
                        {formatMessage({defaultMessage: 'Mark as blocked'})}
                    </StyledDropdownMenuItem>
                }
                {inRun && isBlocked &&
                    <StyledDropdownMenuItem
                        data-testid='task-menu-unblock'
                        onClick={() => props.onChange?.(ChecklistItemState.InProgress)}
                    >
                        <DropdownIcon className='icon-play-outline icon-16'/>
                        {formatMessage({defaultMessage: 'Unblock task'})}
                    </StyledDropdownMenuItem>
                }
                {props.playbookRunId !== undefined && canSkip &&
                    <StyledDropdownMenuItem
                        onClick={() => props.onChange?.(props.isSkipped ? ChecklistItemState.Open : ChecklistItemState.Skip)}
                    >
                        <DropdownIcon className={props.isSkipped ? 'icon-refresh icon-16 btn-icon' : 'icon-close icon-16 btn-icon'}/>
                        {props.isSkipped ? formatMessage({defaultMessage: 'Restore task'}) : formatMessage({defaultMessage: 'Skip task'})}
                    </StyledDropdownMenuItem>
                }
                {(props.playbookRunId === undefined || props.isChannelChecklist) &&
                    <StyledDropdownMenuItemRed
                        onClick={() => props.onDeleteChecklistItem?.()}
                    >
                        <DropdownIconRed className={'icon-trash-can-outline icon-16'}/>
                        {formatMessage({defaultMessage: 'Delete task'})}
                    </StyledDropdownMenuItemRed>
                }
            </DotMenu>
        </HoverMenu>
    );
};

export const HoverMenu = styled.div`
    position: absolute;
    top: -6px;
    right: 1px;
    display: flex;
    height: 32px;
    align-items: center;
    padding: 0 3px;
    border: 1px solid var(--center-channel-color-08);
    border-radius: 4px;
    background: var(--center-channel-bg);
    box-shadow: 0 2px 3px rgba(0 0 0 / 0.08);
`;

const ToggleDescriptionButton = styled(ChecklistHoverMenuButton) <{$showDescription: boolean}>`
    padding: 0;
    border-radius: 4px;

    &::before {
        transform: ${({$showDescription}) => ($showDescription ? 'rotate(0deg)' : 'rotate(180deg)')};
        transition: all 0.2s linear;
    }
`;

const DotMenuButton = styled(StyledDotMenuButton)`
    width: 24px;
    height: 24px;
`;

const ConditionTextWrapper = styled.span`
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
`;

const BetaBadge = styled.span`
    display: inline-flex;
    align-items: center;
    margin-left: 6px;
    padding: 0 6px;
    height: 16px;
    border-radius: 4px;
    background-color: #5D89EA;
    color: var(--button-color, #FFF);
    font-family: "Open Sans";
    font-size: 10px;
    font-style: normal;
    font-weight: 600;
    line-height: 16px;
    letter-spacing: 0.2px;
    text-transform: uppercase;
`;

export default ChecklistItemHoverMenu;
