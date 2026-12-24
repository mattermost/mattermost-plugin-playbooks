// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package report

import (
	"cmp"
	"fmt"
	"path"
	"strconv"
	"strings"
)

func (b *builder) branding(t Template) Branding {
	out := Branding{
		Organization: strings.TrimSpace(t.Organization),
		Marking:      strings.TrimSpace(t.Marking),
		Note:         strings.TrimSpace(t.Footer),
	}
	if IsLogoDataURI(t.Logo) {
		out.Logo = t.Logo
	}
	for ln := range strings.SplitSeq(t.Letterhead, "\n") {
		if ln = strings.TrimSpace(ln); ln != "" {
			out.Letterhead = append(out.Letterhead, ln)
		}
	}
	return out
}

func (b *builder) transcriptPost(p RenderPost) Post {
	post := b.post(p.AuthorID, p.CreateAt, p.Message)
	if len(p.Files) == 0 {
		return post
	}
	post.FilesLabel = b.T("app.report.run.transcript.files")
	for _, f := range p.Files {
		if f.Unreadable {
			post.Files = append(post.Files, File{Label: b.T("app.report.run.transcript.file_unreadable"), Kind: FileKindOther, Unreadable: true})
			continue
		}
		file := File{Label: f.Name, Name: f.Name, Kind: fileKind(f.Name), Ext: strings.ToUpper(strings.TrimPrefix(path.Ext(f.Name), "."))}
		if f.Size > 0 {
			file.Size = fileSize(f.Size)
			file.Label = fmt.Sprintf("%s (%s)", f.Name, file.Size)
		}
		post.Files = append(post.Files, file)
	}
	return post
}

var fileKinds = map[string]string{
	"png": FileKindImage, "jpg": FileKindImage, "jpeg": FileKindImage, "gif": FileKindImage, "webp": FileKindImage, "bmp": FileKindImage, "svg": FileKindImage, "tif": FileKindImage, "tiff": FileKindImage, "heic": FileKindImage,
	"mp4": FileKindVideo, "mov": FileKindVideo, "avi": FileKindVideo, "mkv": FileKindVideo, "webm": FileKindVideo,
	"mp3": FileKindAudio, "wav": FileKindAudio, "ogg": FileKindAudio, "m4a": FileKindAudio, "flac": FileKindAudio,
	"pdf": FileKindPDF,
	"doc": FileKindDocument, "docx": FileKindDocument, "odt": FileKindDocument, "rtf": FileKindDocument, "txt": FileKindDocument, "md": FileKindDocument,
	"xls": FileKindSpreadsheet, "xlsx": FileKindSpreadsheet, "ods": FileKindSpreadsheet, "csv": FileKindSpreadsheet, "tsv": FileKindSpreadsheet,
	"ppt": FileKindPresentation, "pptx": FileKindPresentation, "odp": FileKindPresentation, "key": FileKindPresentation,
	"zip": FileKindArchive, "gz": FileKindArchive, "tgz": FileKindArchive, "tar": FileKindArchive, "rar": FileKindArchive, "7z": FileKindArchive,
	"go": FileKindCode, "js": FileKindCode, "ts": FileKindCode, "tsx": FileKindCode, "py": FileKindCode, "java": FileKindCode, "rb": FileKindCode,
	"c": FileKindCode, "cpp": FileKindCode, "h": FileKindCode, "rs": FileKindCode, "sh": FileKindCode, "json": FileKindCode, "yaml": FileKindCode,
	"yml": FileKindCode, "xml": FileKindCode, "html": FileKindCode, "css": FileKindCode, "sql": FileKindCode, "log": FileKindCode,
}

// fileKind tells a file's kind from its extension.
func fileKind(name string) string {
	return cmp.Or(fileKinds[strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))], FileKindOther)
}

// fileSize shows a size in bytes, KB or MB.
func fileSize(n int64) string {
	switch {
	case n >= 1024*1024:
		return strconv.FormatFloat(float64(n)/(1024*1024), 'f', 1, 64) + " MB"
	case n >= 1024:
		return strconv.FormatInt((n+512)/1024, 10) + " KB"
	default:
		return strconv.FormatInt(n, 10) + " B"
	}
}

func (b *builder) timing(t *RenderTiming) TimingSection {
	T := b.T
	s := TimingSection{Section: Section{Title: T("app.report.run.timing.title"), Empty: T("app.report.run.timing.empty")}}
	if t == nil {
		return s
	}
	s.Stats = []Stat{
		{Label: T("app.report.run.timing.duration"), Value: cmpDash(b.durationIfAny(t.DurationMs))},
		{Label: T("app.report.run.timing.waiting"), Value: cmpDash(b.durationIfAny(t.WaitingMs)), Hint: T("app.report.run.timing.waiting_hint")},
		{Label: T("app.report.run.timing.blocked_now"), Value: strconv.Itoa(t.BlockedTasks)},
	}

	if len(t.Metrics) > 0 {
		s.Metrics = Table{
			Title:   T("app.report.run.timing.metrics_title"),
			Headers: []string{T("app.report.run.timing.metric"), T("app.report.run.timing.target"), T("app.report.run.timing.measured"), T("app.report.run.timing.result")},
		}
		for _, m := range t.Metrics {
			name := m.Name
			if m.IndustryName != "" && m.IndustryName != m.Name {
				name = fmt.Sprintf("%s (%s)", m.Name, m.IndustryName)
			}
			result := b.metricStatus(m.Status)
			if m.Reopened {
				result += " · " + T("app.report.run.timing.reopened")
			}
			s.Metrics.Rows = append(s.Metrics.Rows, []string{name, cmpDash(b.durationIfAny(m.TargetMs)), cmpDash(b.durationIfAny(m.ValueMs)), result})
		}
	}

	if len(t.Tasks) > 0 {
		s.Tasks = Table{
			Title:   T("app.report.run.timing.tasks_title"),
			Headers: []string{T("app.report.run.timing.task"), T("app.report.run.timing.started"), T("app.report.run.timing.finished"), T("app.report.run.timing.took"), T("app.report.run.timing.blocked")},
		}
		for _, task := range t.Tasks {
			took := ""
			if task.StartedAt > 0 && task.FinishedAt > task.StartedAt {
				took = b.duration(task.FinishedAt - task.StartedAt)
			}
			var blocked []string
			if task.BlockCount > 0 {
				blocked = append(blocked, T("app.report.run.timing.blocked_times", task.BlockCount, map[string]any{"Count": task.BlockCount, "Duration": b.duration(task.BlockedMs)}))
			}
			if task.BlockedNow {
				blocked = append(blocked, T("app.report.run.timing.still_blocked"))
			}
			finished := b.date(task.FinishedAt)
			if task.Reopened && finished != "" {
				finished += " · " + T("app.report.run.timing.reopened")
			}
			s.Tasks.Rows = append(s.Tasks.Rows, []string{task.Title, cmpDash(b.date(task.StartedAt)), cmpDash(finished), cmpDash(took), cmpDash(strings.Join(blocked, " · "))})
		}
	}
	return s
}

func (b *builder) metricStatus(status string) string {
	switch status {
	case "met":
		return b.T("app.report.run.timing.status.met")
	case "missed":
		return b.T("app.report.run.timing.status.missed")
	case "done":
		return b.T("app.report.run.timing.status.done")
	case "running":
		return b.T("app.report.run.timing.status.running")
	case "unmeasurable":
		return b.T("app.report.run.timing.status.unmeasurable")
	default:
		return b.T("app.report.run.timing.status.not_started")
	}
}

func (b *builder) durationIfAny(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return b.duration(ms)
}

func cmpDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func (b *builder) integrity(in *RenderIntegrity) IntegritySection {
	T := b.T
	s := IntegritySection{
		Section: Section{Title: T("app.report.run.integrity.title"), Empty: T("app.report.run.integrity.empty")},
		HowTo:   T("app.report.run.integrity.how_to"),
	}
	if in == nil {
		return s
	}
	s.Valid = in.Valid
	switch {
	case in.Valid && in.ChainedEvents == 0:
		s.Verdict = T("app.report.run.integrity.verdict_unchained")
	case in.Valid:
		s.Verdict = T("app.report.run.integrity.verdict_valid")
	default:
		s.Verdict = T("app.report.run.integrity.verdict_broken", map[string]any{"Reason": in.Reason})
	}
	s.Facts = []Field{
		{Label: T("app.report.run.integrity.verified_at"), Value: plain(b.date(in.VerifiedAt))},
		{Label: T("app.report.run.integrity.chained"), Value: plain(strconv.Itoa(in.ChainedEvents))},
		{Label: T("app.report.run.integrity.unchained"), Value: plain(strconv.Itoa(in.UnchainedEvents))},
		{Label: T("app.report.run.integrity.deleted"), Value: plain(strconv.Itoa(in.DeletedEvents))},
		{Label: T("app.report.run.integrity.receipts"), Value: plain(T("app.report.run.integrity.receipts_value", map[string]any{"Checked": in.ReceiptsChecked, "Mismatched": in.ReceiptsMismatched}))},
	}
	if in.HeadHash != "" {
		s.Facts = append(s.Facts, Field{Label: T("app.report.run.integrity.head"), Value: plain(fmt.Sprintf("#%d · %s", in.HeadSeq, in.HeadHash))})
	}
	if len(in.Receipts) > 0 {
		s.Receipts = Table{
			Title:   T("app.report.run.integrity.receipts_title"),
			Headers: []string{T("app.report.run.integrity.receipt_when"), T("app.report.run.integrity.receipt_kind"), T("app.report.run.integrity.receipt_by"), T("app.report.run.integrity.receipt_head")},
		}
		for _, r := range in.Receipts {
			by := "-"
			if r.ActorID != "" {
				by = b.userName(r.ActorID)
			}
			s.Receipts.Rows = append(s.Receipts.Rows, []string{b.date(r.At), b.receiptKind(r.Kind), by, fmt.Sprintf("#%d · %s", r.Seq, r.HeadHash)})
		}
	}
	return s
}

func (b *builder) receiptKind(kind string) string {
	switch kind {
	case "status_update":
		return b.T("app.report.run.integrity.kind.status_update")
	case "run_finished":
		return b.T("app.report.run.integrity.kind.run_finished")
	case "retrospective_published":
		return b.T("app.report.run.integrity.kind.retrospective_published")
	default:
		return kind
	}
}

// coverage lists the sections shown and left out, and every kind of data
// the report doesn't carry, so nothing is dropped without saying so.
func (b *builder) coverage(rc RenderContext, r *RunReport) CoverageSection {
	T := b.T
	s := CoverageSection{Section: Section{Title: T("app.report.run.coverage.title"), Empty: T("app.report.run.coverage.nothing_left_out")}}

	var included, notSelected []string
	for _, key := range r.Order {
		title, omitted, ok := r.section(key)
		if !ok || key == SectionCoverage {
			continue
		}
		if omitted {
			notSelected = append(notSelected, title)
		} else {
			included = append(included, title)
		}
	}
	for _, key := range DefaultSectionOrder {
		if title, _, ok := r.section(key); ok && !rc.Template.Includes(key) {
			notSelected = append(notSelected, title)
		}
	}
	s.Included = Field{Label: T("app.report.run.coverage.included"), Value: plain(strings.Join(included, ", "))}
	s.NotSelected = Field{Label: T("app.report.run.coverage.not_selected"), Value: plain(strings.Join(notSelected, ", "))}

	note := func(id string, n int) {
		if n > 0 {
			s.Notes = append(s.Notes, T(id, n, map[string]any{"Count": n}))
		}
	}

	if rc.Sections.Transcript {
		files, unreadable := 0, 0
		for _, p := range rc.Transcript {
			for _, f := range p.Files {
				files++
				if f.Unreadable {
					unreadable++
				}
			}
		}
		note("app.report.run.coverage.files", files-unreadable)
		note("app.report.run.coverage.files_unreadable", unreadable)
		note("app.report.run.coverage.system_messages", rc.Coverage.SystemMessages)
		note("app.report.run.coverage.edited_messages", rc.Coverage.EditedMessages)
		if rc.TranscriptTruncation.Hit {
			s.Notes = append(s.Notes, r.Transcript.Truncated)
		}
		if len(rc.Transcript) == 0 && rc.TranscriptOmittedReason != "" {
			s.Notes = append(s.Notes, r.Transcript.Empty)
		}
	}
	note("app.report.run.coverage.references_unresolved", rc.Markdown.Unresolved)
	note("app.report.run.coverage.unreadable_updates", rc.Coverage.UnreadableUpdates)
	note("app.report.run.coverage.hidden_tasks", rc.Coverage.HiddenTasks)
	note("app.report.run.coverage.hidden_attributes", rc.Coverage.HiddenAttributes)
	if rc.Sections.Timeline {
		note("app.report.run.coverage.deleted_events", rc.Coverage.DeletedTimelineEvents)
	}
	return s
}

// section returns a section's title and whether it was left out.
func (r *RunReport) section(key string) (string, bool, bool) {
	switch key {
	case SectionSummary:
		return r.Summary.Title, r.Summary.Omitted, true
	case SectionUpdates:
		return r.StatusUpdates.Title, r.StatusUpdates.Omitted, true
	case SectionTimeline:
		return r.Timeline.Title, r.Timeline.Omitted, true
	case SectionRetro:
		return r.Retrospective.Title, r.Retrospective.Omitted, true
	case SectionTasks:
		return r.Tasks.Title, r.Tasks.Omitted, true
	case SectionTiming:
		return r.Timing.Title, r.Timing.Omitted, true
	case SectionIntegrity:
		return r.Integrity.Title, r.Integrity.Omitted, true
	case SectionTranscript:
		return r.Transcript.Title, r.Transcript.Omitted, true
	case SectionCoverage:
		return r.Coverage.Title, false, true
	}
	return "", false, false
}
