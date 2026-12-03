// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

// Package boardssource contains helpers to expose playbook runs as a Boards data source.
package boardssource

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pkg/errors"

	"github.com/mattermost/mattermost-plugin-playbooks/server/app"
)

var (
	ErrUnknownField    = errors.New("unknown playbook field")
	ErrFieldNotOnRun   = errors.New("run does not have this field")
	ErrOptionNotMapped = errors.New("option does not map to the run")
)

// RunFieldMapper translates property field and option ids between a playbook
// and one of its runs. Runs get their own field and option ids when they start,
// so the playbook may diverge from them afterwards.
type RunFieldMapper struct {
	playbookFields map[string]*app.PropertyField
	runFields      map[string]*app.PropertyField
	runByParent    map[string]*app.PropertyField
}

// NewRunFieldMapper indexes one run's fields against the playbook's current fields.
func NewRunFieldMapper(playbookFields []app.PropertyField, runFields []app.PropertyField) *RunFieldMapper {
	m := &RunFieldMapper{
		playbookFields: make(map[string]*app.PropertyField, len(playbookFields)),
		runFields:      make(map[string]*app.PropertyField, len(runFields)),
		runByParent:    make(map[string]*app.PropertyField, len(runFields)),
	}

	for i := range playbookFields {
		m.playbookFields[playbookFields[i].ID] = &playbookFields[i]
	}
	for i := range runFields {
		f := &runFields[i]
		m.runFields[f.ID] = f
		if f.Attrs.ParentID == "" {
			continue
		}
		if _, exists := m.runByParent[f.Attrs.ParentID]; !exists {
			m.runByParent[f.Attrs.ParentID] = f
		}
	}

	return m
}

// PlaybookField returns the playbook field with the given id.
func (m *RunFieldMapper) PlaybookField(playbookFieldID string) (*app.PropertyField, bool) {
	f, ok := m.playbookFields[playbookFieldID]
	return f, ok
}

// ToPlaybookValue maps a stored run value to the playbook field id and playbook option ids.
// ok is false when the value has to be dropped.
func (m *RunFieldMapper) ToPlaybookValue(runFieldID string, value json.RawMessage) (playbookFieldID string, mapped json.RawMessage, ok bool) {
	runField, found := m.runFields[runFieldID]
	if !found || runField.Attrs.ParentID == "" {
		return "", nil, false
	}
	playbookField, found := m.playbookFields[runField.Attrs.ParentID]
	if !found {
		return "", nil, false
	}
	if isEmptyValue(value) {
		return "", nil, false
	}

	switch runField.Type {
	case model.PropertyFieldTypeSelect:
		var optionID string
		if err := json.Unmarshal(value, &optionID); err != nil {
			return "", nil, false
		}
		mappedID, found := mapOptionID(optionID, runField.Attrs.Options, playbookField.Attrs.Options)
		if !found {
			return "", nil, false
		}
		out, err := json.Marshal(mappedID)
		if err != nil {
			return "", nil, false
		}
		return playbookField.ID, out, true

	case model.PropertyFieldTypeMultiselect:
		var optionIDs []string
		if err := json.Unmarshal(value, &optionIDs); err != nil {
			return "", nil, false
		}
		mappedIDs := make([]string, 0, len(optionIDs))
		for _, id := range optionIDs {
			mappedID, found := mapOptionID(id, runField.Attrs.Options, playbookField.Attrs.Options)
			if !found || containsString(mappedIDs, mappedID) {
				continue
			}
			mappedIDs = append(mappedIDs, mappedID)
		}
		if len(mappedIDs) == 0 {
			return "", nil, false
		}
		out, err := json.Marshal(mappedIDs)
		if err != nil {
			return "", nil, false
		}
		return playbookField.ID, out, true

	default:
		return playbookField.ID, value, true
	}
}

// ToRunValue maps a value expressed with playbook field and option ids to this run's
// field and option ids. Empty values are passed through unchanged.
func (m *RunFieldMapper) ToRunValue(playbookFieldID string, value json.RawMessage) (runField *app.PropertyField, mapped json.RawMessage, err error) {
	playbookField, found := m.playbookFields[playbookFieldID]
	if !found {
		return nil, nil, errors.Wrapf(ErrUnknownField, "field %q", playbookFieldID)
	}
	runField, found = m.runByParent[playbookFieldID]
	if !found {
		return nil, nil, errors.Wrapf(ErrFieldNotOnRun, "field %q (%s)", playbookFieldID, playbookField.Name)
	}
	if isEmptyValue(value) {
		return runField, value, nil
	}

	switch playbookField.Type {
	case model.PropertyFieldTypeSelect:
		var optionID string
		if err := json.Unmarshal(value, &optionID); err != nil {
			return nil, nil, errors.Wrapf(ErrOptionNotMapped, "invalid select value for field %q", playbookField.Name)
		}
		mappedID, found := mapOptionID(optionID, playbookField.Attrs.Options, runField.Attrs.Options)
		if !found {
			return nil, nil, errors.Wrapf(ErrOptionNotMapped, "option %q of field %q", optionID, playbookField.Name)
		}
		out, err := json.Marshal(mappedID)
		if err != nil {
			return nil, nil, errors.Wrap(err, "failed to encode mapped value")
		}
		return runField, out, nil

	case model.PropertyFieldTypeMultiselect:
		var optionIDs []string
		if err := json.Unmarshal(value, &optionIDs); err != nil {
			return nil, nil, errors.Wrapf(ErrOptionNotMapped, "invalid multiselect value for field %q", playbookField.Name)
		}
		mappedIDs := make([]string, 0, len(optionIDs))
		for _, id := range optionIDs {
			mappedID, found := mapOptionID(id, playbookField.Attrs.Options, runField.Attrs.Options)
			if !found {
				return nil, nil, errors.Wrapf(ErrOptionNotMapped, "option %q of field %q", id, playbookField.Name)
			}
			if !containsString(mappedIDs, mappedID) {
				mappedIDs = append(mappedIDs, mappedID)
			}
		}
		out, err := json.Marshal(mappedIDs)
		if err != nil {
			return nil, nil, errors.Wrap(err, "failed to encode mapped value")
		}
		return runField, out, nil

	default:
		return runField, value, nil
	}
}

// mapOptionID finds the option in dst that corresponds to the option with the given id in src:
// by name first (exact, then trimmed and case-insensitive), then by position.
func mapOptionID(id string, src, dst model.PropertyOptions[*model.PluginPropertyOption]) (string, bool) {
	srcIdx := -1
	for i, opt := range src {
		if opt != nil && opt.GetID() == id {
			srcIdx = i
			break
		}
	}
	if srcIdx < 0 {
		return "", false
	}
	name := src[srcIdx].GetName()

	for _, opt := range dst {
		if opt != nil && opt.GetName() == name {
			return opt.GetID(), true
		}
	}
	normalized := normalizeName(name)
	for _, opt := range dst {
		if opt != nil && normalizeName(opt.GetName()) == normalized {
			return opt.GetID(), true
		}
	}

	if srcIdx < len(dst) && dst[srcIdx] != nil {
		return dst[srcIdx].GetID(), true
	}
	return "", false
}

func normalizeName(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func isEmptyValue(value json.RawMessage) bool {
	v := bytes.TrimSpace(value)
	switch string(v) {
	case "", "null", `""`, "[]":
		return true
	}
	return false
}
