// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package app

import (
	"testing"

	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeDisabledTaskStates(t *testing.T) {
	t.Run("dedupes and orders known states", func(t *testing.T) {
		states, err := NormalizeDisabledTaskStates([]string{ChecklistItemStateSkipped, ChecklistItemStateInProgress, ChecklistItemStateSkipped})
		require.NoError(t, err)
		assert.Equal(t, []string{ChecklistItemStateInProgress, ChecklistItemStateSkipped}, states)
	})

	t.Run("empty is an empty list", func(t *testing.T) {
		states, err := NormalizeDisabledTaskStates(nil)
		require.NoError(t, err)
		assert.Equal(t, []string{}, states)
	})

	t.Run("open and done cannot be turned off", func(t *testing.T) {
		_, err := NormalizeDisabledTaskStates([]string{ChecklistItemStateClosed})
		assert.Error(t, err)
		_, err = NormalizeDisabledTaskStates([]string{ChecklistItemStateOpen})
		assert.Error(t, err)
	})
}

func TestCheckTaskStateAllowed(t *testing.T) {
	run := &PlaybookRun{DisabledTaskStates: []string{ChecklistItemStateInProgress, ChecklistItemStateBlocked}}

	tests := []struct {
		name     string
		from, to string
		allowed  bool
	}{
		{"done is always allowed", ChecklistItemStateOpen, ChecklistItemStateClosed, true},
		{"skipped is allowed when on", ChecklistItemStateOpen, ChecklistItemStateSkipped, true},
		{"started is refused when off", ChecklistItemStateOpen, ChecklistItemStateInProgress, false},
		{"blocked is refused when off", ChecklistItemStateOpen, ChecklistItemStateBlocked, false},
		{"a task already blocked can be unblocked", ChecklistItemStateBlocked, ChecklistItemStateInProgress, true},
		{"a task can stay in its state", ChecklistItemStateInProgress, ChecklistItemStateInProgress, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := checkTaskStateAllowed(run, tc.from, tc.to)
			if tc.allowed {
				assert.NoError(t, err)
				return
			}
			assert.True(t, errors.Is(err, ErrMalformedPlaybookRun))
		})
	}

	t.Run("everything is allowed when nothing is off", func(t *testing.T) {
		assert.NoError(t, checkTaskStateAllowed(&PlaybookRun{}, ChecklistItemStateOpen, ChecklistItemStateBlocked))
	})
}
