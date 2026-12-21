// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package app

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func assigneeEvents(h taskStateService) []*TimelineEvent {
	var events []*TimelineEvent
	for _, event := range h.store.events {
		if event.EventType == AssigneeChanged {
			events = append(events, event)
		}
	}
	return events
}

func TestBlockingAssignsToTheBlocker(t *testing.T) {
	t.Run("assigns the task to the first person it is blocked by and says so on the timeline", func(t *testing.T) {
		h, _ := newBlockedByService(t)
		h.store.run.Checklists[0].Items[0].AssigneeID = "user1"

		require.NoError(t, blockBy(h, "member1", "outsider"))

		item := h.store.item()
		assert.Equal(t, "member1", item.AssigneeID)
		require.NotNil(t, item.BlockHandback)
		assert.Equal(t, "user1", item.BlockHandback.AssigneeID)
		events := assigneeEvents(h)
		require.Len(t, events, 1)
		assert.Equal(t, "assigned checklist item **Deploy the thing** to **@alice** while it's blocked", events[0].Summary)
	})

	t.Run("unblocking hands the task back to the previous assignee", func(t *testing.T) {
		h, _ := newBlockedByService(t)
		h.store.run.Checklists[0].Items[0].AssigneeID = "user1"
		require.NoError(t, blockBy(h, "member1"))

		require.NoError(t, h.svc.ModifyCheckedState("run1", "user1", ChecklistItemStateInProgress, 0, 0))

		item := h.store.item()
		assert.Equal(t, "user1", item.AssigneeID)
		assert.Nil(t, item.BlockHandback)
		events := assigneeEvents(h)
		require.Len(t, events, 2)
		assert.Equal(t, "handed checklist item **Deploy the thing** back to **@actor** after it was unblocked", events[1].Summary)
	})

	t.Run("an unassigned task goes back to unassigned", func(t *testing.T) {
		h, _ := newBlockedByService(t)
		require.NoError(t, blockBy(h, "member1"))

		require.NoError(t, h.svc.ModifyCheckedState("run1", "member1", ChecklistItemStateClosed, 0, 0))

		assert.Empty(t, h.store.item().AssigneeID)
		assert.Equal(t, "handed checklist item **Deploy the thing** back to **No Assignee** after it was unblocked", assigneeEvents(h)[1].Summary)
	})

	t.Run("skipping a blocked task hands it back", func(t *testing.T) {
		h, _ := newBlockedByService(t)
		h.store.run.Checklists[0].Items[0].AssigneeID = "user1"
		require.NoError(t, blockBy(h, "member1"))

		require.NoError(t, h.svc.SkipChecklistItem("run1", "user1", 0, 0))

		assert.Equal(t, "user1", h.store.item().AssigneeID)
		assert.Nil(t, h.store.item().BlockHandback)
	})

	t.Run("skipping the whole checklist hands blocked tasks back and says so", func(t *testing.T) {
		h, _ := newBlockedByService(t)
		h.store.run.Checklists[0].Items[0].AssigneeID = "user1"
		require.NoError(t, blockBy(h, "member1"))

		require.NoError(t, h.svc.SkipChecklist("run1", "user1", 0))

		assert.Equal(t, "user1", h.store.item().AssigneeID)
		events := assigneeEvents(h)
		require.Len(t, events, 2)
		assert.Equal(t, "handed checklist item **Deploy the thing** back to **@actor** after it was unblocked", events[1].Summary)
	})

	t.Run("restoring the whole checklist hands blocked tasks back and says so", func(t *testing.T) {
		h, _ := newBlockedByService(t)
		h.store.run.Checklists[0].Items[0].AssigneeID = "user1"
		require.NoError(t, blockBy(h, "member1"))

		require.NoError(t, h.svc.RestoreChecklist("run1", "user1", 0))

		assert.Equal(t, "user1", h.store.item().AssigneeID)
		require.Len(t, assigneeEvents(h), 2)
	})

	t.Run("leaves the assignee alone when the blocker already has the task", func(t *testing.T) {
		h, _ := newBlockedByService(t)
		h.store.run.Checklists[0].Items[0].AssigneeID = "member1"

		require.NoError(t, blockBy(h, "member1"))
		require.NoError(t, h.svc.ModifyCheckedState("run1", "member1", ChecklistItemStateInProgress, 0, 0))

		assert.Equal(t, "member1", h.store.item().AssigneeID)
		assert.Empty(t, assigneeEvents(h))
	})

	t.Run("leaves the assignee alone when nobody is named", func(t *testing.T) {
		h := newBlockedTaskService(t, itemWithState("item1", ChecklistItemStateInProgress))
		h.store.run.Checklists[0].Items[0].AssigneeID = "user1"

		require.NoError(t, block(h, "Waiting on vendor"))

		assert.Equal(t, "user1", h.store.item().AssigneeID)
		assert.Nil(t, h.store.item().BlockHandback)
	})

	t.Run("the previous assignee can still unblock a task locked to its assignee", func(t *testing.T) {
		h, _ := newBlockedByService(t)
		h.store.run.Checklists[0].Items[0].AssigneeID = "user1"
		h.store.run.Checklists[0].Items[0].AssigneeOnlyComplete = true
		require.NoError(t, blockBy(h, "member1"))

		require.NoError(t, h.svc.ModifyCheckedState("run1", "user1", ChecklistItemStateInProgress, 0, 0))

		assert.Equal(t, "user1", h.store.item().AssigneeID)
	})
}

func TestHandBackFromBlocker(t *testing.T) {
	t.Run("an owner role is resolved to the current owner", func(t *testing.T) {
		item := ChecklistItem{AssigneeID: "old-owner", AssigneeType: AssigneeTypeOwner, BlockedByUserIDs: []string{"member1"}}
		require.True(t, assignToBlocker(&item, 10))
		assert.Equal(t, AssigneeTypeSpecificUser, item.AssigneeType)

		require.True(t, handBackFromBlocker(&item, &PlaybookRun{OwnerUserID: "new-owner"}, 20))

		assert.Equal(t, "new-owner", item.AssigneeID)
		assert.Equal(t, AssigneeTypeOwner, item.AssigneeType)
		assert.Equal(t, int64(20), item.AssigneeModified)
	})

	t.Run("reassigning while blocked cancels the hand-back", func(t *testing.T) {
		item := ChecklistItem{AssigneeID: "user1", BlockedByUserIDs: []string{"member1"}}
		require.True(t, assignToBlocker(&item, 10))

		applyAssigneeUpdate(&item, "someone-else")

		assert.Nil(t, item.BlockHandback)
		assert.False(t, handBackFromBlocker(&item, &PlaybookRun{}, 20))
	})

	t.Run("a property role is resolved to the property's current user", func(t *testing.T) {
		item := ChecklistItem{AssigneeID: "userA", AssigneeType: AssigneeTypePropertyUser, AssigneePropertyFieldID: "playbook-field", BlockedByUserIDs: []string{"member1"}}
		require.True(t, assignToBlocker(&item, 10))

		field := PropertyField{}
		field.ID = "run-field"
		field.Attrs.ParentID = "playbook-field"
		run := &PlaybookRun{
			PropertyFields: []PropertyField{field},
			PropertyValues: []PropertyValue{{FieldID: "run-field", Value: []byte(`"userC"`)}},
		}
		require.True(t, handBackFromBlocker(&item, run, 20))

		assert.Equal(t, "userC", item.AssigneeID)
		assert.Equal(t, AssigneeTypePropertyUser, item.AssigneeType)
		assert.Equal(t, "playbook-field", item.AssigneePropertyFieldID)
	})

	t.Run("a property role keeps its user when the run's properties aren't loaded", func(t *testing.T) {
		item := ChecklistItem{AssigneeID: "userA", AssigneeType: AssigneeTypePropertyUser, AssigneePropertyFieldID: "field", BlockedByUserIDs: []string{"member1"}}
		require.True(t, assignToBlocker(&item, 10))

		require.True(t, handBackFromBlocker(&item, &PlaybookRun{}, 20))

		assert.Equal(t, "userA", item.AssigneeID)
	})
}
