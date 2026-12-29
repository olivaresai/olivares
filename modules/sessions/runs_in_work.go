// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// THE COCKPIT READ (GET /v1/m/sessions/cockpit): a person's own sessions in work, at once,
// each with what it needs from them, and how many are working, idle and waiting for them.
// It is Olivares AI Engineer: the route gate places it (core/api placedRoutes), so the
// Community build answers 403 edition_required and a license for Engineer or above opens it.
//
// It is the person's OWN sessions and nobody else's, whatever their role: the filter is the
// launcher, never readableRuns. An administrator reads another person's session only under
// Business oversight, and that view is the Business cockpit's; here an
// administrator sees their own sessions like anyone else, and a run no person launched is
// nobody's own.
//
// The Go names here say "runs in work" and not the product noun on purpose: the Community
// artifact carries only the session-cockpit literals scripts/community-session-cockpit-
// strings.allow lists, and a symbol name is a literal of the binary.

// The attention of a run in work: what it needs from its person now.
const (
	attentionNeedsYou = "needs_you"
	attentionWorking  = "working"
	attentionIdle     = "idle"
)

// Bounds for the optional live tail on GET /v1/m/sessions/cockpit?tail=<n>.
const (
	runInWorkTailMaxLines         = 16
	runInWorkTailMaxBytes         = 2048
	runInWorkSummaryMaxRunes      = 200
	runInWorkRingScanFrames       = 64
	runInWorkApprovalKind         = model.Kind("governance.approval")
	runInWorkApprovalDecisionKind = model.Kind("governance.approval_decision")
	runInWorkPermApprovalAdmin    = auth.Permission("governance:approval:admin")
)

// runsInWorkStates are the stored states of a run in work: alive (pending, running and the
// idle it derives to) or held for a person (waiting_approval). An ended run is in the
// Sessions list, not here.
var runsInWorkStates = []string{statePending, stateRunning, stateWaitingApproval}

// runInWorkLivePreviewDTO is the O(1) in-memory preview of a caller's own live session,
// read strictly from the redacted outputRing and populated ONLY when readsContent permits.
type runInWorkLivePreviewDTO struct {
	Kind        string   `json:"kind,omitempty"`
	ToolName    string   `json:"tool_name,omitempty"`
	SummaryLine string   `json:"summary_line,omitempty"`
	Lines       []string `json:"lines,omitempty"`
	Truncated   bool     `json:"truncated,omitempty"`
	UpdatedAt   string   `json:"updated_at,omitempty"`
}

// runInWorkDiffStatsDTO is the non-blocking file-edit and branch summary of a caller's own
// session, populated ONLY when readsContent permits.
type runInWorkDiffStatsDTO struct {
	Files   int    `json:"files"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	Branch  string `json:"branch,omitempty"`
}

// runInWorkPendingApprovalDTO hydrates the oldest pending human request a run awaits so a
// grid card can show context and preserve oldest-first Alt+A ordering.
type runInWorkPendingApprovalDTO struct {
	ApprovalRef string `json:"approval_ref"`
	ToolName    string `json:"tool_name,omitempty"`
	ResourceRef string `json:"resource_ref,omitempty"`
	Summary     string `json:"summary,omitempty"`
	RiskTier    string `json:"risk_tier,omitempty"`
	Decidable   bool   `json:"decidable"`
	RequestedAt string `json:"requested_at,omitempty"`
}

// runInWorkDTO is a run as the runs list answers it, with its attention and optional live
// preview, diff stats, context percentage and pending approval details.
type runInWorkDTO struct {
	runDTO
	Attention       string                       `json:"attention"`
	LivePreview     *runInWorkLivePreviewDTO     `json:"live_preview,omitempty"`
	DiffStats       *runInWorkDiffStatsDTO       `json:"diff_stats,omitempty"`
	ContextPercent  *int                         `json:"context_percent,omitempty"`
	PendingApproval *runInWorkPendingApprovalDTO `json:"pending_approval,omitempty"`
}

// runsInWorkCounts are the totals over every run in work of the person, not over a page.
type runsInWorkCounts struct {
	Sessions int `json:"sessions"`
	Working  int `json:"working"`
	Idle     int `json:"idle"`
	NeedsYou int `json:"needs_you"`
}

type runsInWorkResponse struct {
	Items  api.JSONArray[runInWorkDTO] `json:"items"`
	Counts runsInWorkCounts            `json:"counts"`
	// HasMore says the person has more runs in work than one read scans; the counts are
	// then over the scanned runs only.
	HasMore bool `json:"has_more"`
}

// runAttention is the one rule of what a run in work needs, the console's runWantsAPerson,
// isWorkingRun and isLiveRun (web/src/features/sessions/provenance.ts) for these states:
// its provider needs a sign-in, its launch waits for an approval, a tool call of the live
// run waits on one, or it stopped after repeated denials; else it works, or it is idle.
func runAttention(dto runDTO) string {
	live := dto.State == statePending || dto.State == stateRunning || dto.State == stateIdle
	switch {
	case dto.ProviderAuthState == "required",
		dto.State == stateWaitingApproval,
		live && dto.PendingApprovalRef != "",
		live && dto.NeedsPerson != nil:
		return attentionNeedsYou
	case dto.State == stateIdle:
		return attentionIdle
	default:
		return attentionWorking
	}
}

// handleRunsInWork lists the caller's own sessions in work, each with what it needs from
// them, and how many are working, idle and waiting for them.
func (m *Module) handleRunsInWork(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	tailLines, err := parseRunInWorkTail(r.URL.Query().Get("tail"))
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	out := runsInWorkResponse{Items: api.JSONArray[runInWorkDTO]{}}
	// A credential that names no person has no sessions of its own: an empty filter value
	// must never reach the store, where it could match the runs nobody launched.
	if mc.Principal.UserID.IsZero() {
		writeJSON(w, http.StatusOK, out)
		return
	}
	q := model.Query{
		Filters: []model.Filter{
			eq(colRunLauncherUserID, mc.Principal.UserID.String()),
			{Column: colState, Op: model.OpIn, Value: runsInWorkStates},
		},
		Sort:  []model.Sort{{Column: model.ColCreatedAt, Desc: true}},
		Limit: runListScanPage,
	}
	var shown []model.Record
	var approvalRows map[string]model.Record
	var decidedByCaller map[string]bool
	err = mc.Data.View(r.Context(), func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		recs, page, err := repo.List(r.Context(), q)
		if err != nil {
			return err
		}
		out.HasMore = page.HasMore
		items := make([]runDTO, 0, len(recs))
		var approvalRefs []string
		for _, rec := range recs {
			dto := m.toRunDTO(rec)
			dto.WorkLeaseState = runWorkLeaseState(r.Context(), sc, rec)
			items = append(items, dto)
			if ref, _ := runInWorkApprovalRef(dto); ref != "" {
				approvalRefs = append(approvalRefs, ref)
			}
		}
		m.attachRunFacts(r.Context(), sc, mc.Tenant, items, recs)
		approvalRows, decidedByCaller = loadRunInWorkApprovals(r.Context(), sc, approvalRefs, mc.Principal.UserID.String())
		shown = recs
		for _, dto := range items {
			out.Items = append(out.Items, runInWorkDTO{runDTO: dto})
		}
		return nil
	})
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	facts := make([]runDTO, len(out.Items))
	for i := range out.Items {
		facts[i] = out.Items[i].runDTO
	}
	m.attachSourcedFacts(r.Context(), mc.Tenant, facts, shown)
	for i := range out.Items {
		rec := shown[i]
		out.Items[i].runDTO = facts[i]
		m.showContent(r.Context(), mc, rec, &out.Items[i].runDTO)
		// Content-bearing fields (live_preview, diff_stats, context_percent) are populated
		// strictly when the caller may read this session's content (readsContent + output:read).
		if titleReadable(r.Context(), mc, rec) {
			out.Items[i].LivePreview, out.Items[i].DiffStats, out.Items[i].ContextPercent = m.runInWorkContentPreview(rec, out.Items[i].runDTO, tailLines)
		}
		out.Items[i].PendingApproval = m.hydrateRunInWorkApproval(r.Context(), mc, rec, out.Items[i].runDTO, approvalRows, decidedByCaller)
		attention := runAttention(out.Items[i].runDTO)
		out.Items[i].Attention = attention
		switch attention {
		case attentionNeedsYou:
			out.Counts.NeedsYou++
		case attentionIdle:
			out.Counts.Idle++
		default:
			out.Counts.Working++
		}
	}
	out.Counts.Sessions = len(out.Items)
	writeJSON(w, http.StatusOK, out)
}

func parseRunInWorkTail(raw string) (int, error) {
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 0, badRequest("tail must be a non-negative integer")
	}
	if n > runInWorkTailMaxLines {
		n = runInWorkTailMaxLines
	}
	return n, nil
}

func runInWorkApprovalRef(dto runDTO) (ref string, isToolWait bool) {
	if dto.PendingApprovalRef != "" {
		return dto.PendingApprovalRef, true
	}
	if dto.State == stateWaitingApproval && dto.ApprovalRef != "" {
		return dto.ApprovalRef, false
	}
	if dto.ResumeApprovalRef != "" {
		return dto.ResumeApprovalRef, false
	}
	return "", false
}

func loadRunInWorkApprovals(ctx context.Context, sc store.Scope, refs []string, callerUserID string) (map[string]model.Record, map[string]bool) {
	if len(refs) == 0 {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(refs))
	unique := make([]string, 0, len(refs))
	for _, ref := range refs {
		if _, ok := seen[ref]; !ok && ref != "" {
			seen[ref] = struct{}{}
			unique = append(unique, ref)
		}
	}
	var out map[string]model.Record
	if repo, err := sc.Ext(runInWorkApprovalKind); err == nil {
		out = make(map[string]model.Record, len(unique))
		for i := 0; i < len(unique); i += factsBatch {
			end := min(i+factsBatch, len(unique))
			rows, _, err := repo.List(ctx, model.Query{
				Filters: []model.Filter{{Column: model.ColID, Op: model.OpIn, Value: unique[i:end]}},
				Limit:   factsBatch,
			})
			if err != nil {
				break
			}
			for _, row := range rows {
				out[row.String(model.ColID)] = row
			}
		}
	}
	var decided map[string]bool
	if callerUserID != "" {
		if decRepo, err := sc.Ext(runInWorkApprovalDecisionKind); err == nil {
			decided = make(map[string]bool, len(unique))
			for i := 0; i < len(unique); i += factsBatch {
				end := min(i+factsBatch, len(unique))
				rows, _, err := decRepo.List(ctx, model.Query{
					Filters: []model.Filter{
						{Column: "approval_id", Op: model.OpIn, Value: unique[i:end]},
						eq("decider_user", callerUserID),
					},
					Limit: factsBatch,
				})
				if err != nil {
					break
				}
				for _, row := range rows {
					decided[row.String("approval_id")] = true
				}
			}
		}
	}
	return out, decided
}

func isSessionToolApprovalAction(action, subjectKind string) bool {
	return action == "claude.tool.use" && subjectKind == "claude.tool" ||
		action == "sessions.provider.approval" && subjectKind == "session_run" ||
		action == "mcp.tool.call" && subjectKind == "tool" ||
		(action == "gitpublish.push" || action == "gitpublish.pull_request") && subjectKind == "gitpublish.folder" ||
		action == "session.request_secret" && subjectKind == "session.secret_request" ||
		action == "session.start_elsewhere" && subjectKind == "session.start"
}

func (m *Module) hydrateRunInWorkApproval(
	ctx context.Context,
	mc api.ModuleContext,
	rec model.Record,
	dto runDTO,
	approvalRows map[string]model.Record,
	decidedByCaller map[string]bool,
) *runInWorkPendingApprovalDTO {
	ref, isToolWait := runInWorkApprovalRef(dto)
	if ref == "" {
		return nil
	}
	_, confined := mc.Principal.ConfinedWorkspaceIn(mc.Tenant)
	canAdminDecide := !confined && !mc.Principal.UserID.IsZero() &&
		mc.Admits(auth.WithAuthorizationRecording(ctx, nil), runInWorkPermApprovalAdmin, auth.ResourceFor(runInWorkPermApprovalAdmin))
	signedIn := mc.Principal.Kind == auth.KindUser && mc.Principal.AAL >= auth.AAL1
	asThemselves := signedIn && mc.Principal.SessionIdentity == "" && mc.Principal.AgentIdentity == ""
	owns := ownsRun(rec, mc.Principal)
	if !canAdminDecide && !owns {
		return nil
	}
	out := &runInWorkPendingApprovalDTO{
		ApprovalRef: ref,
	}
	if row, ok := approvalRows[ref]; ok {
		out.ResourceRef = row.String("subject_ref")
		out.RequestedAt = row.String(model.ColCreatedAt)
		out.ToolName, out.Summary, out.RiskTier = extractApprovalPreviewFields(row)
		status := row.String("status")
		expired := false
		if rawExp := row.String("expires_at"); rawExp != "" {
			if exp, err := model.ParseTimestamp(rawExp); err == nil && !m.now().Before(exp.Time()) {
				expired = true
			}
		}
		open := (status == "" || status == "pending") && !expired && !decidedByCaller[ref]
		// Match governance approval_read rules: a requester cannot decide their own
		// approval (separation of duty), and a launcher without governance:approval:admin
		// may decide only their own session's tool requests — never a launch approval.
		requester := auth.PersonRef{User: row.String("requested_by_user"), Actor: row.String("requested_by")}
		decider := auth.PersonRef{User: mc.Principal.UserID.String(), Actor: mc.Principal.Actor()}
		distinct, _ := auth.TwoDistinctPeople(requester, decider, auth.AcceptWhenUndetermined)
		askRefusal := row.String("origin") == "ask" && !signedIn
		launcherToolReq := asThemselves && row.String("session_ref") != "" &&
			isSessionToolApprovalAction(row.String("action"), row.String("subject_kind")) &&
			auth.PersonRefFromActor(row.String("launched_by")).User == mc.Principal.UserID.String()
		out.Decidable = open && distinct && !askRefusal && (canAdminDecide || launcherToolReq)
	} else {
		// Without a stored governance row, only a live session tool approval on the
		// caller's own session can be self-decided; a launch/resume approval is never
		// decidable by its own launcher.
		out.Decidable = isToolWait && !decidedByCaller[ref] && (canAdminDecide || (owns && asThemselves))
	}
	if out.RequestedAt == "" {
		if at := m.pendingApprovalRequestedAt(rec, ref); !at.IsZero() {
			out.RequestedAt = at.UTC().Format(time.RFC3339Nano)
		} else if dto.State == stateWaitingApproval && dto.CreatedAt != "" {
			out.RequestedAt = dto.CreatedAt
		}
	}
	return out
}

func extractApprovalPreviewFields(row model.Record) (toolName, summary, riskTier string) {
	action := strings.TrimSpace(row.String("action"))
	reason := strings.TrimSpace(row.String("reason"))
	if rawReview := strings.TrimSpace(row.String("review")); rawReview != "" {
		var rev struct {
			ToolName string `json:"tool_name"`
			Tool     string `json:"tool"`
			Title    string `json:"title"`
			Summary  string `json:"summary"`
			Text     string `json:"text"`
			Command  string `json:"command"`
			RiskTier string `json:"risk_tier"`
			Risk     string `json:"risk"`
		}
		if json.Unmarshal([]byte(rawReview), &rev) == nil {
			toolName = cmp.Or(strings.TrimSpace(rev.ToolName), strings.TrimSpace(rev.Tool))
			summary = cmp.Or(strings.TrimSpace(rev.Summary), strings.TrimSpace(rev.Title), strings.TrimSpace(rev.Command), strings.TrimSpace(rev.Text))
			riskTier = cmp.Or(strings.TrimSpace(rev.RiskTier), strings.TrimSpace(rev.Risk))
		}
	}
	if toolName == "" {
		toolName = action
	}
	if summary == "" {
		summary = reason
	}
	if riskTier == "" {
		riskTier = strings.TrimSpace(row.String("change_class"))
	}
	return clipPreviewLine(toolName, 80), clipPreviewLine(summary, runInWorkSummaryMaxRunes), riskTier
}

// runInWorkContentPreview reads live_preview, diff_stats and context_percent O(1) in-memory
// from the run's live ring and cached metering without blocking on disk or subprocesses.
func (m *Module) runInWorkContentPreview(rec model.Record, dto runDTO, tailLines int) (*runInWorkLivePreviewDTO, *runInWorkDiffStatsDTO, *int) {
	var preview *runInWorkLivePreviewDTO
	var diffStats *runInWorkDiffStatsDTO
	var ctxPercent *int

	branch := rec.String(colRunWorktreeBranch)
	var frames []seqFrame
	var delta *attachFrame
	var redact *secretRedactor

	lr, live := m.currentLiveOf(rec)
	if live && lr.ring != nil {
		redact = lr.redact
		rd := lr.ring.readFrom(lr.ring.tailCursor(runInWorkRingScanFrames))
		frames = rd.frames
		delta = rd.delta
	}

	if len(frames) > 0 || delta != nil {
		preview = buildRunInWorkLivePreview(frames, delta, redact, tailLines)
	}
	diffStats = buildRunInWorkDiffStats(frames, branch)
	ctxPercent = computeRunInWorkContextPercent(rec, dto, lr, frames)
	return preview, diffStats, ctxPercent
}

func buildRunInWorkLivePreview(frames []seqFrame, delta *attachFrame, redact *secretRedactor, tailLines int) *runInWorkLivePreviewDTO {
	type extractedLine struct {
		kind     string
		toolName string
		text     string
		at       string
	}
	collected := make([]extractedLine, 0, len(frames)+1)
	for _, f := range frames {
		if len(f.Data) == 0 {
			continue
		}
		data := f.Data
		if redact != nil {
			data = redact.apply(data)
		}
		if len(data) == 0 {
			continue
		}
		kind, toolName, lines := extractPreviewLinesFromFrame(f.Stream, data)
		at := attachFrameTime(f.At)
		for _, ln := range lines {
			ln = strings.TrimSpace(ln)
			if ln == "" {
				continue
			}
			collected = append(collected, extractedLine{kind: kind, toolName: toolName, text: ln, at: at})
		}
	}
	if delta != nil && strings.TrimSpace(delta.Line) != "" {
		raw := []byte(delta.Line)
		if redact != nil {
			raw = redact.apply(raw)
		}
		if len(raw) > 0 {
			kind, toolName, lines := extractPreviewLinesFromFrame(delta.Stream, raw)
			if kind == "" {
				kind = "delta"
			}
			for _, ln := range lines {
				ln = strings.TrimSpace(ln)
				if ln == "" {
					continue
				}
				collected = append(collected, extractedLine{kind: kind, toolName: toolName, text: ln, at: delta.At})
			}
		}
	}
	if len(collected) == 0 {
		return nil
	}
	latest := collected[len(collected)-1]
	out := &runInWorkLivePreviewDTO{
		Kind:        latest.kind,
		ToolName:    latest.toolName,
		SummaryLine: clipPreviewLine(latest.text, runInWorkSummaryMaxRunes),
		UpdatedAt:   latest.at,
	}
	if tailLines > 0 {
		start := max(0, len(collected)-tailLines)
		truncated := start > 0
		var rev []string
		totalBytes := 0
		for i := len(collected) - 1; i >= start; i-- {
			ln := collected[i].text
			if totalBytes+len(ln) > runInWorkTailMaxBytes {
				remaining := runInWorkTailMaxBytes - totalBytes
				if len(rev) == 0 && remaining > 0 {
					rev = append(rev, clipPreviewBytes(ln, remaining))
				}
				truncated = true
				break
			}
			rev = append(rev, ln)
			totalBytes += len(ln)
		}
		// Restore chronological order (oldest -> newest).
		lines := make([]string, len(rev))
		for i := range rev {
			lines[i] = rev[len(rev)-1-i]
		}
		out.Lines = lines
		out.Truncated = truncated
	}
	return out
}

func extractPreviewLinesFromFrame(stream string, data []byte) (kind, toolName string, lines []string) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return "", "", nil
	}
	if trimmed[0] != '{' {
		kind = "output"
		if stream == streamStderr {
			kind = "notice"
		}
		return kind, "", splitNonEmptyLines(string(trimmed))
	}
	var env struct {
		Type    string `json:"type"`
		Method  string `json:"method"`
		Message struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
		Text   string          `json:"text"`
		Result string          `json:"result"`
		Params json.RawMessage `json:"params"`
		Event  struct {
			Delta struct {
				Text     string `json:"text"`
				Thinking string `json:"thinking"`
			} `json:"delta"`
		} `json:"event"`
	}
	if json.Unmarshal(trimmed, &env) != nil {
		return "output", "", splitNonEmptyLines(string(trimmed))
	}
	switch env.Type {
	case "olivares_notice":
		var notice struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(trimmed, &notice) == nil && notice.Message != "" {
			return "notice", "", splitNonEmptyLines(notice.Message)
		}
		return "", "", nil
	case "assistant":
		return extractAssistantPreview(env.Message.Content)
	case "result":
		if strings.TrimSpace(env.Result) != "" {
			return "assistant", "", splitNonEmptyLines(env.Result)
		}
		return "", "", nil
	case "stream_event":
		if t := strings.TrimSpace(env.Event.Delta.Text); t != "" {
			return "delta", "", splitNonEmptyLines(t)
		}
		if t := strings.TrimSpace(env.Event.Delta.Thinking); t != "" {
			return "delta", "", splitNonEmptyLines(t)
		}
		return "", "", nil
	case "user", "system", "control_request", "control_response":
		return "", "", nil
	}
	// ACP session/update and Codex notifications.
	if env.Method == acpNotifySessionUpdate && len(env.Params) > 0 {
		return extractACPUpdatePreview(env.Params)
	}
	if env.Method != "" && len(env.Params) > 0 {
		return extractCodexNotifyPreview(env.Method, env.Params)
	}
	if strings.TrimSpace(env.Text) != "" {
		return "output", "", splitNonEmptyLines(env.Text)
	}
	return "", "", nil
}

func extractAssistantPreview(raw json.RawMessage) (kind, toolName string, lines []string) {
	if len(raw) == 0 {
		return "", "", nil
	}
	var plain string
	if json.Unmarshal(raw, &plain) == nil {
		return "assistant", "", splitNonEmptyLines(plain)
	}
	var blocks []struct {
		Type  string          `json:"type"`
		Text  string          `json:"text"`
		Name  string          `json:"name"`
		Input json.RawMessage `json:"input"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return "", "", nil
	}
	for _, b := range blocks {
		switch b.Type {
		case "text":
			if ls := splitNonEmptyLines(b.Text); len(ls) > 0 {
				kind = "assistant"
				lines = append(lines, ls...)
			}
		case "tool_use":
			kind = "tool"
			toolName = b.Name
			summary := b.Name
			if arg := previewToolInputHint(b.Input); arg != "" {
				summary += " " + arg
			}
			lines = append(lines, summary)
		}
	}
	return kind, toolName, lines
}

func extractACPUpdatePreview(params json.RawMessage) (kind, toolName string, lines []string) {
	var p struct {
		Update struct {
			SessionUpdate string `json:"sessionUpdate"`
			Title         string `json:"title"`
			Kind          string `json:"kind"`
			Content       struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"update"`
	}
	if json.Unmarshal(params, &p) != nil {
		return "", "", nil
	}
	switch p.Update.SessionUpdate {
	case "agent_message_chunk", "agent_thought_chunk":
		if ls := splitNonEmptyLines(p.Update.Content.Text); len(ls) > 0 {
			return "delta", "", ls
		}
	case "tool_call", "tool_call_update":
		name := cmp.Or(strings.TrimSpace(p.Update.Title), strings.TrimSpace(p.Update.Kind))
		if name != "" {
			return "tool", name, []string{name}
		}
	}
	return "", "", nil
}

func extractCodexNotifyPreview(method string, params json.RawMessage) (kind, toolName string, lines []string) {
	var p struct {
		Delta string `json:"delta"`
		Item  struct {
			Type    string `json:"type"`
			Text    string `json:"text"`
			Command string `json:"command"`
			Name    string `json:"name"`
		} `json:"item"`
	}
	if json.Unmarshal(params, &p) != nil {
		return "", "", nil
	}
	if strings.TrimSpace(p.Delta) != "" {
		return "delta", "", splitNonEmptyLines(p.Delta)
	}
	if p.Item.Command != "" {
		return "tool", "shell", []string{clipPreviewLine(p.Item.Command, runInWorkSummaryMaxRunes)}
	}
	if p.Item.Name != "" {
		return "tool", p.Item.Name, []string{p.Item.Name}
	}
	if strings.TrimSpace(p.Item.Text) != "" {
		return "assistant", "", splitNonEmptyLines(p.Item.Text)
	}
	return "", "", nil
}

func previewToolInputHint(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	for _, key := range []string{"file_path", "path", "command", "pattern", "query", "description"} {
		if v, ok := m[key].(string); ok && strings.TrimSpace(v) != "" {
			return clipPreviewLine(v, 120)
		}
	}
	return ""
}

func buildRunInWorkDiffStats(frames []seqFrame, branch string) *runInWorkDiffStatsDTO {
	files := map[string]struct{}{}
	added, removed := 0, 0
	for _, f := range frames {
		if f.Stream != streamStdout || len(f.Data) == 0 || f.Data[0] != '{' {
			continue
		}
		var env struct {
			Type    string `json:"type"`
			Message struct {
				Content []struct {
					Type  string          `json:"type"`
					Name  string          `json:"name"`
					Input json.RawMessage `json:"input"`
				} `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(f.Data, &env) != nil || env.Type != "assistant" {
			continue
		}
		for _, b := range env.Message.Content {
			if b.Type != "tool_use" {
				continue
			}
			switch b.Name {
			case "Edit":
				var in struct {
					FilePath  string `json:"file_path"`
					OldString string `json:"old_string"`
					NewString string `json:"new_string"`
				}
				if json.Unmarshal(b.Input, &in) == nil && in.FilePath != "" {
					files[in.FilePath] = struct{}{}
					added += countTextLines(in.NewString)
					removed += countTextLines(in.OldString)
				}
			case "Write":
				var in struct {
					FilePath string `json:"file_path"`
					Content  string `json:"content"`
				}
				if json.Unmarshal(b.Input, &in) == nil && in.FilePath != "" {
					files[in.FilePath] = struct{}{}
					added += countTextLines(in.Content)
				}
			case "MultiEdit":
				var in struct {
					FilePath string `json:"file_path"`
					Edits    []struct {
						OldString string `json:"old_string"`
						NewString string `json:"new_string"`
					} `json:"edits"`
				}
				if json.Unmarshal(b.Input, &in) == nil && in.FilePath != "" {
					files[in.FilePath] = struct{}{}
					for _, e := range in.Edits {
						added += countTextLines(e.NewString)
						removed += countTextLines(e.OldString)
					}
				}
			}
		}
	}
	if len(files) == 0 && branch == "" {
		return nil
	}
	return &runInWorkDiffStatsDTO{
		Files:   len(files),
		Added:   added,
		Removed: removed,
		Branch:  branch,
	}
}

func countTextLines(s string) int {
	if s == "" {
		return 0
	}
	return strings.Count(s, "\n") + 1
}

func computeRunInWorkContextPercent(rec model.Record, dto runDTO, lr *liveRun, frames []seqFrame) *int {
	modelName := cmp.Or(dto.UsageModelRef, dto.ModelRef)
	var tokens int64
	// Prefer the most recent assistant message's request input volume from the live ring.
	for i := len(frames) - 1; i >= 0; i-- {
		if frames[i].Stream != streamStdout || len(frames[i].Data) == 0 || frames[i].Data[0] != '{' {
			continue
		}
		var msg struct {
			Type    string `json:"type"`
			Message struct {
				Model string `json:"model"`
				Usage *struct {
					InputTokens              int64 `json:"input_tokens"`
					CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
					CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
				} `json:"usage"`
			} `json:"message"`
		}
		if json.Unmarshal(frames[i].Data, &msg) == nil && msg.Type == "assistant" && msg.Message.Usage != nil {
			u := msg.Message.Usage
			if sum := u.InputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens; sum > 0 {
				tokens = sum
				if msg.Message.Model != "" {
					modelName = msg.Message.Model
				}
				break
			}
		}
	}
	if tokens == 0 && lr != nil {
		lr.mu.Lock()
		cur := lr.inflight.current
		curModel := lr.inflight.model
		lr.mu.Unlock()
		if sum := cur.totalInputTokens(); sum > 0 {
			tokens = sum
			if curModel != "" {
				modelName = curModel
			}
		}
	}
	if tokens <= 0 || modelName == "" {
		return nil
	}
	probe := activityDTO{Model: modelName, ContextTokens: tokens}
	activityContextWindow(&probe, rec)
	if probe.ContextPercent == nil {
		return nil
	}
	pct := int(math.Round(*probe.ContextPercent))
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	return &pct
}

func splitNonEmptyLines(s string) []string {
	raw := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(raw))
	for _, ln := range raw {
		ln = strings.TrimSpace(ln)
		if ln != "" {
			out = append(out, ln)
		}
	}
	return out
}

func clipPreviewLine(s string, maxRunes int) string {
	s = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(s, "\r", " "), "\n", " "))
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	return string([]rune(s)[:maxRunes])
}

func clipPreviewBytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	for maxBytes > 0 && !utf8.RuneStart(s[maxBytes]) {
		maxBytes--
	}
	return s[:maxBytes]
}
