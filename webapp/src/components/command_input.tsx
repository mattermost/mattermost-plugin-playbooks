// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React, {useCallback, useRef, useState} from 'react';
import {useIntl} from 'react-intl';
import {CodeBracketsIcon} from '@mattermost/compass-icons/components';

import styled from 'styled-components';

import {useUniqueId} from 'src/utils';

import {Textbox as AutocompleteTextbox} from 'src/webapp_globals';
import {InsertVariableButton, TemplateSuggestionList, useTemplateVariablePicker} from 'src/components/backstage/playbook_edit/automation/template_variable_picker';

import {BaseInput, InputTrashIcon} from './assets/inputs';

const Container = styled.div`
    position: relative;
`;

const InputRow = styled.div`
    display: flex;
    align-items: center;
    gap: 4px;
`;

const AutocompleteWrapper = styled.div`
    position: relative;
    height: 40px;
    flex-grow: 1;
    line-height: 40px;

    input {
        padding-right: 30px;
    }

    && {
        input.custom-textarea.custom-textarea {
            height: 40px;
            min-height: 40px;
            border: none;
            box-shadow: inset 0 0 0 1px rgba(var(--center-channel-color-rgb), 0.16);
            transition: all 0.15s ease;

            &:focus {
                padding: 12px 30px 12px 16px;
                box-shadow: inset 0 0 0 2px var(--button-bg);
            }
        }
    }
`;

const CommandInsertVariableButton = styled(InsertVariableButton)`
    width: 32px;
    height: 32px;
    flex-shrink: 0;
`;

interface CommandInputProps {
    command: string;
    setCommand: (command: string) => void;
    autocompleteOnBottom: boolean;

    // Property field names offered as variables alongside the system tokens.
    fieldNames?: string[];
}

const NO_FIELDS: string[] = [];

const CommandInput = (props: CommandInputProps) => {
    const {formatMessage} = useIntl();

    const [command, setCommand] = useState(props.command);
    const [hover, setHover] = useState(false);
    const [insertCounter, setInsertCounter] = useState(0);
    const textboxRef = useRef(null);
    const containerRef = useRef<HTMLDivElement>(null);
    const id = useUniqueId('step-command-');

    const getInputElement = useCallback(() => (
        containerRef.current?.querySelector<HTMLInputElement | HTMLTextAreaElement>('input, textarea') ?? null
    ), []);

    const insertVariable = useCallback((updated: string) => {
        setCommand(updated);
        props.setCommand(updated);
    }, [props.setCommand]);

    // Braces are common in slash command arguments (e.g. JSON), so only the button opens the list.
    const picker = useTemplateVariablePicker({
        input: command,
        onChange: insertVariable,
        getInputElement,
        containerRef,
        fieldNames: props.fieldNames ?? NO_FIELDS,
        enabled: true,
        keyboardTrigger: false,
        openInsertToggle: insertCounter,
    });

    const save = () => {
        // Discard invalid slash commands.
        if (command.trim() === '/' || command.trim() === '') {
            setCommand('');
            props.setCommand('');
        } else {
            props.setCommand(command);
        }
    };
    const shouldShowTrashIcon = command !== '' && command !== '/' && hover;
    const insertVariableLabel = formatMessage({defaultMessage: 'Insert variable'});
    const suggestionsId = `${id}-variables`;

    return (
        <Container
            ref={containerRef}
            onBlur={picker.handleContainerBlur}

            // Capture phase so the slash command autocomplete doesn't also handle these keys.
            onKeyDownCapture={(e) => {
                if (picker.handleKeyDown(e)) {
                    e.stopPropagation();
                }
            }}
        >
            <InputRow>
                <AutocompleteWrapper
                    onMouseOver={() => setHover(true)}
                    onMouseLeave={() => setHover(false)}
                >
                    <AutocompleteTextbox
                        id={id}
                        ref={textboxRef}
                        inputComponent={BaseInput}
                        createMessage={formatMessage({defaultMessage: 'Slash Command'})}
                        onKeyDown={(e: KeyboardEvent) => {
                            if (e.key === 'Escape') {
                                if (textboxRef.current) {
                                    // @ts-ignore
                                    textboxRef.current.blur();
                                }
                            } else if (e.key === 'Enter') {
                                if (e.target) {
                                    const input = e.target as HTMLInputElement;
                                    setCommand(input.value);
                                }
                            }
                        }}
                        onChange={(e: React.FormEvent<HTMLInputElement>) => {
                            if (e.target) {
                                const input = e.target as HTMLInputElement;
                                setCommand(input.value);
                                picker.handleValueChange(input.value, input.selectionStart ?? input.value.length);
                            }
                        }}
                        suggestionListStyle={props.autocompleteOnBottom ? 'bottom' : 'top'}
                        type='text'
                        value={command}
                        onBlur={save}

                        // the following are required props but aren't used
                        characterLimit={256}
                        onKeyPress={() => true}
                        openWhenEmpty={true}
                    />
                    <InputTrashIcon $show={shouldShowTrashIcon}>
                        <i
                            className='icon-trash-can-outline icon-12 icon--no-spacing mr-1'
                            onClick={() => {
                                setCommand('');
                                props.setCommand('');
                            }}
                        />
                    </InputTrashIcon>
                </AutocompleteWrapper>
                <CommandInsertVariableButton
                    type='button'

                    // Keep focus (and the cursor position) in the command input.
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() => setInsertCounter((n) => n + 1)}
                    aria-label={insertVariableLabel}
                    aria-haspopup='listbox'
                    aria-expanded={picker.showSuggestions}
                    aria-controls={suggestionsId}
                    title={insertVariableLabel}
                    data-testid='command-input-insert-variable'
                >
                    <CodeBracketsIcon
                        size={16}
                        aria-hidden={true}
                    />
                </CommandInsertVariableButton>
            </InputRow>
            <TemplateSuggestionList
                id={suggestionsId}
                testId='command-input-variables'
                show={picker.showSuggestions}
                options={picker.filteredOptions}
                selectedIndex={picker.selectedIndex}
                onSelect={picker.acceptOption}
                onHover={picker.setSelectedIndex}
            />
        </Container>
    );
};

export default CommandInput;
