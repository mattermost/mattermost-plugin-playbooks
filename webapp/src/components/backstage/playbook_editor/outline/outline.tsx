// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import styled from 'styled-components';
import React, {
    Children,
    ReactNode,
    useCallback,
    useRef,
    useState,
} from 'react';

import {useIntl} from 'react-intl';

import MarkdownEdit from 'src/components/markdown_edit';
import ChecklistList from 'src/components/checklist/checklist_list';
import {Toggle} from 'src/components/backstage/playbook_edit/automation/toggle';
import PlaybookActionsModal from 'src/components/playbook_actions_modal';
import {FullPlaybook, Loaded, useUpdatePlaybook} from 'src/hooks/playbooks';
import {clientFetchPlaybook, savePlaybook} from 'src/client';
import {useToaster} from 'src/components/backstage/toast_banner';
import {ToastStyle} from 'src/components/backstage/toast';
import {useAllowRetrospectiveAccess} from 'src/hooks';
import {Checklist, OptionalTaskState, PlaybookWithChecklist} from 'src/types/playbook';
import {PlaybookType, TimingMetric} from 'src/types/timing_metrics';
import OwnerGroupOnlyActionsToggle from 'src/components/backstage/playbook_editor/owner_group_only_actions_toggle';

import StatusUpdates from './section_status_updates';
import SectionAdminSettings from './section_admin_settings';
import Retrospective from './section_retrospective';
import SectionTiming from './section_timing';
import SectionTaskStates from './section_task_states';
import Actions, {PhasesChange} from './section_actions';
import ScrollNavBase from './scroll_nav';
import Section from './section';

interface Props {
    playbook: Loaded<FullPlaybook>;
    refetch: () => void;
    canEdit?: boolean;
    adminOnlyEdit?: boolean;
    showAdminSettings?: boolean;
    restPlaybook?: PlaybookWithChecklist;
}

type StyledAttrs = {className?: string};

const Outline = ({playbook, refetch, canEdit = true, adminOnlyEdit, showAdminSettings = false, restPlaybook}: Props) => {
    const {formatMessage} = useIntl();
    const updatePlaybook = useUpdatePlaybook(playbook.id);
    const retrospectiveAccess = useAllowRetrospectiveAccess();
    const toaster = useToaster();
    const [adminOnlyEditOverride, setAdminOnlyEditOverride] = useState<boolean | undefined>(undefined);
    const effectiveAdminOnlyEdit = adminOnlyEditOverride ?? adminOnlyEdit ?? false;
    const archived = playbook.delete_at !== 0;
    const [ownerGroupOnlyActionsOverride, setOwnerGroupOnlyActionsOverride] = useState<boolean | undefined>(undefined);
    const [isSavingOwnerGroupOnlyActions, setIsSavingOwnerGroupOnlyActions] = useState(false);
    const effectiveOwnerGroupOnlyActions = ownerGroupOnlyActionsOverride ?? restPlaybook?.owner_group_only_actions;
    const effectiveRestPlaybook = restPlaybook && effectiveOwnerGroupOnlyActions !== undefined ? {...restPlaybook, owner_group_only_actions: effectiveOwnerGroupOnlyActions} : restPlaybook;
    const [checklistCollapseState, setChecklistCollapseState] = useState<Record<number, boolean>>({});
    const [autoArchiveOverride, setAutoArchiveOverride] = useState<boolean | undefined>(undefined);
    const effectiveAutoArchive = autoArchiveOverride ?? restPlaybook?.auto_archive_channel ?? false;
    const [phasesOverride, setPhasesOverride] = useState<PhasesChange>({});

    // The phase settings the server confirmed since the page loaded: restPlaybook is not fetched again
    // after a save, so a failed save goes back to these rather than to what the page loaded with.
    const confirmedPhases = useRef<PhasesChange>({});
    const latestPhasesSave = useRef(0);
    const effectivePhases = {
        enabled: phasesOverride.phases_enabled ?? restPlaybook?.phases_enabled ?? false,
        useTaskLists: phasesOverride.use_checklists_as_phases ?? restPlaybook?.use_checklists_as_phases ?? false,
        custom: phasesOverride.custom_phases ?? restPlaybook?.custom_phases ?? [],
    };
    const [bulkEditMode, setBulkEditMode] = useState(false);
    const latestToggleReq = useRef(0);
    const [newChannelOnlyOverride, setNewChannelOnlyOverride] = useState<boolean | undefined>(undefined);
    const savingNewChannelOnly = useRef(false);
    const effectiveNewChannelOnly = newChannelOnlyOverride ?? restPlaybook?.new_channel_only ?? false;
    const [timingOverride, setTimingOverride] = useState<{playbookType: PlaybookType, timingMetrics: TimingMetric[]} | undefined>(undefined);
    const playbookType = timingOverride?.playbookType ?? restPlaybook?.playbook_type ?? PlaybookType.Operational;
    const timingMetrics = timingOverride?.timingMetrics ?? restPlaybook?.timing_metrics ?? [];
    const [disabledTaskStatesOverride, setDisabledTaskStatesOverride] = useState<OptionalTaskState[] | undefined>(undefined);
    const disabledTaskStates = disabledTaskStatesOverride ?? restPlaybook?.disabled_task_states ?? [];
    const confirmedTaskStates = useRef<OptionalTaskState[] | undefined>(undefined);
    const latestTaskStatesSave = useRef(0);

    // Settings are saved by fetching the latest playbook and PUTting it whole, so two saves in
    // flight at once could each overwrite the other's change. Run them one after another.
    const saveQueue = useRef<Promise<unknown>>(Promise.resolve());
    const saveWithLatest = (playbookId: string, change: (latest: PlaybookWithChecklist) => PlaybookWithChecklist) => {
        const save = () => clientFetchPlaybook(playbookId).then((latest) => {
            if (!latest) {
                throw new Error('Unable to fetch latest playbook before save');
            }
            return savePlaybook(change(latest));
        });
        const next = saveQueue.current.then(save, save);
        saveQueue.current = next.catch(() => undefined);
        return next;
    };

    const onChecklistCollapsedStateChange = (checklistIndex: number, state: boolean) => {
        setChecklistCollapseState({
            ...checklistCollapseState,
            [checklistIndex]: state,
        });
    };
    const onEveryChecklistCollapsedStateChange = (state: Record<number, boolean>) => {
        setChecklistCollapseState(state);
    };

    const handleNewChannelOnlyChange = ({new_channel_only}: {new_channel_only: boolean}) => {
        if (archived || !playbook.id || savingNewChannelOnly.current || !restPlaybook) {
            return;
        }
        const prev = effectiveNewChannelOnly;
        if (prev === new_channel_only) {
            return;
        }
        setNewChannelOnlyOverride(new_channel_only);
        savingNewChannelOnly.current = true;
        saveWithLatest(restPlaybook.id, (latest) => ({...latest, new_channel_only, channel_mode: new_channel_only ? 'create_new_channel' : latest.channel_mode}))
            .then(() => {
                refetch();
            })
            .catch(() => {
                setNewChannelOnlyOverride(prev);
                toaster.add({
                    content: formatMessage({defaultMessage: 'Failed to save setting. Please try again.'}),
                    toastStyle: ToastStyle.Failure,
                });
            })
            .finally(() => {
                savingNewChannelOnly.current = false;
            });
    };

    const changePhases = (change: PhasesChange) => {
        if (archived || !canEdit || !restPlaybook) {
            return;
        }

        // Turning phases on for the first time starts from the task lists, the common case.
        const turnsOn = change.phases_enabled === true && !effectivePhases.enabled;
        const applied: PhasesChange = turnsOn && !effectivePhases.useTaskLists && effectivePhases.custom.length === 0 && change.use_checklists_as_phases === undefined ? {...change, use_checklists_as_phases: true} : change;

        setPhasesOverride((current) => ({...current, ...applied}));
        latestPhasesSave.current += 1;
        const saveID = latestPhasesSave.current;
        saveWithLatest(restPlaybook.id, (latest) => ({...latest, ...applied}))
            .then(() => {
                confirmedPhases.current = {...confirmedPhases.current, ...applied};
                if (saveID === latestPhasesSave.current) {
                    setPhasesOverride(confirmedPhases.current);
                }
                refetch();
            })
            .catch(() => {
                setPhasesOverride(confirmedPhases.current);
                refetch();
                toaster.add({
                    content: formatMessage({defaultMessage: 'Failed to save setting. Please try again.'}),
                    toastStyle: ToastStyle.Failure,
                });
            });
    };

    const changeDisabledTaskStates = (next: OptionalTaskState[]) => {
        if (archived || !canEdit || !restPlaybook) {
            return;
        }
        if (confirmedTaskStates.current === undefined) {
            confirmedTaskStates.current = restPlaybook.disabled_task_states ?? [];
        }
        setDisabledTaskStatesOverride(next);
        latestTaskStatesSave.current += 1;
        const saveID = latestTaskStatesSave.current;
        saveWithLatest(restPlaybook.id, (latest) => ({...latest, disabled_task_states: next}))
            .then(() => {
                confirmedTaskStates.current = next;
            })
            .catch(() => {
                if (saveID === latestTaskStatesSave.current) {
                    setDisabledTaskStatesOverride(confirmedTaskStates.current);
                }
                toaster.add({
                    content: formatMessage({defaultMessage: 'Failed to save setting. Please try again.'}),
                    toastStyle: ToastStyle.Failure,
                });
            });
    };

    const toggleStatusUpdate = () => {
        if (archived || !canEdit) {
            return;
        }
        updatePlaybook({
            statusUpdateEnabled: !playbook.status_update_enabled,
            webhookOnStatusUpdateEnabled: !playbook.status_update_enabled,
            broadcastEnabled: !playbook.status_update_enabled,
        });
    };

    const handleAutoArchiveChange = (updated: {auto_archive_channel: boolean}) => {
        if (!archived && playbook.id) {
            const prev = effectiveAutoArchive;
            const isForcedLinkedReset =
                updated.auto_archive_channel === false &&
                restPlaybook?.channel_mode === 'link_existing_channel';
            setAutoArchiveOverride(updated.auto_archive_channel);
            saveWithLatest(playbook.id, (latest) => ({...latest, auto_archive_channel: updated.auto_archive_channel}))
                .then(() => refetch())
                .catch(() => {
                    if (!isForcedLinkedReset) {
                        setAutoArchiveOverride(prev);
                    }
                    toaster.add({
                        content: formatMessage({defaultMessage: 'Failed to save setting. Please try again.'}),
                        toastStyle: ToastStyle.Failure,
                    });
                });
        }
    };

    const toggleRetrospective = () => {
        if (archived || !canEdit || !retrospectiveAccess) {
            return;
        }
        updatePlaybook({
            retrospectiveEnabled: !playbook.retrospective_enabled,
        });
    };

    const handleAdminOnlyEditChange = (value: boolean) => {
        if (archived) {
            return;
        }
        latestToggleReq.current += 1;
        const reqID = latestToggleReq.current;
        const prev = effectiveAdminOnlyEdit;
        setAdminOnlyEditOverride(value);
        saveWithLatest(playbook.id, (latest) => ({...latest, admin_only_edit: value}))
            .then(() => refetch())
            .catch(() => {
                if (reqID === latestToggleReq.current) {
                    setAdminOnlyEditOverride(prev);
                    toaster.add({
                        content: formatMessage({defaultMessage: 'Failed to save setting. Please try again.'}),
                        toastStyle: ToastStyle.Failure,
                    });
                }
            });
    };

    const handleOwnerGroupOnlyActionsChange = useCallback(async (updated: {owner_group_only_actions: boolean}) => {
        if (archived || !restPlaybook) {
            return;
        }
        const prev = ownerGroupOnlyActionsOverride ?? restPlaybook.owner_group_only_actions;
        setIsSavingOwnerGroupOnlyActions(true);
        setOwnerGroupOnlyActionsOverride(updated.owner_group_only_actions);
        try {
            await saveWithLatest(restPlaybook.id, (latest) => ({...latest, owner_group_only_actions: updated.owner_group_only_actions}));
        } catch {
            setOwnerGroupOnlyActionsOverride(prev);
            toaster.add({
                content: formatMessage({defaultMessage: 'Failed to save setting. Please try again.'}),
                toastStyle: ToastStyle.Failure,
            });
        } finally {
            setIsSavingOwnerGroupOnlyActions(false);
        }
    }, [archived, restPlaybook, ownerGroupOnlyActionsOverride, setOwnerGroupOnlyActionsOverride, toaster, formatMessage]);

    return (
        <Sections
            data-testid='preview-content'
        >
            <Section
                id={'summary'}
                title={formatMessage({defaultMessage: 'Summary'})}
            >
                <MarkdownEdit
                    disabled={archived || !canEdit}
                    placeholder={formatMessage({defaultMessage: 'Add a run summary template…'})}
                    value={(playbook.run_summary_template_enabled && playbook.run_summary_template) || ''}
                    onSave={(runSummaryTemplate) => {
                        updatePlaybook({
                            runSummaryTemplate,
                            runSummaryTemplateEnabled: Boolean(runSummaryTemplate.trim()),
                        });
                    }}
                />
            </Section>
            <Section
                id={'status-updates'}
                title={formatMessage({defaultMessage: 'Status Updates'})}
                hasSubtitle={true}
                hoverEffect={true}
                headerRight={(
                    <HoverMenuContainer data-testid={'status-update-toggle'}>
                        <Toggle
                            disabled={archived || !canEdit}
                            isChecked={playbook.status_update_enabled}
                            onChange={toggleStatusUpdate}
                        />
                    </HoverMenuContainer>
                )}
                onHeaderClick={toggleStatusUpdate}
            >
                <StatusUpdates
                    playbook={playbook}
                    canEdit={canEdit}
                />
            </Section>
            <Section
                id={'checklists'}
                title={formatMessage({defaultMessage: 'Tasks'})}
                headerRight={archived || !canEdit ? undefined : (
                    <BulkEditButton
                        data-testid='bulk-edit-button'
                        $active={bulkEditMode}
                        onClick={() => setBulkEditMode(!bulkEditMode)}
                    >
                        <i className={bulkEditMode ? 'icon icon-close' : 'icon icon-pencil-outline'}/>
                        {bulkEditMode ? formatMessage({defaultMessage: 'Exit bulk edit'}) : formatMessage({defaultMessage: 'Bulk edit'})
                        }
                    </BulkEditButton>
                )}
            >
                <ChecklistList
                    playbook={playbook}
                    isReadOnly={!canEdit}
                    checklistsCollapseState={checklistCollapseState}
                    onChecklistCollapsedStateChange={onChecklistCollapsedStateChange}
                    onEveryChecklistCollapsedStateChange={onEveryChecklistCollapsedStateChange}
                    bulkEditMode={bulkEditMode}
                    onExitBulkEdit={() => setBulkEditMode(false)}
                />
            </Section>
            {restPlaybook && (
                <Section
                    id={'task-states'}
                    title={formatMessage({defaultMessage: 'Task states'})}
                >
                    <SectionTaskStates
                        disabledStates={disabledTaskStates}
                        canEdit={canEdit && !archived}
                        onChange={changeDisabledTaskStates}
                    />
                </Section>
            )}
            {restPlaybook && (
                <Section
                    id={'timing'}
                    title={formatMessage({defaultMessage: 'Timing'})}
                >
                    <SectionTiming
                        playbookId={playbook.id}
                        checklists={playbook.checklists as Checklist[]}
                        phases={effectivePhases.enabled && !effectivePhases.useTaskLists ? effectivePhases.custom : []}
                        playbookType={playbookType}
                        timingMetrics={timingMetrics}
                        canEdit={canEdit && !archived}
                        onSaved={(nextType, nextMetrics) => setTimingOverride({playbookType: nextType, timingMetrics: nextMetrics})}
                    />
                </Section>
            )}
            <Section
                id={'retrospective'}
                title={formatMessage({defaultMessage: 'Retrospective'})}
                hasSubtitle={retrospectiveAccess && !playbook.retrospective_enabled}
                hoverEffect={true}
                headerRight={(
                    <HoverMenuContainer data-testid='retrospective-toggle'>
                        <Toggle
                            disabled={archived || !canEdit || !retrospectiveAccess}
                            isChecked={playbook.retrospective_enabled}
                            onChange={toggleRetrospective}
                        />
                    </HoverMenuContainer>
                )}
                onHeaderClick={toggleRetrospective}
            >
                <Retrospective
                    playbook={playbook}
                    refetch={refetch}
                    canEdit={canEdit}
                />
            </Section>
            <Section
                id={'actions'}
                title={formatMessage({defaultMessage: 'Actions'})}
            >
                <Actions
                    playbook={playbook}
                    canEdit={canEdit}
                    newChannelOnly={effectiveNewChannelOnly}
                    onNewChannelOnlyChange={restPlaybook ? handleNewChannelOnlyChange : undefined}
                    restPlaybook={restPlaybook}
                    autoArchiveChannel={effectiveAutoArchive}
                    onAutoArchiveChange={handleAutoArchiveChange}
                    phases={effectivePhases}
                    onPhasesChange={restPlaybook ? changePhases : undefined}
                />
            </Section>
            {showAdminSettings && (
                <Section
                    id={'admin-edit-settings'}
                    title={formatMessage({defaultMessage: 'Settings'})}
                    hideHeader={true}
                >
                    <SectionAdminSettings
                        isChecked={effectiveAdminOnlyEdit}
                        onChange={handleAdminOnlyEditChange}
                    />
                </Section>
            )}
            {showAdminSettings && effectiveRestPlaybook && (
                <AdminSettingsSection>
                    <OwnerGroupOnlyActionsToggle
                        playbook={effectiveRestPlaybook}
                        isPlaybookAdmin={showAdminSettings}
                        disabled={archived || isSavingOwnerGroupOnlyActions}
                        onChange={handleOwnerGroupOnlyActionsChange}
                    />
                </AdminSettingsSection>
            )}
            <PlaybookActionsModal
                playbook={playbook}
                readOnly={!canEdit}
            />
        </Sections>
    );
};

export const ScrollNav = styled(ScrollNavBase)`/* stylelint-disable no-empty-source */`;

type SectionItem = {id: string, title: string};

type SectionsProps = {
    children: ReactNode;
    'data-testid'?: string;
}

const SectionsImpl = ({
    children,
    className,
    'data-testid': dataTestId,
}: SectionsProps & StyledAttrs) => {
    const items = Children.toArray(children).reduce<Array<SectionItem>>((result, node) => {
        if (!React.isValidElement<SectionItem & {children?: ReactNode}>(node)) {
            return result;
        }
        const {id, title, children: sectionChildren} = node.props;
        if (id && title && sectionChildren) {
            result.push({id, title});
        }
        return result;
    }, []);

    return (
        <>
            <ScrollNav
                items={items}
            />
            <div
                className={className}
                data-testid={dataTestId}
            >
                {children}
            </div>
        </>
    );
};

export const Sections = styled(SectionsImpl)`
    display: flex;
    flex-direction: column;
    flex-grow: 1;
    padding: 2rem;
    border: 1px solid rgba(var(--center-channel-color-rgb), 0.04);
    border-radius: 8px;
    margin-bottom: 40px;
    background: var(--center-channel-bg);
    box-shadow: 0 4px 6px rgba(0 0 0 / 0.12);
`;

const AdminSettingsSection = styled.div`
    padding: 0.5rem 3rem 2rem;
`;

const HoverMenuContainer = styled.div`
    position: relative;
    right: 1px;
    display: flex;
    height: 32px;
    align-items: center;
    padding: 0 8px;
`;

const BulkEditButton = styled.button<{$active: boolean}>`
    display: flex;
    align-items: center;
    gap: 4px;
    padding: 4px 10px;
    border: none;
    border-radius: 4px;
    background: ${({$active}) => ($active ? 'var(--button-bg-08)' : 'none')};
    color: ${({$active}) => ($active ? 'var(--button-bg)' : 'rgba(var(--center-channel-color-rgb), 0.56)')};
    cursor: pointer;
    font-size: 12px;
    font-weight: 600;

    &:hover {
        background: var(--button-bg-08);
        color: var(--button-bg);
    }

    i {
        font-size: 14px;
    }
`;

export default Outline;
