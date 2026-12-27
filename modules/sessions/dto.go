// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
)

// listResponse is the paginated envelope every list endpoint returns: the ONE
// engine-wide shape (items + opaque cursor + has_more), aliased rather than
// re-declared so an empty page can never serialize as `{"items":null}` here
// while it serializes as `{"items":[]}` next door (core/api/listresponse.go).
type listResponse[T any] = api.ListResponse[T]

// liveDTO is the live operation of one session: what it is doing now, its
// objective, its live tokens/cost and an activity summary. cc_state (the Claude
// Code state) and duration are derived at read time; goal/summary are modeled
// but only populated when a richer channel provides them (is minimal-data
// and does not carry them — never fabricated).
type liveDTO struct {
	SessionRef      string `json:"session_ref"`
	AgentRef        string `json:"agent_ref,omitempty"`
	CCState         string `json:"cc_state"`
	CurrentAction   string `json:"current_action,omitempty"`
	CurrentResource string `json:"current_resource,omitempty"`
	CurrentMode     string `json:"current_mode,omitempty"`
	ModelRef        string `json:"model_ref,omitempty"`
	InputTokens     int64  `json:"input_tokens"`
	OutputTokens    int64  `json:"output_tokens"`
	CostMicroUSD    int64  `json:"cost_micro_usd"`
	EventCount      int64  `json:"event_count"`
	ToolCallCount   int64  `json:"tool_call_count"`
	FirstEventAt    string `json:"first_event_at"`
	LastEventAt     string `json:"last_event_at"`
	DurationSeconds int64  `json:"duration_seconds"`
	Goal            string `json:"goal,omitempty"`
	Summary         string `json:"summary,omitempty"`
	// LastMessage is the session's last assistant message, trimmed to what two lines of a
	// tile show (live_last_message.go). It is read from the session's transcript when the
	// list or the read by live_ref is answered, never stored, and only for a caller who may
	// read that conversation (sessions:output:read over the run): the live read alone is not
	// that permission. Omitted when the session has no run, no answer yet, or the caller
	// may not read it (then LastMessageWithheld says so).
	LastMessage string `json:"last_message,omitempty"`
	// LastMessageWithheld is true when the row has a run and the caller may not read its
	// conversation (the conversation door refused), so a tile shows no words rather than
	// taking the row for a session that has not answered yet. The transcript is not read for
	// such a caller, so it says nothing of the conversation, not even whether there is one.
	// Omitted otherwise.
	LastMessageWithheld bool `json:"last_message_withheld,omitempty"`
	// Unclaimed reports activity seen from a session holding no live claim
	// (SG-02). It is sticky and it is NOT folded into cc_state: silent_evasion
	// means the connector caught a discrepancy, and an unclaimed session is a
	// different fact. Collapsing them would make an operator unable to tell which
	// of the two they are looking at.
	Unclaimed   bool   `json:"unclaimed,omitempty"`
	UnclaimedAt string `json:"unclaimed_at,omitempty"`
	// Engine names the agent engine driving this session ("claude", "codex"), and
	// Posture how firmly it is governed ("enforced" | "observed"). Both are omitted
	// when unknown rather than defaulted: a console that renders a blank badge is
	// telling the truth, and one that renders "enforced" by default is not.
	Engine  string `json:"engine,omitempty"`
	Posture string `json:"posture,omitempty"`

	// B2 — the row's identity beyond its external id. LiveRef is the opaque,
	// unambiguous reference of THIS row (the one new readers navigate by).
	// Attribution says which channel the row was folded from: legacy (no stamped
	// registration), observed (a source dedicated to a profile), source (a known
	// registration with no verifiable profile) or managed (the plane's own bridge
	// for a run it launched). CanonicalSID and RunRef are present ONLY on a managed
	// row, because only the bridge can prove them; an observed row that copies a
	// run's external id carries neither. References and labels only — no path.
	LiveRef            string `json:"live_ref"`
	Attribution        string `json:"attribution"`
	ProviderProfileRef string `json:"provider_profile_ref,omitempty"`
	Provider           string `json:"provider,omitempty"`
	EnvironmentRef     string `json:"environment_ref,omitempty"`
	SourceBindingRef   string `json:"source_binding_ref,omitempty"`
	CanonicalSID       string `json:"canonical_sid,omitempty"`
	RunRef             string `json:"run_ref,omitempty"`
	// Project is the folder name the session works in, as its hooks reported it. A name
	// only: the path is not kept. Omitted until a producer reports one.
	Project string `json:"project,omitempty"`
	// Pinned and PinnedAt are the CALLER's own pin on this row (run_pin.go), as on a run:
	// another person's pin never shows. A row that belongs to a run reads that run's pin.
	Pinned   *bool  `json:"pinned,omitempty"`
	PinnedAt string `json:"pinned_at,omitempty"`
}

// toLiveDTO projects a live record to its DTO, deriving the Claude Code state and
// duration from the record at read time.
func (m *Module) toLiveDTO(rec model.Record) liveDTO {
	return liveDTO{
		SessionRef:         rec.String(colSessionRef),
		AgentRef:           rec.String(colAgentRef),
		CCState:            m.deriveCC(rec),
		Engine:             rec.String(colEngine),
		Posture:            rec.String(colPosture),
		CurrentAction:      rec.String(colCurrentTool),
		CurrentResource:    rec.String(colCurrentRes),
		CurrentMode:        rec.String(colCurrentMode),
		ModelRef:           rec.String(colModelRef),
		InputTokens:        rec.Int(colInputTokens),
		OutputTokens:       rec.Int(colOutputTokens),
		CostMicroUSD:       rec.Int(colCostMicroUSD),
		EventCount:         rec.Int(colEventCount),
		ToolCallCount:      rec.Int(colToolCalls),
		FirstEventAt:       rec.String(colFirstEventAt),
		LastEventAt:        rec.String(colLastEventAt),
		DurationSeconds:    durationSeconds(rec.String(colFirstEventAt), rec.String(colLastEventAt)),
		Goal:               rec.String(colGoal),
		Summary:            rec.String(colSummary),
		Unclaimed:          rec.String(colUnclaimedAt) != "",
		UnclaimedAt:        rec.String(colUnclaimedAt),
		LiveRef:            rec.String(model.ColID),
		Attribution:        attributionOf(rec.String(colObservationScope)),
		ProviderProfileRef: rec.String(colLiveProfileID),
		Provider:           rec.String(colLiveProvider),
		EnvironmentRef:     rec.String(colLiveEnvRef),
		SourceBindingRef:   rec.String(colLiveBindingRef),
		CanonicalSID:       rec.String(colLiveCanonicalSID),
		RunRef:             rec.String(colLiveRunRef),
		Project:            rec.String(colProject),
	}
}

// liveSnapshot is a live DTO tagged with its tenant, so the broker delivers it
// only to subscribers authorized for that tenant, and with its row's run lineage,
// so a reader placed in a department hears only its department's runs.
type liveSnapshot struct {
	tenant model.TenantID
	// workspace is the row's run lineage (authz_workspace_id); zero for a row that
	// names no run or whose run has none.
	workspace model.ID
	dto       liveDTO
}

// snapshot builds a tenant-tagged snapshot for the stream broker.
func (m *Module) snapshot(rec model.Record, tenant model.TenantID) liveSnapshot {
	return liveSnapshot{tenant: tenant, workspace: model.ID(rec.String(colRunAuthzWorkspaceID)), dto: m.toLiveDTO(rec)}
}

// timelineDTO is one replayable event in a session's history.
type timelineDTO struct {
	At               string `json:"at"`
	Kind             string `json:"kind"`
	ToolRef          string `json:"tool_ref,omitempty"`
	ResourceRef      string `json:"resource_ref,omitempty"`
	Mode             string `json:"mode,omitempty"`
	Source           string `json:"source,omitempty"`
	Title            string `json:"title,omitempty"`
	Project          string `json:"project,omitempty"`
	PreviousProject  string `json:"previous_project,omitempty"`
	Posture          string `json:"posture,omitempty"`
	PreviousPosture  string `json:"previous_posture,omitempty"`
	ModelRef         string `json:"model_ref,omitempty"`
	PreviousModelRef string `json:"previous_model_ref,omitempty"`
}

func toTimelineDTO(rec model.Record) timelineDTO {
	return timelineDTO{
		At:               rec.String(colTLAt),
		Kind:             rec.String(colTLKind),
		ToolRef:          rec.String(colTLToolRef),
		ResourceRef:      rec.String(colTLResource),
		Mode:             rec.String(colTLMode),
		Source:           rec.String(colTLSource),
		Title:            rec.String(colTLTitle),
		Project:          rec.String(colTLProject),
		PreviousProject:  rec.String(colTLPrevProject),
		Posture:          rec.String(colTLPosture),
		PreviousPosture:  rec.String(colTLPrevPosture),
		ModelRef:         rec.String(colTLModelRef),
		PreviousModelRef: rec.String(colTLPrevModelRef),
	}
}

// durationSeconds returns last-first in whole seconds (0 if unparseable).
func durationSeconds(first, last string) int64 {
	ft, err := model.ParseTimestamp(first)
	if err != nil {
		return 0
	}
	lt, err := model.ParseTimestamp(last)
	if err != nil {
		return 0
	}
	d := int64(lt.Time().Sub(ft.Time()).Seconds())
	if d < 0 {
		return 0
	}
	return d
}

// errorBody is the small error envelope module endpoints return.
var errorBody = api.ModuleErrorBody

// deletedDTO is the answer of a removal that reports it: the session, the folder or the
// file is gone.
type deletedDTO struct {
	Deleted bool `json:"deleted"`
	// HomeLeft is the home of its own the session's tool kept its files in, when the deletion
	// left it on disk, with why; absent otherwise.
	HomeLeft *SessionHomeLeft `json:"home_left,omitempty"`
}
