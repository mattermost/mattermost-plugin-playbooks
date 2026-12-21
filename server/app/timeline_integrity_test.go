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
	t.Run("removing the newest events breaks the recorded head", func(t *testing.T) {
		events := chainedEvents("a", "b", "c")
		head := TimelineChainState{HeadSeq: events[2].ChainSeq, HeadHash: events[2].Hash}

		assert.True(t, VerifyTimelineChain(events, []TimelineReceipt{receiptAt(events[0])}, head).Valid)

		result := VerifyTimelineChain(events[:2], []TimelineReceipt{receiptAt(events[0])}, head)
		assert.False(t, result.Valid)
		assert.Equal(t, "events were removed from the end of the timeline", result.Reason)

		assert.False(t, VerifyTimelineChain(nil, nil, head).Valid, "removing every event")
	})

	t.Run("events chained after the head was read are still valid", func(t *testing.T) {
		events := chainedEvents("a", "b", "c")
		head := TimelineChainState{HeadSeq: events[1].ChainSeq, HeadHash: events[1].Hash}
		assert.True(t, VerifyTimelineChain(events, nil, head).Valid)
	})

	t.Run("an untouched chain is valid", func(t *testing.T) {
		events := chainedEvents("a", "b", "c")
		result := VerifyTimelineChain(events, []TimelineReceipt{receiptAt(events[1]), receiptAt(events[2])}, TimelineChainState{})

		assert.True(t, result.Valid)
		assert.Equal(t, 3, result.ChainedEvents)
		assert.Equal(t, 2, result.ReceiptsChecked)
		assert.Zero(t, result.ReceiptsMismatched)
	})

	t.Run("order of the input does not matter", func(t *testing.T) {
		events := chainedEvents("a", "b", "c")
		events[0], events[2] = events[2], events[0]
		assert.True(t, VerifyTimelineChain(events, nil, TimelineChainState{}).Valid)
	})

	t.Run("removing an event from the timeline is not tampering", func(t *testing.T) {
		events := chainedEvents("a", "b")
		events[0].DeleteAt = 5

		result := VerifyTimelineChain(events, nil, TimelineChainState{})
		assert.True(t, result.Valid)
		assert.Equal(t, 1, result.DeletedEvents)
	})

	t.Run("events from before the chain are counted, not checked", func(t *testing.T) {
		events := append([]TimelineEvent{{ID: "legacy"}}, chainedEvents("a")...)

		result := VerifyTimelineChain(events, nil, TimelineChainState{UnchainedEvents: 1})
		assert.True(t, result.Valid)
		assert.Equal(t, 1, result.UnchainedEvents)
		assert.Equal(t, 1, result.ChainedEvents)
	})

	t.Run("an event whose hash was cleared breaks the chain", func(t *testing.T) {
		events := append([]TimelineEvent{{ID: "legacy"}}, chainedEvents("a", "b")...)
		receipts := []TimelineReceipt{receiptAt(events[1])}
		events[2].Summary = "edited"
		events[2].Hash, events[2].PrevHash, events[2].ChainSeq = "", "", 0

		result := VerifyTimelineChain(events, receipts, TimelineChainState{UnchainedEvents: 1})
		require.False(t, result.Valid)
		assert.Equal(t, "b", result.BrokenAtEventID)
	})

	t.Run("an edited event breaks the chain", func(t *testing.T) {
		events := chainedEvents("a", "b", "c")
		events[1].Summary = "edited"

		result := VerifyTimelineChain(events, nil, TimelineChainState{})
		require.False(t, result.Valid)
		assert.Equal(t, "b", result.BrokenAtEventID)
	})

	t.Run("a backdated event breaks the chain", func(t *testing.T) {
		events := chainedEvents("a", "b")
		events[1].EventAt = 0

		assert.False(t, VerifyTimelineChain(events, nil, TimelineChainState{}).Valid)
	})

	t.Run("a hard deleted event breaks the chain", func(t *testing.T) {
		events := chainedEvents("a", "b", "c")

		result := VerifyTimelineChain([]TimelineEvent{events[0], events[2]}, nil, TimelineChainState{})
		require.False(t, result.Valid)
		assert.Equal(t, "c", result.BrokenAtEventID)
	})

	t.Run("a rebuilt chain no longer matches its receipts", func(t *testing.T) {
		original := chainedEvents("a", "b")
		receipts := []TimelineReceipt{receiptAt(original[1])}

		result := VerifyTimelineChain(chainedEvents("a", "rewritten"), receipts, TimelineChainState{})
		assert.False(t, result.Valid)
		assert.Equal(t, 1, result.ReceiptsMismatched)
		assert.Empty(t, result.BrokenAtEventID)
	})

	t.Run("a receipt for an empty chain matches", func(t *testing.T) {
		assert.True(t, VerifyTimelineChain(nil, []TimelineReceipt{{}}, TimelineChainState{}).Valid)
	})
}
