// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package main

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/mattermost/mattermost-plugin-playbooks/client"
)

func gqlChecklistItem(id, title string) map[string]any {
	return map[string]any{
		"id":               id,
		"title":            title,
		"description":      "",
		"state":            "",
		"stateModified":    0,
		"assigneeID":       "",
		"assigneeModified": 0,
		"command":          "",
		"commandLastRun":   0,
		"dueDate":          0,
		"conditionID":      "",
	}
}

func TestChecklistItemAIPrompt(t *testing.T) {
	e := Setup(t)
	e.CreateBasic()
	ctx := context.Background()

	const prompt = "Summarize run {SEQ} for {OWNER}"
	playbookCount := 0
	createPlaybook := func(t *testing.T) (string, []client.ChecklistItem) {
		t.Helper()
		playbookCount++
		playbookID, err := e.PlaybooksClient.Playbooks.Create(ctx, client.PlaybookCreateOptions{
			Title:           "AI prompts",
			TeamID:          e.BasicTeam.Id,
			Public:          true,
			RunNumberPrefix: fmt.Sprintf("INC%d", playbookCount),
			Checklists: []client.Checklist{{
				Title: "Checklist",
				Items: []client.ChecklistItem{
					{Title: "Summarize", AIPrompt: prompt},
					{Title: "Plain"},
				},
			}},
		})
		require.NoError(t, err)

		playbook, err := e.PlaybooksClient.Playbooks.Get(ctx, playbookID)
		require.NoError(t, err)
		items := playbook.Checklists[0].Items
		require.Equal(t, prompt, items[0].AIPrompt)
		require.NotEmpty(t, items[0].ID)
		return playbookID, items
	}
	createRun := func(t *testing.T) *client.PlaybookRun {
		t.Helper()
		playbookID, _ := createPlaybook(t)
		run, err := e.PlaybooksClient.PlaybookRuns.Create(ctx, client.PlaybookRunCreateOptions{
			Name:        "INC run",
			OwnerUserID: e.RegularUser.Id,
			TeamID:      e.BasicTeam.Id,
			PlaybookID:  playbookID,
		})
		require.NoError(t, err)
		require.Equal(t, prompt, run.Checklists[0].Items[0].AIPrompt)
		return run
	}

	t.Run("an editor save over GraphQL keeps the prompts", func(t *testing.T) {
		playbookID, items := createPlaybook(t)
		err := gqlTestPlaybookUpdate(e, t, playbookID, map[string]any{
			"checklists": []map[string]any{{
				"title": "Checklist",
				"items": []map[string]any{
					gqlChecklistItem(items[0].ID, "Summarize the run"),
					gqlChecklistItem(items[1].ID, "Plain"),
					gqlChecklistItem("", "New task"),
				},
			}},
		})
		require.NoError(t, err)

		saved, err := e.PlaybooksClient.Playbooks.Get(ctx, playbookID)
		require.NoError(t, err)
		savedItems := saved.Checklists[0].Items
		require.Len(t, savedItems, 3)
		require.Equal(t, "Summarize the run", savedItems[0].Title)
		require.Equal(t, prompt, savedItems[0].AIPrompt)
		require.Empty(t, savedItems[1].AIPrompt)
		require.NotEmpty(t, savedItems[2].ID, "a new task gets an ID so a prompt can be set on it")
	})

	t.Run("an editor save over PATCH keeps the prompts", func(t *testing.T) {
		playbookID, items := createPlaybook(t)
		updates := []client.PlaybookChecklistItemUpdate{
			{ID: &items[0].ID, Title: "Summarize the incident"},
			{ID: &items[1].ID, Title: items[1].Title},
			{Title: "Another task"},
		}

		_, err := e.PlaybooksClient.Playbooks.UpdatePartial(ctx, playbookID, client.PlaybookUpdateOptions{
			Checklists: &[]client.PlaybookChecklistUpdate{{Title: "Checklist", Items: updates}},
		})
		require.NoError(t, err)

		saved, err := e.PlaybooksClient.Playbooks.Get(ctx, playbookID)
		require.NoError(t, err)
		savedItems := saved.Checklists[0].Items
		require.Len(t, savedItems, 3)
		require.Equal(t, "Summarize the incident", savedItems[0].Title)
		require.Equal(t, prompt, savedItems[0].AIPrompt)
		require.Empty(t, savedItems[1].AIPrompt)
		require.NotEmpty(t, savedItems[2].ID, "a new task gets an ID so a prompt can be set on it")
	})

	t.Run("sets a prompt on a playbook task by ID", func(t *testing.T) {
		playbookID, items := createPlaybook(t)
		err := e.PlaybooksClient.Playbooks.SetChecklistItemAIPrompt(ctx, playbookID, items[1].ID, "Draft a status update for {OWNER}")
		require.NoError(t, err)

		saved, err := e.PlaybooksClient.Playbooks.Get(ctx, playbookID)
		require.NoError(t, err)
		require.Equal(t, "Draft a status update for {OWNER}", saved.Checklists[0].Items[1].AIPrompt)
		require.Equal(t, prompt, saved.Checklists[0].Items[0].AIPrompt)
	})

	t.Run("rejects an unknown task, a prompt that is too long, and a user who can't edit", func(t *testing.T) {
		playbookID, items := createPlaybook(t)
		err := e.PlaybooksClient.Playbooks.SetChecklistItemAIPrompt(ctx, playbookID, "unknownitemid", "Hello")
		requireErrorWithStatusCode(t, err, http.StatusNotFound)

		err = e.PlaybooksClient.Playbooks.SetChecklistItemAIPrompt(ctx, playbookID, items[0].ID, strings.Repeat("a", 4001))
		requireErrorWithStatusCode(t, err, http.StatusBadRequest)

		err = e.PlaybooksClientNotInTeam.Playbooks.SetChecklistItemAIPrompt(ctx, playbookID, items[0].ID, "Hello")
		requireErrorWithStatusCode(t, err, http.StatusForbidden)

		saved, err := e.PlaybooksClient.Playbooks.Get(ctx, playbookID)
		require.NoError(t, err)
		require.Equal(t, prompt, saved.Checklists[0].Items[0].AIPrompt)
	})

	t.Run("fills in the run's variables", func(t *testing.T) {
		run := createRun(t)
		resolved, err := e.PlaybooksClient.PlaybookRuns.GetItemAIPrompt(ctx, run.ID, 0, 0)
		require.NoError(t, err)
		require.Regexp(t, `^Summarize run INC\d+-\d+ for \S`, resolved)
		require.NotContains(t, resolved, "{")
	})

	t.Run("sets a prompt on a run task and leaves unknown variables as written", func(t *testing.T) {
		run := createRun(t)
		err := e.PlaybooksClient.PlaybookRuns.SetItemAIPrompt(ctx, run.ID, 0, 1, "Check {Unknown} for run {SEQ}")
		require.NoError(t, err)

		resolved, err := e.PlaybooksClient.PlaybookRuns.GetItemAIPrompt(ctx, run.ID, 0, 1)
		require.NoError(t, err)
		require.Regexp(t, `^Check \{Unknown\} for run INC\d+-\d+$`, resolved)
	})

	t.Run("a task without a prompt has nothing to resolve", func(t *testing.T) {
		run := createRun(t)
		err := e.PlaybooksClient.PlaybookRuns.SetItemAIPrompt(ctx, run.ID, 0, 0, "")
		require.NoError(t, err)

		_, err = e.PlaybooksClient.PlaybookRuns.GetItemAIPrompt(ctx, run.ID, 0, 0)
		requireErrorWithStatusCode(t, err, http.StatusNotFound)
	})

	t.Run("a finished run's prompt can be read but not changed", func(t *testing.T) {
		run := createRun(t)
		require.NoError(t, e.PlaybooksClient.PlaybookRuns.Finish(ctx, run.ID))

		resolved, err := e.PlaybooksClient.PlaybookRuns.GetItemAIPrompt(ctx, run.ID, 0, 0)
		require.NoError(t, err)
		require.Contains(t, resolved, "Summarize run INC")

		err = e.PlaybooksClient.PlaybookRuns.SetItemAIPrompt(ctx, run.ID, 0, 0, "Hello")
		requireErrorWithStatusCode(t, err, http.StatusBadRequest)
	})

	t.Run("a user outside the team can't read or set a run prompt", func(t *testing.T) {
		run := createRun(t)
		_, err := e.PlaybooksClientNotInTeam.PlaybookRuns.GetItemAIPrompt(ctx, run.ID, 0, 0)
		requireErrorWithStatusCode(t, err, http.StatusForbidden)

		err = e.PlaybooksClientNotInTeam.PlaybookRuns.SetItemAIPrompt(ctx, run.ID, 0, 0, "Hello")
		requireErrorWithStatusCode(t, err, http.StatusForbidden)
	})
}
