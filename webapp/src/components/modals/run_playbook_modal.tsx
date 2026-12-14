// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React, {
    ComponentProps,
    useCallback,
    useEffect,
    useMemo,
    useRef,
    useState,
} from 'react';

import {FormattedMessage, useIntl} from 'react-intl';
import styled from 'styled-components';

import {getCurrentUserId, getUser} from 'mattermost-redux/selectors/entities/users';
import {getProfilesByIds} from 'mattermost-redux/actions/users';
import {getTeammateNameDisplaySetting} from 'mattermost-redux/selectors/entities/preferences';
import {displayUsername} from 'mattermost-redux/utils/user_utils';
import {ArrowLeftIcon, CloseIcon} from '@mattermost/compass-icons/components';
import {Button} from '@mattermost/shared/components/button';
import {ApolloProvider} from '@apollo/client';
import {useStore} from 'react-redux';
import {getCurrentChannel, getCurrentChannelId} from 'mattermost-redux/selectors/entities/channels';
import {GlobalState} from '@mattermost/types/store';
import General from 'mattermost-redux/constants/general';

import {useAppDispatch, useAppSelector} from 'src/hooks/redux';

import {getPlaybooksGraphQLClient} from 'src/graphql_client';
import {useCanCreatePlaybooksInTeam, usePlaybook, usePlaybookAttributesWithStatus} from 'src/hooks';
import {usePlaybook as useRestPlaybook} from 'src/hooks/crud';
import {useAllowPlaybookAttributes} from 'src/hooks/license';
import {BaseInput, BaseTextArea} from 'src/components/assets/inputs';
import ConditionalTooltip from 'src/components/widgets/conditional_tooltip';
import GenericModal, {InlineLabel, ModalSideheading} from 'src/components/widgets/generic_modal';
import {createPlaybookRun} from 'src/client';
import {ButtonLabel, StyledChannelSelector, VerticalSplit} from 'src/components/backstage/playbook_edit/automation/channel_access';
import ClearIndicator from 'src/components/backstage/playbook_edit/automation/clear_indicator';
import MenuList from 'src/components/backstage/playbook_edit/automation/menu_list';
import {HorizontalSpacer, RadioInput, StyledSelect} from 'src/components/backstage/styles';
import {displayPlaybookCreateModal} from 'src/actions';
import PlaybooksSelector from 'src/components/playbooks_selector';
import {RUN_NAME_MAX_LENGTH} from 'src/constants';
import Profile from 'src/components/profile/profile';
import ProfileSelector from 'src/components/profile/profile_selector';
import {useProfilesInTeam, useSearchProfilesForRun, useUserDisplayNameMap} from 'src/hooks/general';
import LoadingSpinner from 'src/components/assets/loading_spinner';
import {
    buildTemplatePreview,
    extractTemplateFieldNames,
    getCurrentUserRunDateTimezone,
    referencesFieldOverridableToken,
    shadowedSystemTokens,
} from 'src/utils/template_utils';
import {PropertyField, PropertyFieldType} from 'src/types/properties';
import {HelpText} from 'src/components/backstage/playbook_runs/shared';

const ID = 'playbooks_run_playbook_dialog';

export const makeModalDefinition = (
    playbookId: string | undefined,
    triggerChannelId: string | undefined,
    teamId: string,
    onRunCreated: (runId: string, channelId: string, statsData: object) => void,
) => ({
    modalId: ID,
    dialogType: ApolloWrappedModal,
    dialogProps: {playbookId, triggerChannelId, teamId, onRunCreated},
});

type Props = {
    playbookId?: string,
    triggerChannelId?: string,
    teamId: string,
    onRunCreated: (runId: string, channelId: string, statsData: object) => void,
} & Partial<ComponentProps<typeof GenericModal>>;

export const RunPlaybookModal = ({
    playbookId,
    triggerChannelId,
    teamId,
    onRunCreated,
    ...modalProps
}: Props) => {
    const {formatMessage} = useIntl();
    const dispatch = useAppDispatch();
    const {onHide, ...restModalProps} = modalProps;

    const [step, setStep] = useState(playbookId === undefined ? 'select-playbook' : 'run-details');
    const [selectedPlaybookId, setSelectedPlaybookId] = useState(playbookId);
    const [playbook, {isFetching: playbookLoading, error: playbookError}] = usePlaybook(selectedPlaybookId || '');
    const {attributes: playbookAttributes, loading: attributesFetching} = usePlaybookAttributesWithStatus(selectedPlaybookId || '');

    // useRestPlaybook's isFetching flips to false as soon as the fetch is fired, not once it
    // resolves (see useThing), so it can't signal "still loading" here — restPlaybook itself
    // stays undefined until the fetch (or a cache hit) actually settles, so that's the check to use.
    //
    // useThing also never resets its cached value back to undefined when selectedPlaybookId
    // changes, and has no fetch cancellation — so a slow fetch for a previously-selected
    // playbook can resolve after a newer one is already selected and clobber restPlaybook with
    // the wrong playbook's data. Guard against that the same way `playbook` (the GraphQL side)
    // is already guarded at the effect below (`playbook.id !== selectedPlaybookId`): only trust
    // restPlaybook once its id actually matches the currently selected playbook, otherwise treat
    // it the same as still loading.
    const [restPlaybookRaw] = useRestPlaybook(selectedPlaybookId || '');
    const restPlaybook = restPlaybookRaw?.id === selectedPlaybookId ? restPlaybookRaw : undefined;
    const restPlaybookLoading = Boolean(selectedPlaybookId) && restPlaybook === undefined;
    const [runName, setRunName] = useState('');
    const [runSummary, setRunSummary] = useState('');
    const [channelMode, setChannelMode] = useState('');
    const [channelId, setChannelId] = useState('');
    const [createPublicRun, setCreatePublicRun] = useState(false);
    const [searchTerm, setSearchTerm] = useState('');
    const [isSubmitting, setIsSubmitting] = useState(false);
    const isSubmittingRef = useRef(false);
    const isMountedRef = useRef(true);
    const initializedPlaybookIdRef = useRef<string | undefined>(undefined);
    useEffect(() => {
        return () => {
            isMountedRef.current = false;
        };
    }, []);
    const [submitError, setSubmitError] = useState('');
    const [propertyValues, setPropertyValues] = useState<Record<string, string | number | boolean | null | string[]>>({});
    const canCreatePlaybooks = useCanCreatePlaybooksInTeam(teamId || '');

    const currentChannelId = useAppSelector(getCurrentChannelId);
    const currentChannel = useAppSelector(getCurrentChannel);
    const currentChannelIsDMOrGM = currentChannel?.type === General.DM_CHANNEL || currentChannel?.type === General.GM_CHANNEL;
    const currentUserId = useAppSelector(getCurrentUserId);
    const currentTimezone = useAppSelector(getCurrentUserRunDateTimezone);
    const userId = (playbook?.default_owner_enabled && playbook.default_owner_id) ? playbook.default_owner_id : currentUserId;

    const teammateNameDisplaySetting = useAppSelector(getTeammateNameDisplaySetting) || '';
    const userMap = useUserDisplayNameMap();

    // pickerUserNames captures display names for users selected via the picker
    // that may not be in the Redux team-profiles slice (found via search API).
    const [pickerUserNames, setPickerUserNames] = useState<Record<string, string>>({});
    const handleUserKnown = useCallback((user: {id: string} & Record<string, unknown>) => {
        const name = displayUsername(user as Parameters<typeof displayUsername>[0], teammateNameDisplaySetting);
        setPickerUserNames((prev) => ({...prev, [user.id]: name}));
    }, [teammateNameDisplaySetting]);
    const effectiveUserMap = useMemo(() => ({...userMap, ...pickerUserNames}), [userMap, pickerUserNames]);

    // Ensure user profiles for user-type property values are loaded so the preview
    // resolves IDs to display names even for users outside the first team-profiles page.
    const userIdsInPropertyValues = useMemo(() => {
        if (!playbookAttributes) {
            return [];
        }
        const ids: string[] = [];
        for (const field of playbookAttributes) {
            const val = propertyValues[field.id];
            if (field.type === PropertyFieldType.User && typeof val === 'string' && val) {
                ids.push(val);
            } else if (field.type === PropertyFieldType.Multiuser && Array.isArray(val)) {
                ids.push(...val.filter((v): v is string => typeof v === 'string' && v !== ''));
            }
        }
        return ids;
    }, [playbookAttributes, propertyValues]);

    // Inline: load missing user profiles for user-type property values.
    // Avoids src/hooks/general.ts useEnsureProfiles whose inline useSelector closure
    // breaks useSyncExternalStoreWithSelector memoization and triggers re-render loops.
    const ensureProfilesStore = useStore<GlobalState>();
    useEffect(() => {
        if (userIdsInPropertyValues.length === 0) {
            return;
        }
        const state = ensureProfilesStore.getState();
        const unknownIds = userIdsInPropertyValues.filter((id) => !getUser(state, id));
        if (unknownIds.length > 0) {
            dispatch(getProfilesByIds(unknownIds));
        }
    }, [userIdsInPropertyValues, ensureProfilesStore, dispatch]);

    const isNewChannelOnly = Boolean(restPlaybook?.new_channel_only);

    const hasTemplate = Boolean(playbook?.channel_name_template);

    const playbookInitializationKey = playbook ? JSON.stringify({
        id: playbook.id,
        channelNameTemplate: playbook.channel_name_template ?? '',
        runSummaryTemplateEnabled: playbook.run_summary_template_enabled,
        runSummaryTemplate: playbook.run_summary_template ?? '',
        channelMode: playbook.channel_mode,
        channelId: playbook.channel_id,
        createPublicPlaybookRun: playbook.create_public_playbook_run,
        isNewChannelOnly,
    }) : undefined;

    // Single effect for atomic init: prevents race conditions from independent effects exposing stale state.
    useEffect(() => {
        // Reset form state first; skip isSubmitting if a submission is already in flight
        // to avoid a split-brain where the button looks clickable but isSubmittingRef blocks clicks.
        setPropertyValues({});
        setSubmitError('');
        if (!isSubmittingRef.current) {
            setIsSubmitting(false);
        }

        if (!playbook || playbook.id !== selectedPlaybookId) {
            initializedPlaybookIdRef.current = undefined;
            setRunName('');
            setRunSummary('');
            return;
        }

        if (playbookInitializationKey === initializedPlaybookIdRef.current) {
            return;
        }
        initializedPlaybookIdRef.current = playbookInitializationKey;

        // Pre-fill with the raw channel_name_template so the user can see it (or, when not
        // locked, edit it). Submitting it unedited still resolves correctly — the backend
        // resolves tokens in a user-supplied name the same way it resolves the template itself.
        setRunName(playbook.channel_name_template ?? '');

        setRunSummary(playbook.run_summary_template_enabled ? playbook.run_summary_template : '');
        setChannelMode(isNewChannelOnly ? 'create_new_channel' : playbook.channel_mode);
        setChannelId(playbook.channel_id);
        setCreatePublicRun(playbook.create_public_playbook_run);
    }, [playbook?.id, selectedPlaybookId, playbookInitializationKey]);

    const locked = hasTemplate && (restPlaybook?.channel_name_template_locked ?? false);

    const attributeNames = useMemo(() => (playbookAttributes ?? []).map((f) => f.name), [playbookAttributes]);

    const templateFieldNames = useMemo(() => {
        const names = new Set<string>();
        if (playbook?.channel_name_template) {
            extractTemplateFieldNames(playbook.channel_name_template, attributeNames).forEach((n) => names.add(n.toLowerCase()));
        }
        return names;
    }, [playbook?.channel_name_template, attributeNames]);

    // An edited (unlocked) name can reference an attribute that overrides a system token the
    // template doesn't use. Its input is offered but optional: the server resolves a typed name
    // best-effort and leaves unresolved tokens as literal text.
    const editedNameFieldNames = useMemo(() => {
        const names = new Set<string>();
        if (locked) {
            return names;
        }
        const overridden = new Set(shadowedSystemTokens(attributeNames));
        extractTemplateFieldNames(runName, attributeNames)
            .filter((n) => overridden.has(n.trim().toUpperCase()))
            .forEach((n) => names.add(n.toLowerCase()));
        return names;
    }, [locked, attributeNames, runName]);

    const templateFields = useMemo(() => {
        if (!playbookAttributes) {
            return [];
        }
        const seen = new Set<string>();
        return playbookAttributes.filter((f) => {
            const lower = f.name.trim().toLowerCase();
            if ((templateFieldNames.has(lower) || editedNameFieldNames.has(lower)) && !seen.has(lower)) {
                seen.add(lower);
                return true;
            }
            return false;
        }) as unknown as PropertyField[];
    }, [playbookAttributes, templateFieldNames, editedNameFieldNames]);

    const allowPlaybookAttributes = useAllowPlaybookAttributes();

    // Block submission while the attribute list is being fetched for a name that needs it:
    // one referencing attributes, or a token an attribute could override. Required-field
    // coverage and overriding cannot be determined before then.
    const template = playbook?.channel_name_template ?? '';
    const attributesLoading = attributesFetching && (
        templateFieldNames.size > 0 ||
        extractTemplateFieldNames(runName).length > 0 ||
        (allowPlaybookAttributes && (referencesFieldOverridableToken(template) || referencesFieldOverridableToken(runName)))
    );

    const unmatchedTemplateNames = useMemo(() => {
        if (!playbook?.channel_name_template || templateFieldNames.size === 0) {
            return [];
        }
        if (!playbookAttributes) {
            return [];
        }
        const loadedNames = new Set((playbookAttributes).map((f) => f.name.trim().toLowerCase()));
        return [...templateFieldNames].filter((n) => !loadedNames.has(n));
    }, [templateFieldNames, playbookAttributes, playbook?.channel_name_template]);

    // Preview the resolved name (client-side approximation). Always sourced from the current
    // run-name field content — not just the playbook's own template — so typing a recognized
    // token (e.g. "Release {Version}") previews correctly whether that text came from the
    // template or was typed freehand; the backend resolves tokens in a user-supplied name the
    // same way.
    const runNameHasToken = (/\{[^}]+\}/).test(runName);
    const namePreview = useMemo(() => {
        if (!runNameHasToken) {
            return '';
        }
        return buildTemplatePreview(
            runName,
            (playbookAttributes ?? []) as unknown as PropertyField[],
            propertyValues,
            {
                prefix: playbook?.run_number_prefix,
                userMap: effectiveUserMap,
                ownerUserId: userId,
                creatorUserId: currentUserId,
                nextRunNumber: playbook?.next_run_number,
                ownerFallback: formatMessage({defaultMessage: "Owner's name"}),
                creatorFallback: formatMessage({defaultMessage: "Creator's name"}),
                creatorTimezone: currentTimezone,
            },
        );
    }, [runName, runNameHasToken, playbook?.run_number_prefix, playbookAttributes, playbook?.next_run_number, propertyValues, effectiveUserMap, userId, currentUserId, currentTimezone, formatMessage]);

    const createNewChannel = channelMode === 'create_new_channel' || isNewChannelOnly;

    // The value that will actually be used as the run/channel name: the live preview when the
    // name contains a token (resolved, whether locked or not), otherwise the raw name itself
    // when locked (a locked literal template's raw text IS the final value — nothing to
    // substitute, so there's no separate preview to check against).
    let effectiveResolvedName = '';
    if (runNameHasToken) {
        effectiveResolvedName = namePreview;
    } else if (locked) {
        effectiveResolvedName = runName;
    }

    // Name is required unless the template is locked (authoritative and will be used as-is).
    // When locked, the resolved value must fit within the limit so the backend accepts it;
    // the raw template string itself is not validated against the limit.
    const templateNameValid = effectiveResolvedName === '' || [...effectiveResolvedName].length <= RUN_NAME_MAX_LENGTH;
    const freeNameValid = runName !== '' && [...runName].length <= RUN_NAME_MAX_LENGTH;
    const nameValid = locked ? templateNameValid : freeNameValid;

    const namePreviewTooLong = effectiveResolvedName !== '' && [...effectiveResolvedName].length > RUN_NAME_MAX_LENGTH;

    const requiredFieldsFilled = useMemo(() => templateFields.every((field) => {
        if (!templateFieldNames.has(field.name.trim().toLowerCase())) {
            return true;
        }
        const val = propertyValues[field.id];
        if (val === undefined || val === null || val === '') {
            return false;
        }
        if (Array.isArray(val) && val.length === 0) {
            return false;
        }
        return true;
    }), [templateFields, templateFieldNames, propertyValues]);

    const isFormValid = !attributesLoading && nameValid && !namePreviewTooLong && requiredFieldsFilled && unmatchedTemplateNames.length === 0 && (createNewChannel || channelId !== '');

    const handleSetChannelMode = useCallback((mode: 'link_existing_channel' | 'create_new_channel') => {
        if (isNewChannelOnly && mode === 'link_existing_channel') {
            return;
        }

        setChannelMode(mode);

        // Default to the current channel when choosing link to the existing channel, we are in a channel context and the playbook does not have a linked channel.
        // Skip the fallback when we're sitting in a DM/GM — the selector
        // excludes DMs/GMs as link targets, so pre-selecting one would be
        // invalid and renders as "Unknown Channel".
        if (mode === 'link_existing_channel' && playbook?.channel_mode === 'create_new_channel' && channelId === '' && currentChannelId && !currentChannelIsDMOrGM) {
            setChannelId(currentChannelId);
        }
    }, [isNewChannelOnly, playbook?.channel_mode, channelId, currentChannelId, currentChannelIsDMOrGM]);

    const onCreatePlaybook = () => {
        dispatch(displayPlaybookCreateModal({}));
        onHide?.();
    };

    const handleSelectPlaybook = useCallback((id: string) => {
        setSelectedPlaybookId(id);
        setStep('run-details');
    }, []);
    const buildStatsData = useCallback((isNewChannel: boolean, isLinkedChannel: boolean): Parameters<typeof onRunCreated>[2] => ({
        playbookId: selectedPlaybookId,
        channelMode,
        public: isNewChannel ? createPublicRun : undefined,
        hasPlaybookChanged: playbookId !== selectedPlaybookId,
        hasNameChanged: runName !== (playbook!.channel_name_template ?? ''),
        hasSummaryChanged: runSummary !== (playbook!.run_summary_template_enabled ? playbook!.run_summary_template : ''),
        hasChannelModeChanged: channelMode !== playbook!.channel_mode,
        hasChannelIdChanged: channelId !== playbook!.channel_id,
        hasPublicChanged: !isLinkedChannel && createPublicRun !== playbook!.create_public_playbook_run,
    }), [selectedPlaybookId, channelMode, createPublicRun, playbookId, runName, runSummary, channelId, playbook]);

    const resetSubmitting = useCallback(() => {
        isSubmittingRef.current = false;
        if (isMountedRef.current) {
            setIsSubmitting(false);
        }
    }, []);

    const onSubmit = useCallback(() => {
        if (!playbook || !selectedPlaybookId || playbook.id !== selectedPlaybookId || isSubmittingRef.current) {
            return;
        }

        // Re-validate at submission time to guard against stale closures where isFormValid
        // may have been computed during a previous render cycle.
        if (!isFormValid) {
            return;
        }

        const isNewChannel = channelMode === 'create_new_channel';
        const isLinkedChannel = channelMode === 'link_existing_channel';

        // isSubmittingRef (ref) and isSubmitting (state) serve different purposes:
        // - isSubmittingRef provides a synchronous guard to prevent double-submission
        //   (checked before the async call, before any React batching).
        // - isSubmitting drives the UI disabled state; it is set via setState so its
        //   update is batched and applied on the next render paint.
        // Both must be set here so the ref guard fires immediately and the button
        // becomes visually disabled on the next frame.
        isSubmittingRef.current = true;
        setSubmitError('');
        setIsSubmitting(true);
        const pvToSend = Object.keys(propertyValues).length > 0 ? propertyValues : undefined;
        let runPromise: ReturnType<typeof createPlaybookRun>;
        try {
            runPromise = createPlaybookRun(
                selectedPlaybookId,
                userId,
                playbook.team_id,
                runName,
                runSummary,
                isLinkedChannel ? channelId : undefined,
                isNewChannel ? createPublicRun : undefined,
                pvToSend,
            );
        } catch {
            resetSubmitting();
            setSubmitError(formatMessage({defaultMessage: 'An error occurred while creating the run.'}));
            return;
        }
        runPromise
            .then((newPlaybookRun) => {
                if (!isMountedRef.current) {
                    resetSubmitting();
                    return;
                }
                resetSubmitting();
                const statsData = buildStatsData(isNewChannel, isLinkedChannel);
                onRunCreated(newPlaybookRun.id, newPlaybookRun.channel_id, statsData);
                onHide?.();
            }).catch(() => {
                if (!isMountedRef.current) {
                    resetSubmitting();
                    return;
                }
                resetSubmitting();
                setSubmitError(formatMessage({defaultMessage: 'An error occurred while creating the run.'}));
            });
    }, [playbook, selectedPlaybookId, isFormValid, propertyValues, userId, runName, runSummary, channelId, createPublicRun, channelMode, playbookId, onHide, onRunCreated, formatMessage, resetSubmitting, buildStatsData]);

    // Start a run tab
    if (step === 'run-details') {
        // Also wait on restPlaybookLoading: the run-name field's readOnly/required behavior
        // depends on restPlaybook.channel_name_template_locked, which fails open (unlocked) while
        // still loading — rendering the interactive form before it resolves would let a locked
        // template briefly show as editable.
        if (selectedPlaybookId && (playbookLoading || restPlaybookLoading) && !submitError) {
            return (
                <StyledGenericModal
                    id={ID}
                    showCancel={false}
                    onHide={onHide}
                    {...restModalProps}
                >
                    <LoadingContainer
                        role='status'
                        aria-label={formatMessage({defaultMessage: 'Loading playbook details…'})}
                    >
                        <LoadingSpinner/>
                    </LoadingContainer>
                </StyledGenericModal>
            );
        }
        if (selectedPlaybookId && playbookError && !playbook) {
            return (
                <StyledGenericModal
                    id={ID}
                    showCancel={false}
                    onHide={onHide}
                    {...restModalProps}
                >
                    <ErrorMessage role='alert'>
                        {formatMessage({defaultMessage: 'Failed to load playbook details. Please close and try again.'})}
                    </ErrorMessage>
                </StyledGenericModal>
            );
        }
        return (
            <StyledGenericModal
                cancelButtonText={formatMessage({defaultMessage: 'Cancel'})}
                confirmButtonText={formatMessage({defaultMessage: 'Start run'})}
                showCancel={true}
                isConfirmDisabled={isSubmitting || !isFormValid}
                handleConfirm={onSubmit}
                autoCloseOnConfirmButton={false}
                enforceFocus={false}
                id={ID}
                modalHeaderText={(
                    <ColContainer>
                        <IconWrapper
                            type='button'
                            aria-label={formatMessage({defaultMessage: 'Back'})}
                            onClick={() => {
                                setSearchTerm('');
                                setStep('select-playbook');
                            }}
                        >
                            <ArrowLeftIcon
                                size={24}
                                color={'rgba(var(--center-channel-color-rgb), 0.56)'}
                            />
                        </IconWrapper>
                        <HeaderTitle>
                            <FormattedMessage defaultMessage='Run playbook'/>
                            <ModalSideheading>{playbook?.title}</ModalSideheading>
                        </HeaderTitle>
                    </ColContainer>
                )}
                onHide={onHide}
                {...restModalProps}
            >
                <Body>
                    <RunNameSection
                        runName={runName}
                        onSetRunName={setRunName}
                        readOnly={locked}
                    />
                    {runNameHasToken && namePreview && (
                        <NamePreview data-testid='run-name-preview'>
                            {formatMessage({defaultMessage: 'Preview: {preview}'}, {preview: namePreview})}
                        </NamePreview>
                    )}
                    {namePreviewTooLong && (
                        <ErrorMessage data-testid='run-name-preview-error'>
                            {locked ? formatMessage({defaultMessage: 'The resolved run name exceeds the {maxLength}-character limit. Shorten the field values used in the template.'}, {maxLength: RUN_NAME_MAX_LENGTH}) : formatMessage({defaultMessage: 'The resolved run name exceeds the {maxLength}-character limit. Shorten the name or use fewer fields.'}, {maxLength: RUN_NAME_MAX_LENGTH})}
                        </ErrorMessage>
                    )}
                    {templateFields.length > 0 && (
                        <PropertyFieldsSection
                            fields={templateFields}
                            values={propertyValues}
                            onSetValues={setPropertyValues}
                            onUserKnown={handleUserKnown}
                        />
                    )}

                    <InlineLabel>{formatMessage({defaultMessage: 'Summary'})}</InlineLabel>
                    <BaseTextArea
                        data-testid={'run-summary-input'}
                        rows={5}
                        value={runSummary}
                        onChange={(e) => setRunSummary(e.target.value)}
                    />
                    <ConfigChannelSection
                        teamId={teamId}
                        channelId={channelId}
                        channelMode={channelMode}
                        createPublicRun={createPublicRun}
                        newChannelOnly={isNewChannelOnly}
                        onSetCreatePublicRun={setCreatePublicRun}
                        onSetChannelMode={handleSetChannelMode}
                        onSetChannelId={setChannelId}
                    />
                    {submitError && <ErrorMessage>{submitError}</ErrorMessage>}
                </Body>
            </StyledGenericModal>
        );
    }

    // Select a playbook tab
    return (
        <StyledGenericModal
            showCancel={false}
            isConfirmDisabled={false}
            id={ID}
            modalHeaderText={(
                <RowContainer>
                    <ColContainer>
                        <HeaderTitle>
                            <FormattedMessage defaultMessage='Run playbook'/>
                        </HeaderTitle>
                        <HeaderButtonWrapper>
                            {canCreatePlaybooks &&
                                <Button
                                    onClick={onCreatePlaybook}
                                    emphasis='tertiary'
                                    size='sm'
                                >
                                    <FormattedMessage defaultMessage='Create new playbook'/>
                                </Button>
                            }
                        </HeaderButtonWrapper>
                    </ColContainer>
                </RowContainer>
            )}
            onHide={onHide}
            {...restModalProps}
        >
            <Body>
                <PlaybooksSelector
                    teamID={teamId}
                    channelID={triggerChannelId || ''}
                    searchTerm={searchTerm}
                    onSelectPlaybook={handleSelectPlaybook}
                />
            </Body>
        </StyledGenericModal>
    );
};

type RunNameProps = {
    runName: string;
    onSetRunName: (name: string) => void;
    readOnly?: boolean;
};

const RunNameSection = ({runName, onSetRunName, readOnly}: RunNameProps) => {
    const {formatMessage} = useIntl();
    const [error, setError] = useState('');

    const onRunNameChange = useCallback((e: React.ChangeEvent<HTMLInputElement>) => {
        const value = e.target.value;
        const length = [...value].length;
        if (error && length <= RUN_NAME_MAX_LENGTH) {
            setError('');
        } else if (!error && length > RUN_NAME_MAX_LENGTH) {
            setError(formatMessage({defaultMessage: 'The run name should not exceed {maxLength} characters'}, {maxLength: RUN_NAME_MAX_LENGTH}));
        }

        onSetRunName(value);
    }, [error, formatMessage, onSetRunName]);

    let suffix = '';
    if (error) {
        suffix = ' ' + formatMessage({defaultMessage: '*'});
    }

    const readOnlyExplanation = formatMessage({defaultMessage: 'The run name is set automatically from this playbook\'s channel name template and can\'t be edited here.'});

    return (<>
        <RunNameLabel invalid={Boolean(error)}>
            {formatMessage(
                {
                    id: 'playbooks.run_playbook_modal.run_name_label',
                    defaultMessage: 'Run name{suffix}',
                },
                {suffix},
            )}
        </RunNameLabel>
        <ConditionalTooltip
            show={Boolean(readOnly)}
            id={'run-name-readonly-tooltip'}
            content={readOnlyExplanation}
        >
            <BaseInput
                $invalid={Boolean(error)}
                $readOnly={readOnly}
                data-testid={'run-name-input'}
                autoFocus={!readOnly}
                type={'text'}
                value={runName}
                readOnly={readOnly}
                aria-describedby={readOnly ? 'run-name-readonly-desc' : undefined}
                onChange={readOnly ? undefined : onRunNameChange}
            />
        </ConditionalTooltip>
        {readOnly && (
            <VisuallyHidden
                id={'run-name-readonly-desc'}
                data-testid={'run-name-readonly-desc'}
            >
                {readOnlyExplanation}
            </VisuallyHidden>
        )}
        {error && <ErrorMessage data-testid={'run-name-error'}>{error}</ErrorMessage>}
    </>);
};

type ChannelProps = {
    teamId: string;
    channelMode: string;
    channelId: string;
    createPublicRun: boolean;
    newChannelOnly?: boolean;
    onSetCreatePublicRun: (val: boolean) => void;
    onSetChannelMode: (mode: 'link_existing_channel' | 'create_new_channel') => void;
    onSetChannelId: (channelId: string) => void;
};

const ConfigChannelSection = ({teamId, channelMode, channelId, createPublicRun, newChannelOnly = false, onSetCreatePublicRun, onSetChannelMode, onSetChannelId}: ChannelProps) => {
    const {formatMessage} = useIntl();
    const createNewChannel = channelMode === 'create_new_channel' || newChannelOnly;
    const linkExistingChannel = channelMode === 'link_existing_channel' && !newChannelOnly;
    return (
        <ChannelContainer>
            {newChannelOnly && (
                <HelpText
                    id='new-channel-only-hint'
                    data-testid='new-channel-only-hint'
                >
                    {formatMessage({defaultMessage: 'This playbook requires a new channel for each run'})}
                </HelpText>
            )}
            <ChannelBlock>
                <StyledRadioInput
                    data-testid={'link-existing-channel-radio'}
                    type='radio'
                    checked={linkExistingChannel}
                    disabled={newChannelOnly}
                    onChange={() => onSetChannelMode('link_existing_channel')}
                />
                <FormattedMessage defaultMessage='Link to an existing channel'/>
            </ChannelBlock>
            {linkExistingChannel && (
                <SelectorWrapper>
                    <StyledChannelSelector
                        id={'link-existing-channel-selector'}
                        data-testid={'link-existing-channel-selector'}
                        onChannelSelected={(channel_id: string) => onSetChannelId(channel_id)}
                        channelIds={channelId ? [channelId] : []}
                        isClearable={true}
                        selectComponents={{ClearIndicator, DropdownIndicator: () => null, IndicatorSeparator: () => null, MenuList}}
                        isDisabled={false}
                        captureMenuScroll={false}
                        shouldRenderValue={true}
                        teamId={teamId}
                        isMulti={false}
                        excludeDMGM={true}
                    />
                </SelectorWrapper>
            )}

            <ChannelBlock >
                <StyledRadioInput
                    data-testid={'create-channel-radio'}
                    type='radio'
                    checked={createNewChannel}
                    onChange={() => onSetChannelMode('create_new_channel')}
                />
                <FormattedMessage defaultMessage='Create a run channel'/>
            </ChannelBlock>

            {createNewChannel && (
                <HorizontalSplit>
                    <VerticalSplit>
                        <ButtonLabel disabled={false}>
                            <RadioInput
                                data-testid={'create-public-channel-radio'}
                                type='radio'
                                checked={createPublicRun}
                                onChange={() => onSetCreatePublicRun(true)}
                            />
                            <Icon
                                $disabled={false}
                                $active={createPublicRun}
                                className={'icon-globe'}
                            />
                            <BigText>{formatMessage({defaultMessage: 'Public channel'})}</BigText>
                        </ButtonLabel>
                        <HorizontalSpacer $size={8}/>
                        <ButtonLabel disabled={false}>
                            <RadioInput
                                data-testid={'create-private-channel-radio'}
                                type='radio'
                                checked={!createPublicRun}
                                onChange={() => onSetCreatePublicRun(false)}
                            />
                            <Icon
                                $disabled={false}
                                $active={!createPublicRun}
                                className={'icon-lock-outline'}
                            />
                            <BigText>{formatMessage({defaultMessage: 'Private channel'})}</BigText>
                        </ButtonLabel>
                    </VerticalSplit>
                </HorizontalSplit>
            )}
        </ChannelContainer>
    );
};

const StyledGenericModal = styled(GenericModal)`
    &&&& {
        h1 {
            width:100%;
        }

        .modal-header {
            padding: 24px 31px;
            margin-bottom: 0;
        }

        .modal-content {
            padding: 0;
            display: flex;
            flex-direction: column;
            max-height: calc(100vh - 16px);
        }

        .modal-body {
            padding: 24px 31px;
            flex: 1;
            overflow-y: auto;
            min-height: 0;
        }

        .modal-footer {
            padding: 0 31px 28px;
            box-shadow: inset 0 -1px 0 rgba(var(--center-channel-color-rgb), 0.16);
            flex-shrink: 0;
        }
    }
`;

const ColContainer = styled.div`
    display: flex;
    flex-direction: row;
`;

const RowContainer = styled.div`
    display: flex;
    flex-direction: column;
    gap: 15px;
`;

const HeaderTitle = styled.div`
    display: flex;
    height: 28px;
    flex-direction: row;
    align-items: center;
`;

const IconWrapper = styled.button`
    background: none;
    border: none;
    padding: 0;
    cursor: pointer;
    display: flex;
    height: 28px;
    flex-direction: column;
    justify-content: center;
    margin-right: 8px;

    &:focus-visible {
        outline: 2px solid var(--button-bg);
        border-radius: 4px;
    }
`;

const Body = styled.div`
    display: flex;
    flex-direction: column;

    & > div, & > input {
        margin-bottom: 12px;
    }
`;

const ChannelContainer = styled.div`
    display: flex;
    flex-direction: column;
    margin-top: 39px;
    gap: 16px;
`;

const StyledRadioInput = styled(RadioInput)`
    && {
        margin: 0;
    }
`;

const ChannelBlock = styled.label`
    display: flex;
    width: 350px;
    flex-direction: row;
    align-items: center;
    align-self: flex-start;
    margin-bottom: 0;
    column-gap: 12px;
    cursor: pointer;
    font-weight: inherit;
`;

const SelectorWrapper = styled.div`
    min-height: 40px;
    margin-left: 28px;
`;

const Icon = styled.i<{ $active?: boolean, $disabled: boolean }>`
    color: ${({$active, $disabled}) => ($active && !$disabled ? 'var(--button-bg)' : 'rgba(var(--center-channel-color-rgb), 0.56)')};
    font-size: 16px;
    line-height: 16px;
`;

const BigText = styled.div`
    font-size: 14px;
    font-weight: 400;
    line-height: 20px;
`;

const HorizontalSplit = styled.div`
    display: block;
    margin-left: 28px;
    text-align: left;
`;

const HeaderButtonWrapper = styled.div`
    font-family: 'Open Sans';
    margin-right: 30px;
    margin-left: auto;
`;

const RunNameLabel = styled(InlineLabel)<{invalid?: boolean}>`
    color: ${(props) => (props.invalid ? 'var(--error-text)' : 'rgba(var(--center-channel-color-rgb), 0.64)')};
`;

// Visually hidden but available to screen readers, so the reason a field is
// read-only (otherwise only shown in the hover tooltip) is in the a11y tree.
const VisuallyHidden = styled.span`
    position: absolute;
    width: 1px;
    height: 1px;
    padding: 0;
    margin: -1px;
    overflow: hidden;
    clip: rect(0, 0, 0, 0);
    white-space: nowrap;
    border: 0;
`;

const ErrorMessage = styled.div`
    margin-top: -8px;
    margin-bottom: 20px;
    color: var(--error-text);
    font-size: 12px;
    font-weight: 400;
    line-height: 16px;
`;

const NamePreview = styled.div`
    margin-top: -8px;
    margin-bottom: 8px;
    color: rgba(var(--center-channel-color-rgb), 0.56);
    font-size: 12px;
    line-height: 16px;
`;

type PropertyFieldsSectionProps = {
    fields: PropertyField[];
    values: Record<string, string | number | boolean | null | string[]>;
    onSetValues: React.Dispatch<React.SetStateAction<Record<string, string | number | boolean | null | string[]>>>;
    onUserKnown?: (user: {id: string} & Record<string, unknown>) => void;
};

const PropertyFieldsSection = ({fields, values, onSetValues, onUserKnown}: PropertyFieldsSectionProps) => {
    const {formatMessage} = useIntl();
    const profilesInTeam = useProfilesInTeam();
    const profilesRef = useRef(profilesInTeam);
    profilesRef.current = profilesInTeam;
    const fetchAllUsersInTeam = useCallback(async () => profilesRef.current, []);
    const searchUsersInTeam = useSearchProfilesForRun();

    const updateValue = useCallback((fieldId: string, value: string | number | boolean | null | string[]) => {
        onSetValues((prev) => ({...prev, [fieldId]: value}));
    }, [onSetValues]);

    return (
        <PropertyFieldsContainer>
            <InlineLabel>{formatMessage({defaultMessage: 'Attributes'})}</InlineLabel>
            {fields.map((field) => {
                return (
                    <PropertyFieldRow key={field.id}>
                        <PropertyFieldLabel htmlFor={`property-field-${field.id}`}>
                            {field.name}
                        </PropertyFieldLabel>
                        <PropertyFieldInput
                            field={field}
                            value={values[field.id]}
                            onChange={updateValue}
                            fetchAllUsersInTeam={fetchAllUsersInTeam}
                            searchUsersInTeam={searchUsersInTeam}
                            inputId={`property-field-${field.id}`}
                            onUserKnown={onUserKnown}
                        />
                    </PropertyFieldRow>
                );
            })}
        </PropertyFieldsContainer>
    );
};

// Format a millisecond timestamp or date string to an HTML date input value (YYYY-MM-DD)
function formatDateInputValue(value: string | number): string {
    if (typeof value === 'number' && value > 0) {
        return new Date(value).toISOString().split('T')[0];
    }
    if (typeof value === 'string' && value) {
        if ((/^\d+$/).test(value)) {
            const ms = parseInt(value, 10);
            if (ms > 0) {
                return new Date(ms).toISOString().split('T')[0];
            }
        }

        const datePart = value.match((/^(\d{4}-\d{2}-\d{2})/));
        if (datePart) {
            return datePart[1];
        }
        return value;
    }
    return '';
}

type PropertyFieldInputProps = {
    field: PropertyField;
    value?: string | number | boolean | null | string[];
    onChange: (fieldId: string, value: string | number | boolean | null | string[]) => void;
    fetchAllUsersInTeam: () => Promise<ReturnType<typeof useProfilesInTeam>>;
    searchUsersInTeam: ReturnType<typeof useSearchProfilesForRun>;
    inputId?: string;
    onUserKnown?: (user: {id: string} & Record<string, unknown>) => void;
};

const UserFieldInput = ({field, value, onChange, fetchAllUsersInTeam, searchUsersInTeam, onUserKnown}: Omit<PropertyFieldInputProps, 'inputId'>) => {
    const {formatMessage} = useIntl();
    const selectedUserId = typeof value === 'string' && value ? value : undefined;

    return (
        <ModalProfileSelector
            data-testid={`property-field-${field.id}`}
            selectedUserId={selectedUserId}
            placeholder={formatMessage({defaultMessage: 'Select user...'})}
            enableEdit={true}
            isClearable={true}
            selfIsFirstOption={true}
            getAllUsers={fetchAllUsersInTeam}
            searchUsers={searchUsersInTeam}
            onSelectedChange={(user) => {
                if (user) {
                    onUserKnown?.(user as {id: string} & Record<string, unknown>);
                }
                onChange(field.id, user?.id ?? '');
            }}
        />
    );
};

const PropertyFieldInput = ({field, value, onChange, fetchAllUsersInTeam, searchUsersInTeam, inputId, onUserKnown}: PropertyFieldInputProps) => {
    const {formatMessage} = useIntl();

    if (field.type === PropertyFieldType.User) {
        return (
            <UserFieldInput
                field={field}
                value={value}
                onChange={onChange}
                fetchAllUsersInTeam={fetchAllUsersInTeam}
                searchUsersInTeam={searchUsersInTeam}
                onUserKnown={onUserKnown}
            />
        );
    }

    if (field.type === PropertyFieldType.Multiuser) {
        const selectedIds = Array.isArray(value) ? value as string[] : [];
        return (
            <MultiuserFieldContainer>
                {selectedIds.length > 0 && (
                    <MultiuserChipsContainer>
                        {selectedIds.map((uid) => (
                            <MultiuserChip key={uid}>
                                <Profile
                                    userId={uid}
                                    withoutName={true}
                                />
                                <MultiuserRemoveButton
                                    onClick={() => onChange(field.id, selectedIds.filter((id) => id !== uid))}
                                    type='button'
                                    aria-label={formatMessage({defaultMessage: 'Remove user'})}
                                >
                                    <CloseIcon size={12}/>
                                </MultiuserRemoveButton>
                            </MultiuserChip>
                        ))}
                    </MultiuserChipsContainer>
                )}
                <ModalProfileSelector
                    data-testid={`property-field-${field.id}`}
                    placeholder={formatMessage({defaultMessage: 'Add user...'})}
                    enableEdit={true}
                    isClearable={false}
                    selfIsFirstOption={true}
                    getAllUsers={fetchAllUsersInTeam}
                    searchUsers={searchUsersInTeam}
                    onSelectedChange={(user) => {
                        if (!user) {
                            return;
                        }
                        onUserKnown?.(user as {id: string} & Record<string, unknown>);
                        if (selectedIds.includes(user.id)) {
                            onChange(field.id, selectedIds.filter((id) => id !== user.id));
                        } else {
                            onChange(field.id, [...selectedIds, user.id]);
                        }
                    }}
                />
            </MultiuserFieldContainer>
        );
    }

    if (field.type === PropertyFieldType.Date) {
        return (
            <BaseInput
                id={inputId}
                data-testid={`property-field-${field.id}`}
                type='date'
                value={typeof value === 'string' || typeof value === 'number' ? formatDateInputValue(value) : ''
                }
                onChange={(e: React.ChangeEvent<HTMLInputElement>) => {
                    const dateStr = e.target.value;
                    if (dateStr) {
                        const millis = new Date(dateStr + 'T00:00:00Z').getTime();
                        onChange(field.id, millis);
                    } else {
                        onChange(field.id, '');
                    }
                }}
            />
        );
    }

    if (field.type === PropertyFieldType.Select || field.type === PropertyFieldType.Multiselect) {
        const options = (field.attrs.options ?? []).map((opt) => ({
            value: opt.id,
            label: opt.name,
        }));

        const isMulti = field.type === PropertyFieldType.Multiselect;

        const selectedValue = isMulti ? options.filter((opt) => Array.isArray(value) && (value as string[]).includes(opt.value)) : options.find((opt) => opt.value === value) ?? null;

        return (
            <StyledSelect
                inputId={inputId}
                data-testid={`property-field-${field.id}`}
                options={options}
                value={selectedValue}
                onChange={(opt: {value: string} | {value: string}[] | null) => {
                    if (isMulti && Array.isArray(opt)) {
                        onChange(field.id, opt.map((o) => o.value));
                    } else if (opt && !Array.isArray(opt)) {
                        onChange(field.id, opt.value);
                    } else {
                        onChange(field.id, isMulti ? [] : '');
                    }
                }}
                isClearable={true}
                isMulti={isMulti}
                placeholder={isMulti ? formatMessage({defaultMessage: 'Select options...'}) : formatMessage({defaultMessage: 'Select...'})
                }
            />
        );
    }

    return (
        <BaseInput
            id={inputId}
            data-testid={`property-field-${field.id}`}
            type='text'
            value={typeof value === 'string' ? value : ''}
            onChange={(e: React.ChangeEvent<HTMLInputElement>) => onChange(field.id, e.target.value)}
        />
    );
};

const ModalProfileSelector = styled(ProfileSelector)`
    width: 100%;
`;

const PropertyFieldsContainer = styled.div`
    position: relative;
    z-index: 2;
    margin-bottom: 12px;
    max-height: 40vh;
    overflow-y: auto;
`;

const PropertyFieldRow = styled.div`
    display: flex;
    flex-direction: column;
    margin-bottom: 8px;
`;

const PropertyFieldLabel = styled.label`
    margin-bottom: 4px;
    color: rgba(var(--center-channel-color-rgb), 0.64);
    font-size: 12px;
    font-weight: 600;
    line-height: 16px;
`;

const MultiuserFieldContainer = styled.div`
    display: flex;
    flex-direction: column;
    gap: 4px;
`;

const MultiuserChipsContainer = styled.div`
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
`;

const MultiuserChip = styled.div`
    display: flex;
    align-items: center;
    gap: 2px;
    background-color: rgba(var(--center-channel-color-rgb), 0.08);
    border-radius: 12px;
    padding: 2px 6px;
`;

const LoadingContainer = styled.div`
    display: flex;
    justify-content: center;
    align-items: center;
    padding: 40px 0;
`;

const MultiuserRemoveButton = styled.button`
    background: none;
    border: none;
    cursor: pointer;
    color: rgba(var(--center-channel-color-rgb), 0.64);
    font-size: 14px;
    padding: 0 2px;
    line-height: 1;

    &:hover {
        color: var(--error-text);
    }
`;

const ApolloWrappedModal = (props: Props) => {
    const client = getPlaybooksGraphQLClient();
    return <ApolloProvider client={client}><RunPlaybookModal {...props}/></ApolloProvider>;
};

