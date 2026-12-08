// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gorilla/mux"
	"github.com/pkg/errors"

	"github.com/mattermost/mattermost-plugin-agents/public/bridgeclient"

	"github.com/mattermost/mattermost-plugin-playbooks/server/app"
	"github.com/mattermost/mattermost-plugin-playbooks/server/report"
)

const (
	assistantMaxMessages     = 20
	assistantMaxMessageRunes = 4000
	assistantMaxSummaryRunes = 1000
	assistantMaxConcurrent   = 4
	assistantMaxTokens       = 1024
)

// AgentBridge is the part of the Agents plugin bridge the report assistant uses.
type AgentBridge interface {
	GetAgents(userID string) ([]bridgeclient.BridgeAgentInfo, error)
	AgentCompletion(agent string, request bridgeclient.CompletionRequest) (string, error)
}

type assistantMessage struct {
	Role    string `json:"role"`
	Message string `json:"message"`
}

type assistantRequest struct {
	Messages []assistantMessage `json:"messages"`
}

// assistantSuggestion is a set of export options the client can apply as is.
type assistantSuggestion struct {
	Template       string   `json:"template"`
	Sections       []string `json:"sections"`
	Format         string   `json:"format"`
	TranscriptMode string   `json:"transcript_mode"`
}

type assistantAgent struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	Username    string `json:"username"`
}

type assistantResponse struct {
	Reply      string               `json:"reply"`
	Suggestion *assistantSuggestion `json:"suggestion"`
	Agent      assistantAgent       `json:"agent"`
}

var assistantSuggestionBlock = regexp.MustCompile("(?s)```json\\s*(\\{.*?\\})\\s*```")

// askReportAssistant is the handler for POST /runs/{id}/report/assistant. It sends the
// conversation, with a description of the run and the export options, to the requester's
// AI agent and returns its reply and any export options it recommends.
func (h *ExportHandler) askReportAssistant(c *Context, w http.ResponseWriter, r *http.Request) {
	runID := mux.Vars(r)["id"]
	userID := r.Header.Get("Mattermost-User-Id")
	logger := c.logger.WithField("run_id", runID)

	if !h.reportsEnabled() {
		h.HandleErrorWithCode(w, logger, http.StatusNotFound, "not found", nil)
		return
	}
	if h.agents == nil {
		h.HandleErrorWithCode(w, logger, http.StatusServiceUnavailable, "The Agents plugin isn't available.", nil)
		return
	}

	var req assistantRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&req); err != nil {
		h.HandleErrorWithCode(w, logger, http.StatusBadRequest, "unable to decode request body", err)
		return
	}
	if err := validateAssistantMessages(req.Messages); err != nil {
		h.HandleErrorWithCode(w, logger, http.StatusBadRequest, err.Error(), err)
		return
	}

	run, err := h.playbookRunService.GetPlaybookRun(runID)
	if err != nil {
		h.HandleErrorWithCode(w, logger, http.StatusNotFound, "not found", err)
		return
	}
	if permErr := h.permissions.RunView(userID, run.ID); permErr != nil {
		h.HandleErrorWithCode(w, logger, http.StatusNotFound, "not found", permErr)
		return
	}

	templates, err := h.templates()
	if err != nil {
		h.HandleErrorWithCode(w, logger, http.StatusInternalServerError, "report templates are misconfigured", err)
		return
	}

	agents, err := h.agents.GetAgents(userID)
	if err != nil {
		h.HandleErrorWithCode(w, logger, http.StatusServiceUnavailable, "The Agents plugin isn't available.", err)
		return
	}
	agent, ok := pickAgent(agents)
	if !ok {
		h.HandleErrorWithCode(w, logger, http.StatusServiceUnavailable, "No AI agent is set up for you. Ask an admin to add one in the Agents plugin.", nil)
		return
	}

	select {
	case h.assistantSem <- struct{}{}:
		defer func() { <-h.assistantSem }()
	default:
		h.HandleErrorWithCode(w, logger, http.StatusTooManyRequests, "rate limited", nil)
		return
	}

	posts := []bridgeclient.Post{{Role: "system", Message: h.assistantSystemPrompt(run, templates)}}
	for _, m := range req.Messages {
		posts = append(posts, bridgeclient.Post{Role: m.Role, Message: m.Message})
	}
	completion, err := h.agents.AgentCompletion(agent.ID, bridgeclient.CompletionRequest{
		Posts:              posts,
		MaxGeneratedTokens: assistantMaxTokens,
		Operation:          "playbooks_report_assistant",
		UserID:             userID,
	})
	if err != nil {
		h.HandleErrorWithCode(w, logger, http.StatusBadGateway, "The AI agent couldn't answer. Try again.", err)
		return
	}

	reply, suggestion := parseAssistantCompletion(completion, templates, run.RetrospectiveEnabled)
	ReturnJSON(w, assistantResponse{
		Reply:      reply,
		Suggestion: suggestion,
		Agent:      assistantAgent{ID: agent.ID, DisplayName: agent.DisplayName, Username: agent.Username},
	}, http.StatusOK)
}

func validateAssistantMessages(messages []assistantMessage) error {
	if len(messages) == 0 || len(messages) > assistantMaxMessages {
		return errors.Errorf("send between 1 and %d messages", assistantMaxMessages)
	}
	for _, m := range messages {
		if m.Role != "user" && m.Role != "assistant" {
			return errors.New("message role must be user or assistant")
		}
		if strings.TrimSpace(m.Message) == "" || utf8.RuneCountInString(m.Message) > assistantMaxMessageRunes {
			return errors.Errorf("each message must have between 1 and %d characters", assistantMaxMessageRunes)
		}
	}
	if messages[len(messages)-1].Role != "user" {
		return errors.New("the last message must be from the user")
	}
	return nil
}

// pickAgent prefers the default agent, then the first one.
func pickAgent(agents []bridgeclient.BridgeAgentInfo) (bridgeclient.BridgeAgentInfo, bool) {
	for _, a := range agents {
		if a.IsDefault {
			return a, true
		}
	}
	if len(agents) == 0 {
		return bridgeclient.BridgeAgentInfo{}, false
	}
	return agents[0], true
}

func (h *ExportHandler) assistantSystemPrompt(run *app.PlaybookRun, templates []report.Template) string {
	var b strings.Builder
	b.WriteString(`You help a Mattermost Playbooks user decide what to include when exporting a report of a run.
Reply briefly, in plain language. Recommend only the options listed below.
When you recommend export settings, end your reply with one fenced json block in exactly this form:
` + "```json" + `
{"template": "<template id, or empty for none>", "sections": ["timeline", "tasks"], "format": "pdf", "transcript_mode": "threaded"}
` + "```" + `
Leave the block out when you are not recommending settings.

Sections (the executive summary and status updates are always included):
- timeline: the run's timeline of events
- tasks: the checklist tasks and their state
- timing: run duration, blocked time, and response metrics against targets
- integrity: the tamper-evident timeline check and audit receipts
- retro: the retrospective
- transcript: the channel's messages; this can be long

Formats: pdf (printable, for executives, regulators and auditors), html, md (Markdown, for editing).
Transcript modes: threaded, chronological.
`)

	b.WriteString("\nTemplates:\n")
	if len(templates) == 0 {
		b.WriteString("- none configured; use an empty template\n")
	}
	for _, t := range templates {
		def := ""
		if t.Default {
			def = " (default)"
		}
		fmt.Fprintf(&b, "- %s: %q%s, sections: %s\n", t.ID, t.Name, def, strings.Join(t.Order(), ", "))
	}

	total, done := 0, 0
	for _, cl := range run.Checklists {
		for _, item := range cl.Items {
			total++
			if item.State == app.ChecklistItemStateClosed || item.State == app.ChecklistItemStateSkipped {
				done++
			}
		}
	}
	b.WriteString("\nThe run:\n")
	fmt.Fprintf(&b, "- name: %q\n", run.Name)
	fmt.Fprintf(&b, "- status: %s\n", run.CurrentStatus)
	fmt.Fprintf(&b, "- started: %s\n", time.UnixMilli(run.CreateAt).UTC().Format(time.RFC3339))
	if run.EndAt > 0 {
		fmt.Fprintf(&b, "- finished: %s\n", time.UnixMilli(run.EndAt).UTC().Format(time.RFC3339))
	}
	fmt.Fprintf(&b, "- status updates: %d\n", len(run.StatusPosts))
	fmt.Fprintf(&b, "- timeline events: %d\n", len(run.TimelineEvents))
	fmt.Fprintf(&b, "- tasks: %d, done or skipped: %d\n", total, done)
	switch {
	case !run.RetrospectiveEnabled:
		b.WriteString("- retrospective: disabled, do not recommend retro\n")
	case run.RetrospectivePublishedAt > 0:
		b.WriteString("- retrospective: published\n")
	default:
		b.WriteString("- retrospective: not published yet\n")
	}
	if summary := strings.TrimSpace(run.Summary); summary != "" {
		if utf8.RuneCountInString(summary) > assistantMaxSummaryRunes {
			summary = string([]rune(summary)[:assistantMaxSummaryRunes]) + "…"
		}
		fmt.Fprintf(&b, "- summary: %q\n", summary)
	}
	return b.String()
}

// parseAssistantCompletion splits the agent's reply from the json block it may end with.
// A block that doesn't parse, or names an unknown template, is dropped. Sections are limited
// to what the export endpoint and the template accept.
func parseAssistantCompletion(completion string, templates []report.Template, retroEnabled bool) (string, *assistantSuggestion) {
	matches := assistantSuggestionBlock.FindAllStringSubmatchIndex(completion, -1)
	if len(matches) == 0 {
		return strings.TrimSpace(completion), nil
	}
	last := matches[len(matches)-1]
	reply := strings.TrimSpace(completion[:last[0]] + completion[last[1]:])

	var raw assistantSuggestion
	if err := json.Unmarshal([]byte(completion[last[2]:last[3]]), &raw); err != nil {
		return reply, nil
	}

	tmpl, ok := report.FindTemplate(templates, raw.Template)
	if !ok {
		return reply, nil
	}
	var valid []string
	for _, s := range raw.Sections {
		s = strings.ToLower(strings.TrimSpace(s))
		if _, known := sectionFlags[s]; known {
			valid = append(valid, s)
		}
	}
	sections, err := parseSectionsQuery(strings.Join(valid, ","))
	if err != nil {
		return reply, nil
	}
	sections.ExecutiveSummary = true
	sections.StatusUpdates = true
	sections.Retrospective = sections.Retrospective && retroEnabled
	sections = tmpl.Restrict(sections)

	format := strings.ToLower(raw.Format)
	if format != "pdf" && format != formatHTML && format != formatMarkdown {
		format = "pdf"
	}
	return reply, &assistantSuggestion{
		Template:       tmpl.ID,
		Sections:       sectionsToList(sections),
		Format:         format,
		TranscriptMode: string(parseTranscriptMode(raw.TranscriptMode)),
	}
}
