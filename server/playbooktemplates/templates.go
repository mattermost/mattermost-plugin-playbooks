// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

// Package playbooktemplates holds the built-in playbook templates. The webapp reads
// the same preset_templates.json for its template picker.
package playbooktemplates

import (
	_ "embed"
	"encoding/json"
	"fmt"
)

//go:embed preset_templates.json
var presetTemplatesJSON []byte

// Template is a built-in playbook template. Playbook is the playbook body sent to
// the create playbook API, minus the team, title and membership.
type Template struct {
	ID          string         `json:"id"`
	Title       string         `json:"title"`
	Description string         `json:"description"`
	Playbook    map[string]any `json:"playbook"`
}

// List returns the built-in templates in display order. Each call returns fresh
// copies, so callers may modify them.
func List() ([]Template, error) {
	var templates []Template
	if err := json.Unmarshal(presetTemplatesJSON, &templates); err != nil {
		return nil, fmt.Errorf("failed to parse playbook templates: %w", err)
	}
	return templates, nil
}
