// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package mattermost

import (
	"strconv"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/util"
)

type nodeRenderer struct{}

func (r *nodeRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(KindMention, r.renderMention)
	reg.Register(KindChannelLink, r.renderChannelLink)
	reg.Register(KindEmoji, r.renderEmoji)
	reg.Register(KindFileImage, r.renderImage)
	reg.Register(KindPermalinkCard, r.renderPermalinkCard)
}

func writeText(w util.BufWriter, s string) {
	_, _ = w.Write(util.EscapeHTML([]byte(s)))
}

func writeAttr(w util.BufWriter, name, value string) {
	_, _ = w.WriteString(" " + name + `="`)
	writeText(w, value)
	_ = w.WriteByte('"')
}

func (r *nodeRenderer) renderMention(w util.BufWriter, _ []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*Mention)
	if n.Shown == "" {
		writeText(w, "@"+n.Name)
		return ast.WalkContinue, nil
	}
	_, _ = w.WriteString(`<span class="mention">`)
	writeText(w, n.Shown)
	_, _ = w.WriteString(`</span>`)
	writeText(w, n.Rest)
	return ast.WalkContinue, nil
}

func (r *nodeRenderer) renderChannelLink(w util.BufWriter, _ []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*ChannelLink)
	if n.Channel == nil {
		writeText(w, "~"+n.Name)
		return ast.WalkContinue, nil
	}
	if n.Channel.URL != "" {
		_, _ = w.WriteString(`<a class="channel-mention"`)
		writeAttr(w, "href", n.Channel.URL)
		_, _ = w.WriteString(`>`)
		writeText(w, "~"+n.Channel.DisplayName)
		_, _ = w.WriteString(`</a>`)
	} else {
		_, _ = w.WriteString(`<span class="channel-mention">`)
		writeText(w, "~"+n.Channel.DisplayName)
		_, _ = w.WriteString(`</span>`)
	}
	writeText(w, n.Rest)
	return ast.WalkContinue, nil
}

func (r *nodeRenderer) renderEmoji(w util.BufWriter, _ []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*Emoji)
	shortcode := ":" + n.Name + ":"
	switch {
	case n.Unicode != "":
		_, _ = w.WriteString(`<span class="emoji"`)
		writeAttr(w, "title", shortcode)
		_, _ = w.WriteString(`>`)
		writeText(w, n.Unicode)
		_, _ = w.WriteString(`</span>`)
	case n.Image != "":
		_, _ = w.WriteString(`<img class="emoji"`)
		writeAttr(w, "src", n.Image)
		writeAttr(w, "alt", shortcode)
		writeAttr(w, "title", shortcode)
		_, _ = w.WriteString(`>`)
	case n.Custom:
		_, _ = w.WriteString(`<code class="emoji-code">`)
		writeText(w, shortcode)
		_, _ = w.WriteString(`</code>`)
	default:
		writeText(w, shortcode)
	}
	return ast.WalkContinue, nil
}

// renderImage embeds a resolved uploaded file. Any other image is never
// fetched: it is shown as a link to its address, labelled with its alt text.
func (r *nodeRenderer) renderImage(w util.BufWriter, _ []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*FileImage)
	if n.Image != nil {
		_, _ = w.WriteString(`<img class="md-image"`)
		writeAttr(w, "src", n.Image.URI)
		writeAttr(w, "alt", n.Alt)
		if n.Image.Width > 0 && n.Image.Height > 0 {
			writeAttr(w, "width", strconv.Itoa(n.Image.Width))
			writeAttr(w, "height", strconv.Itoa(n.Image.Height))
		}
		_, _ = w.WriteString(`>`)
		return ast.WalkContinue, nil
	}
	label := strings.TrimSpace(n.Alt)
	if label == "" {
		label = n.Destination
	}
	lower := strings.ToLower(n.Destination)
	if (strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://")) && !inLink(node) {
		_, _ = w.WriteString(`<a class="md-image-link"`)
		writeAttr(w, "href", n.Destination)
		_, _ = w.WriteString(`>`)
		writeText(w, label)
		_, _ = w.WriteString(`</a>`)
		return ast.WalkContinue, nil
	}
	writeText(w, label)
	return ast.WalkContinue, nil
}

// inLink reports whether n is inside a link, where a link of its own would
// break the outer one.
func inLink(n ast.Node) bool {
	for p := n.Parent(); p != nil; p = p.Parent() {
		if _, ok := p.(*ast.Link); ok {
			return true
		}
	}
	return false
}

func (r *nodeRenderer) renderPermalinkCard(w util.BufWriter, _ []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	p := node.(*PermalinkCard).Permalink
	_, _ = w.WriteString(`<div class="permalink-card"><div class="permalink-card__header"><strong>`)
	writeText(w, p.Author)
	_, _ = w.WriteString(`</strong>`)
	if p.Channel != "" {
		_, _ = w.WriteString(` <span>`)
		writeText(w, "~"+p.Channel)
		_, _ = w.WriteString(`</span>`)
	}
	if p.Date != "" {
		_, _ = w.WriteString(` <span>`)
		writeText(w, p.Date)
		_, _ = w.WriteString(`</span>`)
	}
	_, _ = w.WriteString(`</div>`)
	if p.Excerpt != "" {
		_, _ = w.WriteString(`<div class="permalink-card__excerpt">`)
		writeText(w, p.Excerpt)
		_, _ = w.WriteString(`</div>`)
	}
	_, _ = w.WriteString("</div>\n")
	return ast.WalkSkipChildren, nil
}
