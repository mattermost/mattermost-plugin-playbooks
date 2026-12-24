// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package report

// RenderUser carries only the display fields the report writers need —
// never emails, never auth fields, never anything raw from model.User.
type RenderUser struct {
	UserID string
	// DisplayName is the user's full name, or their username when they have
	// no name set.
	DisplayName string
	Username    string
	Nickname    string
	// Avatar is the user's profile picture as a base64 PNG or JPEG data URI;
	// empty when it could not be fetched.
	Avatar string
}

// Checklist item states and run statuses, as the app layer stores them. The
// report cannot import server/app, so a test pins these to its values.
const (
	ChecklistItemStateClosed  = "closed"
	ChecklistItemStateSkipped = "skipped"

	RunStatusInProgress = "InProgress"
	RunStatusFinished   = "Finished"
)

// TranscriptMode controls how transcript posts are laid out.
//
// Threaded (default): roots in root-CreateAt order, each followed by its
// replies; replies whose root is outside the transcript collect under a
// separate "orphan replies" heading.
//
// Chronological: posts in strict CreateAt order; each reply names the
// author it replies to, or says its parent is not in the transcript.
type TranscriptMode string

const (
	TranscriptModeThreaded      TranscriptMode = "threaded"
	TranscriptModeChronological TranscriptMode = "chronological"
)

// Reasons a requested transcript is empty, so the report can say why.
const (
	// TranscriptOmittedNotMember: the requester is not a member of the run's
	// channel, so no posts were fetched.
	TranscriptOmittedNotMember = "not-member"
	// TranscriptOmittedNoChannel: the run has no channel.
	TranscriptOmittedNoChannel = "no-channel"
)

// RenderContext is the sanitized input to RenderRun. All fields are
// internal DTOs — never raw model.User / model.Post / model.Channel.
//
// The caller (ReportService) is responsible for building this from the
// underlying data sources and applying all permission scoping. The
// renderer trusts every field as already-authorized for the requesting
// user.
type RenderContext struct {
	// Run identifies the run being rendered.
	Run RenderRun

	// Sections are the sections the requester selected; the others are
	// left out of the report.
	Sections SectionFlags

	// Owner is the run's owner. Zero value if the owner cannot be resolved
	// (e.g., deleted user); rendered as "Unknown user" by the renderer.
	Owner RenderUser

	// Participants are users participating in the run, in stable order.
	Participants []RenderUser

	// StatusUpdates are the run's status posts, in chronological order.
	StatusUpdates []RenderStatusUpdate

	// TimelineEvents are the run's audit timeline, in chronological order.
	TimelineEvents []RenderTimelineEvent

	// Checklists are the run's checklists, in stable order. The summary
	// counts their tasks even when the task outline is left out.
	Checklists []RenderChecklist

	// Retrospective is the run's retrospective body and metrics. Its metric
	// values become the headline figures once it's published, even when its
	// section is left out.
	Retrospective RenderRetrospective

	// Attributes are the run's attributes to show, in order.
	Attributes []RenderAttribute

	// Transcript is the time-filtered channel transcript when requested AND
	// the requester is a member of the run's channel; empty otherwise.
	Transcript []RenderPost

	// TranscriptTruncation records whether the transcript was cut short by
	// the post cap, the byte cap or the render timeout.
	TranscriptTruncation Truncation

	// TranscriptOmittedReason carries the data-layer's explanation when
	// rc.Transcript is empty AND the caller requested the transcript
	// section. See the TranscriptOmitted constants. Empty string means either
	// the section was not requested OR posts were fetched normally (the
	// renderer distinguishes those by looking at len(Transcript) and the
	// caller's section flags as appropriate).
	TranscriptOmittedReason string

	// Users holds the users the report names; a user missing from it, or
	// without a name, is shown as an unknown user.
	Users map[string]RenderUser

	// Coverage counts what the data layer left out, so the report can say so.
	Coverage RenderCoverage

	// Markdown resolves what the Markdown bodies refer to; only the HTML
	// report uses it.
	Markdown RenderMarkdownRefs

	// Timing is the run's measured timing; nil when it could not be computed.
	Timing *RenderTiming

	// Integrity is the result of verifying the run's timeline; nil when it
	// could not be verified.
	Integrity *RenderIntegrity

	// Template brands the report and orders its sections.
	Template Template

	// GeneratedAtMillis is the wall-clock time when assembly completed
	// (injected for deterministic golden tests).
	GeneratedAtMillis int64
}

// RenderCoverage counts what the report leaves out of the run's data.
type RenderCoverage struct {
	SystemMessages        int
	EditedMessages        int
	HiddenTasks           int
	HiddenAttributes      int
	DeletedTimelineEvents int
	UnreadableUpdates     int
}

// RenderTiming is how long the run and its tasks took.
type RenderTiming struct {
	DurationMs   int64
	WaitingMs    int64
	BlockedTasks int
	Metrics      []RenderTimingMetric
	Tasks        []RenderTaskTiming
}

// RenderTimingMetric is one measured interval between two points of a run.
type RenderTimingMetric struct {
	Name         string
	IndustryName string
	TargetMs     int64
	ValueMs      int64
	// Status is "met", "missed", "done", "running", "not_started" or "unmeasurable".
	Status   string
	Reopened bool
}

// RenderTaskTiming is how long one task took.
type RenderTaskTiming struct {
	Title      string
	StartedAt  int64
	FinishedAt int64
	BlockedMs  int64
	BlockCount int
	Reopened   bool
	BlockedNow bool
}

// RenderIntegrity is the outcome of re-checking the run's timeline chain.
type RenderIntegrity struct {
	Valid              bool
	Reason             string
	ChainedEvents      int
	UnchainedEvents    int
	DeletedEvents      int
	ReceiptsChecked    int
	ReceiptsMismatched int
	HeadSeq            int64
	HeadHash           string
	VerifiedAt         int64
	Receipts           []RenderReceipt
}

// RenderReceipt is a recorded chain head.
type RenderReceipt struct {
	Kind     string
	Seq      int64
	HeadHash string
	At       int64
	ActorID  string
}

// RenderMarkdownRefs are the mentions, channel links, custom emoji,
// permalinks and uploaded images the Markdown bodies refer to that the
// requester can see. A reference missing from it is shown as written.
type RenderMarkdownRefs struct {
	SiteURL string
	// Users are keyed by lowercase username.
	Users    map[string]RenderUser
	Channels map[string]RenderChannelRef
	// CustomEmoji maps a custom emoji's name to its image as a data URI, or
	// to "" when the image could not be loaded.
	CustomEmoji map[string]string
	Permalinks  map[string]RenderPermalink
	// Images are uploaded image files by ID.
	Images map[string]RenderImage
	// Unresolved counts the references left unresolved because there were
	// too many to look up.
	Unresolved int
}

// RenderChannelRef is a channel a ~channel link names.
type RenderChannelRef struct {
	DisplayName string
	URL         string
}

// RenderPermalink is the post a permalink links to. ChannelName is empty
// for a direct or group message.
type RenderPermalink struct {
	Author      RenderUser
	ChannelName string
	CreateAt    int64
	Message     string
}

// RenderImage is an image as a data URI, with its size in pixels.
type RenderImage struct {
	URI           string
	Width, Height int
}

// RenderFile is a file attached to a transcript message. Unreadable says
// its details could not be loaded.
type RenderFile struct {
	Name       string
	Size       int64
	Unreadable bool
}

// RenderRun is the run's identity and headline state.
type RenderRun struct {
	Name          string
	Summary       string // markdown body
	Status        string // "InProgress" | "Finished"
	StartTimeMs   int64
	EndTimeMs     int64 // 0 if still in progress
	PlaybookTitle string
	// PlaybookURL links to the playbook; empty without a site URL.
	PlaybookURL string
	// ChannelName is the run channel's display name, set only when the
	// requester can read the channel; ChannelURL links to it and is empty
	// without a site URL.
	ChannelName string
	ChannelURL  string
}

// RenderStatusUpdate is one status post in a run's update stream.
type RenderStatusUpdate struct {
	AuthorID string
	CreateAt int64
	Message  string // markdown body
}

// RenderTimelineEvent is one entry in the run's audit timeline.
type RenderTimelineEvent struct {
	EventType string // "incident_created" | "task_state_modified" | ...
	CreateAt  int64
	Summary   string
	Details   string
	SubjectID string // user / channel / etc. — depends on EventType
	CreatorID string
}

// RenderChecklist is one of the run's checklists.
type RenderChecklist struct {
	Title string
	Items []RenderChecklistItem
}

// RenderChecklistItem is one task in a checklist.
type RenderChecklistItem struct {
	Title   string
	State   string // ChecklistItemStateClosed, ChecklistItemStateSkipped, or open
	StateMs int64
	// StateUserID is the user who closed or skipped the task; empty when the
	// task is open or the run's timeline does not say who changed it.
	StateUserID string
	AssigneeID  string // empty if unassigned
	DueAtMs     int64
	Description string // markdown body
	Command     string // empty if no slash command
}

// RenderRetrospective is the run's retrospective text + metrics.
type RenderRetrospective struct {
	Body    string // markdown body
	Metrics []RenderMetric
	// Published says the retrospective was published; an unpublished one is
	// a draft that may still change.
	Published bool
	// Canceled says the retrospective was canceled at CanceledAt (0 when
	// unknown) by CanceledByID (empty when unknown). Its body and metrics
	// are then left out.
	Canceled     bool
	CanceledAt   int64
	CanceledByID string
}

// RenderMetric is one configured metric (with optional measured value).
type RenderMetric struct {
	Title       string
	Description string // markdown body
	Type        string // "duration" | "currency" | "integer"
	Value       int64
	HasValue    bool // distinguishes "0" from "not set"
}

// RenderAttribute is one of a run's attributes. An attribute with no text,
// users or date is shown as not set.
type RenderAttribute struct {
	Name string
	// Text is a text value, or the names of the picked options.
	Text    []string
	UserIDs []string
	// DateMs is a date value, in milliseconds since the epoch.
	DateMs int64
}

// RenderPost is one chat message in a transcript.
type RenderPost struct {
	PostID   string
	AuthorID string
	CreateAt int64
	Message  string // markdown body
	RootID   string // empty if not a reply
	Files    []RenderFile
}

// Truncation records whether a section was truncated by a cap.
type Truncation struct {
	Hit    bool
	Reason string // "posts" | "bytes" | "timeout" | ""
}

// SectionFlags selects which sections are included in a render.
//
// Run sections: ExecutiveSummary, Timeline, StatusUpdates, Checklists,
// Retrospective, Transcript. The executive summary and status updates are
// always included.
type SectionFlags struct {
	ExecutiveSummary bool
	Timeline         bool
	StatusUpdates    bool
	Checklists       bool
	Retrospective    bool
	Transcript       bool
	Timing           bool
	Integrity        bool
}

// DefaultRunSections returns the default section set for a run export:
// everything except the transcript.
func DefaultRunSections() SectionFlags {
	return SectionFlags{
		ExecutiveSummary: true,
		Timeline:         true,
		StatusUpdates:    true,
		Checklists:       true,
		Retrospective:    true,
		Transcript:       false,
		Timing:           true,
		Integrity:        true,
	}
}
