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
	"github.com/mattermost/mattermost-plugin-playbooks/server/safemapstructure"
)

func TestActionCreation(t *testing.T) {
	e := Setup(t)
	e.CreateBasic()

	createNewChannel := func(t *testing.T, name string) *model.Channel {
		t.Helper()

		pubChannel, _, err := e.ServerAdminClient.CreateChannel(context.Background(), &model.Channel{
			DisplayName: name,
			Name:        name,
			Type:        model.ChannelTypeOpen,
			TeamId:      e.BasicTeam.Id,
		})
		assert.NoError(t, err)

		_, _, err = e.ServerAdminClient.AddChannelMember(context.Background(), pubChannel.Id, e.RegularUser.Id)
		assert.NoError(t, err)

		return pubChannel
	}

	t.Run("create valid action", func(t *testing.T) {
		// Create a brand new channel
		channel := createNewChannel(t, "create-valid-action")

		// Create a valid action
		actionID, err := e.PlaybooksClient.Actions.Create(context.Background(), channel.Id, client.ChannelActionCreateOptions{
			ChannelID:   channel.Id,
			Enabled:     true,
			ActionType:  client.ActionTypeWelcomeMessage,
			TriggerType: client.TriggerTypeNewMemberJoins,
			Payload: client.WelcomeMessagePayload{
				Message: "Hello!",
			},
		})

		// Verify that the API succeeds
		assert.NoError(t, err)
		assert.NotEmpty(t, actionID)
	})

	t.Run("create valid partial action", func(t *testing.T) {
		// Create a brand new channel
		channel := createNewChannel(t, "create-valid-partial-action")

		// Create an action with only keywords, but no playbook ID
		actionID, err := e.PlaybooksClient.Actions.Create(context.Background(), channel.Id, client.ChannelActionCreateOptions{
			ChannelID:   channel.Id,
			Enabled:     true,
			ActionType:  client.ActionTypePromptRunPlaybook,
			TriggerType: client.TriggerTypeKeywordsPosted,
			Payload: client.PromptRunPlaybookFromKeywordsPayload{
				Keywords:   []string{"one"},
				PlaybookID: e.BasicPlaybook.ID,
			},
		})

		// Verify that the API succeeds
		assert.NoError(t, err)
		assert.NotEmpty(t, actionID)
	})

	t.Run("create playbook action no permissions to playbook", func(t *testing.T) {
		// Create a brand new channel
		channel := createNewChannel(t, "create-playbook-action-no-permissions")

		_, err := e.PlaybooksClient.Actions.Create(context.Background(), channel.Id, client.ChannelActionCreateOptions{
			ChannelID:   channel.Id,
			Enabled:     true,
			ActionType:  client.ActionTypePromptRunPlaybook,
			TriggerType: client.TriggerTypeKeywordsPosted,
			Payload: client.PromptRunPlaybookFromKeywordsPayload{
				Keywords:   []string{"one"},
				PlaybookID: e.PrivatePlaybookNoMembers.ID,
			},
		})

		requireErrorWithStatusCode(t, err, http.StatusForbidden)
	})

	t.Run("create invalid action - duplicate action and trigger types", func(t *testing.T) {
		// Create a brand new channel
		channel := createNewChannel(t, "create-invalid-action-duplicate")

		// Define an action
		action := client.ChannelActionCreateOptions{
			ChannelID:   channel.Id,
			Enabled:     true,
			ActionType:  client.ActionTypeCategorizeChannel,
			TriggerType: client.TriggerTypeNewMemberJoins,
			Payload: client.CategorizeChannelPayload{
				CategoryName: "category",
			},
		}

		// Create a valid action
		actionID, err := e.PlaybooksClient.Actions.Create(context.Background(), channel.Id, action)

		// Verify that the API succeeds
		assert.NoError(t, err)
		assert.NotEmpty(t, actionID)

		// Turn the action off, which keeps it in the channel
		actions, err := e.PlaybooksClient.Actions.List(context.Background(), channel.Id, client.ChannelActionListOptions{})
		require.NoError(t, err)
		require.Len(t, actions, 1)
		actions[0].Enabled = false
		require.NoError(t, e.PlaybooksClient.Actions.Update(context.Background(), actions[0]))

		// Try to create the same action again
		body, err := json.Marshal(action)
		require.NoError(t, err)
		url := e.ServerClient.URL + "/plugins/" + manifest.Id + "/api/v0/actions/channels/" + channel.Id
		req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, url, bytes.NewReader(body))
		require.NoError(t, err)
		req.Header.Set(model.HeaderAuth, e.ServerClient.AuthType+" "+e.ServerClient.AuthToken)
		resp, err := e.ServerClient.HTTPClient.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		// Verify that the API fails with a 409 that points at the existing action
		require.Equal(t, http.StatusConflict, resp.StatusCode)
		var result struct {
			Error            string `json:"error"`
			ExistingActionID string `json:"existing_action_id"`
		}
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&result))
		assert.Equal(t, `an action with action type "categorize_channel" and trigger type "new_member_joins" already exists in this channel`, result.Error)
		assert.Equal(t, actionID, result.ExistingActionID)

		// Verify that no second action was created
		actions, err = e.PlaybooksClient.Actions.List(context.Background(), channel.Id, client.ChannelActionListOptions{})
		require.NoError(t, err)
		require.Len(t, actions, 1)
		assert.Equal(t, actionID, actions[0].ID)
	})

	t.Run("create invalid action - wrong action type", func(t *testing.T) {
		// Create a brand new channel
		channel := createNewChannel(t, "create-invalid-action-wrong-action")

		// Create an action with a wrong action type
		_, err := e.PlaybooksClient.Actions.Create(context.Background(), channel.Id, client.ChannelActionCreateOptions{
			ChannelID:   channel.Id,
			Enabled:     true,
			ActionType:  "wrong action type",
			TriggerType: client.TriggerTypeNewMemberJoins,
			Payload: client.WelcomeMessagePayload{
				Message: "Hello!",
			},
		})

		// Verify that the API fails with a 400 error
		requireErrorWithStatusCode(t, err, http.StatusBadRequest)
	})

	t.Run("create invalid action - wrong trigger type", func(t *testing.T) {
		// Create a brand new channel
		channel := createNewChannel(t, "create-invalid-action-wrong-trigger")

		// Create an action with a wrong trigger type
		_, err := e.PlaybooksClient.Actions.Create(context.Background(), channel.Id, client.ChannelActionCreateOptions{
			ChannelID:   channel.Id,
			Enabled:     true,
			ActionType:  client.ActionTypeWelcomeMessage,
			TriggerType: "wrong trigger type",
			Payload: client.WelcomeMessagePayload{
				Message: "Hello!",
			},
		})

		// Verify that the API fails with a 400 error
		requireErrorWithStatusCode(t, err, http.StatusBadRequest)
	})

	t.Run("create action forbidden - not channel admin", func(t *testing.T) {
		// Create a brand new channel
		channel := createNewChannel(t, "create-action-forbidden")

		defaultRolePermissions := e.Permissions.SaveDefaultRolePermissions(t)
		defer func() {
			e.Permissions.RestoreDefaultRolePermissions(t, defaultRolePermissions)
		}()

		// Tweak the permissions so that the user is no longer channel admin
		e.Permissions.RemovePermissionFromRole(t, model.PermissionManagePublicChannelProperties.Id, model.ChannelUserRoleId)

		// Attempt to create the action without those permissions
		_, err := e.PlaybooksClient.Actions.Create(context.Background(), channel.Id, client.ChannelActionCreateOptions{
			ChannelID:   channel.Id,
			Enabled:     true,
			ActionType:  client.ActionTypeWelcomeMessage,
			TriggerType: client.TriggerTypeNewMemberJoins,
			Payload: client.WelcomeMessagePayload{
				Message: "Hello!",
			},
		})

		// Verify that the API fails with a 403 error
		requireErrorWithStatusCode(t, err, http.StatusForbidden)
	})

	t.Run("create action allowed - not channel admin, but system admin", func(t *testing.T) {
		// Create a brand new channel
		channel := createNewChannel(t, "create-action-allowed")

		defaultRolePermissions := e.Permissions.SaveDefaultRolePermissions(t)
		defer func() {
			e.Permissions.RestoreDefaultRolePermissions(t, defaultRolePermissions)
		}()

		// Tweak the permissions so that the user is no longer channel admin
		e.Permissions.RemovePermissionFromRole(t, model.PermissionManagePublicChannelProperties.Id, model.ChannelUserRoleId)

		// Attempt to create the action as a sysadmin without being a channel admin
		actionID, err := e.PlaybooksAdminClient.Actions.Create(context.Background(), channel.Id, client.ChannelActionCreateOptions{
			ChannelID:   channel.Id,
			Enabled:     true,
			ActionType:  client.ActionTypePromptRunPlaybook,
			TriggerType: client.TriggerTypeKeywordsPosted,
			Payload: client.PromptRunPlaybookFromKeywordsPayload{
				Keywords:   []string{"one", "two"},
				PlaybookID: e.BasicPlaybook.ID,
			},
		})

		// Verify that the API succeeds
		assert.NoError(t, err)
		assert.NotEmpty(t, actionID)
	})
}

func TestActionList(t *testing.T) {
	e := Setup(t)
	e.CreateBasic()

	// Create three valid actions

	welcomeActionID, err := e.PlaybooksClient.Actions.Create(context.Background(), e.BasicPublicChannel.Id, client.ChannelActionCreateOptions{
		ChannelID:   e.BasicPublicChannel.Id,
		Enabled:     true,
		ActionType:  client.ActionTypeWelcomeMessage,
		TriggerType: client.TriggerTypeNewMemberJoins,
		Payload: client.WelcomeMessagePayload{
			Message: "msg",
		},
	})
	assert.NoError(t, err)

	categorizeActionID, err := e.PlaybooksClient.Actions.Create(context.Background(), e.BasicPublicChannel.Id, client.ChannelActionCreateOptions{
		ChannelID:   e.BasicPublicChannel.Id,
		Enabled:     true,
		ActionType:  client.ActionTypeCategorizeChannel,
		TriggerType: client.TriggerTypeNewMemberJoins,
		Payload: client.CategorizeChannelPayload{
			CategoryName: "category",
		},
	})
	assert.NoError(t, err)

	playbookID := e.BasicPlaybook.ID
	promptActionID, err := e.PlaybooksClient.Actions.Create(context.Background(), e.BasicPublicChannel.Id, client.ChannelActionCreateOptions{
		ChannelID:   e.BasicPublicChannel.Id,
		Enabled:     true,
		ActionType:  client.ActionTypePromptRunPlaybook,
		TriggerType: client.TriggerTypeKeywordsPosted,
		Payload: client.PromptRunPlaybookFromKeywordsPayload{
			Keywords:   []string{"one", "two"},
			PlaybookID: playbookID,
		},
	})
	assert.NoError(t, err)

	t.Run("view list allowed", func(t *testing.T) {
		// List the actions with the default options
		actions, err := e.PlaybooksClient.Actions.List(context.Background(), e.BasicPublicChannel.Id, client.ChannelActionListOptions{})

		// Verify that the API succeeds and that it returns the correct number of actions
		assert.NoError(t, err)
		assert.Len(t, actions, 3)

		// Verify that the returned actions contain the correct payloads
		for _, action := range actions {
			switch action.ID {
			case welcomeActionID:
				var payload client.WelcomeMessagePayload
				err = safemapstructure.Decode(action.Payload, &payload)
				assert.NoError(t, err)
				assert.Equal(t, "msg", payload.Message)

			case categorizeActionID:
				var payload client.CategorizeChannelPayload
				err = safemapstructure.Decode(action.Payload, &payload)
				assert.NoError(t, err)
				assert.Equal(t, "category", payload.CategoryName)

			case promptActionID:
				var payload client.PromptRunPlaybookFromKeywordsPayload
				err = safemapstructure.Decode(action.Payload, &payload)
				assert.NoError(t, err)
				assert.EqualValues(t, []string{"one", "two"}, payload.Keywords)
				assert.Equal(t, playbookID, payload.PlaybookID)

			}
		}
	})

	t.Run("view list forbidden", func(t *testing.T) {
		defaultRolePermissions := e.Permissions.SaveDefaultRolePermissions(t)
		defer func() {
			e.Permissions.RestoreDefaultRolePermissions(t, defaultRolePermissions)
		}()

		// Tweak the permissions so that the user is no longer channel admin
		e.Permissions.RemovePermissionFromRole(t, model.PermissionReadChannel.Id, model.ChannelUserRoleId)

		// Attempt to list the actions
		_, err := e.PlaybooksClient.Actions.List(context.Background(), e.BasicPublicChannel.Id, client.ChannelActionListOptions{})

		// Verify that the API fails with a 403 error
		requireErrorWithStatusCode(t, err, http.StatusForbidden)
	})
}

func TestActionUpdate(t *testing.T) {
	e := Setup(t)
	e.CreateBasic()

	// Create a valid action
	action := client.GenericChannelAction{
		GenericChannelActionWithoutPayload: client.GenericChannelActionWithoutPayload{
			ChannelID:   e.BasicPublicChannel.Id,
			Enabled:     true,
			ActionType:  client.ActionTypeWelcomeMessage,
			TriggerType: client.TriggerTypeNewMemberJoins,
		},
		Payload: client.WelcomeMessagePayload{
			Message: "msg",
		},
	}

	id, err := e.PlaybooksClient.Actions.Create(context.Background(), e.BasicPublicChannel.Id, client.ChannelActionCreateOptions{
		ChannelID:   e.BasicPublicChannel.Id,
		Enabled:     action.Enabled,
		ActionType:  action.ActionType,
		TriggerType: action.TriggerType,
		Payload:     action.Payload,
	})
	assert.NoError(t, err)
	assert.NotEmpty(t, id)

	action.ID = id

	t.Run("valid update", func(t *testing.T) {
		// Make a valid modification
		action.Enabled = false

		// Make the Update request
		err := e.PlaybooksClient.Actions.Update(context.Background(), action)

		// Verify that the API succeeds
		assert.NoError(t, err)
	})

	t.Run("valid update - remove keywords from action", func(t *testing.T) {
		payload := client.PromptRunPlaybookFromKeywordsPayload{
			Keywords:   []string{"one"},
			PlaybookID: e.BasicPlaybook.ID,
		}

		newAction := client.GenericChannelAction{
			GenericChannelActionWithoutPayload: client.GenericChannelActionWithoutPayload{
				ChannelID:   e.BasicPublicChannel.Id,
				Enabled:     true,
				ActionType:  client.ActionTypePromptRunPlaybook,
				TriggerType: client.TriggerTypeKeywordsPosted,
			},
			Payload: payload,
		}

		// Create an action with keywords and playbook ID
		actionID, err := e.PlaybooksClient.Actions.Create(context.Background(), e.BasicPublicChannel.Id, client.ChannelActionCreateOptions{
			ChannelID:   newAction.ChannelID,
			Enabled:     newAction.Enabled,
			ActionType:  newAction.ActionType,
			TriggerType: newAction.TriggerType,
			Payload:     newAction.Payload,
		})
		newAction.ID = actionID

		// Verify that the API succeeds
		assert.NoError(t, err)
		assert.NotEmpty(t, actionID)

		// Retrieve the newly created action and decode its payload
		actions, err := e.PlaybooksClient.Actions.List(context.Background(), e.BasicPublicChannel.Id, client.ChannelActionListOptions{
			TriggerType: client.TriggerTypeKeywordsPosted,
			ActionType:  client.ActionTypePromptRunPlaybook,
		})
		assert.NoError(t, err)
		assert.Len(t, actions, 1)
		fetchedAction := actions[0]
		var fetchedPayload client.PromptRunPlaybookFromKeywordsPayload
		err = safemapstructure.Decode(fetchedAction.Payload, &fetchedPayload)
		assert.NoError(t, err)

		// Verify that the payload of the created action has one keyword
		assert.Len(t, fetchedPayload.Keywords, 1)

		// Remove the keywords from the payload in the action
		payload.Keywords = []string{}
		newAction.Payload = payload

		// Make the Update request with the new action
		err = e.PlaybooksClient.Actions.Update(context.Background(), newAction)

		// Verify that the API succeeds
		assert.NoError(t, err)

		// Retrieve the updated action and decode its payload
		updatedActions, err := e.PlaybooksClient.Actions.List(context.Background(), e.BasicPublicChannel.Id, client.ChannelActionListOptions{
			TriggerType: client.TriggerTypeKeywordsPosted,
			ActionType:  client.ActionTypePromptRunPlaybook,
		})
		assert.NoError(t, err)
		assert.Len(t, updatedActions, 1)
		updatedAction := updatedActions[0]
		var updatedPayload client.PromptRunPlaybookFromKeywordsPayload
		err = safemapstructure.Decode(updatedAction.Payload, &updatedPayload)
		assert.NoError(t, err)

		// Verify that the payload of the updated action has no keywords
		assert.Len(t, updatedPayload.Keywords, 0)
	})

	t.Run("invalid update - permissions", func(t *testing.T) {
		actionOld := action
		defer func() {
			// Restore the original action
			action = actionOld
		}()
		// Make an invalid modification
		action.Payload = client.PromptRunPlaybookFromKeywordsPayload{
			Keywords:   []string{"one"},
			PlaybookID: e.PrivatePlaybookNoMembers.ID,
		}
		action.TriggerType = client.TriggerTypeKeywordsPosted
		action.ActionType = client.ActionTypePromptRunPlaybook

		// Make the Update request
		err := e.PlaybooksClient.Actions.Update(context.Background(), action)

		// Verify that the API fails with a permissions error
		requireErrorWithStatusCode(t, err, http.StatusForbidden)
	})

	t.Run("invalid update - wrong action type", func(t *testing.T) {
		// Make an invalid modification
		action.ActionType = "wrong"

		// Make the Update request
		err := e.PlaybooksClient.Actions.Update(context.Background(), action)

		// Verify that the API fails with a 400 error
		requireErrorWithStatusCode(t, err, http.StatusBadRequest)
	})

	t.Run("invalid update - wrong trigger type", func(t *testing.T) {
		// Make an invalid modification
		action.TriggerType = "wrong"

		// Make the Update request
		err := e.PlaybooksClient.Actions.Update(context.Background(), action)

		// Verify that the API fails with a 400 error
		requireErrorWithStatusCode(t, err, http.StatusBadRequest)
	})

	t.Run("invalid update - wrong payload type", func(t *testing.T) {
		// Make an invalid modification
		action.Payload = client.WelcomeMessagePayload{Message: ""}

		// Make the Update request
		err := e.PlaybooksClient.Actions.Update(context.Background(), action)

		// Verify that the API fails with a 400 error
		requireErrorWithStatusCode(t, err, http.StatusBadRequest)
	})

	t.Run("update action forbidden - not channel admin", func(t *testing.T) {
		defaultRolePermissions := e.Permissions.SaveDefaultRolePermissions(t)
		defer func() {
			e.Permissions.RestoreDefaultRolePermissions(t, defaultRolePermissions)
		}()

		// Tweak the permissions so that the user is no longer channel admin
		e.Permissions.RemovePermissionFromRole(t, model.PermissionManagePublicChannelProperties.Id, model.ChannelUserRoleId)

		// Make a valid modification
		action.Enabled = false

		// Make the Update request
		err := e.PlaybooksClient.Actions.Update(context.Background(), action)

		// Verify that the API fails with a 403 error
		requireErrorWithStatusCode(t, err, http.StatusForbidden)
	})

}

func TestActionUpdatePreservesChannelOwnership(t *testing.T) {
	e := Setup(t)
	e.CreateBasic()

	const originalMessage = "private welcome"
	privateActionID, err := e.PlaybooksAdminClient.Actions.Create(context.Background(), e.BasicPrivateChannel.Id, client.ChannelActionCreateOptions{
		ChannelID:   e.BasicPrivateChannel.Id,
		Enabled:     true,
		ActionType:  client.ActionTypeWelcomeMessage,
		TriggerType: client.TriggerTypeNewMemberJoins,
		Payload: client.WelcomeMessagePayload{
			Message: originalMessage,
		},
	})
	assert.NoError(t, err)
	assert.NotEmpty(t, privateActionID)

	const modifiedMessage = "public welcome"
	err = e.PlaybooksClient.Actions.Update(context.Background(), client.GenericChannelAction{
		GenericChannelActionWithoutPayload: client.GenericChannelActionWithoutPayload{
			ID:          privateActionID,
			ChannelID:   e.BasicPublicChannel.Id,
			Enabled:     false,
			ActionType:  client.ActionTypeWelcomeMessage,
			TriggerType: client.TriggerTypeNewMemberJoins,
		},
		Payload: client.WelcomeMessagePayload{
			Message: modifiedMessage,
		},
	})
	requireErrorWithStatusCode(t, err, http.StatusBadRequest)

	privateActions, err := e.PlaybooksAdminClient.Actions.List(context.Background(), e.BasicPrivateChannel.Id, client.ChannelActionListOptions{
		TriggerType: client.TriggerTypeNewMemberJoins,
		ActionType:  client.ActionTypeWelcomeMessage,
	})
	assert.NoError(t, err)
	assert.Len(t, privateActions, 1)
	assert.Equal(t, privateActionID, privateActions[0].ID)
	assert.True(t, privateActions[0].Enabled)

	var privatePayload client.WelcomeMessagePayload
	err = safemapstructure.Decode(privateActions[0].Payload, &privatePayload)
	assert.NoError(t, err)
	assert.Equal(t, originalMessage, privatePayload.Message)

	publicActions, err := e.PlaybooksAdminClient.Actions.List(context.Background(), e.BasicPublicChannel.Id, client.ChannelActionListOptions{
		TriggerType: client.TriggerTypeNewMemberJoins,
		ActionType:  client.ActionTypeWelcomeMessage,
	})
	assert.NoError(t, err)
	assert.Empty(t, publicActions)
}
