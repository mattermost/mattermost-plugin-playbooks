// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package tools

import (
	"cmp"
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/mattermost/mattermost-plugin-agents/public/mcphelper"
)

// maxReportContentChars bounds how much of the report is handed to the agent.
const maxReportContentChars = 60000

var reportSections = []string{"summary", "updates", "timeline", "retro", "tasks", "timing", "integrity", "transcript"}

type ExportRunReportArgs struct {
	RunID          string   `json:"run_id" jsonschema:"The ID of the playbook run to report on"`
	Format         string   `json:"format,omitempty" jsonschema:"pdf (default), html or md. The pdf link opens a printable page to save with the browser's Print, Save as PDF"`
	Sections       []string `json:"sections,omitempty" jsonschema:"Sections to include: summary, updates, timeline, retro, tasks, timing, integrity, transcript (the chat history). Default: every section but transcript. The summary, status updates and a coverage statement are always included"`
	Template       string   `json:"template,omitempty" jsonschema:"Report template ID from list_report_templates. Empty uses the default template, if any"`
	TimeZone       string   `json:"time_zone,omitempty" jsonschema:"IANA time zone for the report's times, such as Europe/Berlin. Empty uses the user's own"`
	TranscriptMode string   `json:"transcript_mode,omitempty" jsonschema:"threaded (default) or chronological"`
}

type ListReportTemplatesArgs struct{}

type reportTemplate struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Default  bool     `json:"default"`
	Sections []string `json:"sections"`
}

func (p *PlaybooksToolProvider) addMCPHelperReportTools(server *mcphelper.Server) {
	addMCPHelperTool(server, p.clientFactory, "export_run_report",
		"Export a playbook run's report. Returns a link the user can open to get it as PDF, HTML or Markdown, and the report's content so you can answer questions about the run or draft a narrative from it. "+
			"When the user hasn't said what to include, ask who the report is for and choose from that: executives and boards want a short pdf with summary, updates and timing; "+
			"auditors and regulators want a pdf with timeline, tasks, timing and integrity, plus transcript when they need the full record; "+
			"the team's own review wants timeline, tasks, retro and timing, often as md to edit. The transcript can be long, so include it only when asked for. "+
			"Call list_report_templates first and use a template whose name or sections fit. Needs the Reports beta feature. "+
			"Example: {\"run_id\": \"abc123...\", \"format\": \"pdf\", \"sections\": [\"summary\", \"timing\", \"tasks\", \"integrity\"]}",
		toolExportRunReport)

	addMCPHelperTool(server, p.clientFactory, "list_report_templates",
		"List the report templates an admin configured, with the sections each includes, such as a board pack or an auditor record. Pass a template's id to export_run_report. Example: {}",
		toolListReportTemplates)
}

func toolExportRunReport(ctx context.Context, client APIClient, args ExportRunReportArgs) (string, error) {
	if err := validateID(args.RunID, "run_id"); err != nil {
		return "", err
	}
	format := strings.ToLower(cmp.Or(args.Format, "pdf"))
	if format != "pdf" && format != "html" && format != "md" {
		return "", fmt.Errorf("format must be pdf, html or md")
	}
	params := url.Values{}
	if len(args.Sections) > 0 {
		for _, s := range args.Sections {
			if !slices.Contains(reportSections, s) {
				return "", fmt.Errorf("unknown section %q; use one of %s", s, strings.Join(reportSections, ", "))
			}
		}
		params.Set("sections", strings.Join(args.Sections, ","))
	}
	if args.Template != "" {
		params.Set("template", args.Template)
	}
	if args.TimeZone != "" {
		params.Set("time_zone", args.TimeZone)
	}
	switch args.TranscriptMode {
	case "", "threaded":
	case "chronological":
		params.Set("transcript_mode", args.TranscriptMode)
	default:
		return "", fmt.Errorf("transcript_mode must be threaded or chronological")
	}

	endpoint := "runs/" + args.RunID + "/report"
	mdParams := cloneParams(params)
	mdParams.Set("format", "md")
	content, err := client.GetText(ctx, endpoint, mdParams)
	if err != nil {
		return "", fmt.Errorf("failed to export the report: %w", err)
	}

	linkParams := cloneParams(params)
	switch format {
	case "pdf":
		linkParams.Set("format", "html")
		linkParams.Set("disposition", "inline")
	default:
		linkParams.Set("format", format)
	}
	link := client.GetSiteURL() + "/plugins/playbooks/api/v0/" + endpoint + "?" + linkParams.Encode()

	var b strings.Builder
	fmt.Fprintf(&b, "The report is ready: [Open the %s report](%s)\n", strings.ToUpper(format), link)
	if format == "pdf" {
		b.WriteString("The link opens a printable page; choose Print, then Save as PDF.\n")
	}
	b.WriteString("\nThe report's content follows in Markdown. Answer from it only. If the user asks for a narrative or summary, write it from this content alone, start it with \"Draft (AI-generated, review before sharing)\" and don't add facts that aren't in the report. The \"What this report covers\" section says what the report leaves out; mention it when it matters.\n\n---\n\n")
	if len(content) > maxReportContentChars {
		cut := maxReportContentChars
		for cut > 0 && !utf8.RuneStart(content[cut]) {
			cut--
		}
		fmt.Fprintf(&b, "%s\n\n[The content was cut short; the full report is in the link.]\n", content[:cut])
	} else {
		b.WriteString(content)
	}
	return b.String(), nil
}

func toolListReportTemplates(ctx context.Context, client APIClient, _ ListReportTemplatesArgs) (string, error) {
	var templates []reportTemplate
	if err := client.Get(ctx, "reports/templates", nil, &templates); err != nil {
		return "", fmt.Errorf("failed to list report templates: %w", err)
	}
	if len(templates) == 0 {
		return "No report templates are configured; reports use the standard layout.", nil
	}
	var b strings.Builder
	for _, t := range templates {
		def := ""
		if t.Default {
			def = " (default)"
		}
		fmt.Fprintf(&b, "- %s%s, id %q: %s\n", t.Name, def, t.ID, strings.Join(t.Sections, ", "))
	}
	return b.String(), nil
}

func cloneParams(v url.Values) url.Values {
	out := url.Values{}
	for k, vals := range v {
		out[k] = slices.Clone(vals)
	}
	return out
}
