// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package tools

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestToolRunPlaybook(t *testing.T) {
	const (
		playbookID = "abcdefghijklmnopqrstuvwxyz"
		teamID     = "bcdefghijklmnopqrstuvwxyza"
		channelID  = "cdefghijklmnopqrstuvwxyzab"
		runID      = "defghijklmnopqrstuvwxyzabc"
		ownerID    = "efghijklmnopqrstuvwxyzabcd"
	)

	newClient := func() *fakeAPIClient {
		return &fakeAPIClient{
			currentUserID: ownerID,
			listPlaybooks: listPlaybooksResponse{Items: []playbookSummary{{ID: playbookID, Title: "Incident", TeamID: teamID}}},
			run:           playbookRunDetail{ID: runID, Name: "Checkout errors", PlaybookID: playbookID, TeamID: teamID},
		}
	}

	t.Run("starts a run in the playbook's team with the user as owner", func(t *testing.T) {
		client := newClient()

		out, err := toolRunPlaybook(context.Background(), client, RunPlaybookArgs{
			PlaybookID: playbookID,
			Name:       "  Checkout errors  ",
			Summary:    "500s at checkout",
		})
		require.NoError(t, err)

		assert.Equal(t, "playbooks/"+playbookID, client.getEndpoint)
		assert.Equal(t, "runs", client.postEndpoint)
		assert.Equal(t, map[string]any{
			"name":          "Checkout errors",
			"owner_user_id": ownerID,
			"team_id":       teamID,
			"playbook_id":   playbookID,
			"summary":       "500s at checkout",
		}, client.postBody)
		assert.Contains(t, out, "https://mattermost.example.com/playbooks/runs/"+runID)
	})

	t.Run("passes an existing channel through", func(t *testing.T) {
		client := newClient()

		_, err := toolRunPlaybook(context.Background(), client, RunPlaybookArgs{PlaybookID: playbookID, Name: "Run", ChannelID: channelID})
		require.NoError(t, err)

		assert.Equal(t, channelID, client.postBody.(map[string]any)["channel_id"])
	})

	t.Run("uses the linked channel of an existing-channel playbook", func(t *testing.T) {
		client := newClient()
		client.listPlaybooks.Items[0].ChannelMode = linkExistingChannelMode
		client.listPlaybooks.Items[0].ChannelID = channelID

		_, err := toolRunPlaybook(context.Background(), client, RunPlaybookArgs{PlaybookID: playbookID, Name: "Run"})
		require.NoError(t, err)

		assert.Equal(t, channelID, client.postBody.(map[string]any)["channel_id"])
	})

	t.Run("asks for a channel when an existing-channel playbook has none linked", func(t *testing.T) {
		client := newClient()
		client.listPlaybooks.Items[0].ChannelMode = linkExistingChannelMode

		_, err := toolRunPlaybook(context.Background(), client, RunPlaybookArgs{PlaybookID: playbookID, Name: "Run"})

		assert.ErrorContains(t, err, "ask the user which channel")
		assert.Empty(t, client.postEndpoint)
	})

	t.Run("rejects invalid IDs before calling the server", func(t *testing.T) {
		for _, args := range []RunPlaybookArgs{
			{PlaybookID: "bad"},
			{PlaybookID: playbookID, ChannelID: "bad"},
		} {
			client := newClient()
			_, err := toolRunPlaybook(context.Background(), client, args)
			assert.Error(t, err)
			assert.Empty(t, client.postEndpoint)
		}
	})

	t.Run("reports a server error", func(t *testing.T) {
		client := newClient()
		client.postErr = errors.New("forbidden")

		_, err := toolRunPlaybook(context.Background(), client, RunPlaybookArgs{PlaybookID: playbookID, Name: "Run"})
		assert.ErrorContains(t, err, "failed to start run")
	})
}
