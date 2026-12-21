// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package report

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// Section keys, as used by ?sections= and by a template's section order.
const (
	SectionSummary    = "summary"
	SectionUpdates    = "updates"
	SectionTimeline   = "timeline"
	SectionRetro      = "retro"
	SectionTasks      = "tasks"
	SectionTiming     = "timing"
	SectionIntegrity  = "integrity"
	SectionTranscript = "transcript"
	SectionCoverage   = "coverage"
)

// DefaultSectionOrder is the order of a report's sections without a template.
var DefaultSectionOrder = []string{
	SectionSummary,
	SectionUpdates,
	SectionTimeline,
	SectionRetro,
	SectionTasks,
	SectionTiming,
	SectionIntegrity,
	SectionTranscript,
	SectionCoverage,
}

// Template is an admin-configured report layout: branding shown on the cover
// and on every printed page, and which sections appear in what order.
type Template struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Default bool   `json:"default,omitempty"`

	Organization string `json:"organization,omitempty"`
	// Logo is a base64 data URI of a PNG, JPEG, GIF or WebP image.
	Logo string `json:"logo,omitempty"`
	// Letterhead is shown under the logo on the cover, one line per line.
	Letterhead string `json:"letterhead,omitempty"`
	// Marking, such as "CONFIDENTIAL // TLP:AMBER", is shown at the top and
	// bottom of every page.
	Marking string `json:"marking,omitempty"`
	// Footer is shown at the bottom of every page.
	Footer string `json:"footer,omitempty"`

	// Sections lists the section keys to show, in order; empty means every
	// section in DefaultSectionOrder. The summary, status updates and
	// coverage are always shown.
	Sections []string `json:"sections,omitempty"`
}

const (
	maxTemplates         = 20
	maxTemplateLogoBytes = 256 * 1024
	maxTemplateText      = 120
	maxTemplateFooter    = 300
	maxLetterheadLines   = 5
)

var (
	templateIDPattern   = regexp.MustCompile(`^[a-z0-9_-]{1,64}$`)
	templateLogoPattern = regexp.MustCompile(`^data:image/(png|jpeg|gif|webp);base64,`)
)

// ParseTemplates parses and validates the report templates setting, a JSON
// array of Template. An empty setting has no templates.
func ParseTemplates(raw string) ([]Template, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var templates []Template
	if err := json.Unmarshal([]byte(raw), &templates); err != nil {
		return nil, fmt.Errorf("report templates must be a JSON array: %w", err)
	}
	if len(templates) > maxTemplates {
		return nil, fmt.Errorf("at most %d report templates are allowed", maxTemplates)
	}
	seen := make(map[string]bool, len(templates))
	defaults := 0
	for i, t := range templates {
		if err := t.validate(); err != nil {
			return nil, fmt.Errorf("report template %d: %w", i+1, err)
		}
		if seen[t.ID] {
			return nil, fmt.Errorf("report template id %q is used more than once", t.ID)
		}
		seen[t.ID] = true
		if t.Default {
			defaults++
		}
	}
	if defaults > 1 {
		return nil, fmt.Errorf("only one report template can be the default")
	}
	return templates, nil
}

func (t Template) validate() error {
	if !templateIDPattern.MatchString(t.ID) {
		return fmt.Errorf("id must be 1 to 64 lowercase letters, digits, - or _")
	}
	if strings.TrimSpace(t.Name) == "" || utf8.RuneCountInString(t.Name) > maxTemplateText {
		return fmt.Errorf("name must be 1 to %d characters", maxTemplateText)
	}
	if utf8.RuneCountInString(t.Organization) > maxTemplateText || utf8.RuneCountInString(t.Marking) > maxTemplateText {
		return fmt.Errorf("organization and marking must be at most %d characters", maxTemplateText)
	}
	if utf8.RuneCountInString(t.Footer) > maxTemplateFooter {
		return fmt.Errorf("footer must be at most %d characters", maxTemplateFooter)
	}
	if utf8.RuneCountInString(t.Letterhead) > maxTemplateFooter || strings.Count(t.Letterhead, "\n") >= maxLetterheadLines {
		return fmt.Errorf("letterhead must be at most %d lines and %d characters", maxLetterheadLines, maxTemplateFooter)
	}
	if t.Logo != "" {
		prefix := templateLogoPattern.FindString(t.Logo)
		if prefix == "" {
			return fmt.Errorf("logo must be a base64 data URI of a PNG, JPEG, GIF or WebP image")
		}
		data, err := base64.StdEncoding.DecodeString(t.Logo[len(prefix):])
		if err != nil {
			return fmt.Errorf("logo is not valid base64")
		}
		if len(data) > maxTemplateLogoBytes {
			return fmt.Errorf("logo must be at most %d KB", maxTemplateLogoBytes/1024)
		}
	}
	seen := make(map[string]bool, len(t.Sections))
	for _, s := range t.Sections {
		if !slices.Contains(DefaultSectionOrder, s) {
			return fmt.Errorf("unknown section %q", s)
		}
		if seen[s] {
			return fmt.Errorf("section %q is listed more than once", s)
		}
		seen[s] = true
	}
	return nil
}

// IsLogoDataURI reports whether s is an image data URI a template may use as
// its logo.
func IsLogoDataURI(s string) bool {
	return templateLogoPattern.MatchString(s)
}

// FindTemplate returns the template with id, or the default template when id
// is empty. ok is false when there is no such template; an empty id without
// a default template returns the zero Template and true.
func FindTemplate(templates []Template, id string) (Template, bool) {
	for _, t := range templates {
		if (id == "" && t.Default) || (id != "" && t.ID == id) {
			return t, true
		}
	}
	return Template{}, id == ""
}

// Order lists the template's sections in the order they are shown. The
// summary, status updates and coverage are part of every report: when the
// template leaves them out, the summary comes first, the status updates
// after it and the coverage last.
func (t Template) Order() []string {
	if len(t.Sections) == 0 {
		return DefaultSectionOrder
	}
	order := slices.Clone(t.Sections)
	if !slices.Contains(order, SectionSummary) {
		order = slices.Insert(order, 0, SectionSummary)
	}
	if !slices.Contains(order, SectionUpdates) {
		order = slices.Insert(order, slices.Index(order, SectionSummary)+1, SectionUpdates)
	}
	if !slices.Contains(order, SectionCoverage) {
		order = append(order, SectionCoverage)
	}
	return order
}

// Includes reports whether the template shows the section.
func (t Template) Includes(section string) bool {
	return slices.Contains(t.Order(), section)
}

// Restrict leaves out of s the sections the template doesn't show.
func (t Template) Restrict(s SectionFlags) SectionFlags {
	s.Timeline = s.Timeline && t.Includes(SectionTimeline)
	s.Retrospective = s.Retrospective && t.Includes(SectionRetro)
	s.Checklists = s.Checklists && t.Includes(SectionTasks)
	s.Timing = s.Timing && t.Includes(SectionTiming)
	s.Integrity = s.Integrity && t.Includes(SectionIntegrity)
	s.Transcript = s.Transcript && t.Includes(SectionTranscript)
	return s
}
