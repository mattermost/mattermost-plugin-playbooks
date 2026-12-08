// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

/* eslint-disable formatjs/no-literal-string-in-jsx */

import React from 'react';
import renderer, {act} from 'react-test-renderer';

import {findNodeByTestId} from 'src/utils/test_helpers';

import {TemplateInput} from './template_input';

// ---------------------------------------------------------------------------
// Module mocks
// ---------------------------------------------------------------------------

jest.mock('react-intl', () => {
    const reactIntl = jest.requireActual('react-intl');
    const intl = reactIntl.createIntl({locale: 'en'});
    return {
        ...reactIntl,
        useIntl: () => intl,
    };
});

jest.mock('src/components/backstage/playbook_edit/automation/styles', () => ({
    SelectorWrapper: ({children}: {children: React.ReactNode}) => <div data-testid='selector-wrapper'>{children}</div>,
}));

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// Simulate typing into the input — fires onChange with the new value and cursor position.
const simulateInput = (component: renderer.ReactTestRenderer, value: string, cursorAt?: number) => {
    act(() => {
        const tree = component.toJSON();
        const inputNode = findNodeByTestId(tree, 'tpl-input');
        inputNode.props.onChange({
            target: {value, selectionStart: cursorAt ?? value.length},
        });
    });
};

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

describe('TemplateInput', () => {
    beforeEach(() => {
        jest.clearAllMocks();
    });

    it('renders the input with the provided value', () => {
        const onChange = jest.fn();

        const component = renderer.create(
            <TemplateInput
                enabled={true}
                placeholderText='Enter template'
                input='Hello {SEQ}'
                onChange={onChange}
                fieldNames={[]}
                testId='tpl'
            />,
        );
        const tree = component.toJSON();
        const inputNode = findNodeByTestId(tree, 'tpl-input');

        expect(inputNode).not.toBeNull();
        expect(inputNode.props.value).toBe('Hello {SEQ}');
    });

    it('calls onChange when user types', () => {
        const onChange = jest.fn();

        const component = renderer.create(
            <TemplateInput
                enabled={true}
                placeholderText='Enter template'
                input='Hello'
                onChange={onChange}
                fieldNames={[]}
                testId='tpl'
            />,
        );

        simulateInput(component, 'Hello World');

        expect(onChange).toHaveBeenCalledTimes(1);
        expect(onChange).toHaveBeenCalledWith('Hello World');
    });

    it('opens suggestion list when input contains an unmatched {', () => {
        const onChange = jest.fn();

        // Start with input that already has `{` — parent re-renders with this value
        const component = renderer.create(
            <TemplateInput
                enabled={true}
                placeholderText='Enter template'
                input='Hello {'
                onChange={onChange}
                fieldNames={['Zone']}
                testId='tpl'
            />,
        );

        let tree = component.toJSON();

        // Suggestions hidden initially (no input change event yet)
        expect(findNodeByTestId(tree, 'tpl-suggestions').props.hidden).toBe(true);

        // Simulate the onChange that produced "Hello {"
        simulateInput(component, 'Hello {');

        tree = component.toJSON();

        // Now suggestions should appear (not hidden) with system tokens + field names
        const suggestions = findNodeByTestId(tree, 'tpl-suggestions');
        expect(suggestions).not.toBeNull();
        expect(suggestions.props.hidden).toBe(false);
        expect(findNodeByTestId(tree, 'tpl-suggestion-SEQ')).not.toBeNull();
        expect(findNodeByTestId(tree, 'tpl-suggestion-Zone')).not.toBeNull();
    });

    it('inserts selected token via mouseDown on suggestion', () => {
        const onChange = jest.fn();

        const component = renderer.create(
            <TemplateInput
                enabled={true}
                placeholderText='Enter template'
                input='Hello {'
                onChange={onChange}
                fieldNames={[]}
                testId='tpl'
            />,
        );

        // Trigger suggestions by simulating onChange with "Hello {"
        simulateInput(component, 'Hello {');

        // Click the SEQ suggestion
        act(() => {
            const tree = component.toJSON();
            const seqItem = findNodeByTestId(tree, 'tpl-suggestion-SEQ');
            seqItem.props.onMouseDown({preventDefault: jest.fn()});
        });

        // Should insert {SEQ} replacing the `{` and partial query
        expect(onChange).toHaveBeenLastCalledWith('Hello {SEQ}');
    });

    it('filters suggestions as user types after {', () => {
        const onChange = jest.fn();

        const component = renderer.create(
            <TemplateInput
                enabled={true}
                placeholderText='Enter template'
                input='{OW'
                onChange={onChange}
                fieldNames={['Zone']}
                testId='tpl'
            />,
        );

        // Simulate typing "{OW" — trigger is at position 0, query is "OW"
        simulateInput(component, '{OW');

        const tree = component.toJSON();

        // OWNER matches 'OW', SEQ and Zone don't
        expect(findNodeByTestId(tree, 'tpl-suggestion-OWNER')).not.toBeNull();
        expect(findNodeByTestId(tree, 'tpl-suggestion-SEQ')).toBeNull();
        expect(findNodeByTestId(tree, 'tpl-suggestion-Zone')).toBeNull();
    });

    it('closes suggestions when } is typed', () => {
        const onChange = jest.fn();

        // Start with partial "{SE" — trigger active
        const component = renderer.create(
            <TemplateInput
                enabled={true}
                placeholderText='Enter template'
                input='{SE'
                onChange={onChange}
                fieldNames={[]}
                testId='tpl'
            />,
        );

        // Open suggestions
        simulateInput(component, '{SE');
        let tree = component.toJSON();
        expect(findNodeByTestId(tree, 'tpl-suggestions')).not.toBeNull();

        // Re-render with completed token and simulate the change
        act(() => {
            component.update(
                <TemplateInput
                    enabled={true}
                    placeholderText='Enter template'
                    input='{SEQ}'
                    onChange={onChange}
                    fieldNames={[]}
                    testId='tpl'
                />,
            );
        });
        simulateInput(component, '{SEQ}');

        tree = component.toJSON();
        expect(findNodeByTestId(tree, 'tpl-suggestions').props.hidden).toBe(true);
    });

    it('displays unknown field hint for unrecognised field IDs', () => {
        const onChange = jest.fn();

        const component = renderer.create(
            <TemplateInput
                enabled={true}
                placeholderText='Enter template'
                input='{UnknownField}'
                onChange={onChange}
                fieldNames={[]}
                testId='tpl'
            />,
        );

        const tree = component.toJSON();
        const warningNode = findNodeByTestId(tree, 'tpl-unknown-fields-hint');

        expect(warningNode).not.toBeNull();
        const json = JSON.stringify(warningNode);
        expect(json).toContain('UnknownField');
    });

    it('does not display warning when all field references are known', () => {
        const onChange = jest.fn();

        const component = renderer.create(
            <TemplateInput
                enabled={true}
                placeholderText='Enter template'
                input='{SEQ} - Incident'
                onChange={onChange}
                fieldNames={[]}
                prefix='INC'
                testId='tpl'
            />,
        );

        const tree = component.toJSON();
        expect(findNodeByTestId(tree, 'tpl-seq-warning')).toBeNull();
        expect(findNodeByTestId(tree, 'tpl-unknown-fields-hint')).toBeNull();
        expect(findNodeByTestId(tree, 'tpl-unclosed-warning')).toBeNull();
    });

    it('does not flag a field whose name has surrounding whitespace as unknown', () => {
        const component = renderer.create(
            <TemplateInput
                enabled={true}
                placeholderText='Enter template'
                input='{Project}'
                onChange={jest.fn()}
                fieldNames={[' Project ']}
                prefix='INC'
                testId='tpl'
            />,
        );

        expect(findNodeByTestId(component.toJSON(), 'tpl-unknown-fields-hint')).toBeNull();
    });

    describe('{RUN_DATE}', () => {
        const previewText = (tree: renderer.ReactTestRendererJSON | renderer.ReactTestRendererJSON[] | null) =>
            JSON.stringify(findNodeByTestId(tree, 'tpl-preview'));

        beforeEach(() => {
            jest.useFakeTimers();
            jest.setSystemTime(Date.UTC(2026, 11, 3, 5, 30));
        });
        afterEach(() => {
            jest.useRealTimers();
        });

        it('is offered as a suggestion', () => {
            const component = renderer.create(
                <TemplateInput
                    enabled={true}
                    placeholderText='Enter template'
                    input='{SEQ} - {'
                    onChange={jest.fn()}
                    fieldNames={[]}
                    testId='tpl'
                />,
            );
            simulateInput(component, '{SEQ} - {RUN');

            const suggestion = findNodeByTestId(component.toJSON(), 'tpl-suggestion-RUN_DATE');
            expect(suggestion).not.toBeNull();
            expect(JSON.stringify(suggestion)).toContain('Run start date (YYYY-MM-DD)');
        });

        it('offers an overriding attribute instead of the built-in variable', () => {
            const component = renderer.create(
                <TemplateInput
                    enabled={true}
                    placeholderText='Enter template'
                    input='{SEQ} - {'
                    onChange={jest.fn()}
                    fieldNames={['Run_Date']}
                    testId='tpl'
                />,
            );
            simulateInput(component, '{SEQ} - {RUN');

            const tree = component.toJSON();
            expect(findNodeByTestId(tree, 'tpl-suggestion-Run_Date')).not.toBeNull();
            expect(findNodeByTestId(tree, 'tpl-suggestion-RUN_DATE')).toBeNull();
        });

        it('offers {OWNER} rather than an attribute named Owner, without a warning', () => {
            const component = renderer.create(
                <TemplateInput
                    enabled={true}
                    placeholderText='Enter template'
                    input='{OWNER} {'
                    onChange={jest.fn()}
                    fieldNames={['Owner']}
                    testId='tpl'
                />,
            );
            simulateInput(component, '{OWNER} {OW');

            const tree = component.toJSON();
            expect(findNodeByTestId(tree, 'tpl-suggestion-OWNER')).not.toBeNull();
            expect(findNodeByTestId(tree, 'tpl-suggestion-Owner')).toBeNull();
            expect(findNodeByTestId(tree, 'tpl-shadowed-token-hint')).toBeNull();
        });

        it("previews today's date in the given timezone without warnings", () => {
            const component = renderer.create(
                <TemplateInput
                    enabled={true}
                    placeholderText='Enter template'
                    input='{SEQ} - {RUN_DATE}'
                    onChange={jest.fn()}
                    fieldNames={['Zone']}
                    prefix='INC'
                    previewTimezone='America/Los_Angeles'
                    testId='tpl'
                />,
            );

            const tree = component.toJSON();
            expect(previewText(tree)).toContain('INC-N - 2026-12-02');
            expect(findNodeByTestId(tree, 'tpl-warning')).toBeNull();
        });

        it('warns when an attribute with the same name replaces the built-in variable', () => {
            const component = renderer.create(
                <TemplateInput
                    enabled={true}
                    placeholderText='Enter template'
                    input='{SEQ} - {RUN_DATE}'
                    onChange={jest.fn()}
                    fieldNames={['Run_Date']}
                    prefix='INC'
                    testId='tpl'
                />,
            );

            const tree = component.toJSON();
            const hint = findNodeByTestId(tree, 'tpl-shadowed-token-hint');
            expect(hint).not.toBeNull();
            expect(JSON.stringify(hint)).toContain('{RUN_DATE} uses the attribute with the same name');
            expect(previewText(tree)).toContain('INC-N - [RUN_DATE]');
            expect(findNodeByTestId(tree, 'tpl-unknown-fields-hint')).toBeNull();
        });

        it('does not warn about a shadowing attribute the template does not use', () => {
            const component = renderer.create(
                <TemplateInput
                    enabled={true}
                    placeholderText='Enter template'
                    input='{SEQ} - Incident'
                    onChange={jest.fn()}
                    fieldNames={['Run_Date']}
                    prefix='INC'
                    testId='tpl'
                />,
            );

            expect(findNodeByTestId(component.toJSON(), 'tpl-shadowed-token-hint')).toBeNull();
        });
    });

    it('navigates suggestions with ArrowDown/ArrowUp and selects with Enter', () => {
        const onChange = jest.fn();

        const component = renderer.create(
            <TemplateInput
                enabled={true}
                placeholderText='Enter template'
                input='Hello {'
                onChange={onChange}
                fieldNames={[]}
                testId='tpl'
            />,
        );

        // Open suggestions
        simulateInput(component, 'Hello {');

        // Verify initial selected index renders SEQ as highlighted (index 0)
        let tree = component.toJSON();
        const inputNode = findNodeByTestId(tree, 'tpl-input');

        // ArrowDown moves to index 1 (OWNER)
        act(() => {
            inputNode.props.onKeyDown({key: 'ArrowDown', preventDefault: jest.fn()});
        });

        // ArrowDown again wraps around (3 options: SEQ, OWNER, CREATOR) — moves to index 2
        act(() => {
            const updated = findNodeByTestId(component.toJSON(), 'tpl-input');
            updated.props.onKeyDown({key: 'ArrowDown', preventDefault: jest.fn()});
        });

        // ArrowUp moves back to index 1
        act(() => {
            const updated = findNodeByTestId(component.toJSON(), 'tpl-input');
            updated.props.onKeyDown({key: 'ArrowUp', preventDefault: jest.fn()});
        });

        // Enter selects the currently highlighted option (index 1 = OWNER)
        act(() => {
            const updated = findNodeByTestId(component.toJSON(), 'tpl-input');
            updated.props.onKeyDown({key: 'Enter', preventDefault: jest.fn()});
        });

        expect(onChange).toHaveBeenLastCalledWith('Hello {OWNER}');

        // Suggestions should be closed after selection
        tree = component.toJSON();
        expect(findNodeByTestId(tree, 'tpl-suggestions').props.hidden).toBe(true);
    });

    it('closes suggestions with Escape without inserting a token', () => {
        const onChange = jest.fn();

        const component = renderer.create(
            <TemplateInput
                enabled={true}
                placeholderText='Enter template'
                input='Hello {'
                onChange={onChange}
                fieldNames={[]}
                testId='tpl'
            />,
        );

        simulateInput(component, 'Hello {');

        // Clear the mock after the input event so we can assert Escape does not trigger onChange
        onChange.mockClear();

        let tree = component.toJSON();
        expect(findNodeByTestId(tree, 'tpl-suggestions').props.hidden).toBe(false);

        act(() => {
            const inputNode = findNodeByTestId(tree, 'tpl-input');
            inputNode.props.onKeyDown({key: 'Escape', preventDefault: jest.fn()});
        });

        tree = component.toJSON();
        expect(findNodeByTestId(tree, 'tpl-suggestions').props.hidden).toBe(true);
        expect(onChange).not.toHaveBeenCalled();
    });

    it('opens suggestions at cursor position when openInsertToggle changes', () => {
        const onChange = jest.fn();

        const component = renderer.create(
            <TemplateInput
                enabled={true}
                placeholderText='Enter template'
                input='Incident '
                onChange={onChange}
                fieldNames={[]}
                testId='tpl'
                openInsertToggle={0}
            />,
        );

        // Suggestions not open initially
        let tree = component.toJSON();
        expect(findNodeByTestId(tree, 'tpl-suggestions').props.hidden).toBe(true);

        // Change openInsertToggle to simulate button click
        act(() => {
            component.update(
                <TemplateInput
                    enabled={true}
                    placeholderText='Enter template'
                    input='Incident '
                    onChange={onChange}
                    fieldNames={[]}
                    testId='tpl'
                    openInsertToggle={1}
                />,
            );
        });

        tree = component.toJSON();
        expect(findNodeByTestId(tree, 'tpl-suggestions').props.hidden).toBe(false);
    });

    describe('unclosed known-token brace detection', () => {
        it('shows unclosed-warning when a known field name is missing its closing brace', () => {
            const component = renderer.create(
                <TemplateInput
                    enabled={true}
                    placeholderText='Enter template'
                    input='{MyField'
                    onChange={jest.fn()}
                    fieldNames={['MyField']}
                    testId='tpl'
                />,
            );

            const tree = component.toJSON();
            expect(findNodeByTestId(tree, 'tpl-unclosed-warning')).not.toBeNull();
            expect(findNodeByTestId(tree, 'tpl-seq-warning')).toBeNull();
            expect(findNodeByTestId(tree, 'tpl-unknown-fields-hint')).toBeNull();
        });

        it('shows unclosed-warning when a system token is missing its closing brace', () => {
            const component = renderer.create(
                <TemplateInput
                    enabled={true}
                    placeholderText='Enter template'
                    input='Incident {SEQ'
                    onChange={jest.fn()}
                    fieldNames={[]}
                    testId='tpl'
                />,
            );

            expect(findNodeByTestId(component.toJSON(), 'tpl-unclosed-warning')).not.toBeNull();
        });

        it('does not show unclosed-warning for an unrelated literal {', () => {
            // { followed by text that is NOT a known token — intentional literal brace
            const component = renderer.create(
                <TemplateInput
                    enabled={true}
                    placeholderText='Enter template'
                    input='Price {v2'
                    onChange={jest.fn()}
                    fieldNames={[]}
                    testId='tpl'
                />,
            );

            expect(findNodeByTestId(component.toJSON(), 'tpl-unclosed-warning')).toBeNull();
        });

        it('does not show unclosed-warning when the token is properly closed', () => {
            const component = renderer.create(
                <TemplateInput
                    enabled={true}
                    placeholderText='Enter template'
                    input='{MyField} incident'
                    onChange={jest.fn()}
                    fieldNames={['MyField']}
                    testId='tpl'
                />,
            );

            expect(findNodeByTestId(component.toJSON(), 'tpl-unclosed-warning')).toBeNull();
        });
    });

    it('closes suggestions when focus leaves the container', () => {
        jest.useFakeTimers();
        const onChange = jest.fn();

        const component = renderer.create(
            <TemplateInput
                enabled={true}
                placeholderText='Enter template'
                input='Hello {'
                onChange={onChange}
                fieldNames={[]}
                testId='tpl'
            />,
        );

        // Open suggestions
        simulateInput(component, 'Hello {');

        let tree = component.toJSON();
        expect(findNodeByTestId(tree, 'tpl-suggestions')).not.toBeNull();

        // Trigger onBlur on the container
        act(() => {
            const containerNode = findNodeByTestId(tree, 'selector-wrapper');
            const inputContainer = Array.isArray(containerNode.children) ? containerNode.children[0] : null;
            if (inputContainer && inputContainer.props && inputContainer.props.onBlur) {
                inputContainer.props.onBlur();
            }
            jest.runAllTimers();
        });

        tree = component.toJSON();
        expect(findNodeByTestId(tree, 'tpl-suggestions').props.hidden).toBe(true);

        jest.useRealTimers();
    });
});
