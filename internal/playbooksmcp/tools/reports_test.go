// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package tools

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestToolExportRunReport(t *testing.T) {
	runID := "abcdefghijklmnopqrstuvwxyz"

	t.Run("fetches the markdown and links a printable report", func(t *testing.T) {
		client := &fakeAPIClient{text: "# Outage\n\n## What this report covers\n"}
		out, err := toolExportRunReport(context.Background(), client, ExportRunReportArgs{
			RunID:    runID,
			Sections: []string{"summary", "timing"},
			Template: "acme",
			TimeZone: "Europe/Berlin",
		})
		require.NoError(t, err)

		assert.Equal(t, "runs/"+runID+"/report", client.getEndpoint)
		assert.Equal(t, url.Values{"format": {"md"}, "sections": {"summary,timing"}, "template": {"acme"}, "time_zone": {"Europe/Berlin"}}, client.getParams)
		assert.Contains(t, out, "(https://mattermost.example.com/plugins/playbooks/api/v0/runs/"+runID+"/report?disposition=inline&format=html&sections=summary%2Ctiming&template=acme&time_zone=Europe%2FBerlin)")
		assert.Contains(t, out, "Save as PDF")
		assert.Contains(t, out, "Draft (AI-generated, review before sharing)")
		assert.True(t, strings.HasSuffix(out, "# Outage\n\n## What this report covers\n"))
	})

	t.Run("links a markdown download", func(t *testing.T) {
		client := &fakeAPIClient{text: "x"}
		out, err := toolExportRunReport(context.Background(), client, ExportRunReportArgs{RunID: runID, Format: "md"})
		require.NoError(t, err)
		assert.Contains(t, out, "/report?format=md)")
		assert.NotContains(t, out, "Save as PDF")
	})

	t.Run("cuts long content", func(t *testing.T) {
		client := &fakeAPIClient{text: strings.Repeat("é", maxReportContentChars)}
		out, err := toolExportRunReport(context.Background(), client, ExportRunReportArgs{RunID: runID})
		require.NoError(t, err)
		assert.Contains(t, out, "[The content was cut short; the full report is in the link.]")
		assert.Less(t, len(out), maxReportContentChars+2000)
	})

	for name, args := range map[string]ExportRunReportArgs{
		"bad run id":          {RunID: "short"},
		"unknown format":      {RunID: runID, Format: "docx"},
		"unknown section":     {RunID: runID, Sections: []string{"everything"}},
		"bad transcript mode": {RunID: runID, TranscriptMode: "random"},
	} {
		t.Run("rejects "+name, func(t *testing.T) {
			client := &fakeAPIClient{}
			_, err := toolExportRunReport(context.Background(), client, args)
			assert.Error(t, err)
			assert.Empty(t, client.getEndpoint)
			assert.Empty(t, client.postEndpoint)
			assert.Empty(t, client.putEndpoint)
			assert.Empty(t, client.putEndpoints)
			assert.Empty(t, client.deleteEndpoint)
		})
	}
}

func TestToolListReportTemplates(t *testing.T) {
	out, err := toolListReportTemplates(context.Background(), &fakeAPIClient{}, ListReportTemplatesArgs{})
	require.NoError(t, err)
	assert.Contains(t, out, "No report templates")

	client := &fakeAPIClient{templates: []reportTemplate{{ID: "acme", Name: "ACME", Default: true, Sections: []string{"summary", "updates", "coverage"}}}}
	out, err = toolListReportTemplates(context.Background(), client, ListReportTemplatesArgs{})
	require.NoError(t, err)
	assert.Equal(t, "- ACME (default), id \"acme\": summary, updates, coverage\n", out)
	assert.Equal(t, "reports/templates", client.getEndpoint)
}
