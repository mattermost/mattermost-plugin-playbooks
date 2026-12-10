// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package html_writer //nolint:staticcheck

import (
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mattermost/mattermost-plugin-playbooks/server/report"
	"github.com/mattermost/mattermost-plugin-playbooks/server/report/reporttest"
)

func buildRun(rc report.RenderContext) *report.RunReport {
	return report.BuildRun(rc, reporttest.Options("en", time.UTC))
}

func TestRenderRunHTML_Lang(t *testing.T) {
	out, err := RenderRunHTML(report.BuildRun(reporttest.TypicalRun(), reporttest.Options("pt-BR", time.UTC)))
	require.NoError(t, err)
	assert.Contains(t, string(out), `<html lang="pt-BR">`)
}

// TestRenderRunHTML_MaliciousMarkdownNeutralized confirms an attacker
// shoving raw HTML / javascript URLs into status updates, summaries or plain
// text fields cannot escape into executable output.
func TestRenderRunHTML_MaliciousMarkdownNeutralized(t *testing.T) {
	rc := reporttest.TypicalRun()
	rc.Run.Name = `<script>steal()</script>`
	rc.Run.Summary = `<script>steal()</script> and [click](javascript:steal())`
	rc.StatusUpdates[0].Message = `<img src=x onerror="steal()">`
	rc.Retrospective.Body = `<iframe src="http://evil.example"></iframe>`
	rc.Retrospective.Metrics[0].Description = `<script>steal()</script>`

	out, err := RenderRunHTML(buildRun(rc))
	require.NoError(t, err)
	require.True(t, utf8.Valid(out))
	lower := strings.ToLower(string(out))
	for _, forbidden := range []string{"<script", "javascript:", "onerror", "<iframe", "evil.example"} {
		assert.NotContains(t, lower, forbidden)
	}
}

func TestRenderRunHTML_PageHeader(t *testing.T) {
	topLeft := regexp.MustCompile(`@top-left \{ content: (.*?); vertical-align`)
	topRight := regexp.MustCompile(`@top-right \{ content: (.*?); vertical-align`)

	for _, tc := range []struct {
		name, want string
	}{
		{"Tech Escalation: [ECHO-40] Playbooks DB connection exhaustion", `"Tech Escalation: [ECHO-40] Playbooks DB connection exhaustion"`},
		{"javascript:alert(1)", `"javascript:alert(1)"`},
		{"Acme / DB: sizing", `"Acme / DB: sizing"`},
		{`Say "hi" \ bye`, `"Say \22 hi\22  \5c  bye"`},
		{"Tom & Jerry <3", `"Tom \26  Jerry \3c 3"`},
		{"</style><script>steal()</script>", `"\3c /style\3e \3c script\3e steal()\3c /script\3e "`},
		{"Line one\nLine two", `"Line one\a Line two"`},
		{"Ünïcödé 事故", `"Ünïcödé 事故"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rc := reporttest.TypicalRun()
			rc.Run.Name = tc.name

			out, err := RenderRunHTML(buildRun(rc))
			require.NoError(t, err)
			html := string(out)
			m := topLeft.FindStringSubmatch(html)
			require.NotNil(t, m)
			assert.Equal(t, tc.want, m[1])
			m = topRight.FindStringSubmatch(html)
			require.NotNil(t, m)
			assert.Equal(t, `"Run report"`, m[1])
			assert.NotContains(t, html, "ZgotmplZ")
			assert.NotContains(t, html, "<script")
		})
	}
}

func TestRenderRunHTML_Avatars(t *testing.T) {
	out, err := RenderRunHTML(buildRun(reporttest.TypicalRun()))
	require.NoError(t, err)
	html := string(out)

	t.Run("each picture is embedded once and shown wherever its user is named", func(t *testing.T) {
		assert.Equal(t, 1, strings.Count(html, reporttest.BlueAvatar))
		assert.Equal(t, 1, strings.Count(html, reporttest.GreenAvatar))
		assert.Equal(t, 1, strings.Count(html, `<symbol id="av-1"`))
		assert.Greater(t, strings.Count(html, `<use href="#av-1"/>`), 5)
		assert.Greater(t, strings.Count(html, `<use href="#av-2"/>`), 5)
	})

	t.Run("a user without a picture gets the placeholder", func(t *testing.T) {
		assert.Contains(t, html, `<span class="user"><span class="user__lead"><svg class="avatar" aria-hidden="true"><use href="#av-placeholder"/></svg>Carol</span> Chen</span>`)
	})

	t.Run("the content security policy still forbids fetching anything", func(t *testing.T) {
		assert.Contains(t, html, `content="default-src 'none'; script-src 'none'; object-src 'none'; connect-src 'none'; worker-src 'none'; media-src 'none'; style-src 'unsafe-inline'; img-src data:; font-src data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"`)
	})
}

func TestRenderRunHTML_OnlyPNGAndJPEGPicturesAreEmbedded(t *testing.T) {
	for _, uri := range []string{
		"javascript:steal()",
		"https://evil.example/a.png",
		`data:image/svg+xml;base64,PHN2ZyBvbmxvYWQ9InN0ZWFsKCkiLz4=`,
		`data:image/png;base64,not base64"><script>steal()</script>`,
		"data:image/png;base64,",
		"data:image/gif;base64,R0lGODlhAQABAAAAACw=",
		"data:image/webp;base64,UklGRg==",
		"data:image/png,not-base64",
		"DATA:image/png;base64,iVBORw0KGgo=",
	} {
		t.Run(uri, func(t *testing.T) {
			rc := reporttest.TypicalRun()
			alice := rc.Users["u1"]
			alice.Avatar = uri
			rc.Users["u1"] = alice

			out, err := RenderRunHTML(buildRun(rc))
			require.NoError(t, err)
			html := string(out)
			assert.Contains(t, html, `<symbol id="av-1" viewBox="0 0 24 24"><use href="#av-placeholder"/></symbol>`)
			for _, forbidden := range []string{"steal()", "evil.example", "svg+xml", "<script", "image/gif", "image/webp", "not-base64", "DATA:"} {
				assert.NotContains(t, html, forbidden)
			}
		})
	}

	t.Run("a JPEG picture is embedded", func(t *testing.T) {
		rc := reporttest.TypicalRun()
		alice := rc.Users["u1"]
		alice.Avatar = "data:image/jpeg;base64,/9j/4AAQ"
		rc.Users["u1"] = alice

		out, err := RenderRunHTML(buildRun(rc))
		require.NoError(t, err)
		assert.Contains(t, string(out), `<symbol id="av-1" viewBox="0 0 24 24"><image href="data:image/jpeg;base64,/9j/4AAQ"`)
	})
}
