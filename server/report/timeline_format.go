// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package report

import (
	"cmp"
	"encoding/json"
	"strings"
)

// TimelineIcon names the icon shown next to a timeline event; the icons
// are the ones the run page shows for each event type.
type TimelineIcon string

const (
	IconLifecycle TimelineIcon = "lifecycle" // shield
	IconStatus    TimelineIcon = "status"    // flag
	IconRequested TimelineIcon = "update"    // circular arrow
	IconTasks     TimelineIcon = "tasks"     // bulleted list
	IconEdit      TimelineIcon = "edit"      // pencil
	IconPeople    TimelineIcon = "people"    // person
	IconCanceled  TimelineIcon = "cancel"    // crossed-out circle
	IconSettings  TimelineIcon = "clock"     // clock
)

// taskStateDetails is the parsed shape of TaskStateModified's Details JSON.
// The server records the task's title as "task"; Item reads the older
// "item" key.
type taskStateDetails struct {
	Task   string `json:"task"`
	Item   string `json:"item"`
	Action string `json:"action"` // "check" | "uncheck" | "skip" | "restore" | "requirements_updated"
}

// participantsDetails is the parsed shape of the Details JSON of
// ParticipantsChanged and UserJoinedLeft events. Title is set on older
// UserJoinedLeft events instead of the rest.
type participantsDetails struct {
	Action    string   `json:"action"` // "joined" | "left"
	Requester string   `json:"requester"`
	Users     []string `json:"users"`
	Title     string   `json:"title"`
}

// propertyDetails is the parsed shape of PropertyChanged's Details JSON. A
// nil display value means the property had no value.
type propertyDetails struct {
	Name     string  `json:"property_field_name"`
	OldValue *string `json:"old_value_display"`
	NewValue *string `json:"new_value_display"`
}

// parseTaskStateDetails parses a TaskStateModified details payload. Bad or
// empty JSON yields the zero value.
func parseTaskStateDetails(detailsJSON string) taskStateDetails {
	var d taskStateDetails
	_ = json.Unmarshal([]byte(detailsJSON), &d)
	d.Item = cmp.Or(d.Task, d.Item)
	return d
}

// pickActorID returns the user an event is about, falling back to its
// creator.
func pickActorID(ev RenderTimelineEvent) string {
	if ev.SubjectID != "" {
		return ev.SubjectID
	}
	return ev.CreatorID
}

// TimelineEventUserIDs lists the users by ID that timelineEvent shows
// with a picture for ev, in the order it names them. Events worded without
// a user, such as an owner change, name none.
func TimelineEventUserIDs(ev RenderTimelineEvent) []string {
	switch ev.EventType {
	case "incident_created", "run_finished", "run_restored",
		"status_updated", "status_update_snoozed", "status_update_requested",
		"task_state_modified", "assignee_changed", "ran_slash_command",
		"published_retrospective", "canceled_retrospective",
		"status_updates_enabled", "status_updates_disabled",
		"retrospective_enabled", "retrospective_disabled":
		return []string{pickActorID(ev)}
	case "property_changed":
		var d propertyDetails
		if json.Unmarshal([]byte(ev.Details), &d) != nil || d.Name == "" {
			return nil
		}
		return []string{pickActorID(ev)}
	case "user_joined_left":
		var d participantsDetails
		if json.Unmarshal([]byte(ev.Details), &d) != nil || d.Title != "" || len(d.Users) == 0 {
			return nil
		}
		return []string{ev.SubjectID}
	case "participants_changed":
		var d participantsDetails
		if json.Unmarshal([]byte(ev.Details), &d) != nil || len(d.Users) == 0 {
			return nil
		}
		if len(d.Users) == 1 {
			return []string{ev.CreatorID, ev.SubjectID}
		}
		return []string{ev.CreatorID}
	}
	return nil
}

// timelineEvent words an event as the run page does. Events the report
// cannot word show their stored summary, or a generic headline.
func (b *builder) timelineEvent(ev RenderTimelineEvent) TimelineEvent {
	T := b.T
	summary := strings.TrimSpace(ev.Summary)
	// The actor is only resolved where it is shown, so the report embeds no
	// picture of a user it doesn't name.
	actorID := pickActorID(ev)
	headline := func(id string) Text {
		names := b.sentence()
		return names.text(T(id, map[string]any{"Name": names.name(b.user(actorID)), "Summary": summary}))
	}
	f := TimelineEvent{Date: b.date(ev.CreateAt)}

	switch ev.EventType {
	case "incident_created":
		f.Icon, f.Headline = IconLifecycle, headline("app.report.timeline.run_started")
	case "run_finished":
		f.Icon, f.Headline = IconLifecycle, headline("app.report.timeline.run_finished")
	case "run_restored":
		f.Icon, f.Headline = IconLifecycle, headline("app.report.timeline.run_restored")
	case "status_updated":
		f.Icon, f.Headline = IconStatus, headline("app.report.timeline.status_posted")
		if summary != "" {
			f.Headline = headline("app.report.timeline.status_changed")
		}
	case "status_update_snoozed":
		f.Icon, f.Headline = IconStatus, headline("app.report.timeline.status_snoozed")
	case "status_update_requested":
		f.Icon, f.Headline = IconRequested, headline("app.report.timeline.status_requested")
	case "owner_changed":
		f.Icon, f.Headline = IconEdit, plain(T("app.report.timeline.owner_changed", map[string]any{"Summary": summary}))
	case "task_state_modified":
		f.Icon, f.Headline = IconTasks, b.taskHeadline(parseTaskStateDetails(ev.Details), b.user(actorID), summary)
	case "assignee_changed":
		f.Icon, f.Headline = IconEdit, plain(T("app.report.timeline.assignee_changed"))
		f.DetailPlain, f.Detail = Text{b.user(actorID)}, summary
	case "ran_slash_command":
		f.Icon, f.Headline = IconEdit, plain(T("app.report.timeline.ran_slash_command"))
		f.DetailPlain, f.Detail = Text{b.user(actorID)}, summary
	case "event_from_post":
		f.Icon, f.Headline = IconEdit, plain(summary)
	case "user_joined_left":
		f.Icon, f.Headline = IconPeople, b.joinedLeftHeadline(ev)
		if len(f.Headline) > 0 {
			f.Detail = summary
		}
	case "participants_changed":
		f.Icon = IconPeople
		f.Headline, f.DetailPlain = b.participantsHeadline(ev)
	case "published_retrospective":
		f.Icon, f.Headline = IconEdit, headline("app.report.timeline.retrospective_published")
	case "canceled_retrospective":
		f.Icon, f.Headline = IconCanceled, headline("app.report.timeline.retrospective_canceled")
	case "status_updates_enabled":
		f.Icon, f.Headline = IconSettings, headline("app.report.timeline.status_updates_enabled")
	case "status_updates_disabled":
		f.Icon, f.Headline = IconSettings, headline("app.report.timeline.status_updates_disabled")
	case "retrospective_enabled":
		f.Icon, f.Headline = IconSettings, headline("app.report.timeline.retrospective_enabled")
	case "retrospective_disabled":
		f.Icon, f.Headline = IconSettings, headline("app.report.timeline.retrospective_disabled")
	case "property_changed":
		f.Icon, f.Headline = IconEdit, b.propertyHeadline(ev.Details, actorID)
	}

	if f.Headline = f.Headline.trimSpace(); len(f.Headline) == 0 {
		f.Headline = plain(cmp.Or(summary, T("app.report.timeline.event")))
	}
	return f
}

// taskHeadline words a task's check, skip and other changes. Without a
// known action it shows the stored summary, its bold marks turned into
// quotes.
func (b *builder) taskHeadline(td taskStateDetails, actor Segment, summary string) Text {
	key := map[string]string{
		"check":                "checked",
		"uncheck":              "unchecked",
		"skip":                 "skipped",
		"restore":              "restored",
		"requirements_updated": "requirements_updated",
	}[td.Action]
	if key == "" && summary != "" {
		return Text{actor}.append(Segment{Text: " " + strings.ReplaceAll(summary, "**", `"`)})
	}
	names := b.sentence()
	args := map[string]any{"Name": names.name(actor), "Item": td.Item}
	switch {
	case key == "":
		return names.text(b.T("app.report.timeline.task.updated", args))
	case td.Item == "":
		return names.text(b.T("app.report.timeline.task."+key+"_a_task", args))
	default:
		return names.text(b.T("app.report.timeline.task."+key, args))
	}
}

// changedUser shows the one user a participant change is about. The event
// stores their username and, as its subject, their ID; the sentence puts an
// "@" before the name, so it stays a username, their current one when known.
func (b *builder) changedUser(id, storedUsername string) Segment {
	username := storedUsername
	if u, ok := b.users[id]; ok && id != "" && u.Username != "" {
		username = u.Username
	}
	return Segment{Text: username, User: true, Avatar: b.avatarRef(id)}
}

// joinedLeftHeadline says who joined or left the run.
func (b *builder) joinedLeftHeadline(ev RenderTimelineEvent) Text {
	var d participantsDetails
	if json.Unmarshal([]byte(ev.Details), &d) != nil {
		return nil
	}
	if d.Title != "" || len(d.Users) == 0 {
		return plain(d.Title)
	}
	names := b.sentence()
	args := map[string]any{"User": names.name(b.changedUser(ev.SubjectID, d.Users[0]))}
	if d.Action == "joined" {
		return names.text(b.T("app.report.timeline.user_joined", args))
	}
	return names.text(b.T("app.report.timeline.user_left", args))
}

// participantsHeadline says who added or removed whom. When several users
// changed, the headline counts them and the detail names them. The event's
// creator is the requester; its subject is the changed user only when there
// is one, so a list of users is named by their stored usernames.
func (b *builder) participantsHeadline(ev RenderTimelineEvent) (headline, detail Text) {
	var d participantsDetails
	if json.Unmarshal([]byte(ev.Details), &d) != nil || len(d.Users) == 0 {
		return nil, nil
	}
	action := "removed"
	if d.Action == "joined" {
		action = "added"
	}
	requester := Segment{Text: d.Requester}
	if ev.CreatorID != "" {
		requester = b.user(ev.CreatorID)
	}
	names := b.sentence()
	args := map[string]any{"Name": names.name(requester), "Count": len(d.Users)}
	if len(d.Users) == 1 {
		args["User"] = names.name(b.changedUser(ev.SubjectID, d.Users[0]))
		return names.text(b.T("app.report.timeline.participants."+action+"_one", args)), nil
	}
	mentions := make([]string, len(d.Users))
	for i, u := range d.Users {
		mentions[i] = "@" + names.name(b.userByUsername(u))
	}
	args["Users"] = strings.Join(mentions, ", ")
	return names.text(b.T("app.report.timeline.participants."+action+"_many", args)),
		names.text(b.T("app.report.timeline.participants."+action+"_list", args))
}

// propertyHeadline says how an attribute changed.
func (b *builder) propertyHeadline(detailsJSON, actorID string) Text {
	var d propertyDetails
	if json.Unmarshal([]byte(detailsJSON), &d) != nil || d.Name == "" {
		return nil
	}
	names := b.sentence()
	args := map[string]any{"Name": names.name(b.user(actorID)), "Property": d.Name}
	switch {
	case d.NewValue == nil:
		return names.text(b.T("app.report.timeline.property_cleared", args))
	case d.OldValue == nil:
		args["Value"] = *d.NewValue
		return names.text(b.T("app.report.timeline.property_set", args))
	default:
		args["Old"], args["New"] = *d.OldValue, *d.NewValue
		return names.text(b.T("app.report.timeline.property_updated", args))
	}
}
