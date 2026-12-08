// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React, {
    RefObject,
    useCallback,
    useEffect,
    useMemo,
    useRef,
    useState,
} from 'react';
import styled from 'styled-components';
import {useIntl} from 'react-intl';

import {SYSTEM_TOKENS, shadowedSystemTokens} from 'src/utils/template_utils';

const TOKEN_DESCRIPTIONS: Record<string, {id: string; defaultMessage: string}> = {
    SEQ: {id: 'template_token.seq', defaultMessage: 'Sequential ID'},
    OWNER: {id: 'template_token.owner', defaultMessage: 'Run owner'},
    CREATOR: {id: 'template_token.creator', defaultMessage: 'Run creator'},
    RUN_DATE: {id: 'template_token.run_date', defaultMessage: 'Run start date (YYYY-MM-DD)'},
};

export type TokenOption = {
    value: string;
    description: string;
    isSystem: boolean;
};

// pos: where the `{` was typed (keyboard mode) or where the cursor was when insert button was clicked.
// filterStart: index in the string where the user started typing to filter (only advances in insert mode).
// leading: text inserted immediately before the token (a separating space for command triggers).
type TriggerState = {pos: number; isInsert: boolean; filterStart: number; leading: string} | null;

export type InsertPlacement = {pos: number; leading?: string};

type TextElement = HTMLInputElement | HTMLTextAreaElement;

interface PickerOptions {
    input: string;
    onChange: (updatedInput: string) => void;
    getInputElement: () => TextElement | null;
    containerRef: RefObject<HTMLElement | null>;
    fieldNames: string[];
    enabled: boolean;
    onBlur?: () => void;

    // Open the suggestion list when `{` is typed. Disable where literal braces are common.
    keyboardTrigger?: boolean;

    // Changing this value opens the suggestion list at the cursor (insert-variable button).
    openInsertToggle?: number;

    // Where the insert button places a token. Defaults to the current cursor.
    prepareInsert?: (input: string, cursor: number) => InsertPlacement;
}

// System tokens followed by the given property field names, i.e. every variable a template can reference.
export const useTemplateTokenOptions = (fieldNames: string[]): TokenOption[] => {
    const {formatMessage} = useIntl();

    // Each name is offered once, as whatever it resolves to: an attribute that overrides a token
    // replaces the token's option, and an attribute named like any other token is hidden by it.
    return useMemo(() => {
        const overriddenTokens = new Set(shadowedSystemTokens(fieldNames));
        return [
            ...[...SYSTEM_TOKENS]
                .filter((token) => !overriddenTokens.has(token))
                .map((token) => ({
                    value: token,
                    description: TOKEN_DESCRIPTIONS[token] ? formatMessage(TOKEN_DESCRIPTIONS[token]) : '',
                    isSystem: true,
                })),
            ...fieldNames
                .filter((name) => {
                    const upper = name.trim().toUpperCase();
                    return !SYSTEM_TOKENS.has(upper) || overriddenTokens.has(upper);
                })
                .map((name) => ({
                    value: name,
                    description: '',
                    isSystem: false,
                })),
        ];
    }, [formatMessage, fieldNames]);
};

export const useTemplateVariablePicker = ({
    input,
    onChange,
    getInputElement,
    containerRef,
    fieldNames,
    enabled,
    onBlur,
    keyboardTrigger = true,
    openInsertToggle,
    prepareInsert,
}: PickerOptions) => {
    const blurTimeoutRef = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
    const cursorPosRef = useRef(0);
    const [selectedIndex, setSelectedIndex] = useState(0);

    // Track whether the suggestion list is open and where the `{` trigger started.
    // isInsert=true when opened via the insert button (no `{` was typed).
    const [trigger, setTrigger] = useState<TriggerState>(null);

    const allOptions = useTemplateTokenOptions(fieldNames);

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

    const triggerRef = useRef<TriggerState>(null);
    const setTriggerState = useCallback((next: TriggerState) => {
        triggerRef.current = next;
        setTrigger(next);
    }, []);

    const closeSuggestions = useCallback(() => {
        setTriggerState(null);
        setSelectedIndex(0);
    }, [setTriggerState]);

    const acceptOption = useCallback((option: TokenOption) => {
        const token = `{${option.value}}`;

        if (trigger === null) {
            return;
        }

        let before: string;
        let after: string;
        if (trigger.isInsert) {
            // Insert-button mode — no `{` was typed. Drop text typed to filter the list.
            before = input.slice(0, trigger.pos);
            after = input.slice(trigger.pos + query.length);
        } else {
            // Keyboard mode — replace from the `{` through the partial query
            before = input.slice(0, trigger.pos);
            after = input.slice(trigger.pos + 1 + query.length);
        }

        const leading = trigger.isInsert ? trigger.leading : '';
        const newValue = before + leading + token + after;
        onChange(newValue);
        closeSuggestions();

        // Restore focus and cursor
        setTimeout(() => {
            const el = getInputElement();
            if (el) {
                el.focus();
                const newPos = before.length + leading.length + token.length;
                el.setSelectionRange(newPos, newPos);
            }
        }, 0);
    }, [input, trigger, query, onChange, closeSuggestions, getInputElement]);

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

    // Call after every value change, with the new value and cursor position. Does not call onChange.
    const handleValueChange = useCallback((val: string, cursor: number) => {
        // Detect or dismiss the trigger on every keystroke
        if (trigger?.isInsert) {
            const oldCursor = cursorPosRef.current;
            const prefix = input.slice(0, trigger.pos);
            const suffix = input.slice(oldCursor);
            const contiguous = val.startsWith(prefix) &&
                cursor >= trigger.pos &&
                val.slice(cursor) === suffix;
            cursorPosRef.current = cursor;

            // An edit outside the filter would be deleted on accept. Close instead.
            if (!contiguous) {
                closeSuggestions();
            }
            return;
        }
        cursorPosRef.current = cursor;
        if (!keyboardTrigger) {
            return;
        }
        const pos = findTrigger(val, cursor);
        if (pos === null) {
            if (trigger !== null) {
                closeSuggestions();
            }
        } else {
            setTriggerState({pos, isInsert: false, filterStart: pos + 1, leading: ''});
        }
    }, [trigger, input, closeSuggestions, findTrigger, keyboardTrigger, setTriggerState]);

    // Returns true when the key was consumed by the suggestion list.
    const handleKeyDown = useCallback((e: React.KeyboardEvent | KeyboardEvent): boolean => {
        if (trigger === null || filteredOptions.length === 0) {
            return false;
        }
        if (e.key === 'ArrowDown') {
            e.preventDefault();
            setSelectedIndex((prev) => (prev + 1) % filteredOptions.length);
            return true;
        }
        if (e.key === 'ArrowUp') {
            e.preventDefault();
            setSelectedIndex((prev) => ((prev - 1) + filteredOptions.length) % filteredOptions.length);
            return true;
        }
        if (e.key === 'Enter' || e.key === 'Tab') {
            e.preventDefault();
            acceptOption(filteredOptions[selectedIndex]);
            return true;
        }
        if (e.key === 'Escape') {
            e.preventDefault();
            closeSuggestions();
            return true;
        }
        return false;
    }, [trigger, filteredOptions, selectedIndex, acceptOption, closeSuggestions]);

    // Handle the external insert-variable button toggle
    const prevToggleRef = useRef(openInsertToggle);
    useEffect(() => {
        if (openInsertToggle !== undefined && openInsertToggle !== prevToggleRef.current) {
            prevToggleRef.current = openInsertToggle;
            const el = getInputElement();
            const value = el?.value ?? '';
            const cursor = el?.selectionStart ?? value.length;
            const placement = prepareInsert ? prepareInsert(value, cursor) : {pos: cursor};
            cursorPosRef.current = placement.pos;
            setTriggerState({pos: placement.pos, isInsert: true, filterStart: placement.pos, leading: placement.leading ?? ''});
            setSelectedIndex(0);

            // Move the caret after recording the insert position, so the selection event matches it.
            if (el && placement.pos !== cursor) {
                el.setSelectionRange(placement.pos, placement.pos);
            }
            el?.focus();
        }
    }, [openInsertToggle]); // eslint-disable-line react-hooks/exhaustive-deps -- read live DOM value, no need to react to `input` changes

    // Arrow keys, Home, and clicks move the caret without changing the value.
    // The list would otherwise keep its old insert position.
    const handleSelectionChange = useCallback(() => {
        if (triggerRef.current === null) {
            return;
        }
        const el = getInputElement();
        if (!el || document.activeElement !== el) {
            return;
        }
        const start = el.selectionStart ?? 0;
        const end = el.selectionEnd ?? start;
        if (start === end && start === cursorPosRef.current) {
            return;
        }
        closeSuggestions();
    }, [closeSuggestions, getInputElement]);

    useEffect(() => {
        const el = getInputElement();
        if (!el) {
            return undefined;
        }

        // keyup covers arrows and Home. click and mouseup cover a pointer move.
        el.addEventListener('keyup', handleSelectionChange);
        el.addEventListener('click', handleSelectionChange);
        el.addEventListener('mouseup', handleSelectionChange);
        return () => {
            el.removeEventListener('keyup', handleSelectionChange);
            el.removeEventListener('click', handleSelectionChange);
            el.removeEventListener('mouseup', handleSelectionChange);
        };
    }, [getInputElement, handleSelectionChange]);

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
    }, [onBlur, closeSuggestions, containerRef]);

    useEffect(() => {
        return () => {
            if (blurTimeoutRef.current !== undefined) {
                clearTimeout(blurTimeoutRef.current);
            }
        };
    }, []);

    return {
        showSuggestions: trigger !== null && enabled && filteredOptions.length > 0,
        filteredOptions,
        selectedIndex,
        setSelectedIndex,
        acceptOption,
        handleValueChange,
        handleKeyDown,
        handleContainerBlur,
    };
};

interface SuggestionListProps {
    id: string;
    testId?: string;
    show: boolean;
    options: TokenOption[];
    selectedIndex: number;
    onSelect: (option: TokenOption) => void;
    onHover: (index: number) => void;
}

export const TemplateSuggestionList = ({id, testId, show, options, selectedIndex, onSelect, onHover}: SuggestionListProps) => {
    const tid = (suffix: string) => (testId ? `${testId}-${suffix}` : undefined);

    return (
        <SuggestionList
            role='listbox'
            id={id}
            hidden={!show}
            data-testid={tid('suggestions')}
        >
            {options.map((opt, i) => (
                <SuggestionItem
                    key={opt.value}
                    id={`${id}-${i}`}
                    role='option'
                    aria-selected={i === selectedIndex}
                    $selected={i === selectedIndex}
                    onMouseDown={(e) => {
                        e.preventDefault(); // keep focus in input
                        onSelect(opt);
                    }}
                    onMouseEnter={() => onHover(i)}
                    data-testid={tid(`suggestion-${opt.value}`)}
                >
                    {/* eslint-disable-next-line formatjs/no-literal-string-in-jsx -- displaying template token syntax, not translatable text */}
                    <TokenName>{`{${opt.value}}`}</TokenName>
                    {opt.description && <TokenDesc>{opt.description}</TokenDesc>}
                </SuggestionItem>
            ))}
        </SuggestionList>
    );
};

export const InsertVariableButton = styled.button`
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 2px;
    border: none;
    border-radius: 4px;
    background: transparent;
    color: rgba(var(--center-channel-color-rgb), 0.56);
    cursor: pointer;

    &:hover {
        background: rgba(var(--center-channel-color-rgb), 0.08);
        color: var(--button-bg);
    }

    &:focus {
        outline: none;
    }

    &.a11y--focused {
        box-shadow: 0 0 0 2px var(--button-bg);
    }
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
