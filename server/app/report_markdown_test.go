// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin/plugintest"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/mattermost/mattermost-plugin-playbooks/server/report"
)

func encodePNG(t *testing.T, width, height int) []byte {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, width, height))))
	return buf.Bytes()
}

func TestReportServiceResolveMarkdownRefs(t *testing.T) {
	const (
		site      = "https://chat.example.com"
		requester = "requester"
		teamID    = "team1"
	)
	id := func(prefix string) string { return prefix + strings.Repeat("x", 26-len(prefix)) }
	visiblePost, hiddenPost, deletedPost := id("visiblepost"), id("hiddenpost"), id("deletedpost")
	visibleFile, hiddenFile := id("visiblefile"), id("hiddenfile")

	enabled := true
	siteURL := site
	api := &plugintest.API{}
	api.On("GetConfig").Return(&model.Config{ServiceSettings: model.ServiceSettings{SiteURL: &siteURL, EnableCustomEmoji: &enabled}})

	api.On("GetUsersByUsernames", mock.Anything).Return([]*model.User{
		{Id: "alice", Username: "alice", FirstName: "Alice", LastName: "Admin"},
		{Id: "eve", Username: "eve", FirstName: "Eve", LastName: "Elsewhere"},
	}, nil)
	api.On("HasPermissionTo", requester, model.PermissionViewMembers).Return(false)
	api.On("HasPermissionToTeam", requester, teamID, model.PermissionViewMembers).Return(true)
	api.On("GetTeamMember", teamID, "alice").Return(&model.TeamMember{TeamId: teamID, UserId: "alice"}, nil)
	api.On("GetTeamMember", teamID, "eve").Return(nil, model.NewAppError("GetTeamMember", "not_found", nil, "", 404))

	api.On("GetTeam", teamID).Return(&model.Team{Id: teamID, Name: "ops"}, nil)
	open := &model.Channel{Id: "open", TeamId: teamID, Name: "town", DisplayName: "Town", Type: model.ChannelTypeOpen}
	private := &model.Channel{Id: "private", TeamId: teamID, Name: "secret", DisplayName: "Secret", Type: model.ChannelTypePrivate}
	notFound := model.NewAppError("Get", "not_found", nil, "", 404)
	api.On("GetChannelByName", teamID, "town", true).Return(open, nil)
	api.On("GetChannelByName", teamID, "secret", true).Return(private, nil)
	api.On("GetChannelByName", teamID, "missing", true).Return(nil, notFound)
	api.On("GetChannel", "open").Return(open, nil)
	api.On("GetChannel", "private").Return(private, nil)
	api.On("HasPermissionToChannel", requester, "open", model.PermissionReadChannel).Return(false)
	api.On("HasPermissionToTeam", requester, teamID, model.PermissionReadPublicChannel).Return(true)
	api.On("HasPermissionToChannel", requester, "private", model.PermissionReadChannel).Return(false)

	api.On("GetEmojiByName", "acme-logo").Return(&model.Emoji{Id: "e1", Name: "acme-logo"}, nil)
	api.On("GetEmojiImage", "e1").Return(encodePNG(t, 4, 4), "png", nil)
	api.On("GetEmojiByName", "nope").Return(nil, notFound)

	api.On("GetPost", visiblePost).Return(&model.Post{Id: visiblePost, ChannelId: "open", UserId: "alice", CreateAt: 1000, Message: "hello"}, nil)
	api.On("GetPost", hiddenPost).Return(&model.Post{Id: hiddenPost, ChannelId: "private", UserId: "alice", Message: "secret"}, nil)
	api.On("GetPost", deletedPost).Return(&model.Post{Id: deletedPost, ChannelId: "open", DeleteAt: 1}, nil)
	api.On("GetUser", "alice").Return(&model.User{Id: "alice", Username: "alice", FirstName: "Alice", LastName: "Admin"}, nil)

	api.On("GetFileInfo", visibleFile).Return(&model.FileInfo{Id: visibleFile, PostId: visiblePost, Size: 100}, nil)
	api.On("GetFileInfo", hiddenFile).Return(&model.FileInfo{Id: hiddenFile, PostId: hiddenPost, Size: 100}, nil)
	api.On("GetFile", visibleFile).Return(encodePNG(t, 3200, 100), nil)

	rc := report.RenderContext{
		Sections: report.SectionFlags{ExecutiveSummary: true},
		Run: report.RenderRun{Summary: "@alice @eve @nobody ~town ~secret ~missing :acme-logo: :nope: :rocket:\n\n" +
			site + "/ops/pl/" + visiblePost + " " + site + "/ops/pl/" + hiddenPost + " " + site + "/ops/pl/" + deletedPost + "\n\n" +
			"![a](/api/v4/files/" + visibleFile + ") ![b](/api/v4/files/" + hiddenFile + ")"},
		// Sections that aren't shown aren't looked up.
		StatusUpdates: []report.RenderStatusUpdate{{Message: "@unlisted"}},
	}

	s := newTestReportService(api)
	refs := s.resolveMarkdownRefs(context.Background(), &PlaybookRun{TeamID: teamID}, requester, site, rc)

	require.Equal(t, site, refs.SiteURL)
	require.Equal(t, map[string]report.RenderUser{"alice": {UserID: "alice", Username: "alice", DisplayName: "Alice Admin"}}, refs.Users)
	require.Equal(t, map[string]report.RenderChannelRef{"town": {DisplayName: "Town", URL: site + "/ops/channels/town"}}, refs.Channels)
	require.Len(t, refs.CustomEmoji, 1)
	require.True(t, strings.HasPrefix(refs.CustomEmoji["acme-logo"], "data:image/png;base64,"))
	require.Equal(t, map[string]report.RenderPermalink{visiblePost: {
		Author:      report.RenderUser{UserID: "alice", Username: "alice", DisplayName: "Alice Admin"},
		ChannelName: "Town",
		CreateAt:    1000,
		Message:     "hello",
	}}, refs.Permalinks)
	require.Len(t, refs.Images, 1)
	require.Equal(t, 1600, refs.Images[visibleFile].Width)
	require.Equal(t, 50, refs.Images[visibleFile].Height)
	require.Zero(t, refs.Unresolved)
	api.AssertNotCalled(t, "GetUsersByUsernames", []string{"unlisted"})
}

func TestReportServiceMarkdownRefsWithoutViewMembers(t *testing.T) {
	api := &plugintest.API{}
	api.On("GetUsersByUsernames", []string{"alice"}).Return([]*model.User{{Id: "alice", Username: "alice"}}, nil)
	api.On("HasPermissionTo", "requester", model.PermissionViewMembers).Return(false)
	api.On("HasPermissionToTeam", "requester", "team1", model.PermissionViewMembers).Return(false)

	users := newTestReportService(api).mentionedUsers(newRefLookup(context.Background()), "team1", "requester", []string{"alice"})
	require.Empty(t, users)
}

func TestReportServiceMarkdownRefsCap(t *testing.T) {
	api := &plugintest.API{}
	disabled := false
	api.On("GetConfig").Return(&model.Config{ServiceSettings: model.ServiceSettings{EnableCustomEmoji: &disabled}})

	var body strings.Builder
	for i := range maxReportLookups + 10 {
		fmt.Fprintf(&body, ":custom-%d: ", i)
	}
	rc := report.RenderContext{Sections: report.SectionFlags{ExecutiveSummary: true}, Run: report.RenderRun{Summary: body.String()}}
	refs := newTestReportService(api).resolveMarkdownRefs(context.Background(), &PlaybookRun{TeamID: "team1"}, "requester", "", rc)
	require.Equal(t, 10, refs.Unresolved)
	require.Empty(t, refs.CustomEmoji)
}

func newRefLookup(ctx context.Context) *refLookup {
	return &refLookup{ctx: ctx, slots: make(chan struct{}, reportLookupConcurrency)}
}

func TestLookupAll(t *testing.T) {
	keys := []string{"fast", "slow", "missing"}
	got := lookupAll(newRefLookup(context.Background()), keys, 50*time.Millisecond, func(key string) (string, bool) {
		if key == "slow" {
			time.Sleep(time.Second)
		}
		return strings.ToUpper(key), key != "missing"
	})
	require.Equal(t, map[string]string{"fast": "FAST"}, got)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.Empty(t, lookupAll(newRefLookup(ctx), keys, time.Second, func(key string) (string, bool) { return key, true }))
}

func TestLookupAllStopsWhenEverySlotHangs(t *testing.T) {
	l := newRefLookup(context.Background())
	release := make(chan struct{})
	defer close(release)
	keys := make([]string, reportLookupConcurrency*3)
	for i := range keys {
		keys[i] = fmt.Sprint(i)
	}

	start := time.Now()
	got := lookupAll(l, keys, 50*time.Millisecond, func(string) (string, bool) {
		<-release
		return "", true
	})
	require.Empty(t, got)
	require.Less(t, time.Since(start), time.Second)

	// The hung calls still hold every slot, so later lookups don't add to them.
	require.Len(t, l.slots, reportLookupConcurrency)
	require.Empty(t, lookupAll(l, []string{"next"}, 50*time.Millisecond, func(string) (string, bool) { return "", true }))
}

func TestReportServiceCustomEmojiShareTheImageBudget(t *testing.T) {
	api := &plugintest.API{}
	enabled := true
	api.On("GetConfig").Return(&model.Config{ServiceSettings: model.ServiceSettings{EnableCustomEmoji: &enabled}})
	api.On("GetEmojiByName", "big").Return(&model.Emoji{Id: "e1", Name: "big"}, nil)
	api.On("GetEmojiImage", "e1").Return(encodePNG(t, 4, 4), "png", nil)

	l := newRefLookup(context.Background())
	l.imageBytes.Store(maxReportImagesBytes - 10)
	require.Equal(t, map[string]string{"big": ""}, newTestReportService(api).customEmoji(l, []string{"big"}))
}

func mustDecodeDataURI(t *testing.T, uri string) []byte {
	t.Helper()
	_, encoded, found := strings.Cut(uri, ",")
	require.True(t, found)
	data, err := base64.StdEncoding.DecodeString(encoded)
	require.NoError(t, err)
	return data
}

// withEXIFOrientation adds an EXIF orientation tag to a JPEG.
func withEXIFOrientation(t *testing.T, jpg []byte, orientation byte) []byte {
	t.Helper()
	tiff := []byte{'M', 'M', 0, 42, 0, 0, 0, 8, 0, 1, 0x01, 0x12, 0, 3, 0, 0, 0, 1, 0, orientation, 0, 0, 0, 0, 0, 0}
	payload := append([]byte("Exif\x00\x00"), tiff...)
	segment := append([]byte{0xFF, 0xE1, byte((len(payload) + 2) >> 8), byte(len(payload) + 2)}, payload...)
	require.Equal(t, []byte{0xFF, 0xD8}, jpg[:2])
	return append(append([]byte{0xFF, 0xD8}, segment...), jpg[2:]...)
}

func TestEmbedImageOrientation(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 40, 20)), nil))
	rotated := withEXIFOrientation(t, buf.Bytes(), 6)

	// Passed through: the browser turns it, so the size is the turned one.
	img, ok := embedImage(rotated)
	require.True(t, ok)
	require.Equal(t, [2]int{20, 40}, [2]int{img.Width, img.Height})

	// Re-encoded: the pixels themselves are turned.
	var big bytes.Buffer
	require.NoError(t, jpeg.Encode(&big, image.NewRGBA(image.Rect(0, 0, 3200, 100)), nil))
	img, ok = embedImage(withEXIFOrientation(t, big.Bytes(), 6))
	require.True(t, ok)
	require.Equal(t, [2]int{50, 1600}, [2]int{img.Width, img.Height})
	decoded, err := jpeg.DecodeConfig(bytes.NewReader(mustDecodeDataURI(t, img.URI)))
	require.NoError(t, err)
	require.Equal(t, [2]int{50, 1600}, [2]int{decoded.Width, decoded.Height})
}

func TestEmbedImage(t *testing.T) {
	small := encodePNG(t, 20, 10)
	img, ok := embedImage(small)
	require.True(t, ok)
	require.Equal(t, dataURI("image/png", small), img.URI)
	require.Equal(t, [2]int{20, 10}, [2]int{img.Width, img.Height})

	img, ok = embedImage(encodePNG(t, 100, 4000))
	require.True(t, ok)
	require.Equal(t, [2]int{40, 1600}, [2]int{img.Width, img.Height})
	require.True(t, strings.HasPrefix(img.URI, "data:image/png;base64,"))

	// A narrow image that only needs its height scaled isn't passed through.
	img, ok = embedImage(encodePNG(t, 1, 4000))
	require.True(t, ok)
	require.Equal(t, [2]int{1, 1600}, [2]int{img.Width, img.Height})
	decoded, err := png.DecodeConfig(bytes.NewReader(mustDecodeDataURI(t, img.URI)))
	require.NoError(t, err)
	require.Equal(t, 1600, decoded.Height)

	_, ok = embedImage([]byte("<svg xmlns='http://www.w3.org/2000/svg'/>"))
	require.False(t, ok)
}
