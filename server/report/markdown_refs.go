// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package report

import (
	"strings"
	"unicode"

	"github.com/mattermost/mattermost-plugin-playbooks/server/report/markdown/mattermost"
)

// maxExcerptRunes is how much of a linked post its preview shows.
const maxExcerptRunes = 300

// markdownRefs shows the resolved references the way the report shows
// everything else: names in the server's name format, dates in the report's
// time zone.
func (b *builder) markdownRefs(m RenderMarkdownRefs) *mattermost.Refs {
	refs := &mattermost.Refs{
		SiteURL:     m.SiteURL,
		Users:       make(map[string]string, len(m.Users)),
		Channels:    make(map[string]mattermost.Channel, len(m.Channels)),
		CustomEmoji: m.CustomEmoji,
		Permalinks:  make(map[string]mattermost.Permalink, len(m.Permalinks)),
		Images:      make(map[string]mattermost.Image, len(m.Images)),
	}
	for username, u := range m.Users {
		if name := b.displayName(u); name != "" {
			refs.Users[strings.ToLower(username)] = name
		}
	}
	for name, ch := range m.Channels {
		if ch.DisplayName != "" {
			refs.Channels[strings.ToLower(name)] = mattermost.Channel{DisplayName: ch.DisplayName, URL: ch.URL}
		}
	}
	for id, p := range m.Permalinks {
		refs.Permalinks[id] = mattermost.Permalink{
			Author:  b.inlineUserName(p.Author),
			Channel: p.ChannelName,
			Date:    b.date(p.CreateAt),
			Excerpt: excerpt(p.Message, maxExcerptRunes),
		}
	}
	for id, img := range m.Images {
		if img.URI != "" {
			refs.Images[id] = mattermost.Image{URI: img.URI, Width: img.Width, Height: img.Height}
		}
	}
	return refs
}

// excerpt is s on one line, cut to at most n runes.
func excerpt(s string, n int) string {
	s = strings.Join(strings.FieldsFunc(s, unicode.IsSpace), " ")
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return strings.TrimRightFunc(string(runes[:n]), unicode.IsSpace) + "…"
}
