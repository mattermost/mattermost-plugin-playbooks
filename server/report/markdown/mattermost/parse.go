// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package mattermost

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// Node kinds of the extension.
var (
	KindMention       = ast.NewNodeKind("MattermostMention")
	KindChannelLink   = ast.NewNodeKind("MattermostChannelLink")
	KindEmoji         = ast.NewNodeKind("MattermostEmoji")
	KindFileImage     = ast.NewNodeKind("MattermostImage")
	KindPermalinkCard = ast.NewNodeKind("MattermostPermalinkCard")
)

// Mention is an @mention. Name is as written, without the @.
type Mention struct {
	ast.BaseInline
	Name string

	// Shown is how the mention is shown, and Rest the text after it that
	// isn't part of the username; Shown is empty when the mention isn't
	// resolved.
	Shown string
	Rest  string
}

func (n *Mention) Kind() ast.NodeKind { return KindMention }

func (n *Mention) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, map[string]string{"Name": n.Name}, nil)
}

// ChannelLink is a ~channel link. Name is as written, without the ~.
type ChannelLink struct {
	ast.BaseInline
	Name string

	Channel *Channel
	Rest    string
}

func (n *ChannelLink) Kind() ast.NodeKind { return KindChannelLink }

func (n *ChannelLink) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, map[string]string{"Name": n.Name}, nil)
}

// Emoji is an :emoji:. Unicode is set for a standard emoji.
type Emoji struct {
	ast.BaseInline
	Name    string
	Unicode string

	// Custom is set for a known custom emoji, with Image its data URI when
	// it could be loaded.
	Custom bool
	Image  string
}

func (n *Emoji) Kind() ast.NodeKind { return KindEmoji }

func (n *Emoji) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, map[string]string{"Name": n.Name}, nil)
}

// FileImage replaces every Markdown image. FileID is set when the image is
// an uploaded file; Image is set once that file is resolved.
type FileImage struct {
	ast.BaseInline
	Destination string
	Alt         string
	FileID      string

	Image *Image
}

func (n *FileImage) Kind() ast.NodeKind { return KindFileImage }

func (n *FileImage) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, map[string]string{"Destination": n.Destination}, nil)
}

// PermalinkCard previews a linked post after the block that links it.
type PermalinkCard struct {
	ast.BaseBlock
	Permalink Permalink
}

func (n *PermalinkCard) Kind() ast.NodeKind { return KindPermalinkCard }

func (n *PermalinkCard) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, nil, nil)
}

// Extension adds the Mattermost-flavored syntax to goldmark. Render with a
// parser context from NewContext to resolve references.
var Extension goldmark.Extender = &mattermostExtension{}

type mattermostExtension struct{}

func (e *mattermostExtension) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(
		// After code spans, so nothing in code is a reference, and before
		// strikethrough and linkify, which also start at ~.
		parser.WithInlineParsers(
			util.Prioritized(&referenceParser{trigger: '@'}, 150),
			util.Prioritized(&referenceParser{trigger: '~'}, 150),
			util.Prioritized(&referenceParser{trigger: ':'}, 150),
		),
		parser.WithASTTransformers(util.Prioritized(&resolver{}, 1000)),
	)
	m.Renderer().AddOptions(renderer.WithNodeRenderers(util.Prioritized(&nodeRenderer{}, 100)))
}

type referenceParser struct {
	trigger byte
}

func (p *referenceParser) Trigger() []byte { return []byte{p.trigger} }

func (p *referenceParser) Parse(parent ast.Node, block text.Reader, pc parser.Context) ast.Node {
	before := block.PrecendingCharacter()
	if pc.IsInLinkLabel() || !isBoundary(before, p.trigger) {
		return nil
	}
	line, _ := block.PeekLine()
	// Inside _emphasis_, the closing underscores end the emphasis rather
	// than the name.
	opener, _ := parent.LastChild().(*parser.Delimiter)
	inEmphasis := opener != nil && opener.Char == '_' && opener.CanOpen
	name := func(isName func(byte) bool, limit int) int {
		n := nameLength(line[1:], isName, limit)
		if inEmphasis {
			for n > 0 && line[n] == '_' {
				n--
			}
		}
		return n
	}
	switch p.trigger {
	case '@':
		n := name(isUsernameByte, MaxMentionLength)
		if n == 0 {
			return nil
		}
		block.Advance(1 + n)
		return &Mention{Name: string(line[1 : 1+n])}
	case '~':
		n := name(isChannelNameByte, MaxChannelNameLength)
		if n == 0 {
			return nil
		}
		block.Advance(1 + n)
		return &ChannelLink{Name: string(line[1 : 1+n])}
	default:
		n := nameLength(line[1:], isEmojiNameByte, MaxEmojiNameLength)
		if n == 0 || len(line) < n+2 || line[1+n] != ':' || (len(line) > n+2 && isASCIIAlnum(line[n+2])) {
			return nil
		}
		name := strings.ToLower(string(line[1 : 1+n]))
		block.Advance(n + 2)
		return &Emoji{Name: name, Unicode: systemEmoji(name)}
	}
}

// isBoundary reports whether a reference may start after r. As in
// Mattermost, only an ASCII letter or digit joins it to the word before, so
// "alice@example.com" and "10:30:00" have none. A mention or channel link
// also can't follow its own trigger.
func isBoundary(r rune, trigger byte) bool {
	return r >= utf8.RuneSelf || !isASCIIAlnum(byte(r)) && (trigger == ':' || r != rune(trigger))
}

// nameLength is how many name bytes s starts with, or 0 when there are none
// or more than limit.
func nameLength(s []byte, isName func(byte) bool, limit int) int {
	n := 0
	for n < len(s) && isName(s[n]) {
		n++
		if n > limit {
			return 0
		}
	}
	return n
}

func isASCIIAlnum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

func isUsernameByte(c byte) bool {
	return isASCIIAlnum(c) || c == '.' || c == '-' || c == '_'
}

func isChannelNameByte(c byte) bool {
	return isASCIIAlnum(c) || c == '-' || c == '_'
}

func isEmojiNameByte(c byte) bool {
	return isASCIIAlnum(c) || c == '-' || c == '_' || c == '+'
}

// specialMentions notify a channel rather than name a user.
var specialMentions = map[string]bool{"here": true, "channel": true, "all": true}

// nameCandidates lists the names a reference can mean, longest first: as
// written, then without each trailing character in trim, as Mattermost does
// for "@alice." at the end of a sentence.
func nameCandidates(name, trim string) []string {
	name = strings.ToLower(name)
	candidates := []string{name}
	for len(name) > 1 && strings.ContainsRune(trim, rune(name[len(name)-1])) {
		name = name[:len(name)-1]
		candidates = append(candidates, name)
	}
	return candidates
}

const (
	usernameTrim    = ".-_"
	channelNameTrim = "-_"
)

// systemEmoji returns a standard emoji's characters, or "" for any other
// name. Characters that default to text style get the emoji style selector.
func systemEmoji(name string) string {
	code, ok := model.GetSystemEmojiId(name)
	if !ok {
		return ""
	}
	var sb strings.Builder
	parts := strings.Split(code, "-")
	for _, part := range parts {
		r, err := strconv.ParseUint(part, 16, 32)
		if err != nil {
			return ""
		}
		sb.WriteRune(rune(r))
	}
	if r, _ := strconv.ParseUint(parts[0], 16, 32); len(parts) == 1 && r < 0x1F000 {
		sb.WriteRune('\uFE0F')
	}
	return sb.String()
}

// resolver fills in what each reference shows from the context's Refs, turns
// every image into a FileImage, and adds a preview after each block that
// links a resolved permalink.
type resolver struct{}

func (r *resolver) Transform(doc *ast.Document, reader text.Reader, pc parser.Context) {
	refs := refsFrom(pc)
	source := reader.Source()

	var images []*ast.Image
	var links []ast.Node
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *Mention:
			resolveMention(n, refs)
		case *ChannelLink:
			for _, name := range nameCandidates(n.Name, channelNameTrim) {
				if ch, ok := refs.Channels[name]; ok {
					n.Channel, n.Rest = &ch, n.Name[len(name):]
					break
				}
			}
		case *Emoji:
			if n.Unicode == "" {
				image, custom := refs.CustomEmoji[n.Name]
				n.Custom = custom
				if image != "" && refs.embed(image) {
					n.Image = image
				}
			}
		case *ast.Image:
			images = append(images, n)
			return ast.WalkSkipChildren, nil
		case *ast.Link, *ast.AutoLink:
			links = append(links, n)
		}
		return ast.WalkContinue, nil
	})

	for _, img := range images {
		destination := normalizeURL(img.Destination)
		node := &FileImage{
			Destination: destination,
			Alt:         plainText(img, source),
			FileID:      FileID(destination, refs.SiteURL),
		}
		if image, ok := refs.Images[node.FileID]; ok && node.FileID != "" && refs.embed(image.URI) {
			node.Image = &image
		}
		img.Parent().ReplaceChild(img.Parent(), img, node)
	}

	lastCard := map[ast.Node]ast.Node{}
	shown := map[string]bool{}
	for _, link := range links {
		postID := PermalinkPostID(linkDestination(link, source), refs.SiteURL)
		permalink, ok := refs.Permalinks[postID]
		if postID == "" || !ok || shown[postID] {
			continue
		}
		shown[postID] = true
		block := cardAnchor(link)
		if block == nil {
			continue
		}
		after := block
		if last, ok := lastCard[block]; ok {
			after = last
		}
		card := &PermalinkCard{Permalink: permalink}
		block.Parent().InsertAfter(block.Parent(), after, card)
		lastCard[block] = card
	}
}

func resolveMention(n *Mention, refs *Refs) {
	for _, name := range nameCandidates(n.Name, usernameTrim) {
		if specialMentions[name] {
			n.Shown, n.Rest = "@"+name, n.Name[len(name):]
			return
		}
		if shown, ok := refs.Users[name]; ok && shown != "" {
			n.Shown, n.Rest = "@"+shown, n.Name[len(name):]
			return
		}
	}
}

// cardAnchor is the block a permalink preview follows: the top-level block,
// list item paragraph or quote paragraph holding the link.
func cardAnchor(n ast.Node) ast.Node {
	for n != nil && n.Parent() != nil {
		if n.Type() == ast.TypeBlock {
			switch n.Parent().(type) {
			case *ast.Document, *ast.ListItem, *ast.Blockquote:
				return n
			}
		}
		n = n.Parent()
	}
	return nil
}

func linkDestination(n ast.Node, source []byte) string {
	switch n := n.(type) {
	case *ast.Link:
		return normalizeURL(n.Destination)
	case *ast.AutoLink:
		return string(n.URL(source))
	}
	return ""
}

// normalizeURL resolves a link destination's escapes and character
// references, as goldmark does before writing it out.
func normalizeURL(destination []byte) string {
	return string(util.URLEscape(destination, true))
}

// plainText is the text of n's descendants, with escapes and character
// references resolved outside code.
func plainText(n ast.Node, source []byte) string {
	var sb strings.Builder
	_ = ast.Walk(n, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch c := c.(type) {
		case *ast.Text:
			value := c.Segment.Value(source)
			if _, inCode := c.Parent().(*ast.CodeSpan); !inCode {
				value = util.ResolveEntityNames(util.ResolveNumericReferences(util.UnescapePunctuations(value)))
			}
			sb.Write(value)
		case *ast.String:
			sb.Write(c.Value)
		case *Mention:
			sb.WriteString("@" + c.Name)
		case *ChannelLink:
			sb.WriteString("~" + c.Name)
		case *Emoji:
			sb.WriteString(":" + c.Name + ":")
		}
		return ast.WalkContinue, nil
	})
	return sb.String()
}
