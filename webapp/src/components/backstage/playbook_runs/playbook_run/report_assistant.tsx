// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React, {useEffect, useRef, useState} from 'react';
import styled from 'styled-components';
import {useIntl} from 'react-intl';
import {CloseIcon, CreationOutlineIcon, SendIcon} from '@mattermost/compass-icons/components';
import {Button} from '@mattermost/compass-ui/components/button';
import {Icon} from '@mattermost/compass-ui/components/icon';
import {IconButton} from '@mattermost/compass-ui/components/icon-button';
import {Spinner} from '@mattermost/compass-ui/components/spinner';
import {TextArea} from '@mattermost/compass-ui/components/text-area';

import {
    ReportAssistantMessage,
    ReportAssistantSuggestion,
    ReportTemplate,
    askReportAssistant,
    fetchReportTemplates,
    reportSectionsFromParams,
} from 'src/client';
import {useReportExport} from 'src/components/export_options_modal';
import FormattedMarkdown from 'src/components/formatted_markdown';
import {useAppSelector} from 'src/hooks/redux';
import {selectReportsEnabled} from 'src/selectors';
import {PlaybookRun} from 'src/types/playbook_run';

type ChatEntry = ReportAssistantMessage & {suggestion?: ReportAssistantSuggestion | null};

type Props = {
    playbookRun: PlaybookRun;
};

// ReportAssistant is a floating chat with the user's AI agent about what to put in this run's report.
const ReportAssistant = ({playbookRun}: Props) => {
    const {formatMessage} = useIntl();
    const reportsEnabled = useAppSelector(selectReportsEnabled);
    const exportReport = useReportExport();
    const [open, setOpen] = useState(false);
    const [entries, setEntries] = useState<ChatEntry[]>([]);
    const [draft, setDraft] = useState('');
    const [pending, setPending] = useState(false);
    const [error, setError] = useState('');
    const [agentName, setAgentName] = useState('');
    const [templates, setTemplates] = useState<ReportTemplate[]>([]);
    const [exporting, setExporting] = useState<number | null>(null);
    const toggleRef = useRef<HTMLButtonElement>(null);
    const inputRef = useRef<HTMLTextAreaElement>(null);
    const listEndRef = useRef<HTMLDivElement>(null);

    useEffect(() => {
        if (open && templates.length === 0) {
            fetchReportTemplates().then((list) => setTemplates(list ?? [])).catch(() => undefined);
        }
        if (open) {
            inputRef.current?.focus();
        }
    }, [open]); // eslint-disable-line react-hooks/exhaustive-deps

    useEffect(() => {
        listEndRef.current?.scrollIntoView?.({block: 'end'});
    }, [entries, pending]);

    if (!reportsEnabled) {
        return null;
    }

    const sectionLabels: Record<string, string> = {
        summary: formatMessage({defaultMessage: 'Executive summary'}),
        updates: formatMessage({defaultMessage: 'Status updates'}),
        timeline: formatMessage({defaultMessage: 'Timeline'}),
        tasks: formatMessage({defaultMessage: 'Tasks'}),
        timing: formatMessage({defaultMessage: 'Timing'}),
        integrity: formatMessage({defaultMessage: 'Timeline integrity'}),
        retro: formatMessage({defaultMessage: 'Retrospective'}),
        transcript: formatMessage({defaultMessage: 'Channel transcript'}),
    };
    const formatLabels: Record<string, string> = {
        pdf: formatMessage({defaultMessage: 'PDF'}),
        html: formatMessage({defaultMessage: 'HTML'}),
        md: formatMessage({defaultMessage: 'Markdown'}),
    };
    const examples = [
        formatMessage({defaultMessage: 'What should I send to the board?'}),
        formatMessage({defaultMessage: 'I need a record for the auditors'}),
    ];

    const close = () => {
        setOpen(false);
        toggleRef.current?.focus();
    };

    const send = async (text: string) => {
        const message = text.trim();
        if (!message || pending) {
            return;
        }
        const history: ChatEntry[] = [...entries, {role: 'user', message}];
        setEntries(history);
        setDraft('');
        setError('');
        setPending(true);
        try {
            const result = await askReportAssistant(playbookRun.id, history.map(({role, message: m}) => ({role, message: m})));
            if (!result) {
                throw new Error('');
            }
            setAgentName(result.agent.display_name || result.agent.username);
            setEntries([...history, {
                role: 'assistant',
                message: result.reply || formatMessage({defaultMessage: 'Here are the settings I recommend.'}),
                suggestion: result.suggestion,
            }]);
        } catch (err) {
            setEntries(entries);
            setDraft(message);
            setError(err instanceof Error && err.message ? err.message : formatMessage({defaultMessage: 'The AI agent couldn\'t answer. Try again.'}));
        } finally {
            setPending(false);
        }
    };

    const runExport = async (index: number, suggestion: ReportAssistantSuggestion) => {
        setExporting(index);
        await exportReport(playbookRun.id, reportSectionsFromParams(suggestion.sections), suggestion.format, {
            template: suggestion.template,
            transcriptMode: suggestion.transcript_mode,
        });
        setExporting(null);
    };

    const lastSuggestion = entries.reduce((last, entry, i) => (entry.suggestion ? i : last), -1);
    const title = formatMessage({defaultMessage: 'Report assistant'});

    return (
        <>
            {open && (
                <Panel
                    role='dialog'
                    aria-label={title}
                    data-testid='report-assistant-panel'
                    onKeyDown={(e) => {
                        if (e.key === 'Escape') {
                            e.stopPropagation();
                            close();
                        }
                    }}
                >
                    <PanelHeader>
                        <HeaderText>
                            <Title>{title}</Title>
                            {agentName && <Subtitle>{agentName}</Subtitle>}
                        </HeaderText>
                        <IconButton
                            size='small'
                            icon={<Icon glyph={<CloseIcon/>}/>}
                            aria-label={formatMessage({defaultMessage: 'Close'})}
                            onClick={close}
                        />
                    </PanelHeader>
                    <Messages aria-live='polite'>
                        {entries.length === 0 && (
                            <Intro>
                                <p>{formatMessage({defaultMessage: 'Tell me who the report is for, and I\'ll suggest a template and what to include.'})}</p>
                                <Examples>
                                    {examples.map((example) => (
                                        <Button
                                            key={example}
                                            emphasis='tertiary'
                                            size='small'
                                            onClick={() => send(example)}
                                        >
                                            {example}
                                        </Button>
                                    ))}
                                </Examples>
                            </Intro>
                        )}
                        {entries.map((entry, i) => (
                            <Entry
                                key={i} // eslint-disable-line react/no-array-index-key
                                $mine={entry.role === 'user'}
                            >
                                <Bubble $mine={entry.role === 'user'}>
                                    {entry.role === 'user' ? entry.message : <FormattedMarkdown value={entry.message}/>}
                                </Bubble>
                                {entry.suggestion && (
                                    <SuggestionCard data-testid='report-assistant-suggestion'>
                                        <SuggestionRow>
                                            <SuggestionLabel>{formatMessage({defaultMessage: 'Template'})}</SuggestionLabel>
                                            <span>{templates.find((t) => t.id === entry.suggestion?.template)?.name || entry.suggestion.template || formatMessage({defaultMessage: 'None'})}</span>
                                        </SuggestionRow>
                                        <SuggestionRow>
                                            <SuggestionLabel>{formatMessage({defaultMessage: 'Sections'})}</SuggestionLabel>
                                            <span>{entry.suggestion.sections.map((s) => sectionLabels[s] ?? s).join(', ')}</span>
                                        </SuggestionRow>
                                        <SuggestionRow>
                                            <SuggestionLabel>{formatMessage({defaultMessage: 'Format'})}</SuggestionLabel>
                                            <span>{formatLabels[entry.suggestion.format] ?? entry.suggestion.format}</span>
                                        </SuggestionRow>
                                        <div>
                                            <Button
                                                emphasis={i === lastSuggestion ? 'primary' : 'tertiary'}
                                                size='small'
                                                loading={exporting === i}
                                                disabled={exporting !== null}
                                                onClick={() => entry.suggestion && runExport(i, entry.suggestion)}
                                            >
                                                {formatMessage({defaultMessage: 'Export report'})}
                                            </Button>
                                        </div>
                                    </SuggestionCard>
                                )}
                            </Entry>
                        ))}
                        {pending && (
                            <Entry $mine={false}>
                                <Spinner
                                    size='20'
                                    aria-label={formatMessage({defaultMessage: 'Waiting for the AI agent'})}
                                />
                            </Entry>
                        )}
                        <div ref={listEndRef}/>
                    </Messages>
                    <Composer
                        onSubmit={(e) => {
                            e.preventDefault();
                            send(draft);
                        }}
                    >
                        <ComposerInput>
                            <TextArea
                                ref={inputRef}
                                size='small'
                                rows={2}
                                aria-label={formatMessage({defaultMessage: 'Message the report assistant'})}
                                placeholder={formatMessage({defaultMessage: 'Ask what to export'})}
                                value={draft}
                                maxLength={4000}
                                invalid={Boolean(error)}
                                message={error || undefined}
                                messageTone={error ? 'error' : undefined}
                                onChange={(e) => setDraft(e.target.value)}
                                onKeyDown={(e) => {
                                    if (e.key === 'Enter' && !e.shiftKey) {
                                        e.preventDefault();
                                        send(draft);
                                    }
                                }}
                            />
                        </ComposerInput>
                        <IconButton
                            type='submit'
                            size='small'
                            icon={<Icon glyph={<SendIcon/>}/>}
                            aria-label={formatMessage({defaultMessage: 'Send'})}
                            disabled={pending || !draft.trim()}
                        />
                    </Composer>
                </Panel>
            )}
            <Fab>
                <IconButton
                    ref={toggleRef}
                    size='large'
                    rounded={true}

                    // Compass IconButton's style prop is its appearance, not CSS.
                    // eslint-disable-next-line react/style-prop-object
                    style='inverted'
                    icon={<Icon glyph={<CreationOutlineIcon/>}/>}
                    aria-label={open ? formatMessage({defaultMessage: 'Close report assistant'}) : formatMessage({defaultMessage: 'Open report assistant'})}
                    aria-expanded={open}
                    data-testid='report-assistant-toggle'
                    onClick={() => (open ? close() : setOpen(true))}
                />
            </Fab>
        </>
    );
};

export default ReportAssistant;

// The button's own size; there is no token for it.
const FAB_SIZE = '48px';

const Fab = styled.div`
    position: fixed;
    right: var(--spacing-xxl);
    bottom: var(--spacing-xxl);
    z-index: var(--z-sidebar);
    display: flex;
    align-items: center;
    justify-content: center;
    width: ${FAB_SIZE};
    height: ${FAB_SIZE};
    border-radius: var(--radius-pill);
    background: var(--button-bg);
    box-shadow: var(--elevation-4);
`;

const Panel = styled.div`
    position: fixed;
    right: var(--spacing-xxl);
    bottom: calc(var(--spacing-xxl) + ${FAB_SIZE} + var(--spacing-xs));
    z-index: var(--z-sidebar);
    display: flex;
    flex-direction: column;
    width: min(380px, calc(100vw - 2 * var(--spacing-xxl)));
    height: min(560px, 70vh);
    border: 1px solid rgba(var(--center-channel-color-rgb), 0.08);
    border-radius: var(--radius-l);
    background: var(--center-channel-bg);
    box-shadow: var(--elevation-5);
    color: var(--center-channel-color);
`;

const PanelHeader = styled.div`
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--spacing-xs);
    padding: var(--spacing-m) var(--spacing-l);
    border-bottom: 1px solid rgba(var(--center-channel-color-rgb), 0.08);
`;

const HeaderText = styled.div`
    display: flex;
    flex-direction: column;
    min-width: 0;
`;

const Title = styled.h2`
    margin: 0;
    font-size: var(--font-size-200);
    font-weight: var(--font-weight-semibold);
`;

const Subtitle = styled.span`
    font-size: var(--font-size-75);
    color: var(--center-channel-color-muted, rgba(var(--center-channel-color-rgb), 0.75));
`;

const Messages = styled.div`
    flex: 1;
    display: flex;
    flex-direction: column;
    gap: var(--spacing-m);
    padding: var(--spacing-l);
    overflow-y: auto;
`;

const Intro = styled.div`
    display: flex;
    flex-direction: column;
    gap: var(--spacing-m);
    color: var(--center-channel-color-muted, rgba(var(--center-channel-color-rgb), 0.75));

    p {
        margin: 0;
    }
`;

const Examples = styled.div`
    display: flex;
    flex-wrap: wrap;
    gap: var(--spacing-xs);
`;

const Entry = styled.div<{$mine: boolean}>`
    display: flex;
    flex-direction: column;
    align-items: ${({$mine}) => ($mine ? 'flex-end' : 'flex-start')};
    gap: var(--spacing-xs);
`;

const Bubble = styled.div<{$mine: boolean}>`
    max-width: 85%;
    padding: var(--spacing-xs) var(--spacing-m);
    border-radius: var(--radius-m);
    background: ${({$mine}) => ($mine ? 'rgba(var(--button-bg-rgb), 0.08)' : 'rgba(var(--center-channel-color-rgb), 0.04)')};
    white-space: ${({$mine}) => ($mine ? 'pre-wrap' : 'normal')};
    overflow-wrap: anywhere;

    p:last-child {
        margin-bottom: 0;
    }
`;

const SuggestionCard = styled.div`
    display: flex;
    flex-direction: column;
    gap: var(--spacing-xs);
    width: 85%;
    padding: var(--spacing-m);
    border: 1px solid rgba(var(--center-channel-color-rgb), 0.16);
    border-radius: var(--radius-m);
`;

const SuggestionRow = styled.div`
    display: flex;
    gap: var(--spacing-xs);
    font-size: var(--font-size-75);
`;

const SuggestionLabel = styled.span`
    flex-shrink: 0;
    width: 72px;
    color: var(--center-channel-color-muted, rgba(var(--center-channel-color-rgb), 0.75));
`;

const Composer = styled.form`
    display: flex;
    align-items: flex-end;
    gap: var(--spacing-xs);
    padding: var(--spacing-m) var(--spacing-l);
    border-top: 1px solid rgba(var(--center-channel-color-rgb), 0.08);
`;

const ComposerInput = styled.div`
    flex: 1;
    min-width: 0;
`;
