// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React, {useCallback, useMemo, useRef} from 'react';
import styled from 'styled-components';
import {useIntl} from 'react-intl';

import {SelectorWrapper} from 'src/components/backstage/playbook_edit/automation/styles';
import {TemplateSuggestionList, useTemplateVariablePicker} from 'src/components/backstage/playbook_edit/automation/template_variable_picker';
import {
    SYSTEM_TOKENS,
    buildTemplatePreview,
    extractTemplateFieldNames,
    shadowedSystemTokens,
} from 'src/utils/template_utils';
import {BaseInput} from 'src/components/assets/inputs';
import {PropertyField} from 'src/types/properties';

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
    const getInputElement = useCallback(() => inputRef.current, []);

    const picker = useTemplateVariablePicker({
        input,
        onChange,
        getInputElement,
        containerRef,
        fieldNames,
        enabled,
        onBlur,
        openInsertToggle,
    });

    const overriddenTokens = useMemo(() => new Set(shadowedSystemTokens(fieldNames)), [fieldNames]);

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

    const handleInputChange = useCallback((e: React.ChangeEvent<HTMLInputElement>) => {
        const val = e.target.value;
        onChange(val);
        picker.handleValueChange(val, e.target.selectionStart ?? val.length);
    }, [onChange, picker]);

    const {showSuggestions, selectedIndex} = picker;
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
                onBlur={picker.handleContainerBlur}
            >
                <TextBox
                    ref={inputRef}
                    disabled={!enabled}
                    type='text'
                    value={input}
                    onChange={handleInputChange}
                    onKeyDown={picker.handleKeyDown}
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
                <TemplateSuggestionList
                    id={suggestionsId}
                    testId={testId}
                    show={showSuggestions}
                    options={picker.filteredOptions}
                    selectedIndex={selectedIndex}
                    onSelect={picker.acceptOption}
                    onHover={picker.setSelectedIndex}
                />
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
