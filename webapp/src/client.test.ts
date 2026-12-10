// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import {moveToNextPhase} from 'src/client';

describe('moveToNextPhase', () => {
    const fetchMock = jest.fn();
    const realFetch = global.fetch;

    afterAll(() => {
        global.fetch = realFetch;
    });

    beforeEach(() => {
        fetchMock.mockReset();
        fetchMock.mockResolvedValue({ok: true, headers: {get: () => 'application/json'}, json: async () => ({})});
        global.fetch = fetchMock;
    });

    it('sends the phase the person saw as current with the move', async () => {
        await moveToNextPhase('run-1', false, 'p1');

        expect(fetchMock).toHaveBeenCalledTimes(1);
        const [url, options] = fetchMock.mock.calls[0];
        expect(url).toMatch(/\/plugins\/playbooks\/api\/v0\/runs\/run-1\/phases\/move$/);
        expect(options.method).toBe('POST');
        expect(JSON.parse(options.body)).toEqual({close_current: false, expected_current_phase_id: 'p1'});
    });

    it('returns the conflict when the phase is no longer current', async () => {
        fetchMock.mockResolvedValue({ok: false, status: 409, headers: {get: () => 'application/json'}, json: async () => ({error: 'changed'}), text: async () => '{"error": "changed"}'});

        const result = await moveToNextPhase('run-1', true, 'p1');

        expect((result as {error: {status_code: number}}).error.status_code).toBe(409);
    });
});
