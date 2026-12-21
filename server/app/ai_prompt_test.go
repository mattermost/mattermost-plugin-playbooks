// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package app

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRestoreAIPrompts(t *testing.T) {
	stored, err := StoredAIPrompts([]byte(`[
		{"items": [{"id": "a", "ai_prompt": "Summarize {SEQ}", "state_modified": 1.5}, {"id": "b", "ai_prompt": "Draft an update"}, {"id": "d"}]}
	]`))
	require.NoError(t, err)

	next := []Checklist{
		{Items: []ChecklistItem{{ID: "b", Title: "moved"}}},
		{Items: []ChecklistItem{{ID: "a"}, {ID: "d", AIPrompt: "stale"}, {ID: "c", AIPrompt: "copied with the task"}, {Title: "new"}}},
	}
	RestoreAIPrompts(stored, next)

	require.Equal(t, "Draft an update", next[0].Items[0].AIPrompt)
	require.Equal(t, "Summarize {SEQ}", next[1].Items[0].AIPrompt)
	require.Empty(t, next[1].Items[1].AIPrompt)
	require.Equal(t, "copied with the task", next[1].Items[2].AIPrompt)
	require.Empty(t, next[1].Items[3].AIPrompt)
}

func TestGetChecklistItemUpdates_AIPrompt(t *testing.T) {
	before := ChecklistItem{ID: "item-1"}
	after := before
	after.AIPrompt = "Summarize {SEQ}"

	updates := GetChecklistItemUpdates([]ChecklistItem{before}, []ChecklistItem{after})
	require.Len(t, updates.Updates, 1)
	require.Equal(t, "Summarize {SEQ}", updates.Updates[0].Fields["ai_prompt"])
}

func TestValidateChecklistItemAIPrompt(t *testing.T) {
	require.NoError(t, ValidateChecklistItemAIPrompt(strings.Repeat("é", MaxAIPromptRunes)))
	require.ErrorIs(t, ValidateChecklistItemAIPrompt(strings.Repeat("a", MaxAIPromptRunes+1)), ErrAIPromptTooLong)
}
