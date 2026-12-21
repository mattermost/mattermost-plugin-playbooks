// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mattermost/mattermost-plugin-agents/public/mcphelper"
	"github.com/mattermost/mattermost-plugin-playbooks/server/app"
	"github.com/mattermost/mattermost-plugin-playbooks/server/playbooktemplates"
)

type ListPlaybookTemplatesArgs struct{}

type CreatePlaybookFromTemplateArgs struct {
	TeamID     string `json:"team_id" jsonschema:"Team ID to create the playbook in"`
	TemplateID string `json:"template_id" jsonschema:"Template ID from list_playbook_templates"`
	Title      string `json:"title,omitempty" jsonschema:"Optional playbook title. Empty uses the template's title"`
	Public     *bool  `json:"public,omitempty" jsonschema:"Optional; whether everyone on the team can view the playbook. Defaults to true"`
}

func (p *PlaybooksToolProvider) addMCPHelperTemplateTools(server *mcphelper.Server) {
	addMCPHelperTool(server, p.clientFactory, "list_playbook_templates",
		"List the built-in playbook templates that Playbooks offers when creating a playbook, with each template's stages and tasks. "+
			"These are not existing playbooks; use list_playbooks for those. "+
			"Call this before creating a playbook, suggest the template that fits what the user describes, and use create_playbook_from_template once they agree. Example: {}",
		toolListPlaybookTemplates)
	addMCPHelperTool(server, p.clientFactory, "create_playbook_from_template",
		"Create a playbook in a team from a built-in template, the same way the Playbooks UI does. Call list_playbook_templates first to get the template_id. "+
			"The current user becomes a playbook admin. Returns the created playbook and its URL. "+
			"To tailor it afterwards, use get_playbook, then rename_playbook_section, add_playbook_section, remove_playbook_section, add_playbook_task, edit_playbook_task and remove_playbook_task. "+
			"Example: {\"team_id\": \"abc123...\", \"template_id\": \"incident_resolution\", \"title\": \"Payments incident response\"}",
		toolCreatePlaybookFromTemplate)
}

func toolListPlaybookTemplates(_ context.Context, _ APIClient, _ ListPlaybookTemplatesArgs) (string, error) {
	templates, err := playbooktemplates.List()
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	sb.WriteString("Built-in playbook templates:\n")
	for _, t := range templates {
		fmt.Fprintf(&sb, "\n- %s (template_id: %s): %s\n", t.Title, t.ID, strings.TrimSpace(t.Description))
		checklists, _ := t.Playbook["checklists"].([]any)
		for _, c := range checklists {
			checklist, _ := c.(map[string]any)
			title, _ := checklist["title"].(string)
			items, _ := checklist["items"].([]any)
			tasks := make([]string, 0, len(items))
			for _, i := range items {
				item, _ := i.(map[string]any)
				if task, _ := item["title"].(string); task != "" {
					tasks = append(tasks, task)
				}
			}
			fmt.Fprintf(&sb, "  - Stage %q: %s\n", title, strings.Join(tasks, "; "))
		}
	}
	return strings.TrimRight(sb.String(), "\n"), nil
}

func toolCreatePlaybookFromTemplate(ctx context.Context, client APIClient, args CreatePlaybookFromTemplateArgs) (string, error) {
	if err := validateID(args.TeamID, "team_id"); err != nil {
		return "", err
	}
	templates, err := playbooktemplates.List()
	if err != nil {
		return "", err
	}
	var template *playbooktemplates.Template
	ids := make([]string, 0, len(templates))
	for i := range templates {
		ids = append(ids, templates[i].ID)
		if templates[i].ID == args.TemplateID {
			template = &templates[i]
		}
	}
	if template == nil {
		return "", fmt.Errorf("unknown template_id %q; available: %s", args.TemplateID, strings.Join(ids, ", "))
	}

	currentUserID, err := client.GetCurrentUserID(ctx)
	if err != nil {
		return "", fmt.Errorf("failed to get current user ID: %w", err)
	}

	title := strings.TrimSpace(args.Title)
	if title == "" {
		title = template.Title
	}
	body := template.Playbook
	body["title"] = title
	body["team_id"] = args.TeamID
	body["public"] = boolValue(args.Public, true)
	body["members"] = []map[string]any{{"user_id": currentUserID, "roles": []string{app.PlaybookRoleMember, app.PlaybookRoleAdmin}}}
	// Matches the webapp, which sets a daily reminder on playbooks created from templates.
	body["reminder_timer_default_seconds"] = defaultReminderTimerSeconds

	var created struct {
		ID string `json:"id"`
	}
	if err := client.Post(ctx, "playbooks", body, &created); err != nil {
		return "", fmt.Errorf("failed to create playbook: %w", err)
	}
	if created.ID == "" {
		return "", fmt.Errorf("failed to create playbook: response missing id")
	}
	var playbook map[string]any
	if err := client.Get(ctx, fmt.Sprintf("playbooks/%s", created.ID), nil, &playbook); err != nil {
		return "", fmt.Errorf("created playbook %s, but failed to fetch details: %w", created.ID, err)
	}

	data, err := json.MarshalIndent(createPlaybookResult{PlaybookURL: client.GetPlaybookURL(created.ID), Playbook: playbook}, "", "  ")
	if err != nil {
		return "", err
	}
	return string(data), nil
}
