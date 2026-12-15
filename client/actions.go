// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package client

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

// ActionsService handles communication with the actions related
// methods of the Playbook API.
type ActionsService struct {
	client *Client
}

// ChannelActionExistsError is returned by ActionsService.Create when the channel already has an
// action with the same action type and trigger type. ExistingActionID is that action's ID, which
// callers can enable again via ActionsService.Update.
type ChannelActionExistsError struct {
	ExistingActionID string
	err              error
}

func (e *ChannelActionExistsError) Error() string {
	return e.err.Error()
}

func (e *ChannelActionExistsError) Unwrap() error {
	return e.err
}

// Create an action. Returns the id of the newly created action.
func (s *ActionsService) Create(ctx context.Context, channelID string, opts ChannelActionCreateOptions) (string, error) {
	actionURL := fmt.Sprintf("actions/channels/%s", channelID)
	req, err := s.client.newAPIRequest(http.MethodPost, actionURL, opts)
	if err != nil {
		return "", err
	}

	var result struct {
		ID string `json:"id"`
	}
	resp, err := s.client.do(ctx, req, &result)
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusConflict {
			return "", newChannelActionExistsError(resp, err)
		}
		return "", err
	}
	resp.Body.Close()

	if resp.StatusCode != http.StatusCreated {
		return "", fmt.Errorf("expected status code %d", http.StatusCreated)
	}

	return result.ID, nil
}

func newChannelActionExistsError(resp *http.Response, err error) *ChannelActionExistsError {
	existsErr := &ChannelActionExistsError{err: err}

	body, readErr := io.ReadAll(resp.Body)
	resp.Body.Close()
	if readErr == nil {
		var payload struct {
			ExistingActionID string `json:"existing_action_id"`
		}
		if json.Unmarshal(body, &payload) == nil {
			existsErr.ExistingActionID = payload.ExistingActionID
		}
	}

	return existsErr
}

// List the actions in a channel.
func (s *ActionsService) List(ctx context.Context, channelID string, opts ChannelActionListOptions) ([]GenericChannelAction, error) {
	actionURL, err := addOptions(fmt.Sprintf("actions/channels/%s", channelID), opts)
	if err != nil {
		return nil, fmt.Errorf("failed to build options: %w", err)
	}

	req, err := s.client.newAPIRequest(http.MethodGet, actionURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to build request: %w", err)
	}

	result := []GenericChannelAction{}
	resp, err := s.client.do(ctx, req, &result)
	if err != nil {
		return nil, fmt.Errorf("failed to execute request: %w", err)
	}
	resp.Body.Close()

	return result, nil
}

// Update an existing action.
func (s *ActionsService) Update(ctx context.Context, action GenericChannelAction) error {
	updateURL := fmt.Sprintf("actions/channels/%s/%s", action.ChannelID, action.ID)
	req, err := s.client.newAPIRequest(http.MethodPut, updateURL, action)
	if err != nil {
		return err
	}

	_, err = s.client.do(ctx, req, nil)
	if err != nil {
		return err
	}

	return nil
}
