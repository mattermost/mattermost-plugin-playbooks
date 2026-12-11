// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package api

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/mux"
	"github.com/pkg/errors"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
	"github.com/mattermost/mattermost/server/public/pluginapi"
	"github.com/mattermost/mattermost/server/public/shared/i18n"

	"github.com/mattermost/mattermost-plugin-playbooks/server/app"
	"github.com/mattermost/mattermost-plugin-playbooks/server/config"
	"github.com/mattermost/mattermost-plugin-playbooks/server/report"
	"github.com/mattermost/mattermost-plugin-playbooks/server/report/html_writer"
	"github.com/mattermost/mattermost-plugin-playbooks/server/report/markdown_writer"
)

const (
	// exportRequestTimeout is the per-request render budget.
	exportRequestTimeout = 30 * time.Second

	// exportRetryAfterSeconds is sent in the Retry-After header on 429.
	exportRetryAfterSeconds = 5

	// maxConcurrentReports bounds concurrent renders; more get a 429.
	maxConcurrentReports = 4

	// filenameMaxLen bounds the ASCII portion of the Content-Disposition
	// filename.
	filenameMaxLen = 80

	// exportIntentHeader is the optional client-supplied hint recorded in
	// the audit log for HTML exports: "print" when the client will
	// browser-print the HTML to PDF, "download" when saving it as HTML.
	exportIntentHeader = "X-Playbooks-Export-Intent"
)

// ExportHandler owns the GET /runs/{id}/report?format=md|html endpoint. The
// HTML is downloaded directly, or browser-printed to PDF by the client.
// Permission gating, concurrency throttling, filename safety and audit
// logging live here.
type ExportHandler struct {
	*ErrorHandler
	pluginAPI          *pluginapi.Client
	config             config.Service
	permissions        *app.PermissionsService
	playbookRunService app.PlaybookRunService
	reportService      *app.ReportService

	// renderSem bounds concurrent renders.
	renderSem chan struct{}

	// agents is nil when the Agents plugin bridge isn't wired.
	agents       AgentBridge
	assistantSem chan struct{}
}

// Report formats, selected with the ?format= query parameter.
const (
	formatMarkdown = "md"
	formatHTML     = "html"
)

// NewExportHandler mounts the run report endpoint on router.
func NewExportHandler(
	router *mux.Router,
	pluginAPI *pluginapi.Client,
	cfg config.Service,
	permissions *app.PermissionsService,
	playbookRunService app.PlaybookRunService,
	reportService *app.ReportService,
	agents AgentBridge,
) *ExportHandler {
	handler := &ExportHandler{
		ErrorHandler:       &ErrorHandler{},
		pluginAPI:          pluginAPI,
		config:             cfg,
		permissions:        permissions,
		playbookRunService: playbookRunService,
		reportService:      reportService,
		renderSem:          make(chan struct{}, maxConcurrentReports),
		agents:             agents,
		assistantSem:       make(chan struct{}, assistantMaxConcurrent),
	}
	router.HandleFunc("/runs/{id:[A-Za-z0-9]+}/report", withContext(handler.exportRun)).Methods(http.MethodGet)
	router.HandleFunc("/runs/{id:[A-Za-z0-9]+}/report/assistant", withContext(handler.askReportAssistant)).Methods(http.MethodPost)
	router.HandleFunc("/reports/templates", withContext(handler.listTemplates)).Methods(http.MethodGet)
	return handler
}

// reportTemplateInfo is what clients need to offer a template.
type reportTemplateInfo struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Default  bool     `json:"default"`
	Sections []string `json:"sections"`
}

// listTemplates is the handler for GET /reports/templates.
func (h *ExportHandler) listTemplates(c *Context, w http.ResponseWriter, _ *http.Request) {
	if !h.reportsEnabled() {
		h.HandleErrorWithCode(w, c.logger, http.StatusNotFound, "not found", nil)
		return
	}
	templates, err := h.templates()
	if err != nil {
		h.HandleErrorWithCode(w, c.logger, http.StatusInternalServerError, "report templates are misconfigured", err)
		return
	}
	out := make([]reportTemplateInfo, 0, len(templates))
	for _, t := range templates {
		out = append(out, reportTemplateInfo{ID: t.ID, Name: t.Name, Default: t.Default, Sections: t.Order()})
	}
	ReturnJSON(w, out, http.StatusOK)
}

func (h *ExportHandler) templates() ([]report.Template, error) {
	if h.config == nil {
		return nil, nil
	}
	return report.ParseTemplates(h.config.GetConfiguration().ReportTemplates)
}

// exportRun is the handler for GET /runs/{id}/report?format=md|html.
func (h *ExportHandler) exportRun(c *Context, w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	runID := vars["id"]
	userID := r.Header.Get("Mattermost-User-Id")
	format := r.URL.Query().Get("format")
	logger := c.logger.
		WithField("export_kind", "run").
		WithField("export_format", format)
	// The request ID ties failures as well as reports to the server's logs.
	if requestID, _ := r.Context().Value(requestIDContextKey).(string); requestID != "" {
		w.Header().Set("X-Request-ID", requestID)
	}

	if !h.reportsEnabled() {
		h.HandleErrorWithCode(w, logger, http.StatusNotFound, "not found", nil)
		return
	}

	auditRec := newExportAuditRecord(r, userID, "run", runID, format)
	defer h.pluginAPI.Audit.Record(auditRec)
	if format != formatMarkdown && format != formatHTML {
		h.HandleErrorWithCode(w, logger, http.StatusBadRequest, "format must be md or html", nil)
		return
	}

	sections, err := parseSectionsQuery(r.URL.Query().Get("sections"))
	if err != nil {
		h.HandleErrorWithCode(w, logger, http.StatusBadRequest, err.Error(), err)
		return
	}
	// The executive summary and status updates are part of every run report.
	sections.ExecutiveSummary = true
	sections.StatusUpdates = true

	templates, err := h.templates()
	if err != nil {
		h.HandleErrorWithCode(w, logger, http.StatusInternalServerError, "report templates are misconfigured", err)
		return
	}
	tmpl, ok := report.FindTemplate(templates, r.URL.Query().Get("template"))
	if !ok {
		h.HandleErrorWithCode(w, logger, http.StatusBadRequest, "unknown report template", nil)
		return
	}
	if tmpl.ID != "" {
		model.AddEventParameterToAuditRec(auditRec, "template", tmpl.ID)
	}
	sections = tmpl.Restrict(sections)
	model.AddEventParameterToAuditRec(auditRec, "sections", sectionsToList(sections))

	inline := r.URL.Query().Get("disposition") == "inline" && format == formatHTML

	location, err := parseTimeZone(r.URL.Query().Get("time_zone"))
	if err != nil {
		h.HandleErrorWithCode(w, logger, http.StatusBadRequest, err.Error(), err)
		return
	}
	if location != nil {
		model.AddEventParameterToAuditRec(auditRec, "time_zone", location.String())
	}

	run, runErr := h.playbookRunService.GetPlaybookRun(runID)
	if runErr != nil {
		h.HandleErrorWithCode(w, logger, http.StatusNotFound, "not found", runErr)
		return
	}
	if permErr := h.permissions.RunView(userID, run.ID); permErr != nil {
		h.HandleErrorWithCode(w, logger, http.StatusNotFound, "not found", permErr)
		return
	}

	select {
	case h.renderSem <- struct{}{}:
		defer func() { <-h.renderSem }()
	default:
		w.Header().Set("Retry-After", strconv.Itoa(exportRetryAfterSeconds))
		h.HandleErrorWithCode(w, logger, http.StatusTooManyRequests, "rate limited", nil)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), exportRequestTimeout)
	defer cancel()
	rc, asmErr := h.reportService.AssembleRunReportContext(ctx, run, userID, sections, format == formatHTML)
	if asmErr != nil {
		h.HandleErrorWithCode(w, logger, http.StatusInternalServerError, "render failed", asmErr)
		return
	}

	rc.Template = tmpl
	filename := reportFilename(rc.Run.Name, "run-"+run.ID, rc.GeneratedAtMillis)

	opts := h.reportOptions(userID, location)
	opts.TranscriptMode = parseTranscriptMode(r.URL.Query().Get("transcript_mode"))
	view := report.BuildRun(rc, opts)
	var data []byte
	var renderErr error
	if format == formatMarkdown {
		data = markdown_writer.RenderRunMarkdown(view)
	} else {
		data, renderErr = html_writer.RenderRunHTML(view)
	}
	if renderErr != nil {
		h.HandleErrorWithCode(w, logger, http.StatusInternalServerError, "render failed", renderErr)
		return
	}
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	w.Header().Set("X-Playbooks-Report-SHA256", digest)
	h.writeReportResponse(w, format, data, filename, rc.TranscriptTruncation, inline)
	auditRec.AddMeta("truncated", rc.TranscriptTruncation.Hit)
	auditRec.AddMeta("sha256", digest)
	auditRec.Success()
}

// ---- response writers ----

// writeReportResponse emits the report as an attachment. The client either
// downloads it or, for HTML, browser-prints it to PDF. The HTML report
// carries its own Content-Security-Policy for when it's opened. An inline
// HTML report opens in the browser, ready to print, in a sandbox with no
// scripts and no access to the site's origin.
func (h *ExportHandler) writeReportResponse(w http.ResponseWriter, format string, data []byte, filename string, trunc report.Truncation, inline bool) {
	contentType := "text/html; charset=utf-8"
	if format == formatMarkdown {
		contentType = "text/markdown; charset=utf-8"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	disposition := buildContentDisposition(filename, format)
	if inline {
		disposition = "inline" + strings.TrimPrefix(disposition, "attachment")
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'; img-src data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	}
	w.Header().Set("Content-Disposition", disposition)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if trunc.Hit {
		w.Header().Set("X-Playbooks-Report-Truncated", "true")
		if trunc.Reason != "" {
			w.Header().Set("X-Playbooks-Report-Truncated-Reason", trunc.Reason)
		}
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data) //nolint:gosec
}

// ---- gating helpers ----

// reportsEnabled returns true when the reports beta feature is enabled.
func (h *ExportHandler) reportsEnabled() bool {
	return h.config != nil && h.config.IsReportsEnabled()
}

// reportOptions loads the requester once to translate the report into their
// language and show times in location, or in their own time zone when
// location is nil, falling back to English and UTC. Users are named as the
// server's teammate name display setting says.
func (h *ExportHandler) reportOptions(userID string, location *time.Location) report.Options {
	locale, userLocation := "en", time.UTC
	if user, err := h.pluginAPI.User.Get(userID); err == nil && user != nil {
		locale = cmp.Or(user.Locale, locale)
		userLocation = user.GetTimezoneLocation()
	}
	if location == nil {
		location = userLocation
	}
	var nameFormat string
	if cfg := h.pluginAPI.Configuration.GetConfig(); cfg != nil && cfg.TeamSettings.TeammateNameDisplay != nil {
		nameFormat = *cfg.TeamSettings.TeammateNameDisplay
	}
	return report.Options{T: i18n.GetUserTranslations(locale), Locale: locale, Location: location, NameFormat: nameFormat}
}

// ---- audit ----

// newExportAuditRecord starts the exportReport audit record for a request.
// It stays a failure unless the handler marks it successful after writing
// the report.
func newExportAuditRecord(r *http.Request, userID, kind, id, format string) *model.AuditRecord {
	rec := plugin.MakeAuditRecord("exportReport", model.AuditStatusFail)
	rec.Actor.UserId = userID
	rec.AddMeta(model.AuditKeyAPIPath, r.URL.Path)
	model.AddEventParameterToAuditRec(rec, "kind", kind)
	model.AddEventParameterToAuditRec(rec, "id", id)
	model.AddEventParameterToAuditRec(rec, "format", format)
	if intent := r.Header.Get(exportIntentHeader); intent != "" {
		model.AddEventParameterToAuditRec(rec, "intent", intent)
	}
	return rec
}

// ---- helpers (file-scoped, no receiver) ----

// sectionFlags maps each ?sections= token to the section it selects.
var sectionFlags = map[string]func(*report.SectionFlags){
	"summary":    func(s *report.SectionFlags) { s.ExecutiveSummary = true },
	"timeline":   func(s *report.SectionFlags) { s.Timeline = true },
	"updates":    func(s *report.SectionFlags) { s.StatusUpdates = true },
	"tasks":      func(s *report.SectionFlags) { s.Checklists = true },
	"retro":      func(s *report.SectionFlags) { s.Retrospective = true },
	"transcript": func(s *report.SectionFlags) { s.Transcript = true },
	"timing":     func(s *report.SectionFlags) { s.Timing = true },
	"integrity":  func(s *report.SectionFlags) { s.Integrity = true },
}

// parseSectionsQuery interprets the ?sections= query param. Empty/missing
// returns the default set; an unknown token returns an error.
func parseSectionsQuery(raw string) (report.SectionFlags, error) {
	if raw == "" {
		return report.DefaultRunSections(), nil
	}
	var s report.SectionFlags
	for tok := range strings.SplitSeq(raw, ",") {
		tok = strings.TrimSpace(strings.ToLower(tok))
		if tok == "" {
			continue
		}
		setter, ok := sectionFlags[tok]
		if !ok {
			return report.SectionFlags{}, errors.Errorf("unknown section token %q", tok)
		}
		setter(&s)
	}
	return s, nil
}

// sectionsToList renders SectionFlags as a sorted slice for stable audit
// payloads.
func sectionsToList(s report.SectionFlags) []string {
	out := []string{}
	add := func(name string, on bool) {
		if on {
			out = append(out, name)
		}
	}
	add("summary", s.ExecutiveSummary)
	add("timeline", s.Timeline)
	add("updates", s.StatusUpdates)
	add("tasks", s.Checklists)
	add("retro", s.Retrospective)
	add("transcript", s.Transcript)
	add("timing", s.Timing)
	add("integrity", s.Integrity)
	sort.Strings(out)
	return out
}

// parseTranscriptMode normalizes the ?transcript_mode= query param. Unknown
// or empty values resolve to threaded — the safer default since orphan
// replies are signaled explicitly rather than silently promoted.
func parseTranscriptMode(raw string) report.TranscriptMode {
	switch report.TranscriptMode(raw) {
	case report.TranscriptModeChronological:
		return report.TranscriptModeChronological
	default:
		return report.TranscriptModeThreaded
	}
}

// parseTimeZone loads the IANA time zone named by the ?time_zone= query
// param. Empty returns nil, meaning the requester's own time zone.
func parseTimeZone(raw string) (*time.Location, error) {
	if raw == "" {
		return nil, nil
	}
	// time.LoadLocation takes "Local" as the server's time zone, which is
	// not a time zone the client can mean.
	location, err := time.LoadLocation(raw)
	if err != nil || raw == "Local" {
		return nil, errors.Errorf("unknown time zone %q", raw)
	}
	return location, nil
}

// safeFilename produces an RFC 6266-safe ASCII filename. The input is the
// human title; fallback is used when input collapses to empty.
func safeFilename(raw, fallback string) string {
	ascii := make([]rune, 0, len(raw))
	for _, r := range raw {
		switch {
		case r >= 'A' && r <= 'Z',
			r >= 'a' && r <= 'z',
			r >= '0' && r <= '9',
			r == '.', r == '_', r == '-':
			ascii = append(ascii, r)
		default:
			ascii = append(ascii, '_')
		}
	}
	out := strings.Trim(string(ascii), "._-")
	out = collapseUnderscores(out)
	if out == "" {
		out = fallback
	}
	if len(out) > filenameMaxLen {
		out = out[:filenameMaxLen]
	}
	return out
}

func collapseUnderscores(s string) string {
	var b strings.Builder
	prev := rune(0)
	for _, r := range s {
		if r == '_' && prev == '_' {
			continue
		}
		b.WriteRune(r)
		prev = r
	}
	return b.String()
}

// reportFilename names a report file, without an extension, after its title
// and generation time in UTC: <title>_<YYYY-MM-DDTHH-MM>. The time keeps
// repeated exports of the same run apart.
func reportFilename(title, fallback string, generatedAtMs int64) string {
	return safeFilename(title, fallback) + "_" + time.UnixMilli(generatedAtMs).UTC().Format("2006-01-02T15-04")
}

// buildContentDisposition returns an RFC 6266 attachment Content-Disposition
// header with both the ASCII and the UTF-8 filename forms.
func buildContentDisposition(name, ext string) string {
	encoded := url.PathEscape(name)
	return fmt.Sprintf(`attachment; filename="%s.%s"; filename*=UTF-8''%s.%s`, name, ext, encoded, ext)
}
