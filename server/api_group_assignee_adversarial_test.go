// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mattermost/mattermost/server/public/model"

	"github.com/mattermost/mattermost-plugin-playbooks/client"
	"github.com/mattermost/mattermost-plugin-playbooks/server/app"
)

// TestGroupAssignee_Adversarial tries to break the group-assignee feature with edge cases.
func TestGroupAssignee_Adversarial(t *testing.T) {
	e := Setup(t)
	e.CreateBasic()

	ctx := context.Background()

	newReferenceableGroup := func(t *testing.T, name string, memberIDs []string) *model.Group {
		t.Helper()
		group, _, err := e.ServerAdminClient.CreateGroup(ctx, &model.Group{
			Name:           &name,
			DisplayName:    name,
			Source:         model.GroupSourceCustom,
			AllowReference: true,
		})
		require.NoError(t, err)
		if len(memberIDs) > 0 {
			_, _, err = e.ServerAdminClient.UpsertGroupMembers(ctx, group.Id, &model.GroupModifyMembers{UserIds: memberIDs})
			require.NoError(t, err)
		}
		return group
	}

	newRunWithOneItem := func(t *testing.T) *client.PlaybookRun {
		t.Helper()
		run, err := e.PlaybooksClient.PlaybookRuns.Create(ctx, client.PlaybookRunCreateOptions{
			Name:        "adversarial run",
			OwnerUserID: e.RegularUser.Id,
			TeamID:      e.BasicTeam.Id,
			PlaybookID:  e.BasicPlaybook.ID,
		})
		require.NoError(t, err)
		require.NoError(t, e.PlaybooksClient.PlaybookRuns.CreateChecklist(ctx, run.ID, client.Checklist{
			Title: "Tasks",
			Items: []client.ChecklistItem{{Title: "Task"}},
		}))
		run, err = e.PlaybooksClient.PlaybookRuns.Get(ctx, run.ID)
		require.NoError(t, err)
		return run
	}

	rawPut := func(t *testing.T, runID, suffix string, body map[string]interface{}) *http.Response {
		t.Helper()
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		url := e.ServerClient.URL + "/plugins/" + manifest.Id + "/api/v0/runs/" + runID + "/checklists/0/item/0/" + suffix
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, url, bytes.NewReader(raw))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(model.HeaderAuth, e.ServerClient.AuthType+" "+e.ServerClient.AuthToken)
		resp, err := e.ServerClient.HTTPClient.Do(req)
		require.NoError(t, err)
		t.Cleanup(func() { resp.Body.Close() })
		return resp
	}

	t.Run("assigning an empty group saves the assignment but adds no participants", func(t *testing.T) {
		group := newReferenceableGroup(t, "empty-group-"+model.NewId(), nil)
		run := newRunWithOneItem(t)
		require.Len(t, run.ParticipantIDs, 1) // just the owner

		err := e.PlaybooksClient.PlaybookRuns.SetItemGroupAssignee(ctx, run.ID, 0, 0, group.Id)
		require.NoError(t, err, "assigning an empty referenceable group should not error")

		run, err = e.PlaybooksClient.PlaybookRuns.Get(ctx, run.ID)
		require.NoError(t, err)
		assert.Equal(t, app.AssigneeTypeGroup, run.Checklists[0].Items[0].AssigneeType)
		assert.Equal(t, group.Id, run.Checklists[0].Items[0].AssigneeGroupID)
		assert.Len(t, run.ParticipantIDs, 1, "an empty group adds no new participants")
	})

	t.Run("assigning a non-existent group id is rejected with 400, not 500", func(t *testing.T) {
		run := newRunWithOneItem(t)
		resp := rawPut(t, run.ID, "assignee", map[string]interface{}{"assignee_group_id": model.NewId()})
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "an unknown group is a bad request, not a server error")

		run, err := e.PlaybooksClient.PlaybookRuns.Get(ctx, run.ID)
		require.NoError(t, err)
		assert.Empty(t, run.Checklists[0].Items[0].AssigneeGroupID, "failed assignment must not persist")
		assert.Empty(t, run.Checklists[0].Items[0].AssigneeType)
	})

	t.Run("assignee_id and assignee_group_id together are rejected (400)", func(t *testing.T) {
		run := newRunWithOneItem(t)
		resp := rawPut(t, run.ID, "assignee", map[string]interface{}{
			"assignee_id":       e.RegularUser2.Id,
			"assignee_group_id": model.NewId(),
		})
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	})

	t.Run("locking a group-assigned task returns 400, not 500", func(t *testing.T) {
		group := newReferenceableGroup(t, "lockgroup-"+model.NewId(), []string{e.RegularUser2.Id})
		run := newRunWithOneItem(t)
		require.NoError(t, e.PlaybooksClient.PlaybookRuns.SetItemGroupAssignee(ctx, run.ID, 0, 0, group.Id))

		resp := rawPut(t, run.ID, "assignee_only_complete", map[string]interface{}{"assignee_only_complete": true})
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "the lock is unsupported for groups and should be a clean 400")

		run, err := e.PlaybooksClient.PlaybookRuns.Get(ctx, run.ID)
		require.NoError(t, err)
		assert.False(t, run.Checklists[0].Items[0].AssigneeOnlyComplete, "the inert lock must not be stored")
	})

	t.Run("reassigning a group to empty clears the group id", func(t *testing.T) {
		group := newReferenceableGroup(t, "cleargroup-"+model.NewId(), []string{e.RegularUser2.Id})
		run := newRunWithOneItem(t)
		require.NoError(t, e.PlaybooksClient.PlaybookRuns.SetItemGroupAssignee(ctx, run.ID, 0, 0, group.Id))

		require.NoError(t, e.PlaybooksClient.PlaybookRuns.SetItemAssignee(ctx, run.ID, 0, 0, ""))

		run, err := e.PlaybooksClient.PlaybookRuns.Get(ctx, run.ID)
		require.NoError(t, err)
		assert.Empty(t, run.Checklists[0].Items[0].AssigneeGroupID)
		assert.Empty(t, run.Checklists[0].Items[0].AssigneeType)
		assert.Empty(t, run.Checklists[0].Items[0].AssigneeID)
	})

	t.Run("adding a checklist item with an unknown group assignee is rejected", func(t *testing.T) {
		run := newRunWithOneItem(t)
		// Bulk add path: assignee_type=group with a group id that doesn't resolve.
		err := e.PlaybooksClient.PlaybookRuns.CreateChecklist(ctx, run.ID, client.Checklist{
			Title: "Bulk",
			Items: []client.ChecklistItem{{
				Title:           "bulk group item",
				AssigneeType:    app.AssigneeTypeGroup,
				AssigneeGroupID: model.NewId(),
			}},
		})
		require.Error(t, err, "a bulk write with an unknown group must be rejected")
	})
}
