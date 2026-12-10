// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package report

import (
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/stretchr/testify/require"
)

func avatarUsers() map[string]RenderUser {
	return map[string]RenderUser{
		"u1": {UserID: "u1", Username: "alice", DisplayName: "Alice Admin", Avatar: "data:image/png;base64,QUxJQ0U="},
		"u2": {UserID: "u2", Username: "bob", DisplayName: "Bob Builder", Avatar: "data:image/png;base64,Qk9C"},
		// carol's picture could not be fetched.
		"u3": {UserID: "u3", Username: "carol", DisplayName: "Carol Chen"},
		// Resolved without a name, so shown as an unknown user.
		"u4": {UserID: "u4", Avatar: "data:image/png;base64,SElEREVO"},
	}
}

func TestSentence(t *testing.T) {
	b := newBuilder(avatarUsers(), testOptions())
	alice, bob := b.user("u1"), b.user("u2")

	t.Run("names go wherever the translation puts them", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			translate func(first, second string) string
			want      Text
		}{
			{"first", func(a, _ string) string { return a + " posted" }, Text{alice, {Text: " posted"}}},
			{"last", func(a, _ string) string { return "Run started by " + a }, Text{{Text: "Run started by "}, alice}},
			{"alone", func(a, _ string) string { return a }, Text{alice}},
			{"reordered", func(a, b string) string { return b + " und " + a }, Text{bob, {Text: " und "}, alice}},
			{"repeated", func(a, _ string) string { return a + ", " + a }, Text{alice, {Text: ", "}, alice}},
			{"no names", func(_, _ string) string { return "Nothing happened" }, Text{{Text: "Nothing happened"}}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				names := b.sentence()
				first, second := names.name(alice), names.name(bob)
				require.Equal(t, tc.want, names.text(tc.translate(first, second)))
			})
		}
	})

	t.Run("an @ before a user's name is dropped", func(t *testing.T) {
		names := b.sentence()
		got := names.text("Alice added @" + names.name(bob) + " to the run")
		require.Equal(t, Text{{Text: "Alice added "}, bob, {Text: " to the run"}}, got)
	})

	t.Run("a mentioned user keeps their username for text-only output", func(t *testing.T) {
		names := b.sentence()
		got := names.text("Alice added @" + names.name(b.userByUsername("bob")) + " to the run")
		require.Equal(t, Text{{Text: "Alice added "}, {Text: "bob", User: true, Avatar: bob.Avatar, Mention: "bob"}, {Text: " to the run"}}, got)
		require.Equal(t, "Alice added @bob to the run", got.String())
	})

	t.Run("a user named without an @ is not a mention", func(t *testing.T) {
		names := b.sentence()
		got := names.text("Alice added " + names.name(b.userByUsername("bob")) + " to the run")
		require.Equal(t, Text{{Text: "Alice added "}, bob, {Text: " to the run"}}, got)
		require.Equal(t, "Alice added bob to the run", got.String())
	})

	t.Run("an @ before a name that is not a user stays plain text", func(t *testing.T) {
		names := b.sentence()
		got := names.text("@" + names.name(b.userByUsername("ghost")) + " joined the run")
		require.Equal(t, Text{{Text: "@ghost joined the run"}}, got)
	})

	t.Run("text that looks like a token is not a name", func(t *testing.T) {
		names := b.sentence()
		forged := tokenStart + "0" + tokenEnd
		other := newBuilder(avatarUsers(), testOptions()).sentence().prefix + "0" + tokenEnd
		got := names.text(names.name(alice) + " renamed " + forged + other)
		require.Equal(t, Text{alice, {Text: " renamed " + forged + other}}, got)
	})
}

func TestAvatarRefs(t *testing.T) {
	b := newBuilder(avatarUsers(), testOptions())

	require.Equal(t, Segment{Text: "bob", User: true, Avatar: 1}, b.user("u2"), "refs follow the order users are first named")
	require.Equal(t, Segment{Text: "alice", User: true, Avatar: 2}, b.user("u1"))
	require.Equal(t, 1, b.user("u2").Avatar, "a user named again keeps their picture")
	require.Equal(t, Segment{Text: "carol", User: true}, b.user("u3"), "no picture, placeholder")
	require.Equal(t, Segment{Text: "Unknown user", User: true}, b.user("u4"), "an unknown user gets no picture, even with one fetched")
	require.Equal(t, Segment{Text: "Unknown user", User: true}, b.user("ghost"))
	require.Equal(t, Segment{Text: "ghost", User: true}, b.inlineUser(RenderUser{UserID: "ghost", Username: "ghost", Avatar: "data:image/png;base64,R0hPU1Q="}),
		"a picture is only taken from the report's users")

	require.Equal(t, []Avatar{
		{Ref: 1, URI: "data:image/png;base64,Qk9C"},
		{Ref: 2, URI: "data:image/png;base64,QUxJQ0U="},
	}, b.avatars, "each picture is kept once")
}

func TestBuildRunAvatars(t *testing.T) {
	base := func() RenderContext {
		return RenderContext{
			Sections:      SectionFlags{ExecutiveSummary: true, StatusUpdates: true},
			Owner:         avatarUsers()["u1"],
			StatusUpdates: []RenderStatusUpdate{{AuthorID: "u1", Message: "hi"}, {AuthorID: "u3", Message: "hey"}},
			Users:         avatarUsers(),
		}
	}

	t.Run("standalone names get their user's picture", func(t *testing.T) {
		r := BuildRun(base(), testOptions())
		require.Equal(t, []Avatar{{Ref: 1, URI: "data:image/png;base64,QUxJQ0U="}}, r.Avatars)
		require.Equal(t, Text{{Text: "alice", User: true, Avatar: 1}}, r.Details[0].Value)
		require.Equal(t, Text{{Text: "alice", User: true, Avatar: 1}}, r.StatusUpdates.Updates[0].Author)
		require.Equal(t, Text{{Text: "carol", User: true}}, r.StatusUpdates.Updates[1].Author)
	})

	// bob is only named in a section that was left out.
	for name, onlyBob := range map[string]func(*RenderContext){
		"tasks": func(rc *RenderContext) {
			rc.Checklists = []RenderChecklist{{Items: []RenderChecklistItem{{Title: "a", AssigneeID: "u2"}}}}
		},
		"timeline": func(rc *RenderContext) {
			rc.TimelineEvents = []RenderTimelineEvent{{EventType: "run_finished", SubjectID: "u2"}}
		},
		"retrospective": func(rc *RenderContext) {
			rc.Retrospective = RenderRetrospective{Canceled: true, CanceledAt: testStart, CanceledByID: "u2"}
		},
		"transcript": func(rc *RenderContext) { rc.Transcript = []RenderPost{{PostID: "p1", AuthorID: "u2"}} },
	} {
		t.Run("a left-out "+name+" embeds no picture", func(t *testing.T) {
			rc := base()
			onlyBob(&rc)
			require.Equal(t, []Avatar{{Ref: 1, URI: "data:image/png;base64,QUxJQ0U="}}, BuildRun(rc, testOptions()).Avatars)

			rc.Sections = allSections
			require.Len(t, BuildRun(rc, testOptions()).Avatars, 2, "selected, the section shows bob's picture")
		})
	}
}

func TestTimelineEventsThatDontNameTheActor(t *testing.T) {
	for _, ev := range []RenderTimelineEvent{
		{EventType: "owner_changed", SubjectID: "u1", Summary: "@alice to @bob"},
		{EventType: "event_from_post", SubjectID: "u1", Summary: "Database failed over"},
		{EventType: "property_changed", SubjectID: "u1", Details: "not json"},
	} {
		t.Run(ev.EventType, func(t *testing.T) {
			b := newBuilder(avatarUsers(), testOptions())
			b.timelineEvent(ev)
			require.Empty(t, b.avatars, "no picture of an actor the headline doesn't name")
		})
	}
}

func TestForgedTokenInRunData(t *testing.T) {
	forged := tokenStart + "0" + tokenEnd
	rc := RenderContext{
		Sections: allSections,
		TimelineEvents: []RenderTimelineEvent{
			{EventType: "task_state_modified", SubjectID: "u1", Details: `{"action":"check","task":"` + forged + `"}`},
		},
		Users: avatarUsers(),
	}
	got := BuildRun(rc, testOptions()).Timeline.Events[0].Headline
	require.Equal(t, Text{{Text: "alice", User: true, Avatar: 1}, {Text: ` checked off checklist item "` + forged + `"`}}, got)
}

func TestNamesInSentences(t *testing.T) {
	rc := RenderContext{
		Sections: allSections,
		Checklists: []RenderChecklist{{Items: []RenderChecklistItem{
			{Title: "a", AssigneeID: "u2", State: ChecklistItemStateClosed, StateMs: testStart, StateUserID: "u1"},
		}}},
		Retrospective: RenderRetrospective{Canceled: true, CanceledAt: testStart, CanceledByID: "u3"},
		Transcript: []RenderPost{
			{PostID: "p1", AuthorID: "u1", CreateAt: 1},
			{PostID: "p2", AuthorID: "u2", CreateAt: 2, RootID: "p1"},
		},
		Users: avatarUsers(),
	}
	opts := testOptions()
	opts.TranscriptMode = TranscriptModeChronological
	r := BuildRun(rc, opts)

	// The assignee is named before whoever checked the task off.
	bob := Segment{Text: "bob", User: true, Avatar: 1}
	alice := Segment{Text: "alice", User: true, Avatar: 2}
	carol := Segment{Text: "carol", User: true}
	item := r.Tasks.Checklists[0].Items[0]
	require.Equal(t, Text{{Text: "Assigned to "}, bob}, item.Assignee)
	require.Equal(t, Text{{Text: "Checked off by "}, alice, {Text: " on November 14, 2023, 10:13 PM UTC"}}, item.Completed)
	require.Equal(t, Text{{Text: "The retrospective was canceled by "}, carol, {Text: " on November 14, 2023, 10:13 PM UTC."}}, r.Retrospective.Note)
	require.Equal(t, Text{{Text: "reply to "}, alice}, r.Transcript.Posts[1].ParentLabel)
}

func TestParticipantChanges(t *testing.T) {
	users := avatarUsers()
	users["u5"] = RenderUser{UserID: "u5", Username: "frank", DisplayName: "Frank Fox", Avatar: "data:image/png;base64,RlJBTks="}
	opts := testOptions()
	opts.NameFormat = model.ShowFullName

	event := func(ev RenderTimelineEvent) TimelineEvent {
		return newBuilder(users, opts).timelineEvent(ev)
	}
	user := func(name string, ref int) Segment { return Segment{Text: name, User: true, Avatar: ref} }
	mentioned := func(name string, ref int, username string) Segment {
		return Segment{Text: name, User: true, Avatar: ref, Mention: username}
	}

	t.Run("the requester is the creator, shown in the name format", func(t *testing.T) {
		got := event(RenderTimelineEvent{EventType: "participants_changed", CreatorID: "u1", SubjectID: "u2", Details: `{"action":"joined","requester":"alice","users":["bob"]}`})
		require.Equal(t, Text{user("Alice Admin", 1), {Text: " added "}, mentioned("Bob Builder", 2, "bob"), {Text: " to the run"}}, got.Headline)
	})

	t.Run("the one changed user is the subject, not the stored username", func(t *testing.T) {
		got := event(RenderTimelineEvent{EventType: "participants_changed", CreatorID: "u1", SubjectID: "u2", Details: `{"action":"left","requester":"alice","users":["bobby-old"]}`})
		require.Equal(t, Text{user("Alice Admin", 1), {Text: " removed "}, mentioned("Bob Builder", 2, "bob"), {Text: " from the run"}}, got.Headline)
	})

	t.Run("a list of users is resolved by username", func(t *testing.T) {
		got := event(RenderTimelineEvent{EventType: "participants_changed", CreatorID: "u1", SubjectID: "u1", Details: `{"action":"joined","requester":"alice","users":["bob","renamed","frank"]}`})
		require.Equal(t, Text{user("Alice Admin", 1), {Text: " added 3 participants to the run"}}, got.Headline)
		require.Equal(t, Text{
			user("Alice Admin", 1), {Text: " added "}, mentioned("Bob Builder", 2, "bob"), {Text: ", @renamed, "}, mentioned("Frank Fox", 3, "frank"), {Text: " to the run"},
		}, got.DetailPlain)
	})

	t.Run("joined and left name the subject", func(t *testing.T) {
		got := event(RenderTimelineEvent{EventType: "user_joined_left", CreatorID: "u3", SubjectID: "u3", Details: `{"action":"joined","requester":"carol","users":["carol"]}`})
		require.Equal(t, Text{mentioned("Carol Chen", 0, "carol"), {Text: " joined the run"}}, got.Headline)
	})

	t.Run("an unknown subject keeps the stored @username, as plain text", func(t *testing.T) {
		got := event(RenderTimelineEvent{EventType: "user_joined_left", CreatorID: "ghost", SubjectID: "ghost", Details: `{"action":"left","requester":"ghost","users":["ghost"]}`})
		require.Equal(t, Text{{Text: "@ghost left the run"}}, got.Headline)
	})
}

func TestTextTrimSpace(t *testing.T) {
	alice := Segment{Text: "alice", User: true}
	require.Equal(t, Text{alice, {Text: " posted"}}, Text{{Text: "  "}, alice, {Text: " posted \n"}}.trimSpace())
	require.Equal(t, Text{{Text: "x"}}, Text{{Text: " x "}}.trimSpace())
	require.Empty(t, Text{{Text: " "}, {Text: "\t"}}.trimSpace())
	require.Equal(t, Text{alice, {Text: " , "}, alice}, Text{alice, {Text: " , "}, alice}.trimSpace(), "spaces between names stay")
}
