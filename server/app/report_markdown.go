// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	_ "image/gif" // registers the GIF decoder
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/boxes-ltd/imaging"
	"github.com/mattermost/mattermost/server/public/model"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // registers the WebP decoder

	"github.com/mattermost/mattermost-plugin-playbooks/server/report"
	"github.com/mattermost/mattermost-plugin-playbooks/server/report/markdown/mattermost"
)

// Caps on resolving what the report's Markdown refers to. References beyond
// maxReportLookups are shown as written, and the report says how many.
const (
	maxReportLookups        = 500
	reportLookupConcurrency = 6
	reportLookupTimeout     = 500 * time.Millisecond
	reportImageTimeout      = 3 * time.Second

	maxCustomEmojiBytes      = 1024 * 1024
	maxReportImageFileBytes  = 10 * 1024 * 1024
	maxReportImagesBytes     = 20 * 1024 * 1024
	maxReportImagePixels     = 50_000_000
	maxReportImageSide       = 1600
	maxPassthroughImageBytes = 512 * 1024
)

// resolveMarkdownRefs looks up the users, channels, custom emoji, posts and
// image files the report's Markdown refers to, keeping only what userID can
// see. Anything else is left out, so it reads the same as a reference to
// something that doesn't exist.
func (s *ReportService) resolveMarkdownRefs(ctx context.Context, run *PlaybookRun, userID, siteURL string, rc report.RenderContext) report.RenderMarkdownRefs {
	refs := report.RenderMarkdownRefs{SiteURL: siteURL}
	found := mattermost.Collect(siteURL, markdownBodies(rc)...)
	if found.Count() == 0 {
		return refs
	}

	budget := maxReportLookups
	take := func(keys []string) []string {
		n := min(len(keys), budget)
		budget -= n
		refs.Unresolved += len(keys) - n
		return keys[:n]
	}
	usernames := take(found.Usernames)
	channelNames := take(found.ChannelNames)
	emojiNames := take(found.CustomEmoji)
	postIDs := take(found.PostIDs)
	fileIDs := take(found.FileIDs)

	l := &refLookup{ctx: ctx, slots: make(chan struct{}, reportLookupConcurrency)}
	refs.Users = s.mentionedUsers(l, run.TeamID, userID, usernames)
	refs.Channels = s.linkedChannels(l, run.TeamID, userID, siteURL, channelNames)
	refs.CustomEmoji = s.customEmoji(l, emojiNames)
	refs.Permalinks = s.linkedPosts(l, userID, postIDs)
	refs.Images = s.embeddedImages(l, userID, fileIDs)
	return refs
}

// refLookup is one report's lookups. They share reportLookupConcurrency
// slots, and imageBytes counts the image data embedded so far against
// maxReportImagesBytes.
type refLookup struct {
	ctx        context.Context
	slots      chan struct{}
	imageBytes atomic.Int64
}

// fitsImageBudget counts n more bytes of image data, reporting whether
// they fit the report's budget.
func (l *refLookup) fitsImageBudget(n int) bool {
	if l.imageBytes.Add(int64(n)) <= maxReportImagesBytes {
		return true
	}
	l.imageBytes.Add(-int64(n))
	return false
}

// markdownBodies lists the Markdown the report's selected sections show.
func markdownBodies(rc report.RenderContext) []string {
	var bodies []string
	if rc.Sections.ExecutiveSummary {
		bodies = append(bodies, rc.Run.Summary)
	}
	if rc.Sections.StatusUpdates {
		for _, su := range rc.StatusUpdates {
			bodies = append(bodies, su.Message)
		}
	}
	if rc.Sections.Timeline {
		for _, ev := range rc.TimelineEvents {
			bodies = append(bodies, ev.Summary)
		}
	}
	if rc.Sections.Checklists {
		for _, cl := range rc.Checklists {
			for _, item := range cl.Items {
				bodies = append(bodies, item.Title, item.Description)
			}
		}
	}
	if rc.Sections.Retrospective {
		bodies = append(bodies, rc.Retrospective.Body)
	}
	for _, p := range rc.Transcript {
		bodies = append(bodies, p.Message)
	}
	return bodies
}

// mentionedUsers resolves usernames to the users userID may see: everyone
// with the system-wide permission to view members, else the members of the
// run's team when they may view its members.
func (s *ReportService) mentionedUsers(l *refLookup, teamID, userID string, usernames []string) map[string]report.RenderUser {
	if len(usernames) == 0 {
		return nil
	}
	users, _ := callWithTimeout(l, reportLookupTimeout, func() ([]*model.User, bool) {
		users, err := s.pluginAPI.User.ListByUsernames(usernames)
		return users, err == nil
	})
	byID := make(map[string]*model.User, len(users))
	for _, u := range users {
		if u != nil {
			byID[u.Id] = u
		}
	}

	visible := byID
	if !s.pluginAPI.User.HasPermissionTo(userID, model.PermissionViewMembers) {
		visible = nil
		if teamID != "" && s.pluginAPI.User.HasPermissionToTeam(userID, teamID, model.PermissionViewMembers) {
			ids := make([]string, 0, len(byID))
			for id := range byID {
				ids = append(ids, id)
			}
			visible = lookupAll(l, ids, reportLookupTimeout, func(id string) (*model.User, bool) {
				member, err := s.pluginAPI.Team.GetMember(teamID, id)
				return byID[id], err == nil && member != nil && member.DeleteAt == 0
			})
		}
	}

	out := make(map[string]report.RenderUser, len(visible))
	for _, u := range visible {
		out[strings.ToLower(u.Username)] = renderUserFromModel(u)
	}
	return out
}

// canSeeChannel reports whether userID may read a channel's messages.
func (s *ReportService) canSeeChannel(userID string, ch *model.Channel) bool {
	if s.pluginAPI.User.HasPermissionToChannel(userID, ch.Id, model.PermissionReadChannel) {
		return true
	}
	return ch.Type == model.ChannelTypeOpen && s.pluginAPI.User.HasPermissionToTeam(userID, ch.TeamId, model.PermissionReadPublicChannel)
}

func (s *ReportService) linkedChannels(l *refLookup, teamID, userID, siteURL string, names []string) map[string]report.RenderChannelRef {
	if len(names) == 0 || teamID == "" {
		return nil
	}
	var teamName string
	if siteURL != "" {
		if team, err := s.pluginAPI.Team.Get(teamID); err == nil {
			teamName = team.Name
		}
	}
	return lookupAll(l, names, reportLookupTimeout, func(name string) (report.RenderChannelRef, bool) {
		ch, err := s.pluginAPI.Channel.GetByName(teamID, name, true)
		if err != nil || ch == nil || !s.canSeeChannel(userID, ch) {
			return report.RenderChannelRef{}, false
		}
		ref := report.RenderChannelRef{DisplayName: ch.DisplayName}
		if teamName != "" {
			ref.URL = getURLForChannel(siteURL, teamName, ch)
		}
		return ref, true
	})
}

// customEmoji maps each custom emoji that exists to its image, or to "" when
// the image can't be embedded.
func (s *ReportService) customEmoji(l *refLookup, names []string) map[string]string {
	if len(names) == 0 {
		return nil
	}
	if cfg := s.pluginAPI.Configuration.GetConfig(); cfg == nil || cfg.ServiceSettings.EnableCustomEmoji == nil || !*cfg.ServiceSettings.EnableCustomEmoji {
		return nil
	}
	return lookupAll(l, names, reportLookupTimeout, func(name string) (string, bool) {
		emoji, err := s.pluginAPI.Emoji.GetByName(name)
		if err != nil || emoji == nil {
			return "", false
		}
		r, _, err := s.pluginAPI.Emoji.GetImage(emoji.Id)
		if err != nil {
			return "", true
		}
		data, err := io.ReadAll(io.LimitReader(r, maxCustomEmojiBytes+1))
		if err != nil || len(data) > maxCustomEmojiBytes {
			return "", true
		}
		switch contentType := http.DetectContentType(data); contentType {
		case "image/png", "image/jpeg", "image/gif":
			uri := dataURI(contentType, data)
			if !l.fitsImageBudget(len(uri)) {
				return "", true
			}
			return uri, true
		default:
			return "", true
		}
	})
}

// linkedPosts previews the posts permalinks link to in channels userID can
// read.
func (s *ReportService) linkedPosts(l *refLookup, userID string, ids []string) map[string]report.RenderPermalink {
	if len(ids) == 0 {
		return nil
	}
	return lookupAll(l, ids, reportLookupTimeout, func(id string) (report.RenderPermalink, bool) {
		post, err := s.pluginAPI.Post.GetPost(id)
		if err != nil || post == nil || post.DeleteAt != 0 {
			return report.RenderPermalink{}, false
		}
		ch, err := s.pluginAPI.Channel.Get(post.ChannelId)
		if err != nil || ch == nil || !s.canSeeChannel(userID, ch) {
			return report.RenderPermalink{}, false
		}
		p := report.RenderPermalink{Author: s.resolveUser(post.UserId), CreateAt: post.CreateAt, Message: withAttachmentText(post)}
		if ch.Type == model.ChannelTypeOpen || ch.Type == model.ChannelTypePrivate {
			p.ChannelName = ch.DisplayName
		}
		return p, true
	})
}

// embeddedImages embeds the image files posted in channels userID can read,
// scaled down to print size, up to maxReportImagesBytes in all.
func (s *ReportService) embeddedImages(l *refLookup, userID string, ids []string) map[string]report.RenderImage {
	if len(ids) == 0 {
		return nil
	}
	return lookupAll(l, ids, reportImageTimeout, func(id string) (report.RenderImage, bool) {
		info, err := s.pluginAPI.File.GetInfo(id)
		if err != nil || info == nil || info.DeleteAt != 0 || info.PostId == "" || info.Size > maxReportImageFileBytes {
			return report.RenderImage{}, false
		}
		post, err := s.pluginAPI.Post.GetPost(info.PostId)
		if err != nil || post == nil || post.DeleteAt != 0 {
			return report.RenderImage{}, false
		}
		ch, err := s.pluginAPI.Channel.Get(post.ChannelId)
		if err != nil || ch == nil || !s.canSeeChannel(userID, ch) {
			return report.RenderImage{}, false
		}
		r, err := s.pluginAPI.File.Get(id)
		if err != nil {
			return report.RenderImage{}, false
		}
		data, err := io.ReadAll(io.LimitReader(r, maxReportImageFileBytes+1))
		if err != nil || len(data) > maxReportImageFileBytes {
			return report.RenderImage{}, false
		}
		img, ok := embedImage(data)
		if !ok || !l.fitsImageBudget(len(img.URI)) {
			return report.RenderImage{}, false
		}
		return img, true
	})
}

// embedImage turns a PNG, JPEG, GIF or WebP image into a data URI no larger
// than maxReportImageSide on either side. A small image that fits is kept
// as it is; any other is scaled and re-encoded.
func embedImage(data []byte) (img report.RenderImage, ok bool) {
	// Uploaded files are untrusted, and a decoder panic must not take the
	// plugin down.
	defer func() {
		if recover() != nil {
			img, ok = report.RenderImage{}, false
		}
	}()
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > maxReportImagePixels {
		return report.RenderImage{}, false
	}
	// Turned the way its EXIF orientation says, as the browser shows it.
	src, err := imaging.Decode(bytes.NewReader(data), imaging.AutoOrientation(true))
	if err != nil {
		return report.RenderImage{}, false
	}
	bounds := src.Bounds()
	width, height := fitWithin(bounds.Dx(), bounds.Dy(), maxReportImageSide)
	if width == bounds.Dx() && height == bounds.Dy() && len(data) <= maxPassthroughImageBytes {
		switch format {
		case "png", "jpeg", "gif":
			return report.RenderImage{URI: dataURI("image/"+format, data), Width: width, Height: height}, true
		}
	}

	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, bounds, draw.Src, nil)

	var buf bytes.Buffer
	contentType := "image/png"
	if format == "jpeg" {
		contentType = "image/jpeg"
		err = jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 85})
	} else {
		err = png.Encode(&buf, dst)
	}
	if err != nil {
		return report.RenderImage{}, false
	}
	return report.RenderImage{URI: dataURI(contentType, buf.Bytes()), Width: width, Height: height}, true
}

// fitWithin scales width and height down to at most side, keeping the
// aspect ratio.
func fitWithin(width, height, side int) (int, int) {
	if width <= side && height <= side {
		return width, height
	}
	if width >= height {
		return side, max(1, height*side/width)
	}
	return max(1, width*side/height), side
}

func dataURI(contentType string, data []byte) string {
	return "data:" + contentType + ";base64," + base64.StdEncoding.EncodeToString(data)
}

// lookupAll calls fn for each key in l's slots, and returns the values fn
// found within timeout. A call that runs over can't be canceled: it keeps its
// slot until it returns, and its value is dropped. No more calls start once
// ctx ends or no slot frees up within timeout.
func lookupAll[T any](l *refLookup, keys []string, timeout time.Duration, fn func(string) (T, bool)) map[string]T {
	type result struct {
		key   string
		value T
		ok    bool
	}
	results := make(chan result, len(keys))
	started := 0
dispatch:
	for _, key := range keys {
		if l.ctx.Err() != nil {
			break
		}
		wait := time.NewTimer(timeout)
		select {
		case l.slots <- struct{}{}:
			wait.Stop()
		case <-wait.C:
			break dispatch
		case <-l.ctx.Done():
			wait.Stop()
			break dispatch
		}
		started++
		go func() {
			done := make(chan result, 1)
			go func() {
				defer func() { <-l.slots }()
				value, ok := fn(key)
				done <- result{key, value, ok}
			}()
			timer := time.NewTimer(timeout)
			defer timer.Stop()
			select {
			case r := <-done:
				results <- r
			case <-timer.C:
				results <- result{key: key}
			case <-l.ctx.Done():
				results <- result{key: key}
			}
		}()
	}

	out := make(map[string]T, started)
	for range started {
		if r := <-results; r.ok {
			out[r.key] = r.value
		}
	}
	return out
}

func callWithTimeout[T any](l *refLookup, timeout time.Duration, fn func() (T, bool)) (T, bool) {
	value, ok := lookupAll(l, []string{""}, timeout, func(string) (T, bool) { return fn() })[""]
	return value, ok
}
