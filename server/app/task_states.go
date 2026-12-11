// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package app

import (
	"slices"

	"github.com/pkg/errors"
)

// OptionalTaskStates are the task states a playbook can turn off for its runs.
var OptionalTaskStates = []string{ChecklistItemStateInProgress, ChecklistItemStateBlocked, ChecklistItemStateSkipped}

// NormalizeDisabledTaskStates removes duplicates from states, keeping OptionalTaskStates order, and
// rejects states that cannot be turned off.
func NormalizeDisabledTaskStates(states []string) ([]string, error) {
	normalized := []string{}
	for _, state := range OptionalTaskStates {
		if slices.Contains(states, state) {
			normalized = append(normalized, state)
		}
	}
	for _, state := range states {
		if !slices.Contains(OptionalTaskStates, state) {
			return nil, errors.Errorf("task state %q cannot be turned off", state)
		}
	}
	return normalized, nil
}

// TaskStateDisabled reports whether the run's playbook turned off moving tasks into state.
func (r *PlaybookRun) TaskStateDisabled(state string) bool {
	return slices.Contains(r.DisabledTaskStates, state)
}

// checkTaskStateAllowed rejects moving a task into a state the run turned off. Leaving a blocked
// task for in progress is unblocking, which stays possible so a task never gets stuck.
func checkTaskStateAllowed(run *PlaybookRun, fromState, toState string) error {
	if fromState == toState || !run.TaskStateDisabled(toState) {
		return nil
	}
	if toState == ChecklistItemStateInProgress && fromState == ChecklistItemStateBlocked {
		return nil
	}
	return errors.Wrapf(ErrMalformedPlaybookRun, "the %q task state is turned off for this run", toState)
}
