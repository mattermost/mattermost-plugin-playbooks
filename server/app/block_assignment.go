// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package app

import (
	"fmt"

	"github.com/sirupsen/logrus"
	stripmd "github.com/writeas/go-strip-markdown"
)

// BlockHandback is the assignment a blocked item returns to once it is unblocked.
type BlockHandback struct {
	AssigneeID              string `json:"assignee_id"`
	AssigneeType            string `json:"assignee_type"`
	AssigneePropertyFieldID string `json:"assignee_property_field_id"`
	AssigneeGroupID         string `json:"assignee_group_id"`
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
		AssigneeGroupID:         item.AssigneeGroupID,
	}
	item.AssigneeID = blocker
	item.AssigneeType = AssigneeTypeSpecificUser
	item.AssigneePropertyFieldID = ""
	item.AssigneeGroupID = ""
	item.AssigneeModified = timestamp
	return true
}

// currentPropertyUser is the user a run's property field names now. fieldID may be the run field
// or the playbook field it was copied from. Returns false when the run's properties aren't loaded.
func currentPropertyUser(run *PlaybookRun, fieldID string) (string, bool) {
	runFieldID := ""
	for _, field := range run.PropertyFields {
		if field.ID == fieldID || field.Attrs.ParentID == fieldID {
			runFieldID = field.ID
			break
		}
	}
	if runFieldID == "" {
		return "", false
	}
	for _, value := range run.PropertyValues {
		if value.FieldID == runFieldID {
			return extractUserIDFromPropertyValue(value.Value), true
		}
	}
	return "", true
}

// handBackFromBlocker restores the assignment saved by assignToBlocker. Owner, creator and
// property roles are resolved again in case they changed while the item was blocked.
func handBackFromBlocker(item *ChecklistItem, run *PlaybookRun, timestamp int64) bool {
	handback := item.BlockHandback
	if handback == nil {
		return false
	}

	item.BlockHandback = nil
	item.AssigneeID = handback.AssigneeID
	item.AssigneeType = handback.AssigneeType
	item.AssigneePropertyFieldID = handback.AssigneePropertyFieldID
	item.AssigneeGroupID = handback.AssigneeGroupID
	switch handback.AssigneeType {
	case AssigneeTypeOwner:
		item.AssigneeID = run.OwnerUserID
	case AssigneeTypeCreator:
		item.AssigneeID = run.ReporterUserID
	case AssigneeTypePropertyUser:
		if userID, ok := currentPropertyUser(run, handback.AssigneePropertyFieldID); ok {
			item.AssigneeID = userID
		}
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

// createBlockAssigneeEvent records the reassignment on the timeline. The state change it follows is
// already stored, so a failure here is logged rather than stopping the notifications after it.
func (s *PlaybookRunServiceImpl) createBlockAssigneeEvent(playbookRunID, userID string, item ChecklistItem, handedBack bool) {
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
		logrus.WithError(err).WithField("playbook_run_id", playbookRunID).Warn("failed to record the blocked task's reassignment on the timeline")
	}
}
