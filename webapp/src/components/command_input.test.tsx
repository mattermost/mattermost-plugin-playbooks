// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React from 'react';
import {IntlProvider} from 'react-intl';
import {fireEvent, render, screen} from '@testing-library/react';

import CommandInput from './command_input';

jest.mock('src/webapp_globals', () => {
    const {forwardRef} = jest.requireActual('react');
    return {
        Textbox: forwardRef(({inputComponent, createMessage, suggestionListStyle, characterLimit, openWhenEmpty, onKeyPress, ...rest}: any, ref: any) => ( // eslint-disable-line @typescript-eslint/no-unused-vars
            <input
                ref={ref}
                data-testid='command-textbox'
                {...rest}
            />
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

    it('supports keyboard navigation and selection', () => {
        const {setCommand, input, openList} = renderCommandInput({command: '/page '});
        openList(6);

        fireEvent.keyDown(input, {key: 'ArrowDown'});
        fireEvent.keyDown(input, {key: 'Enter'});

        expect(setCommand).toHaveBeenLastCalledWith('/page {OWNER}');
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
});
