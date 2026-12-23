// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

// Package mattermost is a goldmark extension that renders Mattermost-flavored
// Markdown the way the Mattermost UI shows it: @mentions, ~channel links,
// :emoji:, permalink previews and images of uploaded files.
//
// It does no I/O. Collect lists what bodies refer to, the caller resolves
// that with the reader's permissions, and the renderer shows only what Refs
// holds. A reference Refs doesn't hold is shown as written, whether it
// doesn't exist or the reader may not see it.
package mattermost

import "github.com/yuin/goldmark/parser"

// Identifier length caps: a longer identifier isn't a reference.
const (
	MaxMentionLength     = 256
	MaxEmojiNameLength   = 64
	MaxChannelNameLength = 64
)

// MaxEmbeddedBytes caps the image data a render embeds in all, counting
// each time an image is shown; images past it are shown as text.
const MaxEmbeddedBytes = 30 * 1024 * 1024

// Refs is what the renderer shows for the references bodies make. Every
// string is display-ready plain text.
type Refs struct {
	// SiteURL is the server's address, which permalinks and file links
	// start with.
	SiteURL string
	// Users are mentioned users' names, by lowercase username.
	Users map[string]string
	// Channels are linked channels, by channel name.
	Channels map[string]Channel
	// CustomEmoji are custom emoji images as data URIs, by emoji name. An
	// empty URI is an emoji whose image couldn't be loaded.
	CustomEmoji map[string]string
	// Permalinks are linked posts, by post ID.
	Permalinks map[string]Permalink
	// Images are uploaded image files, by file ID.
	Images map[string]Image

	// embedLeft is how many more bytes of image data may be embedded; nil
	// means no limit.
	embedLeft *int
}

// WithEmbedLimit returns a copy of refs that embeds at most limit bytes of
// image data across every body rendered with it.
func (r *Refs) WithEmbedLimit(limit int) *Refs {
	out := &Refs{}
	if r != nil {
		*out = *r
	}
	out.embedLeft = &limit
	return out
}

// embed reports whether a data URI fits what's left to embed, and counts it
// if so.
func (r *Refs) embed(uri string) bool {
	if r.embedLeft == nil {
		return true
	}
	if len(uri) > *r.embedLeft {
		return false
	}
	*r.embedLeft -= len(uri)
	return true
}

// Channel is a linked channel. URL is empty without a site URL.
type Channel struct {
	DisplayName string
	URL         string
}

// Permalink is the preview of a linked post. Channel is empty for direct
// and group messages.
type Permalink struct {
	Author  string
	Channel string
	Date    string
	Excerpt string
}

// Image is an image to embed, as a data URI, with its size in pixels.
type Image struct {
	URI    string
	Width  int
	Height int
}

var refsKey = parser.NewContextKey()

// NewContext returns a parser context that renders references from refs.
func NewContext(refs *Refs) parser.Context {
	pc := parser.NewContext()
	if refs != nil {
		pc.Set(refsKey, refs)
	}
	return pc
}

func refsFrom(pc parser.Context) *Refs {
	if refs, ok := pc.Get(refsKey).(*Refs); ok {
		return refs
	}
	return &Refs{}
}
