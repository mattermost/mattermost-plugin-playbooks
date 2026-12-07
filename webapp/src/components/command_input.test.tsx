// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React from 'react';
import {IntlProvider} from 'react-intl';
import {fireEvent, render, screen} from '@testing-library/react';

import CommandInput from './command_input';

jest.mock('src/webapp_globals', () => {
    const {forwardRef} = jest.requireActual('react');
    return {
        Textbox: forwardRef(({inputComponent, createMessage, suggestionListStyle, characterLimit, openWhenEmpty, onKeyPress, onKeyDown, ...rest}: any, ref: any) => ( // eslint-disable-line @typescript-eslint/no-unused-vars
            <div>
                <input
                    ref={ref}
                    data-testid='command-textbox'
                    onKeyDown={(e) => {
                        (global as {commandTextboxKeyDown?: (event: unknown) => void}).commandTextboxKeyDown?.(e);
                        onKeyDown?.(e);
                    }}
                    {...rest}
                />
                <ul
                    className='suggestion-list'
                    data-testid='mm-suggestion-list'
                />
            </div>
        )),
    };
});

const renderCommandInput = (props: Partial<React.ComponentProps<typeof CommandInput>> = {}) => {
    const setCommand = jest.fn();
    render(
        <IntlProvider locale='en'>
            <CommandInput
                command='/echo  done'
                setCommand={setCommand}
                autocompleteOnBottom={true}
                fieldNames={['Zone']}
                {...props}
            />
        </IntlProvider>,
    );
    const input = screen.getByTestId('command-textbox') as HTMLInputElement;
    const list = screen.getByTestId('command-input-variables-suggestions');
    const openList = (cursor: number) => {
        input.setSelectionRange(cursor, cursor);
        fireEvent.click(screen.getByTestId('command-input-insert-variable'));
    };
    return {setCommand, input, list, openList};
};

describe('CommandInput variables', () => {
    beforeEach(() => {
        jest.useFakeTimers();
    });

    afterEach(() => {
        jest.useRealTimers();
    });

    it('lists system tokens and property fields when the insert variable button is clicked', () => {
        const {list, openList} = renderCommandInput();
        expect(list.hidden).toBe(true);

        openList(6);

        expect(list.hidden).toBe(false);
        expect(screen.getByTestId('command-input-variables-suggestion-SEQ')).toBeTruthy();
        expect(screen.getByTestId('command-input-variables-suggestion-OWNER')).toBeTruthy();
        expect(screen.getByTestId('command-input-variables-suggestion-CREATOR')).toBeTruthy();
        expect(screen.getByTestId('command-input-variables-suggestion-Zone')).toBeTruthy();
    });

    it('inserts the clicked variable at the cursor position', () => {
        const {setCommand, input, list, openList} = renderCommandInput();
        openList(6);

        fireEvent.mouseDown(screen.getByTestId('command-input-variables-suggestion-Zone'));

        expect(setCommand).toHaveBeenLastCalledWith('/echo {Zone} done');
        expect(input.value).toBe('/echo {Zone} done');
        expect(list.hidden).toBe(true);
    });

    it('replaces text typed to filter the insert list', () => {
        const {setCommand, input, openList} = renderCommandInput({command: '/echo ', fieldNames: ['Zone']});
        openList('/echo '.length);

        fireEvent.change(input, {target: {value: '/echo OW', selectionStart: 8}});
        fireEvent.keyDown(input, {key: 'Enter'});

        expect(setCommand).toHaveBeenLastCalledWith('/echo {OWNER}');
    });

    it('closes the insert list when an edit is outside the filter', () => {
        const {setCommand, input, list, openList} = renderCommandInput({command: '/echo OWN', fieldNames: ['Zone']});
        openList('/echo '.length);

        fireEvent.change(input, {target: {value: '/echo OWNE', selectionStart: '/echo OWNE'.length}});
        fireEvent.keyDown(input, {key: 'Enter'});

        expect(list.hidden).toBe(true);
        expect(setCommand).toHaveBeenLastCalledWith('/echo OWNE');
        expect(input.value).toBe('/echo OWNE');
    });

    it('supports keyboard navigation and selection', () => {
        const {setCommand, input, openList} = renderCommandInput({command: '/page '});
        openList(6);

        fireEvent.keyDown(input, {key: 'ArrowDown'});
        fireEvent.keyDown(input, {key: 'Enter'});

        expect(setCommand).toHaveBeenLastCalledWith('/page {OWNER}');
    });

    it('closes the list when the caret moves and does not insert at the old position', () => {
        const {setCommand, input, list, openList} = renderCommandInput({command: '/echo abc def', fieldNames: []});
        const moveCaret = (key: string, cursor: number) => {
            openList('/echo abc def'.length);
            input.focus();
            expect(list.hidden).toBe(false);
            input.setSelectionRange(cursor, cursor);
            fireEvent.keyUp(input, {key});
            expect(list.hidden).toBe(true);
            fireEvent.keyDown(input, {key: 'Enter'});
            expect(setCommand).not.toHaveBeenCalledWith(expect.stringContaining('{SEQ}'));
            setCommand.mockClear();
        };

        input.focus();
        moveCaret('ArrowLeft', '/echo abc def'.length - 1);
        moveCaret('Home', 0);

        openList('/echo abc def'.length);
        input.focus();
        input.setSelectionRange(0, 0);
        fireEvent.click(input);
        expect(list.hidden).toBe(true);
    });

    it('keeps the list open when the caret stays at the filter', () => {
        const {input, list, openList} = renderCommandInput({command: '/echo ', fieldNames: []});
        openList('/echo '.length);
        input.focus();
        fireEvent.change(input, {target: {value: '/echo OW', selectionStart: 8}});
        input.setSelectionRange(8, 8);
        fireEvent.keyUp(input, {key: 'w'});
        fireEvent.keyUp(input, {key: 'ArrowDown'});

        expect(list.hidden).toBe(false);
    });

    it('closes the list on Escape without inserting anything', () => {
        const {setCommand, input, list, openList} = renderCommandInput();
        openList(6);

        fireEvent.keyDown(input, {key: 'Escape'});

        expect(list.hidden).toBe(true);
        expect(setCommand).not.toHaveBeenCalled();
    });

    it('does not open the list when typing a brace', () => {
        const {input, list} = renderCommandInput({command: '/webhook '});

        fireEvent.change(input, {target: {value: '/webhook {'}});

        expect(list.hidden).toBe(true);
    });

    it('offers system tokens when there are no property fields', () => {
        const {openList} = renderCommandInput({fieldNames: undefined});
        openList(0);

        expect(screen.getByTestId('command-input-variables-suggestion-SEQ')).toBeTruthy();
        expect(screen.queryByTestId('command-input-variables-suggestion-Zone')).toBeNull();
    });

    it('inserts at the end when the cursor is still in the command name', () => {
        const {setCommand, openList} = renderCommandInput({command: '/echo done', fieldNames: ['Zone']});
        openList(0);

        fireEvent.mouseDown(screen.getByTestId('command-input-variables-suggestion-SEQ'));

        expect(setCommand).toHaveBeenLastCalledWith('/echo done {SEQ}');
    });

    it('inserts at the end when the cursor is exactly at the end of the command name', () => {
        const {setCommand, openList} = renderCommandInput({command: '/echo hi', fieldNames: ['Zone']});
        openList('/echo'.length);

        fireEvent.mouseDown(screen.getByTestId('command-input-variables-suggestion-SEQ'));

        expect(setCommand).toHaveBeenLastCalledWith('/echo hi {SEQ}');
    });

    it('measures the command name after leading whitespace', () => {
        const {setCommand, openList} = renderCommandInput({command: '  /echo hi', fieldNames: []});
        openList('  /echo'.length);

        fireEvent.mouseDown(screen.getByTestId('command-input-variables-suggestion-SEQ'));

        expect(setCommand).toHaveBeenLastCalledWith('  /echo hi {SEQ}');
    });

    it('adds a space when the command has no arguments yet', () => {
        const {setCommand, openList} = renderCommandInput({command: '/echo', fieldNames: []});
        openList(2);

        fireEvent.mouseDown(screen.getByTestId('command-input-variables-suggestion-SEQ'));

        expect(setCommand).toHaveBeenLastCalledWith('/echo {SEQ}');
    });

    it('keeps Mattermost autocomplete from handling keys while the variable list is open', () => {
        const textboxKeyDown = jest.fn();
        (global as {commandTextboxKeyDown?: jest.Mock}).commandTextboxKeyDown = textboxKeyDown;
        const {input, openList} = renderCommandInput();
        openList(6);

        fireEvent.keyDown(input, {key: 'ArrowDown'});

        expect(textboxKeyDown).not.toHaveBeenCalled();
        expect(input.closest('[data-hide-autocomplete="true"]')).toBeTruthy();
        const mattermostList = screen.getByTestId('mm-suggestion-list');
        expect(window.getComputedStyle(mattermostList).display).toBe('none');
    });

    it('shows an unknown-field hint and a trigger hint', () => {
        const {input} = renderCommandInput({command: '/echo {Region}', fieldNames: ['Zone']});

        expect(screen.getByTestId('command-input-unknown-fields-hint').textContent).toContain('Region');
        expect(screen.queryByTestId('command-input-trigger-hint')).toBeNull();

        fireEvent.change(input, {target: {value: '/{SEQ} hi'}});
        expect(screen.getByTestId('command-input-trigger-hint').textContent).toContain('{SEQ}');
    });

    it('does not hint JSON object text', () => {
        renderCommandInput({command: '/webhook {"a": 1}', fieldNames: []});

        expect(screen.queryByTestId('command-input-unknown-fields-hint')).toBeNull();
    });

    it('hints a placeholder that straddles the command name', () => {
        renderCommandInput({command: '/a{Field Name} x', fieldNames: ['Field Name']});

        expect(screen.getByTestId('command-input-trigger-hint').textContent).toContain('{Field Name}');
    });

    it('hints a variable hidden inside an earlier brace', () => {
        renderCommandInput({command: '/{a{SEQ} x', fieldNames: []});

        expect(screen.getByTestId('command-input-trigger-hint').textContent).toContain('{SEQ}');
    });
});
