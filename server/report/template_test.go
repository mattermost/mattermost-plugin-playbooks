// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package report

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseTemplates(t *testing.T) {
	t.Run("empty setting has no templates", func(t *testing.T) {
		templates, err := ParseTemplates("  ")
		require.NoError(t, err)
		assert.Empty(t, templates)
	})

	t.Run("counts characters, not bytes", func(t *testing.T) {
		templates, err := ParseTemplates(`[{"id":"a","name":"` + strings.Repeat("é", 120) + `","marking":"` + strings.Repeat("機", 120) + `"}]`)
		require.NoError(t, err)
		require.Len(t, templates, 1)
	})

	t.Run("parses a valid template", func(t *testing.T) {
		templates, err := ParseTemplates(`[{"id":"acme","name":"ACME","default":true,"logo":"data:image/png;base64,iVBORw0KGgo=","marking":"CONFIDENTIAL","sections":["timing","summary"]}]`)
		require.NoError(t, err)
		require.Len(t, templates, 1)
		assert.Equal(t, "acme", templates[0].ID)
		assert.True(t, templates[0].Default)
	})

	for name, raw := range map[string]string{
		"not an array":        `{"id":"a"}`,
		"bad id":              `[{"id":"Has Space","name":"A"}]`,
		"no name":             `[{"id":"a"}]`,
		"duplicate id":        `[{"id":"a","name":"A"},{"id":"a","name":"B"}]`,
		"two defaults":        `[{"id":"a","name":"A","default":true},{"id":"b","name":"B","default":true}]`,
		"unknown section":     `[{"id":"a","name":"A","sections":["nope"]}]`,
		"repeated section":    `[{"id":"a","name":"A","sections":["timing","timing"]}]`,
		"remote logo":         `[{"id":"a","name":"A","logo":"https://example.com/logo.png"}]`,
		"svg logo":            `[{"id":"a","name":"A","logo":"data:image/svg+xml;base64,PHN2Zz4="}]`,
		"invalid logo data":   `[{"id":"a","name":"A","logo":"data:image/png;base64,!!!"}]`,
		"long marking":        `[{"id":"a","name":"A","marking":"` + strings.Repeat("x", 121) + `"}]`,
		"too many letterhead": `[{"id":"a","name":"A","letterhead":"1\n2\n3\n4\n5\n6"}]`,
	} {
		t.Run("rejects "+name, func(t *testing.T) {
			_, err := ParseTemplates(raw)
			assert.Error(t, err)
		})
	}
}

func TestFindTemplate(t *testing.T) {
	templates := []Template{{ID: "a", Name: "A"}, {ID: "b", Name: "B", Default: true}}

	got, ok := FindTemplate(templates, "")
	require.True(t, ok)
	assert.Equal(t, "b", got.ID, "an empty id picks the default")

	got, ok = FindTemplate(templates, "a")
	require.True(t, ok)
	assert.Equal(t, "a", got.ID)

	_, ok = FindTemplate(templates, "missing")
	assert.False(t, ok)

	got, ok = FindTemplate([]Template{{ID: "a", Name: "A"}}, "")
	require.True(t, ok)
	assert.Empty(t, got.ID, "without a default, an empty id uses no template")
}

func TestTemplateOrder(t *testing.T) {
	assert.Equal(t, DefaultSectionOrder, Template{}.Order())
	assert.Equal(t,
		[]string{SectionTiming, SectionSummary, SectionUpdates, SectionTasks, SectionCoverage},
		Template{Sections: []string{SectionTiming, SectionSummary, SectionTasks}}.Order(),
		"status updates follow the summary and coverage comes last")
	assert.Equal(t,
		[]string{SectionSummary, SectionUpdates, SectionCoverage, SectionTimeline},
		Template{Sections: []string{SectionCoverage, SectionTimeline}}.Order(),
		"a missing summary comes first; a listed coverage keeps its place")
}

func TestTemplateRestrict(t *testing.T) {
	all := DefaultRunSections()
	all.Transcript = true
	got := Template{Sections: []string{SectionTasks, SectionTiming}}.Restrict(all)
	assert.Equal(t, SectionFlags{ExecutiveSummary: true, StatusUpdates: true, Checklists: true, Timing: true}, got)
	assert.Equal(t, all, Template{}.Restrict(all))
}
