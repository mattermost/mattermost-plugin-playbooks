// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React, {useLayoutEffect, useRef, useState} from 'react';
import {useIntl} from 'react-intl';
import styled, {css} from 'styled-components';
import {CreationOutlineIcon} from '@mattermost/compass-icons/components';
import {Button} from '@mattermost/compass-ui/components/button';
import {TextArea} from '@mattermost/compass-ui/components/text-area';
import {WithTooltip} from '@mattermost/shared/components/tooltip';

import {getTeam} from 'mattermost-redux/selectors/entities/teams';
import {GlobalState} from '@mattermost/types/store';

import {fetchChecklistItemAIPrompt, getSiteUrl} from 'src/client';
import Dropdown from 'src/components/dropdown';
import TextWithTooltipWhenEllipsis from 'src/components/widgets/text_with_tooltip_when_ellipsis';
import {ToastStyle} from 'src/components/backstage/toast';
import {useToaster} from 'src/components/backstage/toast_banner';
import {useAskAgent} from 'src/hooks/ask_agent';
import {useAppSelector} from 'src/hooks/redux';
import {useRun} from 'src/hooks';

const SYSTEM_VARIABLES = ['OWNER', 'CREATOR', 'SEQ', 'RUN_DATE'];
const MAX_PROMPT_LENGTH = 4000;

const promptLength = (text: string) => [...text].length;

interface AIActionProps {
    prompt: string;
    playbookRunId?: string;
    checklistNum: number;
    itemNum: number;
    isEditing: boolean;
    disabled: boolean;
    fieldNames?: string[];
    onChangePrompt: (prompt: string) => void;
}

// AIAction is a task's request for the AI agent. In a run, Ask AI fills in the run's variables
// and opens the agent chat with the request as a draft.
const AIAction = (props: AIActionProps) => {
    const {formatMessage} = useIntl();
    const toaster = useToaster();
    const {agent, askAgent} = useAskAgent();
    const [playbookRun] = useRun(props.playbookRunId ?? '');
    const team = useAppSelector((state: GlobalState) => (playbookRun ? getTeam(state, playbookRun.team_id) : undefined));
    const [open, setOpen] = useState(false);
    const [draft, setDraft] = useState(props.prompt);
    const [asking, setAsking] = useState(false);
    const textAreaRef = useRef<HTMLTextAreaElement>(null);
    const caretRef = useRef<number | null>(null);
    const promptRef = useRef(null);

    const updateOpen = (next: boolean) => {
        if (next && props.disabled) {
            return;
        }
        if (next) {
            setDraft(props.prompt);
        }
        setOpen(next);
    };

    useLayoutEffect(() => {
        if (caretRef.current === null) {
            return;
        }
        textAreaRef.current?.setSelectionRange(caretRef.current, caretRef.current);
        caretRef.current = null;
    }, [draft]);

    const insertVariable = (name: string) => {
        const token = `{${name}}`;
        const textArea = textAreaRef.current;
        const start = textArea?.selectionStart ?? draft.length;
        const end = textArea?.selectionEnd ?? draft.length;
        const next = draft.slice(0, start) + token + draft.slice(end);
        if (promptLength(next) > MAX_PROMPT_LENGTH) {
            return;
        }
        caretRef.current = start + token.length;
        setDraft(next);
    };

    const ask = async () => {
        if (!props.playbookRunId || !playbookRun || !team || asking) {
            return;
        }
        setAsking(true);
        try {
            const resolved = await fetchChecklistItemAIPrompt(props.playbookRunId, props.checklistNum, props.itemNum);
            const runContext = formatMessage(
                {defaultMessage: 'This is for the run "{name}" ({url}, run ID {id}).'},
                {name: playbookRun.name, url: `${getSiteUrl()}/playbooks/runs/${playbookRun.id}`, id: playbookRun.id},
            );
            await askAgent(`${resolved}\n\n${runContext}`, team.name);
        } catch {
            toaster.add({
                content: formatMessage({defaultMessage: "Couldn't prepare the AI request."}),
                toastStyle: ToastStyle.Failure,
            });
        } finally {
            setAsking(false);
        }
    };

    const save = () => {
        setOpen(false);
        if (draft.trim() !== props.prompt.trim()) {
            props.onChangePrompt(draft.trim());
        }
    };

    const canAsk = Boolean(props.playbookRunId && agent && !props.disabled && !props.isEditing);

    let target = (
        <Chip
            data-testid='ai-action-button'
            $isPlaceholder={!props.prompt}
            $isDisabled={props.disabled}
        >
            <CreationOutlineIcon size={14}/>
            {canAsk && (
                <AskLink
                    type='button'
                    data-testid='ai-action-ask'
                    disabled={asking}
                    onClick={(e) => {
                        e.stopPropagation();
                        ask();
                    }}
                >
                    {formatMessage({defaultMessage: 'Ask AI'})}
                </AskLink>
            )}
            {props.prompt && (
                <PromptText
                    ref={promptRef}
                    onClick={() => updateOpen(!open)}
                >
                    <TextWithTooltipWhenEllipsis
                        id={`checklist-ai-action-tooltip-${props.checklistNum}-${props.itemNum}`}
                        text={props.prompt}
                        parentRef={promptRef}
                    />
                </PromptText>
            )}
        </Chip>
    );

    if (!props.prompt) {
        target = (
            <div onClick={() => updateOpen(!open)}>
                <WithTooltip
                    id={`ai-action-tooltip-${props.checklistNum}-${props.itemNum}`}
                    title={formatMessage({defaultMessage: 'AI action'})}
                >
                    {target}
                </WithTooltip>
            </div>
        );
    }

    return (
        <Dropdown
            isOpen={open}
            onOpenChange={updateOpen}
            target={target}
        >
            <Form data-testid='ai-action-form'>
                <TextArea
                    ref={textAreaRef}
                    label={formatMessage({defaultMessage: 'Request for the AI agent'})}
                    value={draft}
                    rows={4}
                    autoFocus={true}
                    onChange={(e) => setDraft([...e.target.value].slice(0, MAX_PROMPT_LENGTH).join(''))}
                />
                <Counter data-testid='ai-action-counter'>
                    {formatMessage({defaultMessage: '{count} / {max}'}, {count: promptLength(draft), max: MAX_PROMPT_LENGTH})}
                </Counter>
                <Variables>
                    <VariablesLabel>{formatMessage({defaultMessage: 'Insert a variable'})}</VariablesLabel>
                    {[...SYSTEM_VARIABLES, ...(props.fieldNames ?? [])].map((name) => {
                        const token = `{${name}}`;
                        return (
                            <Button
                                key={name}
                                emphasis='quaternary'
                                size='x-small'
                                disabled={promptLength(draft) + promptLength(token) > MAX_PROMPT_LENGTH}
                                onMouseDown={(e) => e.preventDefault()}
                                onClick={() => insertVariable(name)}
                            >
                                {token}
                            </Button>
                        );
                    })}
                </Variables>
                <Footer>
                    <Button
                        emphasis='tertiary'
                        size='small'
                        onClick={() => setOpen(false)}
                    >
                        {formatMessage({defaultMessage: 'Cancel'})}
                    </Button>
                    <Button
                        data-testid='ai-action-save'
                        emphasis='primary'
                        size='small'
                        onClick={save}
                    >
                        {formatMessage({defaultMessage: 'Save'})}
                    </Button>
                </Footer>
            </Form>
        </Dropdown>
    );
};

export default AIAction;

const Chip = styled.div<{$isPlaceholder: boolean, $isDisabled: boolean}>`
    display: flex;
    max-width: 100%;
    height: 24px;
    align-items: center;
    padding: ${({$isPlaceholder}) => ($isPlaceholder ? '0 4px' : '0 4px 0 6px')};
    border: ${({$isPlaceholder}) => ($isPlaceholder ? '1px solid rgba(var(--center-channel-color-rgb), 0.08)' : 'none')};
    border-radius: 54px;
    background: ${({$isPlaceholder}) => ($isPlaceholder ? 'transparent' : 'rgba(var(--center-channel-color-rgb), 0.08)')};
    color: ${({$isPlaceholder}) => ($isPlaceholder ? 'rgba(var(--center-channel-color-rgb), 0.64)' : 'var(--center-channel-color)')};
    gap: 4px;

    ${({$isDisabled}) => !$isDisabled && css`
        cursor: pointer;

        &:hover {
            background: rgba(var(--center-channel-color-rgb), 0.16);
            color: var(--center-channel-color);
        }
    `}
`;

const AskLink = styled.button`
    padding: 0;
    border: none;
    background: none;
    color: var(--link-color);
    cursor: pointer;
    font-family: inherit;
    font-size: 12px;
    font-weight: 600;
    white-space: nowrap;

    &:hover:enabled {
        text-decoration: underline;
    }

    &:disabled {
        color: rgba(var(--center-channel-color-rgb), 0.64);
        cursor: default;
    }
`;

const PromptText = styled.div`
    overflow: hidden;
    max-width: 240px;
    font-size: 12px;
    text-overflow: ellipsis;
    white-space: nowrap;
`;

const Form = styled.div`
    display: flex;
    width: 380px;
    box-sizing: border-box;
    flex-direction: column;
    padding: 16px;
    border: 1px solid rgba(var(--center-channel-color-rgb), 0.16);
    border-radius: 8px;
    background: var(--center-channel-bg);
    box-shadow: var(--elevation-4);
    gap: 12px;
`;

const Counter = styled.div`
    margin-top: -8px;
    color: rgba(var(--center-channel-color-rgb), 0.64);
    font-size: 12px;
    text-align: right;
`;

const Variables = styled.div`
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 4px;
`;

const VariablesLabel = styled.span`
    margin-right: 4px;
    color: rgba(var(--center-channel-color-rgb), 0.72);
    font-size: 12px;
`;

const Footer = styled.div`
    display: flex;
    justify-content: flex-end;
    gap: 8px;
`;
