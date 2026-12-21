// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package playbooktemplates

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestList(t *testing.T) {
	templates, err := List()
	require.NoError(t, err)

	ids := make([]string, 0, len(templates))
	for _, tmpl := range templates {
		ids = append(ids, tmpl.ID)
		assert.NotEmpty(t, tmpl.Title)
		assert.NotEmpty(t, tmpl.Playbook["checklists"], tmpl.ID)
	}
	assert.Equal(t, []string{"blank", "product_release", "incident_resolution", "customer_onboarding", "employee_onboarding", "feature_lifecycle", "bug_bash", "learn_how_to_use_playbooks"}, ids)

	templates[1].Playbook["title"] = "changed"
	again, err := List()
	require.NoError(t, err)
	assert.Equal(t, "Product Release", again[1].Playbook["title"])
}
