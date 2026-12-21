// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React from 'react';
import {IntlProvider} from 'react-intl';
import {
    act,
    fireEvent,
    render,
    screen,
} from '@testing-library/react';

import {fetchChecklistItemAIPrompt} from 'src/client';

import AIAction from './ai_action';

const mockAskAgent = jest.fn();
let mockAgent: {id: string} | null = {id: 'bot1'};
jest.mock('src/hooks/ask_agent', () => ({
    useAskAgent: () => ({agent: mockAgent, askAgent: mockAskAgent}),
}));

jest.mock('src/hooks', () => ({
    useRun: (id: string) => [id ? {id, name: 'Suspicious logins', team_id: 'team1'} : null],
}));

jest.mock('src/hooks/redux', () => ({
    useAppSelector: (selector: (state: unknown) => unknown) => selector({}),
}));

jest.mock('mattermost-redux/selectors/entities/teams', () => ({
    getTeam: () => ({name: 'acme'}),
}));

jest.mock('src/client', () => ({
    fetchChecklistItemAIPrompt: jest.fn(),
    getSiteUrl: () => 'http://mm.test',
}));

const mockAddToast = jest.fn();
jest.mock('src/components/backstage/toast_banner', () => ({
    useToaster: () => ({add: mockAddToast}),
}));

jest.mock('src/components/dropdown', () => ({
    __esModule: true,
    default: ({target, children, isOpen}: {target: React.ReactNode; children: React.ReactNode; isOpen: boolean}) => (
        <div>
            {target}
            {isOpen ? children : null}
        </div>
    ),
}));

jest.mock('src/components/widgets/text_with_tooltip_when_ellipsis', () => ({
    __esModule: true,
    default: ({text}: {text: string}) => <span>{text}</span>,
}));

const renderAction = (props: Partial<React.ComponentProps<typeof AIAction>> = {}) => {
    const onChangePrompt = jest.fn();
    render(
        <IntlProvider locale='en'>
            <AIAction
                prompt='Summarize run {SEQ}'
                playbookRunId='run1'
                checklistNum={0}
                itemNum={2}
                isEditing={false}
                disabled={false}
                fieldNames={['Severity']}
                onChangePrompt={onChangePrompt}
                {...props}
            />
        </IntlProvider>,
    );
    return onChangePrompt;
};

describe('AIAction', () => {
    beforeEach(() => {
        jest.clearAllMocks();
        mockAgent = {id: 'bot1'};
    });

    it('asks the agent with the run values filled in', async () => {
        jest.mocked(fetchChecklistItemAIPrompt).mockResolvedValue('Summarize run INC-00001');
        renderAction();

        await act(async () => {
            fireEvent.click(screen.getByTestId('ai-action-ask'));
        });

        expect(fetchChecklistItemAIPrompt).toHaveBeenCalledWith('run1', 0, 2);
        expect(mockAskAgent).toHaveBeenCalledWith(
            expect.stringMatching(/^Summarize run INC-00001\n\nThis is for the run "Suspicious logins" \(http:\/\/mm\.test\/playbooks\/runs\/run1, run ID run1\)\.$/),
            'acme',
        );
    });

    it("tells the user when the request can't be prepared", async () => {
        jest.mocked(fetchChecklistItemAIPrompt).mockRejectedValue(new Error('nope'));
        renderAction();

        await act(async () => {
            fireEvent.click(screen.getByTestId('ai-action-ask'));
        });

        expect(mockAskAgent).not.toHaveBeenCalled();
        expect(mockAddToast).toHaveBeenCalled();
    });

    it('offers Ask AI only in a run with an agent, outside editing', () => {
        mockAgent = null;
        renderAction();
        expect(screen.queryByTestId('ai-action-ask')).toBeNull();
    });

    it('hides Ask AI in the playbook editor', () => {
        renderAction({playbookRunId: undefined});
        expect(screen.queryByTestId('ai-action-ask')).toBeNull();
        expect(screen.getByText('Summarize run {SEQ}')).toBeTruthy();
    });

    it('edits the prompt and inserts a variable', () => {
        const onChangePrompt = renderAction({prompt: '', isEditing: true});

        fireEvent.click(screen.getByTestId('ai-action-button'));
        const textArea = screen.getByRole('textbox') as HTMLTextAreaElement;
        fireEvent.change(textArea, {target: {value: 'Check  now'}});
        textArea.setSelectionRange(6, 6);
        fireEvent.click(screen.getByRole('button', {name: '{Severity}'}));

        expect(textArea.value).toBe('Check {Severity} now');
        expect(textArea.selectionStart).toBe(16);

        fireEvent.click(screen.getByTestId('ai-action-save'));
        expect(onChangePrompt).toHaveBeenCalledWith('Check {Severity} now');
    });

    it("doesn't insert a variable past the length limit", () => {
        renderAction({prompt: '', isEditing: true});

        fireEvent.click(screen.getByTestId('ai-action-button'));
        const textArea = screen.getByRole('textbox') as HTMLTextAreaElement;
        const full = '😀'.repeat(3995);
        fireEvent.change(textArea, {target: {value: full}});
        textArea.setSelectionRange(full.length, full.length);

        expect(screen.getByRole('button', {name: '{Severity}'})).toHaveProperty('disabled', true);
        fireEvent.click(screen.getByRole('button', {name: '{SEQ}'}));
        expect(textArea.value.endsWith('{SEQ}')).toBe(true);
        expect([...textArea.value]).toHaveLength(4000);
    });

    it('limits the prompt by characters, not UTF-16 units', () => {
        renderAction({prompt: '', isEditing: true});

        fireEvent.click(screen.getByTestId('ai-action-button'));
        const textArea = screen.getByRole('textbox') as HTMLTextAreaElement;
        expect(textArea.hasAttribute('maxlength')).toBe(false);

        fireEvent.change(textArea, {target: {value: '😀'.repeat(4001)}});
        expect([...textArea.value]).toHaveLength(4000);
        expect(screen.getByTestId('ai-action-counter').textContent).toBe('4000 / 4000');
    });

    it('disables Ask AI while the request is prepared', async () => {
        let resolve: (prompt: string) => void = () => null;
        jest.mocked(fetchChecklistItemAIPrompt).mockReturnValue(new Promise((r) => {
            resolve = r;
        }));
        renderAction();

        const ask = screen.getByTestId('ai-action-ask');
        expect(ask.tagName).toBe('BUTTON');
        fireEvent.click(ask);
        expect(ask).toHaveProperty('disabled', true);

        await act(async () => {
            resolve('Summarize run INC-00001');
        });
        expect(ask).toHaveProperty('disabled', false);
    });

    it("doesn't open the editor when disabled", () => {
        renderAction({disabled: true});
        fireEvent.click(screen.getByText('Summarize run {SEQ}'));
        expect(screen.queryByTestId('ai-action-form')).toBeNull();
    });
});
