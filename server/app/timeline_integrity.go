// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
)

// A run's timeline events form a hash chain: each event stores its position, the previous event's
// hash and its own hash over its content. Receipts record the head of the chain at key moments,
// and are also written to the server audit log, so a later edit, insertion or reordering of
// events is detected when the chain is verified.

const timelineHashVersion = 1

// Moments at which the chain head is recorded in a receipt.
const (
	TimelineReceiptStatusUpdate = "status_update"
	TimelineReceiptRunFinished  = "run_finished"
	TimelineReceiptRetroPublish = "retrospective_published"
)

type timelineHashInput struct {
	Version       int    `json:"v"`
	Seq           int64  `json:"seq"`
	PrevHash      string `json:"prev"`
	ID            string `json:"id"`
	PlaybookRunID string `json:"run"`
	CreateAt      int64  `json:"create_at"`
	EventAt       int64  `json:"event_at"`
	EventType     string `json:"type"`
	Summary       string `json:"summary"`
	Details       string `json:"details"`
	PostID        string `json:"post_id"`
	SubjectUserID string `json:"subject"`
	CreatorUserID string `json:"creator"`
}

// ComputeTimelineHash hashes an event's content together with its position in the chain. DeleteAt
// is left out, since removing an event from the timeline is a soft delete.
func ComputeTimelineHash(event TimelineEvent) string {
	b, _ := json.Marshal(timelineHashInput{
		Version:       timelineHashVersion,
		Seq:           event.ChainSeq,
		PrevHash:      event.PrevHash,
		ID:            event.ID,
		PlaybookRunID: event.PlaybookRunID,
		CreateAt:      event.CreateAt,
		EventAt:       event.EventAt,
		EventType:     string(event.EventType),
		Summary:       event.Summary,
		Details:       event.Details,
		PostID:        event.PostID,
		SubjectUserID: event.SubjectUserID,
		CreatorUserID: event.CreatorUserID,
	})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// ChainTimelineEvent places event after the chain head.
func ChainTimelineEvent(event *TimelineEvent, headSeq int64, headHash string) {
	event.ChainSeq = headSeq + 1
	event.PrevHash = headHash
	event.Hash = ComputeTimelineHash(*event)
}

// TimelineReceipt records the chain head when something important happened to the run.
type TimelineReceipt struct {
	ID            string `json:"id"`
	PlaybookRunID string `json:"playbook_run_id"`
	Kind          string `json:"kind"`
	ChainSeq      int64  `json:"chain_seq"`
	HeadHash      string `json:"head_hash"`
	ActorUserID   string `json:"actor_user_id"`
	CreateAt      int64  `json:"create_at"`
}

// TimelineVerification is the result of re-checking a run's chain and receipts.
type TimelineVerification struct {
	Valid bool `json:"valid"`

	// ChainedEvents were checked. UnchainedEvents predate the chain and cannot be checked.
	ChainedEvents   int `json:"chained_events"`
	UnchainedEvents int `json:"unchained_events"`
	DeletedEvents   int `json:"deleted_events"`

	ReceiptsChecked    int `json:"receipts_checked"`
	ReceiptsMismatched int `json:"receipts_mismatched"`

	// BrokenAtEventID and Reason are set when the chain itself is broken.
	BrokenAtEventID string `json:"broken_at_event_id,omitempty"`
	Reason          string `json:"reason,omitempty"`

	// HeadSeq and HeadHash identify the last verified event.
	HeadSeq  int64  `json:"head_seq,omitempty"`
	HeadHash string `json:"head_hash,omitempty"`

	Receipts []TimelineReceipt `json:"receipts,omitempty"`

	VerifiedAt int64 `json:"verified_at"`
}

// TimelineChainState is what the run records about its chain, outside the event rows.
type TimelineChainState struct {
	// UnchainedEvents is how many of the run's events predate the chain. Any other event without
	// a hash had it removed.
	UnchainedEvents int

	// HeadSeq and HeadHash are the last event chained, so removing events from the end is caught.
	HeadSeq  int64
	HeadHash string
}

// VerifyTimelineChain checks the events' chain, in any order, and the receipts and recorded head
// against it.
func VerifyTimelineChain(events []TimelineEvent, receipts []TimelineReceipt, state TimelineChainState) TimelineVerification {
	legacyEvents := state.UnchainedEvents
	result := TimelineVerification{Valid: true}

	chained := make([]TimelineEvent, 0, len(events))
	var lastUnchained TimelineEvent
	for _, event := range events {
		if event.DeleteAt != 0 {
			result.DeletedEvents++
		}
		if event.Hash == "" {
			result.UnchainedEvents++
			if event.CreateAt >= lastUnchained.CreateAt {
				lastUnchained = event
			}
			continue
		}
		chained = append(chained, event)
	}
	if result.UnchainedEvents > legacyEvents {
		result.Valid = false
		result.BrokenAtEventID = lastUnchained.ID
		result.Reason = "an event's hash was removed"
		return result
	}
	sort.SliceStable(chained, func(i, j int) bool { return chained[i].ChainSeq < chained[j].ChainSeq })

	hashBySeq := make(map[int64]string, len(chained))
	prevHash := ""
	for i, event := range chained {
		reason := ""
		switch {
		case event.ChainSeq != int64(i+1):
			reason = "an event is missing or out of order"
		case event.PrevHash != prevHash:
			reason = "an event does not follow the one before it"
		case ComputeTimelineHash(event) != event.Hash:
			reason = "an event was changed after it was recorded"
		}
		if reason != "" {
			result.Valid = false
			result.BrokenAtEventID = event.ID
			result.Reason = reason
			return result
		}
		prevHash = event.Hash
		hashBySeq[event.ChainSeq] = event.Hash
		result.ChainedEvents++
		result.HeadSeq, result.HeadHash = event.ChainSeq, event.Hash
	}

	for _, receipt := range receipts {
		result.ReceiptsChecked++
		if receipt.ChainSeq != 0 && hashBySeq[receipt.ChainSeq] != receipt.HeadHash {
			result.ReceiptsMismatched++
		}
	}
	if result.ReceiptsMismatched > 0 {
		result.Valid = false
		result.Reason = "the timeline no longer matches what was recorded earlier"
		return result
	}
	if state.HeadSeq != 0 && hashBySeq[state.HeadSeq] != state.HeadHash {
		result.Valid = false
		result.Reason = "events were removed from the end of the timeline"
	}
	return result
}

// VerifyTimeline re-checks the run's timeline chain and receipts.
func (s *PlaybookRunServiceImpl) VerifyTimeline(playbookRunID string) (*TimelineVerification, error) {
	// Receipts and the recorded head first: everything they point at is in the later read of events.
	receipts, err := s.store.GetTimelineReceipts(playbookRunID)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get timeline receipts")
	}
	state, err := s.store.GetTimelineChainState(playbookRunID)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get timeline chain state")
	}
	events, err := s.store.GetTimelineChain(playbookRunID)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get timeline chain")
	}
	result := VerifyTimelineChain(events, receipts, state)
	result.Receipts = receipts
	result.VerifiedAt = model.GetMillis()
	return &result, nil
}

// recordTimelineReceipt stores the chain head and writes it to the audit log. It never fails the
// change it records.
func (s *PlaybookRunServiceImpl) recordTimelineReceipt(playbookRunID, kind, userID string) {
	receipt, err := s.store.CreateTimelineReceipt(TimelineReceipt{
		PlaybookRunID: playbookRunID,
		Kind:          kind,
		ActorUserID:   userID,
	})
	if err != nil {
		logrus.WithError(err).WithFields(logrus.Fields{"playbook_run_id": playbookRunID, "kind": kind}).Warn("failed to record timeline receipt")
		return
	}

	auditRec := plugin.MakeAuditRecord("timelineReceipt", model.AuditStatusSuccess)
	model.AddEventParameterToAuditRec(auditRec, "playbookRunID", playbookRunID)
	model.AddEventParameterToAuditRec(auditRec, "kind", kind)
	model.AddEventParameterToAuditRec(auditRec, "receiptID", receipt.ID)
	model.AddEventParameterToAuditRec(auditRec, "chainSeq", receipt.ChainSeq)
	model.AddEventParameterToAuditRec(auditRec, "headHash", receipt.HeadHash)
	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	s.api.LogAuditRec(auditRec)
}
