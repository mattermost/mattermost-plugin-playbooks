// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React, {
    useCallback,
    useEffect,
    useMemo,
    useRef,
    useState,
} from 'react';
import styled from 'styled-components';
import {useIntl} from 'react-intl';

import {SelectorWrapper} from 'src/components/backstage/playbook_edit/automation/styles';
import {
    SYSTEM_TOKENS,
    buildTemplatePreview,
    extractTemplateFieldNames,
    shadowedSystemTokens,
} from 'src/utils/template_utils';
import {BaseInput} from 'src/components/assets/inputs';
import {PropertyField} from 'src/types/properties';

const TOKEN_DESCRIPTIONS: Record<string, {id: string; defaultMessage: string}> = {
    SEQ: {id: 'template_token.seq', defaultMessage: 'Sequential ID'},
    OWNER: {id: 'template_token.owner', defaultMessage: 'Run owner'},
    CREATOR: {id: 'template_token.creator', defaultMessage: 'Run creator'},
    RUN_DATE: {id: 'template_token.run_date', defaultMessage: 'Run start date (YYYY-MM-DD)'},
};

type TokenOption = {
    value: string;
    description: string;
    isSystem: boolean;
};

// pos: where the `{` was typed (keyboard mode) or where the cursor was when insert button was clicked.
// filterStart: index in the string where the user started typing to filter (only advances in insert mode).
type TriggerState = {pos: number; isInsert: boolean; filterStart: number} | null;

interface Props {
    enabled: boolean;
    placeholderText: string;
    input: string;
    onChange: (updatedInput: string) => void;
    onBlur?: () => void;
    fieldNames: string[];
    maxLength?: number;
    prefix?: string;
    previewTimezone?: string;
    testId?: string;
    openInsertToggle?: number;
}

export const TemplateInput = ({enabled, placeholderText, input, onChange, onBlur, fieldNames, maxLength, prefix, previewTimezone, testId, openInsertToggle}: Props) => {
    const {formatMessage} = useIntl();
    const inputRef = useRef<HTMLInputElement>(null);
    const containerRef = useRef<HTMLDivElement>(null);
    const blurTimeoutRef = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
    const cursorPosRef = useRef(0);
    const [selectedIndex, setSelectedIndex] = useState(0);

    // Track whether the suggestion list is open and where the `{` trigger started.
    // isInsert=true when opened via the insert button (no `{` was typed).
    const [trigger, setTrigger] = useState<TriggerState>(null);

    // Each name is offered once, as whatever it resolves to: an attribute that overrides a token
    // replaces the token's option, and an attribute named like any other token is hidden by it.
    const overriddenTokens = useMemo(() => new Set(shadowedSystemTokens(fieldNames)), [fieldNames]);

    const systemTokenOptions = useMemo<TokenOption[]>(() => [...SYSTEM_TOKENS]
        .filter((token) => !overriddenTokens.has(token))
        .map((token) => ({
            value: token,
            description: TOKEN_DESCRIPTIONS[token] ? formatMessage(TOKEN_DESCRIPTIONS[token]) : '',
            isSystem: true,
        })), [overriddenTokens, formatMessage]);

    const fieldOptions = useMemo<TokenOption[]>(() => fieldNames
        .filter((name) => {
            const upper = name.trim().toUpperCase();
            return !SYSTEM_TOKENS.has(upper) || overriddenTokens.has(upper);
        })
        .map((name) => ({
            value: name,
            description: '',
            isSystem: false,
        })), [fieldNames, overriddenTokens]);

    const allOptions = useMemo<TokenOption[]>(() => [
        ...systemTokenOptions,
        ...fieldOptions,
    ], [systemTokenOptions, fieldOptions]);

    // In keyboard mode: query = text between `{` and cursor.
    // In insert mode: query = text typed since the button was clicked (filterStart tracks where typing began).
    const query = trigger === null ? '' : input.slice(trigger.filterStart, cursorPosRef.current);

    const filteredOptions = useMemo(() => {
        if (trigger === null) {
            return [];
        }
        return allOptions.filter((opt) => opt.value.toLowerCase().includes(query.toLowerCase()));
    }, [trigger, allOptions, query]);

    // Reset selection when filter changes
    useEffect(() => {
        setSelectedIndex(0);
    }, [filteredOptions]);

    const fieldNamesUpperSet = useMemo(() => new Set(fieldNames.map((n) => n.trim().toUpperCase())), [fieldNames]);

    const unknownFields = useMemo(() => {
        return extractTemplateFieldNames(input).filter((name) => !fieldNamesUpperSet.has(name.toUpperCase()));
    }, [input, fieldNamesUpperSet]);

    const shadowedTokensInUse = useMemo(() => {
        const used = new Set(extractTemplateFieldNames(input, fieldNames).map((n) => n.toUpperCase()));
        return [...overriddenTokens].filter((token) => used.has(token));
    }, [input, fieldNames, overriddenTokens]);

    // Only warn for intentional-looking tokens — avoids false positives on bare `{` chars.
    const hasUnclosedKnownToken = useMemo(() => {
        if (!input.includes('{')) {
            return false;
        }
        const stripped = input.replace(/\{[^}]*\}/g, '');
        const re = /\{([^{]*)/g;
        let match;
        while ((match = re.exec(stripped)) !== null) {
            const partial = match[1].trim().toUpperCase();
            if (!partial) {
                continue;
            }
            for (const name of SYSTEM_TOKENS) {
                if (name.startsWith(partial) || partial.startsWith(name)) {
                    return true;
                }
            }
            for (const name of fieldNamesUpperSet) {
                if (name.startsWith(partial) || partial.startsWith(name)) {
                    return true;
                }
            }
        }
        return false;
    }, [input, fieldNamesUpperSet]);

    const seqWithoutPrefix = useMemo(() => (/\{\s*SEQ\s*\}/i).test(input) && !prefix?.trim(), [input, prefix]);

    const previewText = useMemo(() => {
        if (!input) {
            return '';
        }
        const ownerFallback = formatMessage({defaultMessage: "Owner's name"});
        const creatorFallback = formatMessage({defaultMessage: "Creator's name"});

        // Value-less stand-ins so a field that shadows a system token stays a placeholder.
        const fieldStubs = fieldNames.map((name) => ({id: name, name}) as PropertyField);
        return buildTemplatePreview(input, fieldStubs, {}, {prefix, ownerFallback, creatorFallback, creatorTimezone: previewTimezone})
            .replace(/\{([^}]+)\}/g, (match, inner: string) =>
                (fieldNamesUpperSet.has(inner.trim().toUpperCase()) ? `[${inner.trim()}]` : match),
            );
    }, [input, fieldNames, fieldNamesUpperSet, prefix, previewTimezone, formatMessage]);

    const closeSuggestions = useCallback(() => {
        setTrigger(null);
        setSelectedIndex(0);
    }, []);

    const acceptOption = useCallback((option: TokenOption) => {
        const token = `{${option.value}}`;

        if (trigger === null) {
            return;
        }

        let before: string;
        let after: string;
        if (trigger.isInsert) {
            // Insert-button mode — no `{` was typed, insert at trigger.pos
            before = input.slice(0, trigger.pos);
            after = input.slice(trigger.pos);
        } else {
            // Keyboard mode — replace from the `{` through the partial query
            before = input.slice(0, trigger.pos);
            after = input.slice(trigger.pos + 1 + query.length);
        }

        const newValue = before + token + after;
        onChange(newValue);
        closeSuggestions();

        // Restore focus and cursor
        setTimeout(() => {
            if (inputRef.current) {
                inputRef.current.focus();
                const newPos = before.length + token.length;
                inputRef.current.setSelectionRange(newPos, newPos);
            }
        }, 0);
    }, [input, trigger, query, onChange, closeSuggestions]);

    const findTrigger = useCallback((val: string, cursor: number): number | null => {
        for (let i = cursor - 1; i >= 0; i--) {
            if (val[i] === '}') {
                return null; // closed — no trigger
            }
            if (val[i] === '{') {
                return i;
            }
        }
        return null;
    }, []);

    const handleInputChange = useCallback((e: React.ChangeEvent<HTMLInputElement>) => {
        const val = e.target.value;
        const cursor = e.target.selectionStart ?? val.length;
        cursorPosRef.current = cursor;
        onChange(val);

        // Detect or dismiss the trigger on every keystroke
        if (trigger?.isInsert) {
            // Update filterStart on the first character typed so subsequent chars filter correctly.
            if (trigger.filterStart === trigger.pos) {
                setTrigger({...trigger, filterStart: cursor - 1});
            }
            return;
        }
        const pos = findTrigger(val, cursor);
        if (pos === null) {
            if (trigger !== null) {
                setTrigger(null);
                setSelectedIndex(0);
            }
        } else {
            setTrigger({pos, isInsert: false, filterStart: pos + 1});
        }
    }, [onChange, trigger, findTrigger]);

    const handleKeyDown = useCallback((e: React.KeyboardEvent<HTMLInputElement>) => {
        if (trigger !== null && filteredOptions.length > 0) {
            if (e.key === 'ArrowDown') {
                e.preventDefault();
                setSelectedIndex((prev) => (prev + 1) % filteredOptions.length);
                return;
            }
            if (e.key === 'ArrowUp') {
                e.preventDefault();
                setSelectedIndex((prev) => ((prev - 1) + filteredOptions.length) % filteredOptions.length);
                return;
            }
            if (e.key === 'Enter' || e.key === 'Tab') {
                e.preventDefault();
                acceptOption(filteredOptions[selectedIndex]);
                return;
            }
            if (e.key === 'Escape') {
                e.preventDefault();
                closeSuggestions();
            }
        }
    }, [trigger, filteredOptions, selectedIndex, acceptOption, closeSuggestions]);

    // Handle the external insert-variable button toggle
    const prevToggleRef = useRef(openInsertToggle);
    useEffect(() => {
        if (openInsertToggle !== undefined && openInsertToggle !== prevToggleRef.current) {
            prevToggleRef.current = openInsertToggle;
            const pos = inputRef.current?.selectionStart ?? inputRef.current?.value.length ?? 0;
            setTrigger({pos, isInsert: true, filterStart: pos});
            setSelectedIndex(0);
            inputRef.current?.focus();
        }
    }, [openInsertToggle]); // eslint-disable-line react-hooks/exhaustive-deps -- read live DOM value, no need to react to `input` changes

    const handleContainerBlur = useCallback(() => {
        if (blurTimeoutRef.current !== undefined) {
            clearTimeout(blurTimeoutRef.current);
        }
        blurTimeoutRef.current = setTimeout(() => {
            if (!containerRef.current?.contains(document.activeElement)) {
                closeSuggestions();
                onBlur?.();
            }
        }, 0);
    }, [onBlur, closeSuggestions]);

    useEffect(() => {
        return () => {
            if (blurTimeoutRef.current !== undefined) {
                clearTimeout(blurTimeoutRef.current);
            }
        };
    }, []);

    const showSuggestions = trigger !== null && enabled && filteredOptions.length > 0;
    const suggestionsId = testId ? `${testId}-suggestions-listbox` : 'template-suggestions';
    const tid = (suffix: string) => (testId ? `${testId}-${suffix}` : undefined);
    let feedback: 'unclosed' | 'seq' | 'shadowed' | 'unknown' | null = null;
    if (hasUnclosedKnownToken) {
        feedback = 'unclosed';
    } else if (seqWithoutPrefix) {
        feedback = 'seq';
    } else if (shadowedTokensInUse.length > 0) {
        feedback = 'shadowed';
    } else if (unknownFields.length > 0) {
        feedback = 'unknown';
    }

    return (
        <SelectorWrapper>
            <InputContainer
                ref={containerRef}
                onBlur={handleContainerBlur}
            >
                <TextBox
                    ref={inputRef}
                    disabled={!enabled}
                    type='text'
                    value={input}
                    onChange={handleInputChange}
                    onKeyDown={handleKeyDown}
                    placeholder={placeholderText}
                    maxLength={maxLength}
                    data-testid={tid('input')}
                    role='combobox'
                    aria-haspopup='listbox'
                    aria-label={placeholderText}
                    aria-expanded={showSuggestions}
                    aria-autocomplete='list'
                    aria-controls={suggestionsId}
                    aria-activedescendant={showSuggestions ? `${suggestionsId}-${selectedIndex}` : undefined}
                />
                <SuggestionList
                    role='listbox'
                    id={suggestionsId}
                    hidden={!showSuggestions}
                    data-testid={tid('suggestions')}
                >
                    {filteredOptions.map((opt, i) => (
                        <SuggestionItem
                            key={opt.value}
                            id={`${suggestionsId}-${i}`}
                            role='option'
                            aria-selected={i === selectedIndex}
                            $selected={i === selectedIndex}
                            onMouseDown={(e) => {
                                e.preventDefault(); // keep focus in input
                                acceptOption(opt);
                            }}
                            onMouseEnter={() => setSelectedIndex(i)}
                            data-testid={tid(`suggestion-${opt.value}`)}
                        >
                            {/* eslint-disable-next-line formatjs/no-literal-string-in-jsx -- displaying template token syntax, not translatable text */}
                            <TokenName>{`{${opt.value}}`}</TokenName>
                            {opt.description && <TokenDesc>{opt.description}</TokenDesc>}
                        </SuggestionItem>
                    ))}
                </SuggestionList>
            </InputContainer>
            {input && (
                <Preview data-testid={tid('preview')}>
                    <PreviewLabel>{formatMessage({defaultMessage: 'Preview: '})}</PreviewLabel>
                    <PreviewText aria-live='polite'>{previewText}</PreviewText>
                </Preview>
            )}
            {feedback !== null && (
                <div data-testid={tid('warning')}>
                    {feedback === 'unclosed' && (
                        <Warning
                            role='alert'
                            data-testid={tid('unclosed-warning')}
                        >
                            {formatMessage({defaultMessage: "Template has an unclosed variable — every variable must be wrapped in matching curly braces, e.g. '{Field Name}'."})}
                        </Warning>
                    )}
                    {feedback === 'seq' && (
                        <Warning
                            role='alert'
                            data-testid={tid('seq-warning')}
                        >
                            {formatMessage({defaultMessage: "Without a run number prefix, '{SEQ}' will display as a bare number (e.g. 00001)"})}
                        </Warning>
                    )}
                    {feedback === 'shadowed' && (
                        <Hint
                            role='status'
                            data-testid={tid('shadowed-token-hint')}
                        >
                            {formatMessage(
                                {defaultMessage: '{tokens} uses the attribute with the same name instead of the built-in variable. Rename the attribute to use the built-in variable.'},
                                {tokens: shadowedTokensInUse.map((token) => `{${token}}`).join(', ')},
                            )}
                        </Hint>
                    )}
                    {feedback === 'unknown' && (
                        <Hint
                            role='status'
                            data-testid={tid('unknown-fields-hint')}
                        >
                            {formatMessage(
                                {defaultMessage: '{fields} will appear as literal text — if this is unintentional, check the field name against available options.'},
                                {fields: unknownFields.join(', ')},
                            )}
                        </Hint>
                    )}
                </div>
            )}
        </SelectorWrapper>
    );
};

const InputContainer = styled.div`
    position: relative;
    width: 100%;
`;

const SuggestionList = styled.ul`
    position: absolute;
    top: 100%;
    left: 0;
    right: 0;
    z-index: 10;
    margin: 4px 0 0;
    padding: 4px 0;
    list-style: none;
    background: var(--center-channel-bg);
    border-radius: 4px;
    box-shadow: var(--elevation-4, 0 4px 16px rgba(0 0 0 / 0.12));
    max-height: 200px;
    overflow-y: auto;
`;

const SuggestionItem = styled.li<{$selected: boolean}>`
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 6px 12px;
    cursor: pointer;
    font-size: 13px;
    background: ${({$selected}) => ($selected ? 'rgba(var(--button-bg-rgb), 0.08)' : 'transparent')};

    &:hover {
        background: rgba(var(--button-bg-rgb), 0.08);
    }
`;

const TokenName = styled.span`
    font-weight: 600;
    color: var(--center-channel-color);
`;

const TokenDesc = styled.span`
    color: rgba(var(--center-channel-color-rgb), 0.56);
    font-size: 12px;
`;

const TextBox = styled(BaseInput)`
    width: 100%;
    color: var(--center-channel-color);
    background: ${(props) => (props.disabled ? 'rgba(var(--center-channel-color-rgb), 0.04)' : 'var(--center-channel-bg)')};

    ::placeholder {
        color: var(--center-channel-color);
        opacity: 0.64;
    }
`;

const Preview = styled.div`
    display: flex;
    align-items: center;
    margin-top: 4px;
    font-size: 12px;
    line-height: 16px;
`;

const PreviewLabel = styled.span`
    color: rgba(var(--center-channel-color-rgb), 0.56);
    margin-right: 4px;
`;

const PreviewText = styled.span`
    color: var(--center-channel-color);
`;

const Warning = styled.div`
    display: flex;
    align-items: center;
    margin-top: 4px;
    padding: 4px 8px;
    border-radius: 4px;
    background: rgba(var(--error-text-rgb), 0.08);
    color: var(--error-text);
    font-size: 12px;
`;

const Hint = styled.div`
    margin-top: 4px;
    color: rgba(var(--center-channel-color-rgb), 0.48);
    font-size: 12px;
    font-style: italic;
`;

