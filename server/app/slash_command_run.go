// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package app

import (
	"encoding/json"
	"strings"

	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"github.com/mattermost/mattermost/server/public/model"
)

// resolveSlashCommandForRun substitutes run-name variables and summary $VARIABLES in a checklist command.
func (s *PlaybookRunServiceImpl) resolveSlashCommandForRun(command string, run *PlaybookRun) (string, error) {
	if run == nil {
		return "", errors.New("playbook run is required")
	}

	fields := run.PropertyFields
	licensed := s.licenseChecker != nil && s.licenseChecker.PlaybookAttributesAllowed()
	if !licensed && strings.Contains(command, "{") {
		loaded, err := s.propertyService.GetRunPropertyFields(run.ID)
		if err != nil {
			return "", errors.Wrap(err, "failed to load run property fields for slash command")
		}
		fields = loaded
	}

	var sanitized map[string]json.RawMessage
	if licensed {
		valuesMap := make(map[string]json.RawMessage, len(run.PropertyValues))
		for _, value := range run.PropertyValues {
			valuesMap[value.FieldID] = value.Value
		}
		logger := logrus.WithField("playbook_run_id", run.ID)
		sanitized = s.sanitizePropertyValues(fields, valuesMap, logger)
	}

	format := s.makeSlashCommandFormatFunc()
	users := map[string]slashCommandValue{}
	userErrs := map[string]struct{}{}

	lookup := func(name string) (slashCommandValue, bool, error) {
		trimmed := strings.TrimSpace(name)
		field := findPropertyFieldByName(fields, trimmed)
		if isSystemToken(trimmed) && (field == nil || !isFieldOverridableToken(trimmed)) {
			return s.slashCommandSystemToken(run, trimmed, users, userErrs)
		}
		if field == nil {
			return slashCommandValue{}, false, nil
		}
		if !licensed {
			return slashCommandValue{}, true, slashCommandVariableErrorf("Playbook attributes require a license; {%s} was not substituted and the command was not run.", trimmed)
		}
		raw, ok := sanitized[field.ID]
		if !ok || len(raw) == 0 || string(raw) == "null" {
			return slashCommandValue{}, true, nil
		}
		value, err := format(field, raw)
		if err != nil {
			return slashCommandValue{}, true, err
		}
		if len(value.Elements) == 0 {
			return slashCommandValue{}, true, nil
		}
		return value, true, nil
	}

	return resolveSlashCommand(command, slashCommandVars{
		Lookup: lookup,
		Dollar: slashCommandDollarVars(run.Summary),
	})
}

// validateRunCommand rejects a new or changed run command whose trigger contains a known name.
// An unlicensed run does not carry property fields, so a command that contains '{' is checked
// against the stored field names. Values are not loaded.
func (s *PlaybookRunServiceImpl) validateRunCommand(run *PlaybookRun, command string) error {
	if run == nil {
		return nil
	}
	if _, unchanged := ChecklistCommandSet(run.Checklists)[command]; unchanged {
		return nil
	}
	fields := run.PropertyFields
	licensed := s.licenseChecker != nil && s.licenseChecker.PlaybookAttributesAllowed()
	if !licensed && strings.Contains(command, "{") {
		loaded, err := s.propertyService.GetRunPropertyFields(run.ID)
		if err != nil {
			return errors.Wrap(err, "failed to load run property fields for slash command validation")
		}
		fields = loaded
	}
	return ValidateChecklistItemCommand(command, nil, SlashCommandKnownNames(fields))
}

func findPropertyFieldByName(fields []PropertyField, name string) *PropertyField {
	for i := range fields {
		if strings.EqualFold(strings.TrimSpace(fields[i].Name), name) {
			return &fields[i]
		}
	}
	return nil
}

func (s *PlaybookRunServiceImpl) slashCommandSystemToken(run *PlaybookRun, name string, cache map[string]slashCommandValue, errs map[string]struct{}) (slashCommandValue, bool, error) {
	switch strings.ToUpper(name) {
	case "SEQ":
		if run.SequentialID == "" {
			return slashCommandValue{}, true, nil
		}
		return slashCommandValue{Elements: []string{run.SequentialID}}, true, nil
	case "OWNER":
		value, err := s.slashCommandUsername(run.OwnerUserID, name, cache, errs)
		if err != nil {
			return slashCommandValue{}, true, err
		}
		return value, true, nil
	case "CREATOR":
		value, err := s.slashCommandUsername(run.ReporterUserID, name, cache, errs)
		if err != nil {
			return slashCommandValue{}, true, err
		}
		return value, true, nil
	case "RUN_DATE":
		var creator *model.User
		if run.ReporterUserID != "" {
			if user, err := s.pluginAPI.User.Get(run.ReporterUserID); err == nil {
				creator = user
			}
		}
		return slashCommandValue{Elements: []string{formatRunDate(run.CreateAt, creator)}}, true, nil
	default:
		// PROPERTY_USER is reserved and never resolved.
		return slashCommandValue{}, true, nil
	}
}

func (s *PlaybookRunServiceImpl) slashCommandUsername(userID, token string, cache map[string]slashCommandValue, errs map[string]struct{}) (slashCommandValue, error) {
	if userID == "" {
		return slashCommandValue{}, slashCommandVariableErrorf("Variable {%s} has no value", token)
	}
	if _, ok := errs[userID]; ok {
		return slashCommandValue{}, slashCommandVariableErrorf("Variable {%s} could not be resolved to a username", token)
	}
	if value, ok := cache[userID]; ok {
		return value, nil
	}
	user, err := s.pluginAPI.User.Get(userID)
	if err != nil || user == nil || user.DeleteAt != 0 || user.Username == "" {
		errs[userID] = struct{}{}
		return slashCommandValue{}, slashCommandVariableErrorf("Variable {%s} could not be resolved to a username", token)
	}
	value := slashCommandValue{Elements: []string{"@" + user.Username}, TrustedMention: true}
	cache[userID] = value
	return value, nil
}

// makeSlashCommandFormatFunc formats property values as slash-command arguments.
// User fields become @username. A failed lookup or an option id that no longer exists is an error.
// The closure caches user lookups and is not safe for concurrent use.
func (s *PlaybookRunServiceImpl) makeSlashCommandFormatFunc() func(*PropertyField, json.RawMessage) (slashCommandValue, error) {
	cache := map[string]string{}
	failed := map[string]struct{}{}
	lookupUser := func(userID, fieldName string) (string, error) {
		if userID == "" {
			return "", slashCommandVariableErrorf("Variable {%s} has no value", fieldName)
		}
		if _, ok := failed[userID]; ok {
			return "", slashCommandVariableErrorf("Variable {%s} could not be resolved to a username", fieldName)
		}
		if username, ok := cache[userID]; ok {
			return username, nil
		}
		user, err := s.pluginAPI.User.Get(userID)
		if err != nil || user == nil || user.DeleteAt != 0 || user.Username == "" {
			failed[userID] = struct{}{}
			return "", slashCommandVariableErrorf("Variable {%s} could not be resolved to a username", fieldName)
		}
		cache[userID] = user.Username
		return user.Username, nil
	}

	return func(field *PropertyField, raw json.RawMessage) (slashCommandValue, error) {
		if field == nil {
			return slashCommandValue{}, nil
		}
		switch field.Type {
		case model.PropertyFieldTypeUser:
			var userID string
			if err := json.Unmarshal(raw, &userID); err != nil || userID == "" {
				return slashCommandValue{}, nil
			}
			username, err := lookupUser(userID, field.Name)
			if err != nil {
				return slashCommandValue{}, err
			}
			return slashCommandValue{Elements: []string{"@" + username}, TrustedMention: true}, nil
		case model.PropertyFieldTypeMultiuser:
			var userIDs []string
			if err := json.Unmarshal(raw, &userIDs); err != nil || len(userIDs) == 0 {
				return slashCommandValue{}, nil
			}
			elements := make([]string, 0, len(userIDs))
			for _, userID := range userIDs {
				username, err := lookupUser(userID, field.Name)
				if err != nil {
					return slashCommandValue{}, err
				}
				elements = append(elements, "@"+username)
			}
			return slashCommandValue{Elements: elements, TrustedMention: true}, nil
		case model.PropertyFieldTypeSelect:
			name, empty, err := slashCommandOptionName(field, raw)
			if err != nil || empty {
				return slashCommandValue{}, err
			}
			return slashCommandValue{Elements: []string{name}}, nil
		case model.PropertyFieldTypeMultiselect:
			names, err := slashCommandOptionNames(field, raw)
			if err != nil || len(names) == 0 {
				return slashCommandValue{}, err
			}
			return slashCommandValue{Elements: names}, nil
		default:
			formatted, empty := DefaultFormatPropertyValue(field, raw)
			if empty {
				return slashCommandValue{}, nil
			}
			return slashCommandValue{Elements: []string{formatted}}, nil
		}
	}
}

func slashCommandOptionName(field *PropertyField, raw json.RawMessage) (string, bool, error) {
	var optionID string
	if err := json.Unmarshal(raw, &optionID); err != nil {
		return "", false, slashCommandVariableErrorf("Variable {%s} refers to an option that no longer exists", field.Name)
	}
	if optionID == "" {
		return "", true, nil
	}
	for _, option := range field.Attrs.Options {
		if option != nil && option.GetID() == optionID {
			if option.GetName() == "" {
				return "", true, nil
			}
			return option.GetName(), false, nil
		}
	}
	return "", false, slashCommandVariableErrorf("Variable {%s} refers to an option that no longer exists", field.Name)
}

func slashCommandOptionNames(field *PropertyField, raw json.RawMessage) ([]string, error) {
	var optionIDs []string
	if err := json.Unmarshal(raw, &optionIDs); err != nil {
		return nil, slashCommandVariableErrorf("Variable {%s} refers to an option that no longer exists", field.Name)
	}
	if len(optionIDs) == 0 {
		return nil, nil
	}
	names := make([]string, 0, len(optionIDs))
	for _, optionID := range optionIDs {
		var matched string
		found := false
		for _, option := range field.Attrs.Options {
			if option != nil && option.GetID() == optionID {
				matched = option.GetName()
				found = true
				break
			}
		}
		if !found {
			return nil, slashCommandVariableErrorf("Variable {%s} refers to an option that no longer exists", field.Name)
		}
		if matched == "" {
			return nil, slashCommandVariableErrorf("Variable {%s} has no value", field.Name)
		}
		names = append(names, matched)
	}
	return names, nil
}
