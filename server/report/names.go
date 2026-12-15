// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package report

import (
	"strconv"
	"strings"
)

// Private-use characters around a token, so no translation contains one.
const (
	tokenStart = "\uE000"
	tokenEnd   = "\uE001"
)

// user shows one of the report's users by name, with their picture.
func (b *builder) user(id string) Segment {
	return Segment{Text: b.userName(id), User: true, Avatar: b.avatarRef(id)}
}

// inlineUser shows a user the caller already resolved, with their picture
// when they are one of the report's users.
func (b *builder) inlineUser(u RenderUser) Segment {
	return Segment{Text: b.inlineUserName(u), User: true, Avatar: b.avatarRef(u.UserID)}
}

// userByUsername shows a user the run's timeline names only by username like
// any other user when they are one of the report's users, and as that
// username, in plain text, otherwise.
func (b *builder) userByUsername(username string) Segment {
	id, ok := b.usernames[username]
	if !ok {
		return Segment{Text: username}
	}
	seg := b.user(id)
	seg.Mention = username
	return seg
}

// avatarRef returns the Ref of the picture of the report's user id, adding
// the picture to the report the first time. It is 0, for the placeholder,
// when the user has no picture or is shown as an unknown user.
func (b *builder) avatarRef(id string) int {
	u, ok := b.users[id]
	if !ok || u.Avatar == "" || b.displayName(u) == "" {
		return 0
	}
	if ref, ok := b.avatarRefs[id]; ok {
		return ref
	}
	ref := len(b.avatars) + 1
	b.avatars = append(b.avatars, Avatar{Ref: ref, URI: u.Avatar})
	b.avatarRefs[id] = ref
	return ref
}

// sentence turns a translated sentence that names users into Text. The
// translation gets a token in place of each name and decides where it goes;
// text then splits the tokens back out into the names' segments.
type sentence struct {
	prefix string
	names  []Segment
}

func (b *builder) sentence() *sentence {
	return &sentence{prefix: b.tokenPrefix}
}

// name returns the token to put in the translation's arguments for seg.
func (s *sentence) name(seg Segment) string {
	s.names = append(s.names, seg)
	return s.prefix + strconv.Itoa(len(s.names)-1) + tokenEnd
}

// text splits a translation made with tokens from name into segments. The
// timeline's translations put an "@" before some names, as the run page
// shows them as mentions; it is dropped before a user's name, which is shown
// like everywhere else, and kept before a plain username. The dropped "@"
// stays in Mention, for output without pictures.
func (s *sentence) text(translated string) Text {
	var out Text
	rest := translated
	for {
		start := strings.Index(rest, s.prefix)
		if start < 0 {
			break
		}
		before, after := rest[:start], rest[start+len(s.prefix):]
		end := strings.Index(after, tokenEnd)
		if end < 0 {
			break
		}
		i, err := strconv.Atoi(after[:end])
		if err != nil || i >= len(s.names) {
			break
		}
		seg := s.names[i]
		if seg.User {
			var mentioned bool
			before, mentioned = strings.CutSuffix(before, "@")
			if !mentioned {
				seg.Mention = ""
			}
		}
		out = out.append(Segment{Text: before}).append(seg)
		rest = after[end+len(tokenEnd):]
	}
	return out.append(Segment{Text: rest})
}

// append adds seg, joining plain text to the plain text before it and
// dropping empty plain text.
func (t Text) append(seg Segment) Text {
	if seg.User {
		return append(t, seg)
	}
	if seg.Text == "" {
		return t
	}
	if n := len(t); n > 0 && !t[n-1].User {
		t[n-1].Text += seg.Text
		return t
	}
	return append(t, seg)
}

// join lists segments, separated by commas.
func join(segs []Segment) Text {
	var out Text
	for i, seg := range segs {
		if i > 0 {
			out = out.append(Segment{Text: ", "})
		}
		out = out.append(seg)
	}
	return out
}
