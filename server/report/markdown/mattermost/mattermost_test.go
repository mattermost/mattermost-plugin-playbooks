// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package mattermost

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
)

const siteURL = "https://mm.example.com"

const postID = "abcdefghijklmnopqrstuvwxyz"
const fileID = "zyxwvutsrqponmlkjihgfedcba"

var md = goldmark.New(goldmark.WithExtensions(extension.GFM, Extension))

func render(t *testing.T, source string, refs *Refs) string {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, md.Convert([]byte(source), &buf, parser.WithContext(NewContext(refs))))
	return strings.TrimSpace(buf.String())
}

func testRefs() *Refs {
	return &Refs{
		SiteURL:     siteURL,
		Users:       map[string]string{"alice": "Alice Adams", "bob.smith": "Bob Smith"},
		Channels:    map[string]Channel{"town-square": {DisplayName: "Town Square", URL: siteURL + "/team/channels/town-square"}},
		CustomEmoji: map[string]string{"party-parrot": "data:image/png;base64,AAAA", "no-image": ""},
		Permalinks:  map[string]Permalink{postID: {Author: "Bob Smith", Channel: "Town Square", Date: "Jan 2, 2026", Excerpt: "<b>hi</b>"}},
		Images:      map[string]Image{fileID: {URI: "data:image/png;base64,BBBB", Width: 20, Height: 10}},
	}
}

func TestMentions(t *testing.T) {
	refs := testRefs()
	for name, tc := range map[string]struct{ in, want string }{
		"resolved":           {"hi @alice", `<p>hi <span class="mention">@Alice Adams</span></p>`},
		"case insensitive":   {"@ALICE", `<p><span class="mention">@Alice Adams</span></p>`},
		"trailing period":    {"thanks @alice.", `<p>thanks <span class="mention">@Alice Adams</span>.</p>`},
		"dotted username":    {"@bob.smith!", `<p><span class="mention">@Bob Smith</span>!</p>`},
		"special":            {"@here now", `<p><span class="mention">@here</span> now</p>`},
		"unknown is text":    {"@nobody", `<p>@nobody</p>`},
		"email is not":       {"alice@alice.com", `<p><a href="mailto:alice@alice.com">alice@alice.com</a></p>`},
		"code is not":        {"`@alice`", `<p><code>@alice</code></p>`},
		"escaped html":       {"@alice&lt;b>", `<p><span class="mention">@Alice Adams</span>&lt;b&gt;</p>`},
		"over length is not": {"@" + strings.Repeat("a", MaxMentionLength+1), "<p>@" + strings.Repeat("a", MaxMentionLength+1) + "</p>"},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, render(t, tc.in, refs))
		})
	}
}

func TestChannelLinks(t *testing.T) {
	refs := testRefs()
	assert.Equal(t, `<p>see <a class="channel-mention" href="https://mm.example.com/team/channels/town-square">~Town Square</a>.</p>`, render(t, "see ~town-square.", refs))
	assert.Equal(t, `<p>~secret</p>`, render(t, "~secret", refs))
	assert.Equal(t, `<p><del>struck</del></p>`, render(t, "~~struck~~", refs))
}

func TestEmoji(t *testing.T) {
	refs := testRefs()
	assert.Equal(t, `<p><span class="emoji" title=":rocket:">🚀</span></p>`, render(t, ":rocket:", refs))
	assert.Equal(t, "<p><span class=\"emoji\" title=\":heart:\">\u2764\ufe0f</span></p>", render(t, ":heart:", refs))
	assert.Equal(t, `<p><img class="emoji" src="data:image/png;base64,AAAA" alt=":party-parrot:" title=":party-parrot:"></p>`, render(t, ":party-parrot:", refs))
	assert.Equal(t, `<p><code class="emoji-code">:no-image:</code></p>`, render(t, ":no-image:", refs))
	assert.Equal(t, `<p>:unknown:</p>`, render(t, ":unknown:", refs))
	assert.Equal(t, `<p>at 10:30:00</p>`, render(t, "at 10:30:00", refs))
}

func TestImages(t *testing.T) {
	refs := testRefs()
	assert.Equal(t, `<p><img class="md-image" src="data:image/png;base64,BBBB" alt="chart" width="20" height="10"></p>`,
		render(t, "![chart]("+siteURL+"/api/v4/files/"+fileID+"/preview)", refs))
	assert.Equal(t, `<p><a class="md-image-link" href="https://evil.example.com/x.png">tracker</a></p>`,
		render(t, "![tracker](https://evil.example.com/x.png)", refs))
	assert.Equal(t, `<p>javascript:alert(1)</p>`, render(t, "![](javascript:alert(1))", refs))
	assert.Equal(t, `<p>other</p>`, render(t, "![other](/api/v4/files/"+postID+")", refs))
}

func TestPermalinkCards(t *testing.T) {
	refs := testRefs()
	link := siteURL + "/team/pl/" + postID
	got := render(t, "see "+link+" and ["+"again"+"]("+link+")\n\n- item "+link, refs)
	assert.Equal(t, 1, strings.Count(got, `class="permalink-card"`))
	assert.Contains(t, got, `<strong>Bob Smith</strong> <span>~Town Square</span> <span>Jan 2, 2026</span>`)
	assert.Contains(t, got, `&lt;b&gt;hi&lt;/b&gt;`)
	assert.Less(t, strings.Index(got, "see "), strings.Index(got, "permalink-card"))

	got = render(t, "- one "+link, refs)
	assert.Contains(t, got, "<li>")
	assert.Less(t, strings.Index(got, "permalink-card"), strings.Index(got, "</li>"))

	assert.NotContains(t, render(t, "https://other.example.com/team/pl/"+postID, refs), "permalink-card")
	assert.NotContains(t, render(t, siteURL+"/team/pl/"+fileID, refs), "permalink-card")
}

func TestNoRefs(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, md.Convert([]byte("@alice ~town-square :party-parrot: :rocket:"), &buf))
	assert.Equal(t, `<p>@alice ~town-square :party-parrot: <span class="emoji" title=":rocket:">🚀</span></p>`, strings.TrimSpace(buf.String()))
}

func TestCollect(t *testing.T) {
	refs := Collect(siteURL,
		"@alice. @here @Alice ~town-square_ :party-parrot: :rocket: `@code`",
		"![a]("+siteURL+"/api/v4/files/"+fileID+") "+siteURL+"/team/pl/"+postID+" [x]("+siteURL+"/team/pl/"+postID+")",
		"",
	)
	assert.Equal(t, []string{"alice.", "alice"}, refs.Usernames)
	assert.Equal(t, []string{"town-square_", "town-square"}, refs.ChannelNames)
	assert.Equal(t, []string{"party-parrot"}, refs.CustomEmoji)
	assert.Equal(t, []string{postID}, refs.PostIDs)
	assert.Equal(t, []string{fileID}, refs.FileIDs)
	assert.Equal(t, 7, refs.Count())
}

func TestURLs(t *testing.T) {
	assert.Equal(t, postID, PermalinkPostID("/team/pl/"+postID, siteURL))
	assert.Equal(t, postID, PermalinkPostID("https://MM.example.com/team/pl/"+postID+"?q=1", siteURL))
	assert.Equal(t, postID, PermalinkPostID("https://mm.example.com/sub/team/pl/"+postID, "https://mm.example.com/sub"))
	assert.Empty(t, PermalinkPostID("https://mm.example.com/team/pl/"+postID, "https://mm.example.com/sub"))
	assert.Empty(t, PermalinkPostID("http://mm.example.com/team/pl/"+postID, siteURL))
	assert.Empty(t, PermalinkPostID("https://mm.example.com/team/pl/short", siteURL))
	assert.Empty(t, PermalinkPostID("//other.example.com/team/pl/"+postID, siteURL))

	assert.Equal(t, fileID, FileID("/api/v4/files/"+fileID, siteURL))
	assert.Equal(t, fileID, FileID(siteURL+"/api/v4/files/"+fileID+"/thumbnail", siteURL))
	assert.Empty(t, FileID(siteURL+"/api/v4/files/"+fileID+"/link", siteURL))
	assert.Empty(t, FileID("https://other.example.com/api/v4/files/"+fileID, siteURL))
}

func TestReferenceBoundaries(t *testing.T) {
	refs := testRefs()
	refs.Users["alice_"] = "Alice Underscore"
	for name, tc := range map[string]struct{ in, want string }{
		"consecutive emoji":      {":rocket::heart:", "<p><span class=\"emoji\" title=\":rocket:\">🚀</span><span class=\"emoji\" title=\":heart:\">\u2764\ufe0f</span></p>"},
		"emoji joined to word":   {":rocket:abc", `<p>:rocket:abc</p>`},
		"mention in emphasis":    {"_@alice_", `<p><em><span class="mention">@Alice Adams</span></em></p>`},
		"channel in emphasis":    {"_~town-square_", `<p><em><a class="channel-mention" href="https://mm.example.com/team/channels/town-square">~Town Square</a></em></p>`},
		"after non-ascii":        {"こんにちは@alice", `<p>こんにちは<span class="mention">@Alice Adams</span></p>`},
		"double at is not":       {"@@alice", `<p>@@alice</p>`},
		"escaped underscore":     {`\_@alice_ hi`, `<p>_<span class="mention">@Alice Underscore</span> hi</p>`},
		"trailing underscore ok": {"@bob.smith_ hi", `<p><span class="mention">@Bob Smith</span>_ hi</p>`},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, render(t, tc.in, refs))
		})
	}
}

func TestImageText(t *testing.T) {
	refs := testRefs()
	assert.Equal(t, `<p><a class="md-image-link" href="https://example.com/x?a=1&amp;b=2">R&amp;D</a></p>`,
		render(t, "![R&amp;D](https://example.com/x?a=1&amp;b=2)", refs))
	assert.Equal(t, `<p><a href="https://ci.example.com">build</a></p>`,
		render(t, "[![build](https://img.example.com/badge.png)](https://ci.example.com)", refs))
	assert.Contains(t, render(t, "![chart](//mm.example.com/api/v4/files/"+fileID+")", refs), `class="md-image"`)
	assert.Contains(t, render(t, "[x](https://mm.example.com/team/pl/"+postID+"?a=1&amp;b=2)", refs), "permalink-card")
}

func TestEmbedLimit(t *testing.T) {
	limited := testRefs().WithEmbedLimit(len("data:image/png;base64,BBBB") + len("data:image/png;base64,AAAA"))
	image := "![chart](/api/v4/files/" + fileID + ")"

	assert.Contains(t, render(t, image, limited), `class="md-image"`)
	assert.Contains(t, render(t, ":party-parrot:", limited), `<img class="emoji"`)
	assert.Equal(t, `<p>chart</p>`, render(t, image, limited))
	assert.Equal(t, `<p><code class="emoji-code">:party-parrot:</code></p>`, render(t, ":party-parrot:", limited))
}
