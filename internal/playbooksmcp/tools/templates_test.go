// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package tools

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mattermost/mattermost-plugin-playbooks/server/app"
)

func TestToolListPlaybookTemplates(t *testing.T) {
	out, err := toolListPlaybookTemplates(context.Background(), &fakeAPIClient{}, ListPlaybookTemplatesArgs{})
	require.NoError(t, err)
	assert.Contains(t, out, "- Incident Resolution (template_id: incident_resolution): Resolving incidents requires speed and accuracy.")
	assert.Contains(t, out, `  - Stage "Setup for triage": Add on-call engineer to channel; Start bridge call;`)
	assert.Contains(t, out, "(template_id: bug_bash)")
}

func TestToolCreatePlaybookFromTemplate(t *testing.T) {
	const teamID = "abcdefghijklmnopqrstuvwxyz"

	t.Run("posts the template like the webapp", func(t *testing.T) {
		client := &fakeAPIClient{playbook: map[string]any{"id": "abcdefghijklmnopqrstuvwxyz"}}
		out, err := toolCreatePlaybookFromTemplate(context.Background(), client, CreatePlaybookFromTemplateArgs{TeamID: teamID, TemplateID: "incident_resolution", Title: "  Payments incidents  "})
		require.NoError(t, err)

		assert.Equal(t, "playbooks", client.postEndpoint)
		body := client.postBody.(map[string]any)
		assert.Equal(t, "Payments incidents", body["title"])
		assert.Equal(t, teamID, body["team_id"])
		assert.Equal(t, true, body["public"])
		assert.Equal(t, defaultReminderTimerSeconds, body["reminder_timer_default_seconds"])
		assert.Equal(t, "Incident: <name>", body["channel_name_template"])
		assert.Equal(t, true, body["signal_any_keywords_enabled"])
		assert.Equal(t, []map[string]any{{"user_id": "abcdefghijklmnopqrstuvwxy0", "roles": []string{app.PlaybookRoleMember, app.PlaybookRoleAdmin}}}, body["members"])

		checklists := body["checklists"].([]any)
		require.Len(t, checklists, 4)
		first := checklists[0].(map[string]any)
		assert.Equal(t, "Setup for triage", first["title"])
		assert.Equal(t, map[string]any{"title": "Start bridge call", "command": "/zoom start"}, first["items"].([]any)[1])

		assert.Contains(t, out, "https://mattermost.example.com/playbooks/playbooks/abcdefghijklmnopqrstuvwxyz")
	})

	t.Run("defaults the title and honors private", func(t *testing.T) {
		client := &fakeAPIClient{}
		private := false
		_, err := toolCreatePlaybookFromTemplate(context.Background(), client, CreatePlaybookFromTemplateArgs{TeamID: teamID, TemplateID: "bug_bash", Public: &private})
		require.NoError(t, err)
		body := client.postBody.(map[string]any)
		assert.Equal(t, "Bug Bash", body["title"])
		assert.Equal(t, false, body["public"])
	})

	t.Run("unknown template lists the IDs and creates nothing", func(t *testing.T) {
		client := &fakeAPIClient{}
		_, err := toolCreatePlaybookFromTemplate(context.Background(), client, CreatePlaybookFromTemplateArgs{TeamID: teamID, TemplateID: "nope"})
		require.ErrorContains(t, err, `unknown template_id "nope"; available: blank, product_release, incident_resolution`)
		assert.Empty(t, client.postEndpoint)
	})

	t.Run("invalid team creates nothing", func(t *testing.T) {
		client := &fakeAPIClient{}
		_, err := toolCreatePlaybookFromTemplate(context.Background(), client, CreatePlaybookFromTemplateArgs{TeamID: "bad", TemplateID: "blank"})
		require.Error(t, err)
		assert.Empty(t, client.postEndpoint)
	})
}
