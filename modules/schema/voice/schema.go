// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package voice declares the tables of modules/voice. It is a Community package: a
// build that withholds modules/voice registers the same tables through its registry
// placeholder, so a binary swap between editions finds them.
package voice

import (
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Owned entity kinds and their physical tables (all within the 40-char cap).
const (
	SessionKind   model.Kind = "voice.session"
	SessionTable             = "voice_session"
	PolicyKind    model.Kind = "voice.policy"
	PolicyTable              = "voice_policy"
	DecisionKind  model.Kind = "voice.decision"
	DecisionTable            = "voice_decision"
)

// session columns — one voice/realtime session's METADATA. MUTABLE upsert. There is
// NO content column (audio/transcript text) and NO stored "state" column: state is
// derived at read time from last_event_at recency.
const (
	ColSessionRef    = "session_ref"
	ColAgentRef      = "agent_ref"
	ColModelRef      = "model_ref"
	ColProviderRef   = "provider_ref"
	ColPrincipalRef  = "principal_ref" // the real opener (from the governed open)
	ColPolicyRef     = "policy_ref"
	ColLanguageCode  = "language_code" // BCP-47
	ColUserTurns     = "user_turns"
	ColAgentTurns    = "agent_turns"
	ColDurationMS    = "duration_ms"
	ColLatencyCount  = "latency_count"
	ColLatencySumMS  = "latency_sum_ms"
	ColLatencyMaxMS  = "latency_max_ms"
	ColGoverned      = "governed" // was the open
	ColFirstEventAt  = "first_event_at"
	ColLastEventAt   = "last_event_at"
	ColClosedReason  = "closed_reason"
	ColTranscriptRef = "transcript_ref_hash" // hashHex of an EXTERNAL locator — NEVER transcript text
	ColTransport     = "transport"           // "sip" for OpenAI Realtime calls
	ColCallRef       = "call_ref"            // provider call id, never a SIP address
	ColFromRedacted  = "from_redacted"       // RedactSIPAddress(raw From)
	ColToRedacted    = "to_redacted"         // RedactSIPAddress(raw To)
)

// policy columns — the governance declaration: WHO may open WITH WHICH model/provider.
// Default (no matching row) = DENY.
const (
	ColPolAgentRef   = "agent_ref"            // "*" wildcard or a specific agent
	ColAllowedModel  = "allowed_model_ref"    // id or "*"
	ColAllowedProvi  = "allowed_provider_ref" // id or "*"
	ColMaxSessionMin = "max_session_minutes"  // optional governance bound
	ColMaxLatencyMS  = "max_latency_ms"       // optional SLA bound for the latency-degraded finding
	ColCallsJSON     = "calls_json"           // optional call-policy block, JSON; no SIP addresses/secrets
	ColPolicySetBy   = "set_by"               // audit-actor string (provenance)
)

// decision columns — the APPEND-ONLY open/close governance-evidence ledger
// (deploy_operation shape).
const (
	ColDecSessionRef = "session_ref"
	ColDecAgentRef   = "agent_ref"
	ColReqModelRef   = "requested_model_ref"
	ColReqProviRef   = "requested_provider_ref"
	ColDecPolicyRef  = "policy_ref"
	ColOp            = "op"             // "open_request" | "open" | "close" | "observed"
	ColPolicyVerdict = "policy_verdict" // "allowed" | "denied" | "no_policy"
	ColPlanHash      = "plan_hash"
	ColApprovalRef   = "approval_ref"
	ColGateStatus    = "gate_status"
	ColOpStatus      = "op_status" // requested | blocked | dispatched | declared_not_opened | failed | recorded
	ColDispatchRef   = "dispatch_ref"
	ColActor         = "actor" // REAL principal — never the system actor
	ColActorKind     = "actor_kind"
	ColDetailHash    = "detail_hash"
	ColResult        = "result"
	ColOccurredAt    = "occurred_at"
)

// CallRecordingPolicyDTO is the recording block of a call policy.
type CallRecordingPolicyDTO struct {
	Active      bool `json:"active"`
	DTMFMasking bool `json:"dtmf_masking"`
	PauseResume bool `json:"pause_resume"`
}

// CallPolicyDTO is the call-policy block a voice policy stores in its calls_json
// column; the principal declaration of that column samples it.
type CallPolicyDTO struct {
	Enabled               bool                   `json:"enabled"`
	ToPatterns            []string               `json:"to_patterns,omitempty"`
	FromPatterns          []string               `json:"from_patterns,omitempty"`
	Model                 string                 `json:"model,omitempty"`
	GuardrailInstructions string                 `json:"guardrail_instructions,omitempty"`
	Recording             CallRecordingPolicyDTO `json:"recording,omitempty"`
}

// Principal declarations of the columns above. A declaration shared by several
// columns cites lines that hold for every column using it.
var (
	// pdeclActorRef is the caller principal's audit actor string ("user:<id>" or
	// "token:<id>", core/auth/principal.go:219-227) or the engine's "system"
	// (calls.go:383); it records who acted and is only rendered (dto.go:59,
	// dto.go:111, dto.go:165).
	pdeclActorRef        = model.Ref(model.EncodeUserRef, model.ClassEvidence)
	pdeclNoneActorKind   = model.None("the caller principal's actor kind or the engine's system kind, a closed set: core/auth/principal.go:243-251, calls.go:190")
	pdeclNoneSessionRef  = model.None("the voice session's own key, a telemetry session id or a provider call id: sessions.go:163, policies.go:541, calls.go:374")
	pdeclNoneAgentRef    = model.None("an agent reference (or a policy's \"*\" wildcard), compared between policy and request and gated as an agent subject: policies.go:111, policies.go:322")
	pdeclNoneModelRef    = model.None("a model reference (or a policy's \"*\" wildcard), compared between policy and request only: policies.go:116-118, calls.go:381")
	pdeclNoneProviderRef = model.None("a provider reference (or a policy's \"*\" wildcard), compared between policy and request only: policies.go:117-118, calls.go:382")
	pdeclNonePolicyRef   = model.None("the id of the matched voice policy row: policies.go:290, calls.go:229")
	pdeclNoneSIPMasked   = model.None("an external caller's or callee's SIP address reduced to scheme, host and last four digits, only rendered: connectors/voice/openai_calls.go:316-318, calls.go:98-99, dto.go:76-77")
	pdeclNoneCallPattern = model.None("a phone-number pattern matched digit-wise against an inbound call's SIP To/From: calls.go:222-225, calls.go:244")
	// pdeclCallPolicy is the call-policy block the policy writer marshals from
	// callPolicyDTO (policies.go:221-236); no leaf names an account.
	pdeclCallPolicy = model.Nested(CallPolicyDTO{}, model.ClassEvidence,
		model.Leaf("to_patterns[]", pdeclNoneCallPattern),
		model.Leaf("from_patterns[]", pdeclNoneCallPattern),
		model.Leaf("model", model.None("a provider model name passed to the call accept: calls.go:231, calls.go:127")),
		model.Leaf("guardrail_instructions", model.None("prose instructions forwarded to the provider on accept: calls.go:232, calls.go:128")),
	)
)

// Register declares the module's three owned entities. Every UNIQUE index
// leads model.ColTenantID. The decision ledger is APPEND-ONLY (docs/SECURITY-HARDENING.md). No
// column can hold audio, transcript text, prompt/response content or a secret
// (docs/SECURITY-HARDENING.md) — the hard minimal-data line of a voice plane.
func Register(reg store.ExtensionRegistry) error {
	if err := reg.Register(model.EntityDescriptor{
		Kind:  SessionKind,
		Table: SessionTable,
		Fields: []model.FieldSpec{
			{Name: ColSessionRef, Kind: model.KindText, Principal: pdeclNoneSessionRef},
			{Name: ColAgentRef, Kind: model.KindText, Indexed: true, Principal: pdeclNoneAgentRef},
			{Name: ColModelRef, Kind: model.KindText, Nullable: true, Held: model.HeldFills, Principal: pdeclNoneModelRef},
			{Name: ColProviderRef, Kind: model.KindText, Nullable: true, Held: model.HeldFills, Principal: pdeclNoneProviderRef},
			{Name: ColPrincipalRef, Kind: model.KindText, Nullable: true, Held: model.HeldFills, Principal: pdeclActorRef},
			{Name: ColPolicyRef, Kind: model.KindText, Nullable: true, Held: model.HeldFills, Principal: pdeclNonePolicyRef},
			{Name: ColLanguageCode, Kind: model.KindText, Nullable: true, Held: model.HeldFills, Principal: model.None("a BCP-47 language tag reported by telemetry, only rendered: events.go:33, sessions.go:126, dto.go:61")},
			{Name: ColUserTurns, Kind: model.KindInt, Held: model.HeldGrows},
			{Name: ColAgentTurns, Kind: model.KindInt, Held: model.HeldGrows},
			{Name: ColDurationMS, Kind: model.KindInt, Held: model.HeldGrows},
			{Name: ColLatencyCount, Kind: model.KindInt, Held: model.HeldGrows},
			{Name: ColLatencySumMS, Kind: model.KindInt, Held: model.HeldGrows},
			{Name: ColLatencyMaxMS, Kind: model.KindInt, Held: model.HeldGrows},
			{Name: ColGoverned, Kind: model.KindBool, Held: model.HeldFills},
			{Name: ColFirstEventAt, Kind: model.KindTimestamp},
			{Name: ColLastEventAt, Kind: model.KindTimestamp, Indexed: true, Held: model.HeldGrows},
			{Name: ColClosedReason, Kind: model.KindText, Nullable: true, Held: model.HeldFills, Principal: model.None("a close-reason label reported by telemetry, only rendered: sessions.go:127, dto.go:72")},
			{Name: ColTranscriptRef, Kind: model.KindText, Nullable: true, Held: model.HeldFills, Principal: model.None("a SHA-256 digest of an external transcript locator: sessions.go:129, helpers.go:182")},
			{Name: ColTransport, Kind: model.KindText, Nullable: true, Indexed: true, Held: model.HeldFills, Principal: model.None("a transport label, only ever the constant \"sip\": calls.go:23, calls.go:386")},
			{Name: ColCallRef, Kind: model.KindText, Nullable: true, Indexed: true, Held: model.HeldFills, Principal: model.None("a provider call id, only rendered: calls.go:387, dto.go:75")},
			{Name: ColFromRedacted, Kind: model.KindText, Nullable: true, Held: model.HeldFills, Principal: pdeclNoneSIPMasked},
			{Name: ColToRedacted, Kind: model.KindText, Nullable: true, Held: model.HeldFills, Principal: pdeclNoneSIPMasked},
		},
		Indexes: []model.IndexSpec{{
			Name:    "voice_session_uniq",
			Columns: []string{model.ColTenantID, ColSessionRef},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:  PolicyKind,
		Table: PolicyTable,
		Fields: []model.FieldSpec{
			{Name: ColPolAgentRef, Kind: model.KindText, Indexed: true, Principal: pdeclNoneAgentRef},
			{Name: ColAllowedModel, Kind: model.KindText, Principal: pdeclNoneModelRef},
			{Name: ColAllowedProvi, Kind: model.KindText, Principal: pdeclNoneProviderRef},
			{Name: ColMaxSessionMin, Kind: model.KindInt, Nullable: true},
			{Name: ColMaxLatencyMS, Kind: model.KindInt, Nullable: true},
			{Name: ColCallsJSON, Kind: model.KindText, Nullable: true, Principal: pdeclCallPolicy},
			{Name: ColPolicySetBy, Kind: model.KindText, Principal: pdeclActorRef},
		},
		Indexes: []model.IndexSpec{{
			Name:    "voice_policy_uniq",
			Columns: []string{model.ColTenantID, ColPolAgentRef, ColAllowedModel, ColAllowedProvi},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	return reg.Register(model.EntityDescriptor{
		Kind:       DecisionKind,
		Table:      DecisionTable,
		AppendOnly: true, // immutable open/close governance evidence (docs/SECURITY-HARDENING.md)
		Fields: []model.FieldSpec{
			{Name: ColDecSessionRef, Kind: model.KindText, Indexed: true, Principal: pdeclNoneSessionRef},
			{Name: ColDecAgentRef, Kind: model.KindText, Indexed: true, Principal: pdeclNoneAgentRef},
			{Name: ColReqModelRef, Kind: model.KindText, Principal: pdeclNoneModelRef},
			{Name: ColReqProviRef, Kind: model.KindText, Principal: pdeclNoneProviderRef},
			{Name: ColDecPolicyRef, Kind: model.KindText, Nullable: true, Principal: pdeclNonePolicyRef},
			{Name: ColOp, Kind: model.KindText, Indexed: true, Principal: model.None("a ledger operation, a closed set: policies.go:23-29")},
			{Name: ColPolicyVerdict, Kind: model.KindText, Principal: model.None("a policy verdict, a closed set: policies.go:43-46")},
			{Name: ColPlanHash, Kind: model.KindText, Nullable: true, Indexed: true, Principal: model.None("a SHA-256 plan digest: policies.go:310, helpers.go:182")},
			{Name: ColApprovalRef, Kind: model.KindText, Nullable: true, Principal: model.None("an approval id issued by the approval gate and echoed back to it: policies.go:334, policies.go:354")},
			{Name: ColGateStatus, Kind: model.KindText, Principal: model.None("an approval-gate status, a closed set: ports.go:26-34")},
			{Name: ColOpStatus, Kind: model.KindText, Indexed: true, Principal: model.None("an operation status, a closed set: policies.go:32-45")},
			{Name: ColDispatchRef, Kind: model.KindText, Nullable: true, Principal: model.None("the dispatcher's handle for the opened session or the provider call id: policies.go:394, calls.go:353")},
			{Name: ColActor, Kind: model.KindText, Principal: pdeclActorRef},
			{Name: ColActorKind, Kind: model.KindText, Principal: pdeclNoneActorKind},
			{Name: ColDetailHash, Kind: model.KindText, Nullable: true, Principal: model.None("a SHA-256 digest of the outcome detail: policies.go:578, helpers.go:182")},
			{Name: ColResult, Kind: model.KindText, Nullable: true, Principal: model.None("a short outcome summary written by the open and call paths, or the label telemetry reported over a held one, only rendered: policies.go:581, dto.go:167")},
			{Name: ColOccurredAt, Kind: model.KindTimestamp, Indexed: true},
		},
	})
}
