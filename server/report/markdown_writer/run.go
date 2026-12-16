// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package markdown_writer //nolint:staticcheck

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/mattermost/mattermost-plugin-playbooks/server/report"
)

// RenderRunMarkdown prints r as Mattermost-flavored markdown. The output is
// byte-stable for a fixed report, and @mentions are inert so pasting it into
// Mattermost notifies no one.
func RenderRunMarkdown(r *report.RunReport) []byte {
	var b bytes.Buffer

	writeMarking(&b, r.Branding.Marking)
	writeLetterhead(&b, r.Branding)
	writeHeading(&b, 1, r.Title)

	for _, key := range r.Order {
		switch key {
		case report.SectionSummary:
			writeSummary(&b, r)
		case report.SectionUpdates:
			writeStatusUpdates(&b, r.StatusUpdates)
		case report.SectionTimeline:
			if !r.Timeline.Omitted {
				writeTimeline(&b, r.Timeline)
			}
		case report.SectionRetro:
			if !r.Retrospective.Omitted {
				writeRetrospective(&b, r.Retrospective)
			}
		case report.SectionTasks:
			if !r.Tasks.Omitted {
				writeChecklists(&b, r.Tasks)
			}
		case report.SectionTiming:
			if !r.Timing.Omitted {
				writeTiming(&b, r.Timing)
			}
		case report.SectionIntegrity:
			if !r.Integrity.Omitted {
				writeIntegrity(&b, r.Integrity)
			}
		case report.SectionTranscript:
			if !r.Transcript.Omitted {
				writeTranscript(&b, r.Transcript)
			}
		case report.SectionCoverage:
			writeCoverage(&b, r.Coverage)
		}
	}
	writeFooter(&b, r.Footer)
	if r.Branding.Note != "" {
		b.WriteString("\n_")
		b.WriteString(escapeText(r.Branding.Note))
		b.WriteString("_\n")
	}
	if r.Branding.Marking != "" {
		b.WriteString("\n")
		writeMarking(&b, r.Branding.Marking)
	}

	return inertMentions(b.Bytes())
}

func writeMarking(b *bytes.Buffer, marking string) {
	if marking == "" {
		return
	}
	fmt.Fprintf(b, "**%s**\n\n", escapeText(marking))
}

func writeLetterhead(b *bytes.Buffer, br report.Branding) {
	lines := br.Letterhead
	if br.Organization != "" {
		lines = append([]string{"**" + escapeText(br.Organization) + "**"}, escapedLines(lines)...)
	} else {
		lines = escapedLines(lines)
	}
	if len(lines) == 0 {
		return
	}
	b.WriteString(strings.Join(lines, "  \n"))
	b.WriteString("\n\n")
}

func escapedLines(lines []string) []string {
	out := make([]string, len(lines))
	for i, ln := range lines {
		out[i] = escapeText(ln)
	}
	return out
}

func writeSummary(b *bytes.Buffer, r *report.RunReport) {
	writeHeading(b, 2, r.Summary.Title)
	if r.Summary.Body == "" {
		writeEmpty(b, r.Summary.Empty)
	}
	writeBody(b, r.Summary.Body)
	writeStats(b, r.Stats)
	writeDetails(b, r.DetailsTitle, append([]report.Field{r.Status}, r.Details...))
}

func writeStatusUpdates(b *bytes.Buffer, s report.StatusUpdateSection) {
	writeHeading(b, 2, s.Title)
	if len(s.Updates) == 0 {
		writeEmpty(b, s.Empty)
	}
	for _, su := range s.Updates {
		writeHeading(b, 3, fmt.Sprintf("%s · %s", su.Author, su.Date))
		if su.Body == "" {
			writeEmpty(b, s.NoMessage)
		}
		writeBody(b, su.Body)
	}
}

func writeTimeline(b *bytes.Buffer, s report.TimelineSection) {
	writeHeading(b, 2, s.Title)
	if len(s.Events) == 0 {
		writeEmpty(b, s.Empty)
		return
	}
	for _, ev := range s.Events {
		fmt.Fprintf(b, "- **%s** · %s\n", escapeText(ev.Date), escapeText(ev.Headline.String()))
		detail := strings.TrimSpace(escapeText(ev.DetailPlain.String()) + " " + ev.Detail)
		if detail == "" {
			continue
		}
		// The detail is a nested bullet: an indented line would run
		// on from the headline. Its lines start at the nested item's
		// content column, so they have no indent of their own.
		first, rest, _ := strings.Cut(closeFences(detail, 0), "\n")
		b.WriteString("  - " + first + "\n")
		if rest != "" {
			writeLines(b, rest, "    ")
		}
	}
	b.WriteString("\n")
}

func writeRetrospective(b *bytes.Buffer, s report.RetrospectiveSection) {
	writeHeading(b, 2, s.Title)
	if len(s.Note) > 0 {
		writeEmpty(b, s.Note.String())
	} else if s.Body == "" && len(s.Metrics) == 0 {
		writeEmpty(b, s.Empty)
	}
	writeBody(b, s.Body)
	writeMetrics(b, s.MetricsTitle, s.Metrics)
}

func writeTiming(b *bytes.Buffer, s report.TimingSection) {
	writeHeading(b, 2, s.Title)
	if len(s.Stats) == 0 {
		writeEmpty(b, s.Empty)
		return
	}
	writeStats(b, s.Stats)
	writeTable(b, s.Metrics)
	writeTable(b, s.Tasks)
}

func writeIntegrity(b *bytes.Buffer, s report.IntegritySection) {
	writeHeading(b, 2, s.Title)
	if s.Verdict == "" {
		writeEmpty(b, s.Empty)
		return
	}
	fmt.Fprintf(b, "**%s**\n\n", escapeText(s.Verdict))
	for _, f := range s.Facts {
		fmt.Fprintf(b, "- **%s**: %s\n", escapeText(f.Label), escapeText(f.Value.String()))
	}
	b.WriteString("\n")
	writeTable(b, s.Receipts)
	writeEmpty(b, s.HowTo)
}

func writeCoverage(b *bytes.Buffer, s report.CoverageSection) {
	writeHeading(b, 2, s.Title)
	for _, f := range []report.Field{s.Included, s.NotSelected} {
		if len(f.Value) > 0 {
			fmt.Fprintf(b, "- **%s**: %s\n", escapeText(f.Label), escapeText(f.Value.String()))
		}
	}
	b.WriteString("\n")
	if len(s.Notes) == 0 {
		writeEmpty(b, s.Empty)
		return
	}
	for _, n := range s.Notes {
		fmt.Fprintf(b, "- %s\n", escapeText(n))
	}
	b.WriteString("\n")
}

// writeTable writes a titled table; a table without rows is skipped.
func writeTable(b *bytes.Buffer, t report.Table) {
	if len(t.Rows) == 0 {
		return
	}
	fmt.Fprintf(b, "**%s**\n\n", escapeText(t.Title))
	writeRow(b, t.Headers)
	b.WriteString("|" + strings.Repeat(" --- |", len(t.Headers)) + "\n")
	for _, row := range t.Rows {
		writeRow(b, row)
	}
	b.WriteString("\n")
}

func writeRow(b *bytes.Buffer, cells []string) {
	b.WriteString("|")
	for _, c := range cells {
		b.WriteString(" " + escapeText(c) + " |")
	}
	b.WriteString("\n")
}
