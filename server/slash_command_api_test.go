// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/mattermost/mattermost-plugin-playbooks/client"
)

func TestSlashCommandVariables(t *testing.T) {
	e := Setup(t)
	e.CreateBasic()

	ctx := context.Background()
	playbookID, err := e.PlaybooksClient.Playbooks.Create(ctx, client.PlaybookCreateOptions{
		Title:           "Slash command variables",
		TeamID:          e.BasicTeam.Id,
		Public:          true,
		RunNumberPrefix: "INC",
		Checklists: []client.Checklist{{
			Title: "Checklist",
			Items: []client.ChecklistItem{{
				Title:   "Echo",
				Command: "/echo {SEQ} $env",
			}},
		}},
	})
	require.NoError(t, err)

	run, err := e.PlaybooksClient.PlaybookRuns.Create(ctx, client.PlaybookRunCreateOptions{
		Name:        "INC run",
		OwnerUserID: e.RegularUser.Id,
		TeamID:      e.BasicTeam.Id,
		PlaybookID:  playbookID,
	})
	require.NoError(t, err)
	require.Equal(t, "/echo {SEQ} $env", run.Checklists[0].Items[0].Command)

	summary := "$env=prod"
	_, err = e.PlaybooksClient.PlaybookRuns.Update(ctx, run.ID, client.PlaybookRunUpdateOptions{Summary: &summary})
	require.NoError(t, err)

	t.Run("substitutes seq and summary variables", func(t *testing.T) {
		result, err := e.PlaybooksClient.PlaybookRuns.RunItemCommandWithResult(ctx, run.ID, 0, 0)
		require.NoError(t, err)
		require.Equal(t, "/echo INC-00001 prod", result.Command)

		run, err = e.PlaybooksClient.PlaybookRuns.Get(ctx, run.ID)
		require.NoError(t, err)
		require.NotZero(t, run.Checklists[0].Items[0].CommandLastRun)
		require.Equal(t, "ran the slash command: `/echo INC-00001 prod`", slashCommandTimeline(run).Summary)
	})

	t.Run("a value with a space is rejected and nothing is recorded", func(t *testing.T) {
		spaced := "$env=hello world"
		_, err := e.PlaybooksClient.PlaybookRuns.Update(ctx, run.ID, client.PlaybookRunUpdateOptions{Summary: &spaced})
		require.NoError(t, err)

		before, err := e.PlaybooksClient.PlaybookRuns.Get(ctx, run.ID)
		require.NoError(t, err)

		_, err = e.PlaybooksClient.PlaybookRuns.RunItemCommandWithResult(ctx, run.ID, 0, 0)
		requireErrorWithStatusCode(t, err, http.StatusBadRequest)
		require.ErrorContains(t, err, "not allowed")
		require.NotContains(t, err.Error(), "hello world")

		after, err := e.PlaybooksClient.PlaybookRuns.Get(ctx, run.ID)
		require.NoError(t, err)
		require.Equal(t, before.Checklists[0].Items[0].CommandLastRun, after.Checklists[0].Items[0].CommandLastRun)
		require.Equal(t, len(slashCommandEvents(before)), len(slashCommandEvents(after)))
	})

	t.Run("an undefined variable is a bad request", func(t *testing.T) {
		err := e.PlaybooksClient.PlaybookRuns.SetItemCommand(ctx, run.ID, 0, 0, "/echo $missing")
		require.NoError(t, err)

		_, err = e.PlaybooksClient.PlaybookRuns.RunItemCommandWithResult(ctx, run.ID, 0, 0)
		requireErrorWithStatusCode(t, err, http.StatusBadRequest)
		require.ErrorContains(t, err, "undefined or empty variable")
	})

	t.Run("a command with no variables is returned unchanged", func(t *testing.T) {
		const stored = "/echo hello"
		err := e.PlaybooksClient.PlaybookRuns.SetItemCommand(ctx, run.ID, 0, 0, stored)
		require.NoError(t, err)

		result, err := e.PlaybooksClient.PlaybookRuns.RunItemCommandWithResult(ctx, run.ID, 0, 0)
		require.NoError(t, err)
		require.Equal(t, stored, result.Command)
	})

	t.Run("a licensed text value with a space is rejected", func(t *testing.T) {
		fieldPlaybookID, err := e.PlaybooksClient.Playbooks.Create(ctx, client.PlaybookCreateOptions{
			Title:  "Field value playbook",
			TeamID: e.BasicTeam.Id,
			Public: true,
		})
		require.NoError(t, err)
		_, err = e.PlaybooksClient.Playbooks.CreatePropertyField(ctx, fieldPlaybookID, client.PropertyFieldRequest{
			Name: "Zone",
			Type: "text",
		})
		require.NoError(t, err)

		fieldRun, err := e.PlaybooksClient.PlaybookRuns.Create(ctx, client.PlaybookRunCreateOptions{
			Name:        "field run",
			OwnerUserID: e.RegularUser.Id,
			TeamID:      e.BasicTeam.Id,
			PlaybookID:  fieldPlaybookID,
		})
		require.NoError(t, err)
		err = e.PlaybooksClient.PlaybookRuns.CreateChecklist(ctx, fieldRun.ID, client.Checklist{
			Title: "Checklist",
			Items: []client.ChecklistItem{{Title: "Echo"}},
		})
		require.NoError(t, err)
		err = e.PlaybooksClient.PlaybookRuns.SetItemCommand(ctx, fieldRun.ID, 0, 0, "/echo {Zone}")
		require.NoError(t, err)

		fields, err := e.PlaybooksClient.PlaybookRuns.GetPropertyFields(ctx, fieldRun.ID)
		require.NoError(t, err)
		var zoneID string
		for _, field := range fields {
			if field.Name == "Zone" {
				zoneID = field.ID
			}
		}
		require.NotEmpty(t, zoneID)
		_, err = e.PlaybooksClient.PlaybookRuns.SetPropertyValue(ctx, fieldRun.ID, zoneID, client.PropertyValueRequest{
			Value: []byte(`"hello world"`),
		})
		require.NoError(t, err)

		_, err = e.PlaybooksClient.PlaybookRuns.RunItemCommandWithResult(ctx, fieldRun.ID, 0, 0)
		requireErrorWithStatusCode(t, err, http.StatusBadRequest)
		require.ErrorContains(t, err, "not allowed")
		require.NotContains(t, err.Error(), "hello world")

		got, err := e.PlaybooksClient.PlaybookRuns.Get(ctx, fieldRun.ID)
		require.NoError(t, err)
		require.Zero(t, got.Checklists[0].Items[0].CommandLastRun)
		require.Empty(t, slashCommandEvents(got))
	})

	t.Run("save time rejects a variable in the command name", func(t *testing.T) {
		_, err := e.PlaybooksClient.Playbooks.Create(ctx, client.PlaybookCreateOptions{
			Title:  "Bad trigger playbook",
			TeamID: e.BasicTeam.Id,
			Public: true,
			Checklists: []client.Checklist{{
				Title: "Checklist",
				Items: []client.ChecklistItem{{Title: "Echo", Command: "/{SEQ} hi"}},
			}},
		})
		requireErrorWithStatusCode(t, err, http.StatusBadRequest)

		err = e.PlaybooksClient.PlaybookRuns.SetItemCommand(ctx, run.ID, 0, 0, "/{SEQ} hi")
		requireErrorWithStatusCode(t, err, http.StatusBadRequest)
	})

	t.Run("an already stored trigger variable survives an unrelated edit", func(t *testing.T) {
		legacyID, err := e.PlaybooksClient.Playbooks.Create(ctx, client.PlaybookCreateOptions{
			Title:  "Legacy trigger playbook",
			TeamID: e.BasicTeam.Id,
			Public: true,
			Checklists: []client.Checklist{{
				Title: "Checklist",
				Items: []client.ChecklistItem{{Title: "Echo", Command: "/echo hi"}},
			}},
		})
		require.NoError(t, err)

		sqlSettings := e.Srv.Config().SqlSettings
		db, err := sql.Open(*sqlSettings.DriverName, *sqlSettings.DataSource)
		require.NoError(t, err)
		t.Cleanup(func() { _ = db.Close() })

		pb, err := e.PlaybooksClient.Playbooks.Get(ctx, legacyID)
		require.NoError(t, err)
		pb.Checklists[0].Items[0].Command = "/{SEQ} hi"
		raw, err := json.Marshal(pb.Checklists)
		require.NoError(t, err)
		_, err = db.Exec(`UPDATE IR_Playbook SET ChecklistsJSON = $1 WHERE ID = $2`, string(raw), legacyID)
		require.NoError(t, err)

		pb, err = e.PlaybooksClient.Playbooks.Get(ctx, legacyID)
		require.NoError(t, err)
		require.Equal(t, "/{SEQ} hi", pb.Checklists[0].Items[0].Command)
		pb.Title = "Legacy trigger renamed"
		require.NoError(t, e.PlaybooksClient.Playbooks.Update(ctx, *pb))

		require.NoError(t, gqlTestPlaybookUpdate(e, t, legacyID, map[string]any{
			"title": "Legacy trigger graphql",
		}))
		require.NoError(t, gqlTestPlaybookUpdate(e, t, legacyID, map[string]any{
			"description": "kept",
			"checklists":  checklistUpdate("Checklist", "/{SEQ} hi"),
		}))

		pb, err = e.PlaybooksClient.Playbooks.Get(ctx, legacyID)
		require.NoError(t, err)
		require.Equal(t, "/{SEQ} hi", pb.Checklists[0].Items[0].Command)
		pb.Checklists[0].Items[0].Command = "/{SEQ} other"
		err = e.PlaybooksClient.Playbooks.Update(ctx, *pb)
		requireErrorWithStatusCode(t, err, http.StatusBadRequest)
	})

	t.Run("renaming a field rewrites playbook commands and leaves the run", func(t *testing.T) {
		renameID, err := e.PlaybooksClient.Playbooks.Create(ctx, client.PlaybookCreateOptions{
			Title:  "Rename field playbook",
			TeamID: e.BasicTeam.Id,
			Public: true,
			Checklists: []client.Checklist{{
				Title: "Checklist",
				Items: []client.ChecklistItem{{Title: "Echo", Command: "/echo {Zone}"}},
			}},
		})
		require.NoError(t, err)
		field, err := e.PlaybooksClient.Playbooks.CreatePropertyField(ctx, renameID, client.PropertyFieldRequest{
			Name: "Zone",
			Type: "text",
		})
		require.NoError(t, err)

		renameRun, err := e.PlaybooksClient.PlaybookRuns.Create(ctx, client.PlaybookRunCreateOptions{
			Name:        "rename run",
			OwnerUserID: e.RegularUser.Id,
			TeamID:      e.BasicTeam.Id,
			PlaybookID:  renameID,
		})
		require.NoError(t, err)
		require.Equal(t, "/echo {Zone}", renameRun.Checklists[0].Items[0].Command)

		_, err = e.PlaybooksClient.Playbooks.UpdatePropertyField(ctx, renameID, field.ID, client.PropertyFieldRequest{
			Name: "Severity",
			Type: "text",
		})
		require.NoError(t, err)

		pb, err := e.PlaybooksClient.Playbooks.Get(ctx, renameID)
		require.NoError(t, err)
		require.Equal(t, "/echo {Severity}", pb.Checklists[0].Items[0].Command)

		renameRun, err = e.PlaybooksClient.PlaybookRuns.Get(ctx, renameRun.ID)
		require.NoError(t, err)
		require.Equal(t, "/echo {Zone}", renameRun.Checklists[0].Items[0].Command)
	})
}

func slashCommandEvents(run *client.PlaybookRun) []client.TimelineEvent {
	var events []client.TimelineEvent
	for _, event := range run.TimelineEvents {
		if event.EventType == client.RanSlashCommand {
			events = append(events, event)
		}
	}
	return events
}

func slashCommandTimeline(run *client.PlaybookRun) client.TimelineEvent {
	events := slashCommandEvents(run)
	if len(events) == 0 {
		return client.TimelineEvent{}
	}
	return events[len(events)-1]
}

func checklistUpdate(title, command string) []map[string]any {
	return []map[string]any{{
		"title": title,
		"items": []map[string]any{{
			"title":                   "Echo",
			"description":             "",
			"assigneeID":              "",
			"assigneeModified":        0,
			"state":                   "",
			"stateModified":           0,
			"command":                 command,
			"commandLastRun":          0,
			"dueDate":                 0,
			"conditionID":             "",
			"assigneeType":            "",
			"assigneePropertyFieldID": "",
		}},
	}}
}
