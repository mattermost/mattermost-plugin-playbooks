// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package mattermost

import (
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

// References are what bodies refer to, each once, in the order first
// referred to.
type References struct {
	// Usernames are lowercase. A mention ending in punctuation lists each
	// name it can mean, as for "@alice." both "alice." and "alice".
	Usernames    []string
	ChannelNames []string
	// CustomEmoji are emoji names that aren't standard emoji.
	CustomEmoji []string
	PostIDs     []string
	FileIDs     []string
}

var collector = goldmark.New(goldmark.WithExtensions(extension.GFM, Extension))

// Collect lists the references bodies make. siteURL tells permalinks and
// file links apart from other links.
func Collect(siteURL string, bodies ...string) References {
	var refs References
	seen := map[string]bool{}
	add := func(list *[]string, kind, value string) {
		if value != "" && !seen[kind+value] {
			seen[kind+value] = true
			*list = append(*list, value)
		}
	}
	for _, body := range bodies {
		if strings.TrimSpace(body) == "" {
			continue
		}
		source := []byte(body)
		doc := collector.Parser().Parse(text.NewReader(source), parser.WithContext(NewContext(&Refs{SiteURL: siteURL})))
		_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
			if !entering {
				return ast.WalkContinue, nil
			}
			switch n := n.(type) {
			case *Mention:
				for _, name := range nameCandidates(n.Name, usernameTrim) {
					if specialMentions[name] {
						break
					}
					add(&refs.Usernames, "@", name)
				}
			case *ChannelLink:
				for _, name := range nameCandidates(n.Name, channelNameTrim) {
					add(&refs.ChannelNames, "~", name)
				}
			case *Emoji:
				if n.Unicode == "" {
					add(&refs.CustomEmoji, ":", n.Name)
				}
			case *FileImage:
				add(&refs.FileIDs, "f", n.FileID)
			case *ast.Link, *ast.AutoLink:
				add(&refs.PostIDs, "p", PermalinkPostID(linkDestination(n, source), siteURL))
			}
			return ast.WalkContinue, nil
		})
	}
	return refs
}

// Count is how many references there are.
func (r References) Count() int {
	return len(r.Usernames) + len(r.ChannelNames) + len(r.CustomEmoji) + len(r.PostIDs) + len(r.FileIDs)
}
