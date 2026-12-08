// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package app

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/pluginapi"

	"github.com/mattermost/mattermost-plugin-playbooks/server/bot"
	"github.com/mattermost/mattermost-plugin-playbooks/server/metrics"
)

const (
	playbookCreatedWSEvent  = "playbook_created"
	playbookArchivedWSEvent = "playbook_archived"
	playbookRestoredWSEvent = "playbook_restored"
)

type playbookService struct {
	store            PlaybookStore
	poster           bot.Poster
	api              *pluginapi.Client
	auditor          Auditor
	metricsService   *metrics.Metrics
	propertyService  PropertyService
	conditionService ConditionService
}

type InsightsOpts struct {
	StartUnixMilli int64
	Page           int
	PerPage        int
}

// NewPlaybookService returns a new playbook service
func NewPlaybookService(store PlaybookStore, poster bot.Poster, api *pluginapi.Client, auditor Auditor, metricsService *metrics.Metrics, propertyService PropertyService, conditionService ConditionService) PlaybookService {
	return &playbookService{
		store:            store,
		poster:           poster,
		api:              api,
		auditor:          auditor,
		metricsService:   metricsService,
		propertyService:  propertyService,
		conditionService: conditionService,
	}
}

func (s *playbookService) Create(playbook Playbook, userID string) (string, error) {
	auditRec := s.auditor.MakeAuditRecord("createPlaybook", model.AuditStatusFail)
	defer s.auditor.LogAuditRec(auditRec)

	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterAuditableToAuditRec(auditRec, "playbook", playbook)

	if err := ValidateNewChannelOnlyMode(playbook.NewChannelOnly, playbook.ChannelMode); err != nil {
		auditRec.AddErrorDesc(err.Error())
		return "", err
	}

	playbook.CreateAt = model.GetMillis()
	playbook.UpdateAt = playbook.CreateAt

	if err := s.checkRunNumberPrefixUnique(playbook.TeamID, playbook.RunNumberPrefix, ""); err != nil {
		return "", err
	}

	// Perform the actual operation
	newID, err := s.store.Create(playbook)
	if err != nil {
		auditRec.AddErrorDesc(err.Error())
		return "", err
	}
	playbook.ID = newID

	s.poster.PublishWebsocketEventToTeamReliable(playbookCreatedWSEvent, map[string]interface{}{
		"teamID": playbook.TeamID,
	}, playbook.TeamID)

	if s.metricsService != nil {
		s.metricsService.IncrementPlaybookCreatedCount(1)
	}

	// Mark success and add result state
	auditRec.Success()
	auditRec.AddEventResultState(playbook)

	return newID, nil
}

// GetTeamPlaybookSchemeRoles returns the playbook role names the team's scheme assigns.
func (s *playbookService) GetTeamPlaybookSchemeRoles(teamID string) (PlaybookSchemeRoles, error) {
	return s.store.GetTeamPlaybookSchemeRoles(teamID)
}

func (s *playbookService) Import(data PlaybookImportData, userID string) (string, error) {
	auditRec := s.auditor.MakeAuditRecord("importPlaybook", model.AuditStatusFail)
	defer s.auditor.LogAuditRec(auditRec)

	playbook := data.Playbook
	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "numProperties", len(data.Properties))
	model.AddEventParameterToAuditRec(auditRec, "numConditions", len(data.Conditions))
	model.AddEventParameterAuditableToAuditRec(auditRec, "playbook", playbook)

	// Strip metric IDs on import (export omits them); prevents treating foreign IDs as in-playbook updates.
	for i := range playbook.Metrics {
		playbook.Metrics[i].ID = ""
	}

	condRefs := saveAndClearConditionRefs(&playbook)

	playbook.RunNumberPrefix = s.resolveImportRunNumberPrefix(playbook.TeamID, playbook.RunNumberPrefix, playbook.Title)

	newPlaybookID, err := s.Create(playbook, userID)
	if err != nil {
		auditRec.AddErrorDesc(err.Error())
		return "", err
	}
	playbook.ID = newPlaybookID

	if len(data.Properties) == 0 && len(data.Conditions) == 0 {
		auditRec.Success()
		auditRec.AddEventResultState(playbook)
		return newPlaybookID, nil
	}

	propResult := s.createPropertiesFromExport(newPlaybookID, data.Properties)

	if len(data.Conditions) > 0 && len(propResult.FieldMappings) > 0 {
		propertyMappings := &PropertyCopyResult{
			FieldMappings:  propResult.FieldMappings,
			OptionMappings: propResult.OptionMappings,
			CopiedFields:   propResult.CopiedFields,
		}

		conditionMapping, err := s.conditionService.CreateConditionsFromExport(newPlaybookID, data.Conditions, propertyMappings)
		if err != nil {
			auditRec.AddErrorDesc("failed to create conditions from export: " + err.Error())
			return "", errors.Wrap(err, "failed to create conditions from export")
		}

		if len(conditionMapping) > 0 && len(condRefs) > 0 {
			updatedPlaybook, err := s.Get(newPlaybookID)
			if err != nil {
				auditRec.AddErrorDesc(err.Error())
				return "", errors.Wrap(err, "failed to get playbook for condition remapping")
			}

			remapChecklistConditions(&updatedPlaybook, conditionMapping, condRefs)

			if err := s.Update(updatedPlaybook, userID); err != nil {
				auditRec.AddErrorDesc(err.Error())
				return "", errors.Wrap(err, "failed to update playbook with remapped condition IDs")
			}
		}
	}

	auditRec.Success()
	auditRec.AddEventResultState(playbook)

	return newPlaybookID, nil
}

// GetPlaybookConditionsForExport retrieves all conditions for a playbook for export purposes.
func (s *playbookService) GetPlaybookConditionsForExport(playbookID string) ([]Condition, error) {
	result, err := s.conditionService.GetPlaybookConditions("", playbookID, 0, MaxConditionsPerPlaybook)
	if err != nil {
		return nil, err
	}
	return result.Items, nil
}

type exportedCondRef struct {
	checklistIdx    int
	itemIdx         int
	conditionID     string
	conditionAction ConditionAction
}

// saveAndClearConditionRefs extracts condition references from checklist items
// and clears them so the playbook can be created without dangling IDs.
func saveAndClearConditionRefs(playbook *Playbook) []exportedCondRef {
	var refs []exportedCondRef
	for i := range playbook.Checklists {
		for j := range playbook.Checklists[i].Items {
			if playbook.Checklists[i].Items[j].ConditionID != "" {
				refs = append(refs, exportedCondRef{
					checklistIdx:    i,
					itemIdx:         j,
					conditionID:     playbook.Checklists[i].Items[j].ConditionID,
					conditionAction: playbook.Checklists[i].Items[j].ConditionAction,
				})
			}
			playbook.Checklists[i].Items[j].ConditionID = ""
			playbook.Checklists[i].Items[j].ConditionAction = ""
		}
	}
	return refs
}

// remapChecklistConditions writes back condition IDs that were recreated during
// import, using the saved references from the original export.
func remapChecklistConditions(playbook *Playbook, conditionMapping map[string]*Condition, refs []exportedCondRef) {
	oldToNew := make(map[string]string, len(conditionMapping))
	for oldID, newCond := range conditionMapping {
		oldToNew[oldID] = newCond.ID
	}

	for _, ref := range refs {
		if ref.checklistIdx >= len(playbook.Checklists) ||
			ref.itemIdx >= len(playbook.Checklists[ref.checklistIdx].Items) {
			logrus.WithFields(logrus.Fields{
				"checklist_idx":  ref.checklistIdx,
				"item_idx":       ref.itemIdx,
				"num_checklists": len(playbook.Checklists),
			}).Warn("checklist structure changed after create, skipping condition remap for item")
			continue
		}
		if newCondID, ok := oldToNew[ref.conditionID]; ok {
			playbook.Checklists[ref.checklistIdx].Items[ref.itemIdx].ConditionID = newCondID
			playbook.Checklists[ref.checklistIdx].Items[ref.itemIdx].ConditionAction = ref.conditionAction
		}
	}
}

type importPropertyResult struct {
	FieldMappings  map[string]string
	OptionMappings map[string]string
	CopiedFields   []PropertyField
}

// createPropertiesFromExport creates property fields on the target playbook from
// exported data, builds old->new ID mappings, and remaps ParentID references.
func (s *playbookService) createPropertiesFromExport(playbookID string, properties []ExportPropertyField) importPropertyResult {
	result := importPropertyResult{
		FieldMappings:  make(map[string]string),
		OptionMappings: make(map[string]string),
	}

	for _, exportProp := range properties {
		newField := PropertyField{
			PropertyField: model.PropertyField{
				Name: exportProp.Name,
				Type: exportProp.Type,
			},
			Attrs: exportProp.Attrs,
		}
		createdField, err := s.propertyService.ImportPropertyField(playbookID, newField)
		if err != nil {
			logrus.WithError(err).WithFields(logrus.Fields{
				"playbook_id":       playbookID,
				"property_name":     exportProp.Name,
				"original_field_id": exportProp.ID,
			}).Warn("failed to create property field during import, skipping")
			continue
		}
		result.FieldMappings[exportProp.ID] = createdField.ID
		result.CopiedFields = append(result.CopiedFields, *createdField)

		if createdField.SupportsOptions() {
			for j, oldOption := range exportProp.Attrs.Options {
				if j < len(createdField.Attrs.Options) {
					result.OptionMappings[oldOption.GetID()] = createdField.Attrs.Options[j].GetID()
				}
			}
		}
	}

	for i, field := range result.CopiedFields {
		if field.Attrs.ParentID != "" {
			if newParentID, ok := result.FieldMappings[field.Attrs.ParentID]; ok {
				result.CopiedFields[i].Attrs.ParentID = newParentID
				updatedField := result.CopiedFields[i]
				if _, err := s.propertyService.UpdatePropertyField(playbookID, updatedField); err != nil {
					result.CopiedFields[i].Attrs.ParentID = ""
					logrus.WithError(err).WithFields(logrus.Fields{
						"playbook_id":   playbookID,
						"field_id":      field.ID,
						"old_parent_id": field.Attrs.ParentID,
						"new_parent_id": newParentID,
					}).Warn("failed to remap ParentID on imported property field, cleared to avoid dangling ref")
				}
			}
		}
	}

	return result
}

func (s *playbookService) Get(id string) (Playbook, error) {
	return s.store.Get(id)
}

func (s *playbookService) GetActivePlaybooks() ([]Playbook, error) {
	return s.store.GetActivePlaybooks()
}

func (s *playbookService) GetPlaybooksForTeam(requesterInfo RequesterInfo, teamID string, opts PlaybookFilterOptions) (GetPlaybooksResults, error) {
	return s.store.GetPlaybooksForTeam(requesterInfo, teamID, opts)
}

func (s *playbookService) Update(playbook Playbook, userID string) error {
	auditRec := s.auditor.MakeAuditRecord("updatePlaybook", model.AuditStatusFail)
	defer s.auditor.LogAuditRec(auditRec)

	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterAuditableToAuditRec(auditRec, "playbook", playbook)

	if playbook.DeleteAt != 0 {
		err := errors.New("cannot update a playbook that is archived")
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	if err := ValidateNewChannelOnlyMode(playbook.NewChannelOnly, playbook.ChannelMode); err != nil {
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	playbook.UpdateAt = model.GetMillis()

	if err := s.checkRunNumberPrefixUnique(playbook.TeamID, playbook.RunNumberPrefix, playbook.ID); err != nil {
		return err
	}

	// Perform the actual operation
	if err := s.store.Update(playbook); err != nil {
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	// Mark success and add result state
	auditRec.Success()
	auditRec.AddEventResultState(playbook)

	return nil
}

func (s *playbookService) Archive(playbook Playbook, userID string) error {
	auditRec := s.auditor.MakeAuditRecord("archivePlaybook", model.AuditStatusFail)
	defer s.auditor.LogAuditRec(auditRec)

	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterAuditableToAuditRec(auditRec, "playbook", playbook)

	if playbook.ID == "" {
		err := errors.New("can't archive a playbook without an ID")
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	// Perform the actual operation
	if err := s.store.Archive(playbook.ID); err != nil {
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	if s.metricsService != nil {
		s.metricsService.IncrementPlaybookArchivedCount(1)
	}

	s.poster.PublishWebsocketEventToTeamReliable(playbookArchivedWSEvent, map[string]interface{}{
		"teamID": playbook.TeamID,
	}, playbook.TeamID)

	// Mark success and add result state
	auditRec.Success()
	auditRec.AddEventResultState(playbook)

	return nil
}

func (s *playbookService) Restore(playbook Playbook, userID string) error {
	auditRec := s.auditor.MakeAuditRecord("restorePlaybook", model.AuditStatusFail)
	defer s.auditor.LogAuditRec(auditRec)

	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterAuditableToAuditRec(auditRec, "playbook", playbook)

	if playbook.ID == "" {
		err := errors.New("can't restore a playbook without an ID")
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	if playbook.DeleteAt == 0 {
		// Already restored, mark as success
		auditRec.Success()
		auditRec.AddEventResultState(playbook)
		return nil
	}

	if err := s.checkRunNumberPrefixUnique(playbook.TeamID, playbook.RunNumberPrefix, playbook.ID); err != nil {
		return err
	}

	// Perform the actual operation
	if err := s.store.Restore(playbook.ID); err != nil {
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	if s.metricsService != nil {
		s.metricsService.IncrementPlaybookRestoredCount(1)
	}

	s.poster.PublishWebsocketEventToTeamReliable(playbookRestoredWSEvent, map[string]interface{}{
		"teamID": playbook.TeamID,
	}, playbook.TeamID)

	// Mark success and add result state
	auditRec.Success()
	auditRec.AddEventResultState(playbook)

	return nil
}

// AutoFollow method lets user to auto-follow all runs of a specific playbook
func (s *playbookService) AutoFollow(playbookID, userID string) error {
	if err := s.store.AutoFollow(playbookID, userID); err != nil {
		return errors.Wrapf(err, "user `%s` failed to auto-follow the playbook `%s`", userID, playbookID)
	}

	_, err := s.store.Get(playbookID)
	if err != nil {
		return errors.Wrap(err, "failed to retrieve playbook run")
	}
	return nil
}

// AddPlaybookMember adds a user as a member to a playbook. userID is the acting user.
func (s *playbookService) AddPlaybookMember(playbookID, memberID, userID string) error {
	auditRec := s.auditor.MakeAuditRecord("addPlaybookMember", model.AuditStatusFail)
	defer s.auditor.LogAuditRec(auditRec)

	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookID", playbookID)
	model.AddEventParameterToAuditRec(auditRec, "memberID", memberID)

	if err := s.store.AddPlaybookMember(playbookID, memberID); err != nil {
		auditRec.AddErrorDesc(err.Error())
		return errors.Wrap(err, "unable to add playbook member")
	}

	auditRec.Success()
	return nil
}

// RemovePlaybookMember removes a user from a playbook. userID is the acting user.
func (s *playbookService) RemovePlaybookMember(playbookID, memberID, userID string) error {
	auditRec := s.auditor.MakeAuditRecord("removePlaybookMember", model.AuditStatusFail)
	defer s.auditor.LogAuditRec(auditRec)

	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookID", playbookID)
	model.AddEventParameterToAuditRec(auditRec, "memberID", memberID)

	if err := s.store.RemovePlaybookMember(playbookID, memberID); err != nil {
		auditRec.AddErrorDesc(err.Error())
		return errors.Wrap(err, "unable to remove playbook member")
	}

	auditRec.Success()
	return nil
}

// AutoUnfollow method lets user to not auto-follow the newly created playbook runs
func (s *playbookService) AutoUnfollow(playbookID, userID string) error {
	if err := s.store.AutoUnfollow(playbookID, userID); err != nil {
		return errors.Wrapf(err, "user `%s` failed to auto-unfollow the playbook `%s`", userID, playbookID)
	}

	_, err := s.store.Get(playbookID)
	if err != nil {
		return errors.Wrap(err, "failed to retrieve playbook run")
	}
	return nil
}

// GetAutoFollows returns list of users who auto-follow a playbook
func (s *playbookService) GetAutoFollows(playbookID string) ([]string, error) {
	autoFollows, err := s.store.GetAutoFollows(playbookID)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to get auto-follows for the playbook `%s`", playbookID)
	}

	return autoFollows, nil
}

// Duplicate duplicates a playbook
func (s *playbookService) Duplicate(playbook Playbook, userID string) (string, error) {
	auditRec := s.auditor.MakeAuditRecord("duplicatePlaybook", model.AuditStatusFail)
	defer s.auditor.LogAuditRec(auditRec)

	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterAuditableToAuditRec(auditRec, "originalPlaybook", playbook)

	logrus.WithFields(logrus.Fields{
		"original_playbook_id": playbook.ID,
		"user_id":              userID,
	})

	newPlaybook := playbook.Clone()
	newPlaybook.ID = ""
	// Empty metric IDs if there are such. Otherwise, metrics will not be saved in the database.
	for i := range newPlaybook.Metrics {
		newPlaybook.Metrics[i].ID = ""
	}
	newPlaybook.Title = "Copy of " + playbook.Title

	// Clear prefix (per-team unique constraint) and template (may reference {SEQ} or property fields with new IDs).
	// Locked travels with the template it locks, so it's cleared too — otherwise a duplicate
	// could inherit locked=true against an empty template.
	newPlaybook.RunNumberPrefix = ""
	newPlaybook.NextRunNumber = 0
	newPlaybook.ChannelNameTemplate = ""
	newPlaybook.ChannelNameTemplateLocked = false

	// On duplicating, make the current user the administrator.
	newPlaybook.Members = []PlaybookMember{{
		UserID: userID,
		Roles:  []string{PlaybookRoleMember, PlaybookRoleAdmin},
	}}

	// Create the playbook FIRST so it exists before we create properties/conditions
	playbookID, err := s.Create(newPlaybook, userID)
	if err != nil {
		auditRec.AddErrorDesc(err.Error())
		return "", err
	}
	newPlaybook.ID = playbookID

	// Copy property fields from the original playbook to the new playbook AFTER creating it
	propertyMappings, err := s.propertyService.CopyPlaybookPropertiesToPlaybook(playbook.ID, playbookID)
	if err != nil {
		logrus.WithError(err).WithFields(logrus.Fields{
			"original_playbook_id": playbook.ID,
			"new_playbook_id":      playbookID,
		}).Warn("failed to copy property fields to duplicated playbook - skipping condition copying since conditions require valid property field mappings")
	}

	// Copy conditions from the original playbook to the new playbook AFTER creating it
	var conditionMapping map[string]*Condition
	if propertyMappings != nil {
		conditionMapping, err = s.conditionService.CopyPlaybookConditionsToPlaybook(playbook.ID, playbookID, propertyMappings)
		if err != nil {
			logrus.WithError(err).WithFields(logrus.Fields{
				"original_playbook_id": playbook.ID,
				"new_playbook_id":      playbookID,
			}).Warn("failed to copy conditions to duplicated playbook - playbook will be created without conditions and condition-based checklist items may not work correctly")
		}
	}

	// Update checklist items to reference the new field and condition IDs
	needsUpdate := (propertyMappings != nil && len(propertyMappings.FieldMappings) > 0) || len(conditionMapping) > 0
	if needsUpdate {
		newPlaybook, err = s.Get(playbookID)
		if err != nil {
			logrus.WithError(err).WithFields(logrus.Fields{
				"playbook_id": playbookID,
			}).Error("failed to get newly created playbook for updating field and condition IDs")
			auditRec.AddErrorDesc(err.Error())
			return "", err
		}

		if propertyMappings != nil {
			remapAssigneePropertyFieldIDs(newPlaybook.Checklists, propertyMappings.FieldMappings)
		}
		if len(conditionMapping) > 0 {
			newPlaybook.SwapConditionIDs(conditionMapping)
		}

		if err := s.Update(newPlaybook, userID); err != nil {
			logrus.WithError(err).WithFields(logrus.Fields{
				"playbook_id": playbookID,
			}).Error("failed to update playbook with new field and condition IDs")
			auditRec.AddErrorDesc(err.Error())
			return "", err
		}
	}

	// Mark success and add result state
	auditRec.Success()
	auditRec.AddEventResultState(newPlaybook)

	return playbookID, nil
}

// get top playbooks for teams
func (s *playbookService) GetTopPlaybooksForTeam(teamID, userID string, opts *InsightsOpts) (*PlaybooksInsightsList, error) {
	permissionFlag, err := licenseAndGuestCheck(s, userID, false)
	if err != nil {
		return nil, err
	}
	if !permissionFlag {
		return nil, errors.New("User cannot access playbooks insights")
	}

	return s.store.GetTopPlaybooksForTeam(teamID, userID, opts)
}

// get top playbooks for users
func (s *playbookService) GetTopPlaybooksForUser(teamID, userID string, opts *InsightsOpts) (*PlaybooksInsightsList, error) {
	permissionFlag, err := licenseAndGuestCheck(s, userID, true)
	if err != nil {
		return nil, err
	}
	if !permissionFlag {
		return nil, errors.New("User cannot access playbooks insights")
	}

	return s.store.GetTopPlaybooksForUser(teamID, userID, opts)
}

func licenseAndGuestCheck(s *playbookService, userID string, isMyInsights bool) (bool, error) {
	licenseError := errors.New("invalid license/authorization to use insights API")
	guestError := errors.New("Guests aren't authorized to use insights API")
	lic := s.api.System.GetLicense()

	user, err := s.api.User.Get(userID)
	if err != nil {
		return false, err
	}

	if user.IsGuest() {
		return false, guestError
	}

	if lic == nil && !isMyInsights {
		return false, licenseError
	}

	if !isMyInsights && (lic.SkuShortName != model.LicenseShortSkuProfessional && lic.SkuShortName != model.LicenseShortSkuEnterprise) {
		return false, licenseError
	}

	return true, nil
}

// CreatePropertyField creates a property field for a playbook and bumps the playbook's updated_at
func (s *playbookService) CreatePropertyField(playbookID string, propertyField PropertyField) (*PropertyField, error) {
	createdField, err := s.propertyService.CreatePropertyField(playbookID, propertyField)
	if err != nil {
		return nil, err
	}

	if err := s.store.BumpPlaybookUpdatedAt(playbookID); err != nil {
		return nil, errors.Wrap(err, "failed to bump playbook timestamp")
	}

	return createdField, nil
}

// UpdatePropertyField updates a property field for a playbook and bumps the playbook's updated_at
func (s *playbookService) UpdatePropertyField(playbookID string, propertyField PropertyField) (*PropertyField, error) {
	updatedField, err := s.propertyService.UpdatePropertyField(playbookID, propertyField)
	if err != nil {
		return nil, err
	}

	if err := s.store.BumpPlaybookUpdatedAt(playbookID); err != nil {
		return nil, errors.Wrap(err, "failed to bump playbook timestamp")
	}

	return updatedField, nil
}

// DeletePropertyField deletes a property field for a playbook and bumps the playbook's updated_at
func (s *playbookService) DeletePropertyField(playbookID, propertyID string) error {
	if err := s.propertyService.DeletePropertyField(playbookID, propertyID); err != nil {
		return err
	}

	if err := s.store.BumpPlaybookUpdatedAt(playbookID); err != nil {
		return errors.Wrap(err, "failed to bump playbook timestamp")
	}

	return nil
}

// ReorderPropertyFields reorders property fields for a playbook and bumps the playbook's updated_at
func (s *playbookService) ReorderPropertyFields(playbookID, fieldID string, targetPosition int) ([]PropertyField, error) {
	reorderedFields, err := s.propertyService.ReorderPropertyFields(playbookID, fieldID, targetPosition)
	if err != nil {
		return nil, err
	}

	if err := s.store.BumpPlaybookUpdatedAt(playbookID); err != nil {
		return nil, errors.Wrap(err, "failed to bump playbook timestamp")
	}

	return reorderedFields, nil
}

// checkRunNumberPrefixUnique returns ErrDuplicateEntry if prefix is already used by another
// active playbook in teamID. Pass excludeID = "" when creating a new playbook.
func (s *playbookService) checkRunNumberPrefixUnique(teamID, prefix, excludeID string) error {
	if prefix == "" {
		return nil
	}
	used, err := s.store.IsRunNumberPrefixUsed(teamID, prefix, excludeID)
	if err != nil {
		return errors.Wrapf(err, "failed to check run number prefix uniqueness for team %s, prefix %q", teamID, prefix)
	}
	if used {
		return ErrDuplicateEntry
	}
	return nil
}

// ValidateRunNumberPrefixUnique exposes checkRunNumberPrefixUnique for REST PATCH.
func (s *playbookService) ValidateRunNumberPrefixUnique(teamID, prefix, excludeID string) error {
	return s.checkRunNumberPrefixUnique(teamID, prefix, excludeID)
}

// maxImportPrefixSuffixAttempts caps the "-N" suffixes tried below.
const maxImportPrefixSuffixAttempts = 50

// resolveImportRunNumberPrefix suffixes prefix (e.g. "-2") if it collides with an existing
// playbook in teamID, instead of failing the import or silently dropping the prefix.
func (s *playbookService) resolveImportRunNumberPrefix(teamID, prefix, playbookTitle string) string {
	if prefix == "" {
		return prefix
	}

	if err := s.checkRunNumberPrefixUnique(teamID, prefix, ""); err == nil {
		return prefix
	} else if !errors.Is(err, ErrDuplicateEntry) {
		// Couldn't determine uniqueness (e.g. store error); leave the prefix as-is and let
		// Create's own check surface the error.
		return prefix
	}

	for n := 2; n <= maxImportPrefixSuffixAttempts; n++ {
		suffix := fmt.Sprintf("-%d", n)
		base := prefix
		if len(base)+len(suffix) > MaxRunNumberPrefixLength {
			base = base[:MaxRunNumberPrefixLength-len(suffix)]
		}
		candidate := base + suffix

		if err := s.checkRunNumberPrefixUnique(teamID, candidate, ""); err == nil {
			logrus.WithFields(logrus.Fields{
				"team_id":         teamID,
				"playbook_title":  playbookTitle,
				"original_prefix": prefix,
				"resolved_prefix": candidate,
			}).Warn("run number prefix collided with an existing playbook on import, using a suffixed variant instead")
			return candidate
		}
	}

	logrus.WithFields(logrus.Fields{
		"team_id":         teamID,
		"playbook_title":  playbookTitle,
		"original_prefix": prefix,
	}).Warn("could not find a unique run number prefix variant on import after exhausting attempts, clearing prefix")
	return ""
}

func (s *playbookService) IncrementRunNumber(playbookID string) (int64, error) {
	n, err := s.store.IncrementRunNumber(playbookID)
	if err != nil {
		return 0, errors.Wrap(err, "playbook_service.IncrementRunNumber")
	}
	return n, nil
}

func (s *playbookService) UpdateChannelNameTemplateIfUnchanged(playbookID, oldTemplate, newTemplate string) (bool, error) {
	return s.store.UpdateChannelNameTemplateIfUnchanged(playbookID, oldTemplate, newTemplate)
}

func (s *playbookService) GetChecklistsJSON(playbookID string) ([]byte, error) {
	return s.store.GetChecklistsJSON(playbookID)
}

func (s *playbookService) UpdateChecklistsIfUnchanged(playbookID string, oldChecklistsJSON, newChecklistsJSON []byte) (bool, error) {
	return s.store.UpdateChecklistsIfUnchanged(playbookID, oldChecklistsJSON, newChecklistsJSON)
}

const checklistRewriteAttempts = 3

// RenamePropertyField updates a property field and, when its name changes, rewrites checklist slash commands.
// The bool reports whether the rewrite was stored.
func (s *playbookService) RenamePropertyField(playbookID, oldName string, propertyField PropertyField) (*PropertyField, bool, error) {
	rewritten := false
	var oldJSON, newJSON []byte
	if oldName != propertyField.Name {
		var err error
		rewritten, oldJSON, newJSON, err = s.compareAndSetChecklistCommands(playbookID, oldName, propertyField.Name)
		if err != nil {
			return nil, false, err
		}
	}

	updatedField, err := s.UpdatePropertyField(playbookID, propertyField)
	if err != nil {
		if rewritten {
			reverted, revertErr := s.store.UpdateChecklistsIfUnchanged(playbookID, newJSON, oldJSON)
			if revertErr != nil || !reverted {
				logrus.WithError(revertErr).WithFields(logrus.Fields{
					"playbook_id": playbookID,
					"reverted":    reverted,
				}).Warn("failed to revert checklist commands after failed field rename")
			}
		}
		return nil, false, err
	}
	return updatedField, rewritten, nil
}

// compareAndSetChecklistCommands rewrites {oldName} and stores it if the checklist JSON is unchanged.
// A lost compare-and-set is retried. The rename still proceeds when every attempt loses.
func (s *playbookService) compareAndSetChecklistCommands(playbookID, oldName, newName string) (bool, []byte, []byte, error) {
	fields := logrus.Fields{
		"playbook_id": playbookID,
		"old_name":    oldName,
		"new_name":    newName,
	}
	for attempt := 1; attempt <= checklistRewriteAttempts; attempt++ {
		raw, err := s.store.GetChecklistsJSON(playbookID)
		if err != nil {
			return false, nil, nil, err
		}
		encoded, ok, err := rewrittenChecklistsJSON(playbookID, raw, oldName, newName)
		if err != nil {
			return false, nil, nil, err
		}
		if !ok {
			return false, nil, nil, nil
		}
		updated, updateErr := s.store.UpdateChecklistsIfUnchanged(playbookID, raw, encoded)
		if errors.Is(updateErr, ErrChecklistJSONTooLong) {
			logrus.WithError(updateErr).WithFields(fields).Warn("checklist command rewrite exceeds the json size limit; skipping")
			return false, nil, nil, nil
		}
		if updateErr != nil {
			return false, nil, nil, updateErr
		}
		if updated {
			return true, raw, encoded, nil
		}
		if attempt == checklistRewriteAttempts {
			logrus.WithFields(fields).Warn("checklist command rewrite lost compare-and-set; skipping")
		}
	}
	return false, nil, nil, nil
}

// rewrittenChecklistsJSON returns checklist JSON with {oldName} rewritten to {newName}.
// ok is false when there is nothing to write: the name is absent, the JSON cannot be parsed,
// or the rewritten document would exceed the stored size limit. Those cases leave the commands
// unchanged so the field rename can still proceed.
func rewrittenChecklistsJSON(playbookID string, raw []byte, oldName, newName string) ([]byte, bool, error) {
	if len(raw) == 0 || string(raw) == "null" || oldName == "" {
		return nil, false, nil
	}
	// Always decode. A search of the raw text misses names JSON escaped (&, <, >)
	// and names that match only under Unicode case folding.
	var checklists []Checklist
	if err := json.Unmarshal(raw, &checklists); err != nil {
		logrus.WithError(err).WithFields(logrus.Fields{
			"playbook_id": playbookID,
			"old_name":    oldName,
		}).Warn("checklist json could not be parsed; skipping slash command rewrite")
		return nil, false, nil
	}
	if !rewriteChecklistCommands(checklists, oldName, newName) {
		return nil, false, nil
	}
	encoded, err := json.Marshal(checklists)
	if err != nil {
		return nil, false, errors.Wrap(err, "failed to marshal playbook checklists")
	}
	if len(encoded) > MaxChecklistJSONLength {
		logrus.WithFields(logrus.Fields{
			"playbook_id": playbookID,
			"old_name":    oldName,
			"new_name":    newName,
			"json_bytes":  len(encoded),
		}).Warn("rewritten checklist json exceeds the size limit; skipping slash command rewrite")
		return nil, false, nil
	}
	return encoded, true, nil
}

func (s *playbookService) UpdateChannelNameTemplate(playbookID, template, userID string) error {
	auditRec := s.auditor.MakeAuditRecord("updateChannelNameTemplate", model.AuditStatusFail)
	defer s.auditor.LogAuditRec(auditRec)
	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookID", playbookID)

	if err := ValidateChannelNameTemplate(template); err != nil {
		return errors.Wrap(ErrMalformedPlaybookRun, err.Error())
	}

	fields, err := s.propertyService.GetPropertyFields(playbookID)
	if err != nil {
		return err
	}

	if unknown := ValidateTemplate(template, ResolveOptions{Fields: fields}); len(unknown) > 0 {
		return errors.Wrapf(ErrMalformedPlaybookRun, "channel name template references unknown field(s): %s", strings.Join(unknown, ", "))
	}

	if err := s.store.UpdateChannelNameTemplate(playbookID, template); err != nil {
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	auditRec.Success()
	return nil
}

func (s *playbookService) UpdateChannelNameTemplateLocked(playbookID string, templateLocked bool, userID string) error {
	auditRec := s.auditor.MakeAuditRecord("updateChannelNameTemplateLocked", model.AuditStatusFail)
	defer s.auditor.LogAuditRec(auditRec)
	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookID", playbookID)

	if err := s.store.UpdateChannelNameTemplateLocked(playbookID, templateLocked); err != nil {
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	auditRec.Success()
	return nil
}

func (s *playbookService) UpdateRunNumberPrefix(playbookID, prefix, userID string) error {
	auditRec := s.auditor.MakeAuditRecord("updateRunNumberPrefix", model.AuditStatusFail)
	defer s.auditor.LogAuditRec(auditRec)
	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookID", playbookID)

	prefix = NormalizeRunNumberPrefix(prefix)
	if err := ValidateRunNumberPrefix(prefix); err != nil {
		return errors.Wrap(ErrMalformedPlaybookRun, err.Error())
	}

	playbook, err := s.store.Get(playbookID)
	if err != nil {
		return err
	}

	if playbook.RunNumberPrefix == prefix {
		auditRec.Success()
		return nil
	}

	if err := s.checkRunNumberPrefixUnique(playbook.TeamID, prefix, playbookID); err != nil {
		return err
	}

	if err := s.store.UpdateRunNumberPrefix(playbookID, prefix); err != nil {
		return err
	}

	auditRec.Success()
	return nil
}

// GraphqlUpdate applies a partial field update using a setmap.
// userID is the acting user and is recorded on the audit record.
func (s *playbookService) GraphqlUpdate(id string, setmap map[string]interface{}, userID string) error {
	if len(setmap) == 0 {
		return nil
	}

	auditRec := s.auditor.MakeAuditRecord("graphqlUpdatePlaybook", model.AuditStatusFail)
	defer s.auditor.LogAuditRec(auditRec)
	model.AddEventParameterToAuditRec(auditRec, "userID", userID)
	model.AddEventParameterToAuditRec(auditRec, "playbookID", id)

	fieldNames := make([]string, 0, len(setmap))
	for fieldName := range setmap {
		fieldNames = append(fieldNames, fieldName)
	}
	model.AddEventParameterToAuditRec(auditRec, "fieldsUpdated", strings.Join(fieldNames, ","))

	setmap["UpdateAt"] = model.GetMillis()

	if err := s.store.GraphqlUpdate(id, setmap); err != nil {
		auditRec.AddErrorDesc(err.Error())
		return err
	}

	auditRec.Success()
	return nil
}
