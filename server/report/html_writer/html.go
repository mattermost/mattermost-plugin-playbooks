// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package html_writer //nolint:staticcheck

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"fmt"
	"html/template"
	"strings"

	"github.com/mattermost/mattermost-plugin-playbooks/server/report"
	"github.com/mattermost/mattermost-plugin-playbooks/server/report/markdown/mattermost"
)

//go:embed templates/run_report.html.tmpl
var runReportTmpl string

//go:embed templates/_styles.html.tmpl
var stylesTmpl string

//go:embed templates/_text.html.tmpl
var textTmpl string

// runTemplate is the run report template with the shared _styles and _text
// partials.
var runTemplate = template.Must(template.Must(template.Must(template.New("run_report").Funcs(template.FuncMap{
	"markdown":       func(md string) template.HTML { return markdownToHTML(md, nil) },
	"markdownInline": func(md string) template.HTML { return markdownInlineToHTML(md, nil) },
	"logo":           logoURL,
	"cssString":      cssString,
	"avatarURI":      avatarURI,
	"splitName":      splitName,
}).Parse(stylesTmpl)).Parse(textTmpl)).Parse(runReportTmpl))

// cssString quotes s as a CSS string literal, hex-escaping anything that could
// end the string or the <style> element. html/template would filter the value
// of "{{.}}" as a possible URL, so "Acme: outage" would become "#ZgotmplZ".
func cssString(s string) template.CSS {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r < 0x20, r == 0x7f, r == '"', r == '\\', r == '<', r == '>', r == '&':
			fmt.Fprintf(&b, `\%x `, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return template.CSS(b.String()) //nolint:gosec
}

// splitName splits a name before its first space, so the first word can be
// kept on one line with the picture.
func splitName(name string) [2]string {
	if i := strings.IndexByte(name, ' '); i >= 0 {
		return [2]string{name[:i], name[i:]}
	}
	return [2]string{name, ""}
}

var avatarURIPrefixes = []string{"data:image/png;base64,", "data:image/jpeg;base64,"}

// avatarURI returns a profile picture's URI when it is a base64 PNG or JPEG
// data URI, and nothing otherwise.
func avatarURI(uri string) template.URL {
	for _, prefix := range avatarURIPrefixes {
		if data, ok := strings.CutPrefix(uri, prefix); ok && data != "" {
			if _, err := base64.StdEncoding.DecodeString(data); err == nil {
				return template.URL(uri) //nolint:gosec
			}
		}
	}
	return ""
}

// RenderRunHTML renders r to a complete self-contained HTML document.
//
// The output embeds a strict Content-Security-Policy that forbids all
// scripts and disallows network fetches; styles, images and fonts are
// limited to what the document embeds. Fonts come from the OS, so no font
// files are bundled. The client downloads the document or browser-prints it
// to PDF.
func RenderRunHTML(r *report.RunReport) ([]byte, error) {
	t, err := runTemplate.Clone()
	if err != nil {
		return nil, fmt.Errorf("html_writer: clone run report template: %w", err)
	}
	refs := r.Markdown.WithEmbedLimit(mattermost.MaxEmbeddedBytes)
	t.Funcs(template.FuncMap{
		"markdown":       func(md string) template.HTML { return markdownToHTML(md, refs) },
		"markdownInline": func(md string) template.HTML { return markdownInlineToHTML(md, refs) },
	})
	var buf bytes.Buffer
	if err := t.Execute(&buf, r); err != nil {
		return nil, fmt.Errorf("html_writer: execute run report template: %w", err)
	}
	return buf.Bytes(), nil
}

// markdownInlineToHTML renders a single-line title via the same sanitizer
// as the block path. goldmark wraps single-paragraph input in <p>…</p>; we
// strip that wrapper so the result inlines cleanly into headings and task
// titles. Input of more than one paragraph keeps its wrappers, since
// stripping only the outer wrapper would leave the tags unbalanced.
func markdownInlineToHTML(md string, refs *mattermost.Refs) template.HTML {
	full := string(markdownToHTML(strings.TrimSpace(md), refs))
	full = strings.TrimSpace(full)
	if strings.HasPrefix(full, "<p>") && strings.HasSuffix(full, "</p>") && strings.Count(full, "<p>") == 1 {
		full = full[len("<p>") : len(full)-len("</p>")]
	}
	return template.HTML(full) //nolint:gosec
}

// logoURL lets a template logo, an image data URI, through as an image source.
func logoURL(s string) template.URL {
	if !report.IsLogoDataURI(s) {
		return ""
	}
	return template.URL(s) //nolint:gosec
}
