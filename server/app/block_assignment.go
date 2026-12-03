// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package app

import (
	"fmt"

	"github.com/pkg/errors"
	stripmd "github.com/writeas/go-strip-markdown"
)

// BlockHandback is the assignment a blocked item returns to once it is unblocked.
type BlockHandback struct {
	AssigneeID              string `json:"assignee_id"`
	AssigneeType            string `json:"assignee_type"`
	AssigneePropertyFieldID string `json:"assignee_property_field_id"`
}

// assignToBlocker assigns a newly blocked item to the first user it is blocked by and remembers
// the current assignment for handBackFromBlocker. Returns false when the assignee didn't change.
func assignToBlocker(item *ChecklistItem, timestamp int64) bool {
	if len(item.BlockedByUserIDs) == 0 {
		return false
	}
	blocker := item.BlockedByUserIDs[0]
	if item.AssigneeID == blocker && item.AssigneeType == AssigneeTypeSpecificUser {
		return false
	}

	item.BlockHandback = &BlockHandback{
		AssigneeID:              item.AssigneeID,
		AssigneeType:            item.AssigneeType,
		AssigneePropertyFieldID: item.AssigneePropertyFieldID,
	}
	item.AssigneeID = blocker
	item.AssigneeType = AssigneeTypeSpecificUser
	item.AssigneePropertyFieldID = ""
	item.AssigneeModified = timestamp
	return true
}

// handBackFromBlocker restores the assignment saved by assignToBlocker. Owner and creator roles
// are resolved again in case they changed while the item was blocked.
func handBackFromBlocker(item *ChecklistItem, run *PlaybookRun, timestamp int64) bool {
	handback := item.BlockHandback
	if handback == nil {
		return false
	}

	item.BlockHandback = nil
	item.AssigneeID = handback.AssigneeID
	item.AssigneeType = handback.AssigneeType
	item.AssigneePropertyFieldID = handback.AssigneePropertyFieldID
	switch handback.AssigneeType {
	case AssigneeTypeOwner:
		item.AssigneeID = run.OwnerUserID
	case AssigneeTypeCreator:
		item.AssigneeID = run.ReporterUserID
	}
	item.AssigneeModified = timestamp
	return true
}

func (s *PlaybookRunServiceImpl) assigneeMention(userID string) string {
	if userID == "" {
		return noAssigneeName
	}
	user, err := s.pluginAPI.User.Get(userID)
	if err != nil {
		return noAssigneeName
	}
	return "@" + user.Username
}

func (s *PlaybookRunServiceImpl) createBlockAssigneeEvent(playbookRunID, userID string, item ChecklistItem, handedBack bool) error {
	title := stripmd.Strip(item.Title)
	summary := fmt.Sprintf("assigned checklist item **%s** to **%s** while it's blocked", title, s.assigneeMention(item.AssigneeID))
	if handedBack {
		summary = fmt.Sprintf("handed checklist item **%s** back to **%s** after it was unblocked", title, s.assigneeMention(item.AssigneeID))
	}

	event := &TimelineEvent{
		PlaybookRunID: playbookRunID,
		CreateAt:      item.AssigneeModified,
		EventAt:       item.AssigneeModified,
		EventType:     AssigneeChanged,
		Summary:       summary,
		SubjectUserID: userID,
	}
	if _, err := s.store.CreateTimelineEvent(event); err != nil {
		return errors.Wrap(err, "failed to create timeline event")
	}
	return nil
}
