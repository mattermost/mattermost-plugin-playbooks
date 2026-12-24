// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package report

import (
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/mattermost/mattermost/server/public/shared/i18n"

	"github.com/mattermost/mattermost-plugin-playbooks/server/report/markdown/mattermost"
)

// Options controls how BuildRun translates and localizes a report.
type Options struct {
	// T translates every label, title and sentence in the report.
	T i18n.TranslateFunc
	// Locale is the language T translates into; empty means English.
	Locale string
	// Location is the time zone every time is shown in; nil means UTC.
	Location *time.Location
	// NameFormat is the server's teammate name display setting, one of
	// model.ShowUsername, model.ShowNicknameFullName and model.ShowFullName;
	// empty means model.ShowUsername.
	NameFormat string
	// TranscriptMode lays out the transcript; empty means threaded.
	TranscriptMode TranscriptMode
}

// RunReport is a run report ready to print: every string is translated and
// every time and number formatted. The writers only lay it out.
//
// Fields documented as Markdown hold user-written Markdown bodies, which the
// HTML writer converts and sanitizes and the Markdown writer emits as they
// are. Every other string is plain text.
type RunReport struct {
	// Lang is the report's language, as a BCP 47 tag.
	Lang  string
	Title string
	// Kind ("Run report") and Generated, when the report was generated,
	// are shown on the cover page under the title.
	Kind      string
	Generated string
	// Status is the run's status, with Kind one of StatusInProgress,
	// StatusFinished or StatusOther. It is empty when the run has none.
	Status     Field
	StatusKind StatusKind
	Stats      []Stat
	// Details lists the start and end times, the owner, the participants,
	// the channel and the playbook, each when known, under DetailsTitle.
	DetailsTitle string
	Details      []Field

	Summary       BodySection
	Timeline      TimelineSection
	StatusUpdates StatusUpdateSection
	Tasks         ChecklistSection
	Retrospective RetrospectiveSection
	Transcript    TranscriptSection
	Timing        TimingSection
	Integrity     IntegritySection
	Coverage      CoverageSection

	// Order lists the section keys in the order they are shown.
	Order    []string
	Branding Branding

	// Footer says when the report was generated, with the time zone.
	Footer string

	// Avatars are the profile pictures of the users the report names, each
	// once, in the order the report first names them.
	Avatars []Avatar

	// Markdown resolves the Markdown bodies' references; the HTML writer
	// shows a reference it doesn't resolve as written.
	Markdown *mattermost.Refs
}

// Avatar is a user's profile picture.
type Avatar struct {
	// Ref is how a Segment refers to the picture; it is never 0.
	Ref int
	// URI is a base64 PNG or JPEG data URI.
	URI string
}

// Text is plain text in which some segments name users. The HTML writer
// shows each user's picture next to their name; the Markdown writer shows
// the text alone.
type Text []Segment

// Segment is a run of plain text. When User is set it is a user's name,
// shown with the picture in RunReport.Avatars whose Ref is Avatar, or with a
// placeholder when Avatar is 0. Mention, when set, is the username the text
// refers to as an @mention, for output that has no pictures.
type Segment struct {
	Text    string
	User    bool
	Avatar  int
	Mention string
}

// String returns the text without the pictures, with users that were
// mentioned as @username.
func (t Text) String() string {
	var sb strings.Builder
	for _, s := range t {
		if s.Mention != "" {
			sb.WriteString("@" + s.Mention)
			continue
		}
		sb.WriteString(s.Text)
	}
	return sb.String()
}

func plain(s string) Text {
	if s == "" {
		return nil
	}
	return Text{{Text: s}}
}

// trimSpace drops the text's leading and trailing white space.
func (t Text) trimSpace() Text {
	out := slices.Clone(t)
	for len(out) > 0 && !out[0].User {
		if out[0].Text = strings.TrimLeftFunc(out[0].Text, unicode.IsSpace); out[0].Text != "" {
			break
		}
		out = out[1:]
	}
	for len(out) > 0 && !out[len(out)-1].User {
		last := &out[len(out)-1]
		if last.Text = strings.TrimRightFunc(last.Text, unicode.IsSpace); last.Text != "" {
			break
		}
		out = out[:len(out)-1]
	}
	return out
}

// Branding is the template's organization details and page markings.
type Branding struct {
	Organization string
	// Logo is a validated image data URI.
	Logo       string
	Letterhead []string
	Marking    string
	Note       string
}

// Table is a grid of plain-text cells under a title.
type Table struct {
	Title   string
	Headers []string
	Rows    [][]string
}

// TimingSection is how long the run and its tasks took.
type TimingSection struct {
	Section
	Stats   []Stat
	Metrics Table
	Tasks   Table
}

// IntegritySection says whether the run's timeline is intact and lists the
// recorded chain heads.
type IntegritySection struct {
	Section
	Valid    bool
	Verdict  string
	Facts    []Field
	Receipts Table
	// HowTo says how to check a copy of this report against the server.
	HowTo string
}

// CoverageSection says what the report includes and what it leaves out.
type CoverageSection struct {
	Section
	Included    Field
	NotSelected Field
	Notes       []string
}

// StatusKind styles a run's status.
type StatusKind string

const (
	StatusInProgress StatusKind = "inprogress"
	StatusFinished   StatusKind = "finished"
	StatusOther      StatusKind = "neutral"
)

// Field is a labelled value.
type Field struct {
	Label string
	Value Text
	// URL links the value when set.
	URL string
}

// Stat is a headline figure, with an optional hint under it.
type Stat struct {
	Label string
	Value string
	Hint  string
}

// Section is a titled part of a report. Empty is shown when it has nothing
// to show. An omitted section was not selected and is left out entirely.
type Section struct {
	Title   string
	Empty   string
	Omitted bool
}

// BodySection is a section holding one Markdown body.
type BodySection struct {
	Section
	// Body is Markdown; empty when there is none.
	Body string
}

// TimelineSection lists a run's timeline events.
type TimelineSection struct {
	Section
	Events []TimelineEvent
}

// TimelineEvent is one line of a run's timeline, worded as on the run page.
type TimelineEvent struct {
	Date string
	Icon TimelineIcon
	// Headline is never empty.
	Headline Text
	// DetailPlain and then Detail (Markdown) are shown under the headline;
	// either may be empty.
	DetailPlain Text
	Detail      string
}

// StatusUpdateSection lists a run's status updates.
type StatusUpdateSection struct {
	Section
	// NoMessage stands in for an update without a message.
	NoMessage string
	Updates   []Post
}

// Post is a status update or a transcript message.
type Post struct {
	Author Text
	Date   string
	// Body is Markdown; empty when there is none.
	Body string
	// IsReply and ParentLabel are only set in the chronological transcript.
	IsReply     bool
	ParentLabel Text
	Files       []File
	FilesLabel  string
}

// File is a file attached to a message.
type File struct {
	// Label is the file's name and size, or says the file couldn't be read.
	Label string
	Name  string
	Size  string
	// Kind is one of the FileKind constants, and Ext the file's extension
	// in upper case.
	Kind       string
	Ext        string
	Unreadable bool
}

// Kinds of attached file.
const (
	FileKindImage        = "image"
	FileKindVideo        = "video"
	FileKindAudio        = "audio"
	FileKindPDF          = "pdf"
	FileKindDocument     = "document"
	FileKindSpreadsheet  = "spreadsheet"
	FileKindPresentation = "presentation"
	FileKindArchive      = "archive"
	FileKindCode         = "code"
	FileKindOther        = "other"
)

// ChecklistSection lists checklists.
type ChecklistSection struct {
	Section
	Checklists []Checklist
}

// Checklist is one checklist with its progress.
type Checklist struct {
	Title string
	// Progress is "2/4 · 50%".
	Progress string
	// Empty is set when the checklist has no tasks.
	Empty string
	Items []ChecklistItem
}

// ChecklistItem is one task.
type ChecklistItem struct {
	Done    bool
	Skipped bool
	// Title is Markdown.
	Title string
	// Assignee is "Assigned to <user>", or "Unassigned", shown only on tasks
	// that have an assignee, a due date or a command.
	Assignee Text
	// Due is "Due: <date>" or empty.
	Due     string
	Command string
	// Completed says who checked off or skipped the task and when; it is
	// empty for open tasks and when that is unknown.
	Completed Text
	// Description is Markdown.
	Description string
}

// RetrospectiveSection is a run's retrospective.
type RetrospectiveSection struct {
	Section
	// Note says the retrospective is a draft or was canceled; it is empty
	// for a published one.
	Note Text
	// Body is Markdown.
	Body         string
	MetricsTitle string
	Metrics      []Metric
}

// Metric is a retrospective metric and its measured value.
type Metric struct {
	Title       string
	Value       string
	Description string
}

// TranscriptSection is a run's channel transcript, threaded or in
// chronological order.
type TranscriptSection struct {
	Section
	// Chronological selects Posts; otherwise Threads and Orphans are set.
	Chronological bool
	Threads       []Thread
	Posts         []Post
	OrphansTitle  string
	OrphansNote   string
	Orphans       []Post
	// Truncated says how many posts are shown when the transcript was cut
	// short; it is empty otherwise.
	Truncated string
}

// Thread is a root post and its replies.
type Thread struct {
	Post
	Replies []Post
}

// HasPosts reports whether the transcript has any post to show.
func (s TranscriptSection) HasPosts() bool {
	return len(s.Threads) > 0 || len(s.Posts) > 0 || len(s.Orphans) > 0
}
