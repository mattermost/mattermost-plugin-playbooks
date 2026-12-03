// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package app

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func chainedEvents(summaries ...string) []TimelineEvent {
	events := make([]TimelineEvent, len(summaries))
	var seq int64
	head := ""
	for i, summary := range summaries {
		events[i] = TimelineEvent{ID: summary, PlaybookRunID: "run1", CreateAt: int64(i + 1), EventAt: int64(i + 1), EventType: ManualEvent, Summary: summary}
		ChainTimelineEvent(&events[i], seq, head)
		seq, head = events[i].ChainSeq, events[i].Hash
	}
	return events
}

func receiptAt(event TimelineEvent) TimelineReceipt {
	return TimelineReceipt{ChainSeq: event.ChainSeq, HeadHash: event.Hash}
}

func TestVerifyTimelineChain(t *testing.T) {
	t.Run("an untouched chain is valid", func(t *testing.T) {
		events := chainedEvents("a", "b", "c")
		result := VerifyTimelineChain(events, []TimelineReceipt{receiptAt(events[1]), receiptAt(events[2])})

		assert.True(t, result.Valid)
		assert.Equal(t, 3, result.ChainedEvents)
		assert.Equal(t, 2, result.ReceiptsChecked)
		assert.Zero(t, result.ReceiptsMismatched)
	})

	t.Run("order of the input does not matter", func(t *testing.T) {
		events := chainedEvents("a", "b", "c")
		events[0], events[2] = events[2], events[0]
		assert.True(t, VerifyTimelineChain(events, nil).Valid)
	})

	t.Run("removing an event from the timeline is not tampering", func(t *testing.T) {
		events := chainedEvents("a", "b")
		events[0].DeleteAt = 5

		result := VerifyTimelineChain(events, nil)
		assert.True(t, result.Valid)
		assert.Equal(t, 1, result.DeletedEvents)
	})

	t.Run("events from before the chain are counted, not checked", func(t *testing.T) {
		events := append([]TimelineEvent{{ID: "legacy"}}, chainedEvents("a")...)

		result := VerifyTimelineChain(events, nil)
		assert.True(t, result.Valid)
		assert.Equal(t, 1, result.UnchainedEvents)
		assert.Equal(t, 1, result.ChainedEvents)
	})

	t.Run("an edited event breaks the chain", func(t *testing.T) {
		events := chainedEvents("a", "b", "c")
		events[1].Summary = "edited"

		result := VerifyTimelineChain(events, nil)
		require.False(t, result.Valid)
		assert.Equal(t, "b", result.BrokenAtEventID)
	})

	t.Run("a backdated event breaks the chain", func(t *testing.T) {
		events := chainedEvents("a", "b")
		events[1].EventAt = 0

		assert.False(t, VerifyTimelineChain(events, nil).Valid)
	})

	t.Run("a hard deleted event breaks the chain", func(t *testing.T) {
		events := chainedEvents("a", "b", "c")

		result := VerifyTimelineChain([]TimelineEvent{events[0], events[2]}, nil)
		require.False(t, result.Valid)
		assert.Equal(t, "c", result.BrokenAtEventID)
	})

	t.Run("a rebuilt chain no longer matches its receipts", func(t *testing.T) {
		original := chainedEvents("a", "b")
		receipts := []TimelineReceipt{receiptAt(original[1])}

		result := VerifyTimelineChain(chainedEvents("a", "rewritten"), receipts)
		assert.False(t, result.Valid)
		assert.Equal(t, 1, result.ReceiptsMismatched)
		assert.Empty(t, result.BrokenAtEventID)
	})

	t.Run("a receipt for an empty chain matches", func(t *testing.T) {
		assert.True(t, VerifyTimelineChain(nil, []TimelineReceipt{{}}).Valid)
	})
}
