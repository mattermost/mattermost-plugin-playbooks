// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import {
    RunUpdateFields,
    doFetchWithoutResponse,
    doPost,
    getApiUrl,
    moveToNextPhase,
    updatePlaybook,
    updatePlaybookRun,
} from './client';

describe('REST fetch options (MM-69322)', () => {
    const originalFetch = global.fetch;
    let fetchMock: jest.Mock;

    beforeEach(() => {
        fetchMock = jest.fn().mockResolvedValue({
            ok: true,
            headers: {get: () => 'application/json'},
            json: async () => ({}),
        });
        global.fetch = fetchMock;
    });

    afterEach(() => {
        global.fetch = originalFetch;
    });

    const contentTypeValues = () => {
        const headers = fetchMock.mock.calls[0][1].headers as Record<string, string>;
        return Object.entries(headers)
            .filter(([name]) => name.toLowerCase() === 'content-type')
            .map(([, value]) => value);
    };

    it('sends a single Content-Type header on POST', async () => {
        await doPost('/plugins/playbooks/api/v0/runs/run_id/participants', JSON.stringify({user_ids: ['u1']}));

        expect(contentTypeValues()).toEqual(['application/json']);
    });

    it('sends a single Content-Type header on PATCH', async () => {
        await doFetchWithoutResponse('/plugins/playbooks/api/v0/runs/run_id', {
            method: 'PATCH',
            body: JSON.stringify({name: 'n'}),
        });

        expect(contentTypeValues()).toEqual(['application/json']);
    });
});

describe('updatePlaybookRun', () => {
    const originalFetch = global.fetch;
    let fetchMock: jest.Mock;

    beforeEach(() => {
        fetchMock = jest.fn().mockResolvedValue({
            ok: true,
            headers: {get: () => 'application/json'},
            json: async () => ({id: 'run-1'}),
        });
        global.fetch = fetchMock;
    });

    afterEach(() => {
        global.fetch = originalFetch;
    });

    it('sends the PlaybookRunUpdateOptions keys, omits undefined, and passes null through', async () => {
        const allFields: Required<RunUpdateFields> = {
            name: 'Incident',
            summary: null,
            channelID: 'channel-1',
            createChannelMemberOnNewParticipant: true,
            removeChannelMemberOnRemovedParticipant: false,
            statusUpdateBroadcastChannelsEnabled: null,
            statusUpdateBroadcastWebhooksEnabled: true,
            broadcastChannelIDs: ['chan-a'],
            webhookOnStatusUpdateURLs: null,
        };

        await updatePlaybookRun('run-1', allFields);

        expect(fetchMock).toHaveBeenCalledTimes(1);
        const [url, options] = fetchMock.mock.calls[0];
        expect(url).toBe(`${getApiUrl()}/runs/run-1`);
        expect(options.method).toBe('PATCH');
        expect(JSON.parse(options.body)).toEqual({
            name: 'Incident',
            summary: null,
            channel_id: 'channel-1',
            create_channel_member_on_new_participant: true,
            remove_channel_member_on_removed_participant: false,
            status_update_broadcast_channels_enabled: null,
            status_update_broadcast_webhooks_enabled: true,
            broadcast_channel_ids: ['chan-a'],
            webhook_on_status_update_urls: null,
        });

        fetchMock.mockClear();
        await updatePlaybookRun('run-1', {name: 'Only name'});

        expect(fetchMock).toHaveBeenCalledTimes(1);
        expect(JSON.parse(fetchMock.mock.calls[0][1].body)).toEqual({name: 'Only name'});
    });
});

describe('updatePlaybook', () => {
    const originalFetch = global.fetch;
    let fetchMock: jest.Mock;

    beforeEach(() => {
        fetchMock = jest.fn().mockResolvedValue({
            ok: true,
            headers: {get: () => 'application/json'},
            json: async () => ({id: 'playbook-1'}),
        });
        global.fetch = fetchMock;
    });

    afterEach(() => {
        global.fetch = originalFetch;
    });

    it('sends checklist item ids so the server keeps them', async () => {
        await updatePlaybook('playbook-1', {
            checklists: [{title: 'Stage', items: [{id: 'item-1', title: 'kept'}, {title: 'new'}]}],
        });

        const body = JSON.parse(fetchMock.mock.calls[0][1].body);
        expect(body.checklists[0].items.map((item: {id: string}) => item.id)).toEqual(['item-1', '']);
    });
});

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
