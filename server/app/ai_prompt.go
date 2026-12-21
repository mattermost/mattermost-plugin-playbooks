// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package app

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
)

// MaxAIPromptRunes is the longest AI prompt a checklist item can carry.
const MaxAIPromptRunes = 4000

// ErrAIPromptTooLong occurs when a checklist item's AI prompt exceeds MaxAIPromptRunes.
var ErrAIPromptTooLong = errors.Errorf("the AI prompt can't be longer than %d characters", MaxAIPromptRunes)

// ValidateChecklistItemAIPrompt rejects an AI prompt that is too long.
func ValidateChecklistItemAIPrompt(prompt string) error {
	if utf8.RuneCountInString(prompt) > MaxAIPromptRunes {
		return ErrAIPromptTooLong
	}
	return nil
}

// StoredAIPrompts returns the AI prompt of every stored checklist item, keyed by item ID. It reads
// nothing else, so stored data a full decode would reject can't block a write.
func StoredAIPrompts(checklistsJSON []byte) (map[string]string, error) {
	var checklists []struct {
		Items []struct {
			ID       string `json:"id"`
			AIPrompt string `json:"ai_prompt"`
		} `json:"items"`
	}
	if len(checklistsJSON) > 0 {
		if err := json.Unmarshal(checklistsJSON, &checklists); err != nil {
			return nil, errors.Wrap(err, "failed to decode stored AI prompts")
		}
	}

	prompts := map[string]string{}
	for _, checklist := range checklists {
		for _, item := range checklist.Items {
			if item.ID != "" {
				prompts[item.ID] = item.AIPrompt
			}
		}
	}
	return prompts, nil
}

// RestoreAIPrompts sets each already stored item back to its stored AI prompt, for writes that
// don't change prompts and may carry a stale copy. Items that aren't stored yet keep theirs.
func RestoreAIPrompts(stored map[string]string, checklists []Checklist) {
	for i := range checklists {
		for j := range checklists[i].Items {
			item := &checklists[i].Items[j]
			if prompt, ok := stored[item.ID]; ok {
				item.AIPrompt = prompt
			}
		}
	}
}

// SetChecklistItemAIPrompt sets the AI prompt of the playbook checklist item with the given ID.
func (s *playbookService) SetChecklistItemAIPrompt(playbookID, itemID, prompt, userID string) error {
	auditRec := s.auditor.MakeAuditRecord("setPlaybookChecklistItemAIPrompt", model.AuditStatusFail)
	defer s.auditor.LogAuditRec(auditRec)
	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookID", playbookID)
	model.AddEventParameterToAuditRec(auditRec, "itemID", itemID)

	if err := ValidateChecklistItemAIPrompt(prompt); err != nil {
		return err
	}

	playbook, err := s.store.Get(playbookID)
	if err != nil {
		return errors.Wrap(err, "failed to get playbook")
	}
	if playbook.DeleteAt != 0 {
		return errors.New("cannot update a playbook that is archived")
	}

	// Compare-and-set so a concurrent editor save is neither lost nor overwritten.
	for attempt := 1; attempt <= checklistRewriteAttempts; attempt++ {
		raw, err := s.store.GetChecklistsJSON(playbookID)
		if err != nil {
			return errors.Wrap(err, "failed to get playbook checklists")
		}
		var checklists []Checklist
		if err = json.Unmarshal(raw, &checklists); err != nil {
			return errors.Wrap(err, "failed to decode playbook checklists")
		}
		if !setItemAIPrompt(checklists, itemID, prompt) {
			return errors.Wrapf(ErrNotFound, "checklist item %s not found in playbook %s", itemID, playbookID)
		}
		encoded, err := json.Marshal(checklists)
		if err != nil {
			return errors.Wrap(err, "failed to encode playbook checklists")
		}
		updated, err := s.store.UpdateChecklistsIfUnchanged(playbookID, raw, encoded)
		if err != nil {
			return errors.Wrap(err, "failed to update playbook checklists")
		}
		if updated {
			auditRec.Success()
			return nil
		}
	}
	return errors.New("the playbook changed while saving the AI prompt; try again")
}

func setItemAIPrompt(checklists []Checklist, itemID, prompt string) bool {
	for i := range checklists {
		for j := range checklists[i].Items {
			if checklists[i].Items[j].ID == itemID {
				checklists[i].Items[j].AIPrompt = prompt
				return true
			}
		}
	}
	return false
}

// SetAIPromptToChecklistItem sets the AI prompt of a run checklist item.
func (s *PlaybookRunServiceImpl) SetAIPromptToChecklistItem(playbookRunID, userID string, checklistNumber, itemNumber int, prompt string) error {
	if err := ValidateChecklistItemAIPrompt(prompt); err != nil {
		return err
	}

	target := newChecklistTarget(checklistNumber, itemNumber)
	return retryIfRunChanged(func() error {
		playbookRunToModify, checklistNumber, itemNumber, err := s.checklistItemTargetVerify(playbookRunID, target)
		if err != nil {
			return err
		}

		var originalRun *PlaybookRun
		if s.configService.IsIncrementalUpdatesEnabled() {
			originalRun = playbookRunToModify.Clone()
		}

		item := &playbookRunToModify.Checklists[checklistNumber].Items[itemNumber]
		item.AIPrompt = prompt
		updateChecklistAndItemTimestamp(&playbookRunToModify.Checklists[checklistNumber], item, 0)

		if playbookRunToModify, err = s.store.UpdatePlaybookRunIfUnchanged(playbookRunToModify); err != nil {
			return errors.Wrapf(err, "failed to update playbook run")
		}

		s.sendPlaybookRunObjectUpdatedWS(playbookRunID, originalRun, playbookRunToModify)
		return nil
	})
}

// ResolveChecklistItemAIPrompt returns a run checklist item's AI prompt with its {variables}
// filled in from the run. Variables without a value are left as written.
func (s *PlaybookRunServiceImpl) ResolveChecklistItemAIPrompt(playbookRunID string, checklistNumber, itemNumber int) (string, error) {
	run, err := s.GetPlaybookRun(playbookRunID)
	if err != nil {
		return "", errors.Wrap(err, "failed to get playbook run")
	}
	if !IsValidChecklistItemIndex(run.Checklists, checklistNumber, itemNumber) {
		return "", errors.Wrap(ErrNotFound, "invalid checklist item indices")
	}

	prompt := run.Checklists[checklistNumber].Items[itemNumber].AIPrompt
	if strings.TrimSpace(prompt) == "" {
		return "", errors.Wrap(ErrNotFound, "no AI prompt associated with this checklist item")
	}

	var values map[string]json.RawMessage
	if s.licenseChecker != nil && s.licenseChecker.PlaybookAttributesAllowed() {
		raw := make(map[string]json.RawMessage, len(run.PropertyValues))
		for _, value := range run.PropertyValues {
			raw[value.FieldID] = value.Value
		}
		values = s.sanitizePropertyValues(run.PropertyFields, raw, logrus.WithField("playbook_run_id", run.ID))
	}

	resolved, _ := s.resolveRunTemplate(prompt, run, run.SequentialID, run.PropertyFields, values)
	return resolved, nil
}
