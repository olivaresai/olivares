// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudeapi

import (
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestVerifyWebhookSignatureAndParseEventP50(t *testing.T) {
	body := []byte(`{"type":"session.completed","session_id":"sess_1","workspace_id":"ws_1","created_at":"2026-07-01T12:00:00Z"}`)
	secret := "whsec_" + "test_p50_key"
	rawHex := signWebhook(secret, body)

	if !VerifyWebhookSignature(secret, body, rawHex) {
		t.Fatal("VerifyWebhookSignature(raw hex) = false, want true")
	}
	if !VerifyWebhookSignature(secret, body, "  sha256="+rawHex+" \n") {
		t.Fatal("VerifyWebhookSignature(trimmed sha256= prefix) = false, want true")
	}
	if VerifyWebhookSignature("", body, rawHex) {
		t.Fatal("empty secret must fail closed")
	}
	if VerifyWebhookSignature(secret, body, "") {
		t.Fatal("empty signature must fail closed")
	}
	if VerifyWebhookSignature(secret, body, "sha256=not-hex!!") {
		t.Fatal("malformed hex signature must fail closed")
	}
	if VerifyWebhookSignature("whsec_wrong", body, rawHex) {
		t.Fatal("wrong secret must fail closed")
	}

	ev, ok := ParseWebhookEvent(body)
	if !ok {
		t.Fatal("ParseWebhookEvent(session.completed) = false, want true")
	}
	if ev.Type != "session.completed" || ev.SessionID != "sess_1" || ev.WorkspaceRef != "ws_1" {
		t.Fatalf("unexpected parsed event: %+v", ev)
	}

	vaultBody := []byte(`{"type":"vault.credential.archived","vault_id":"vault_9","workspace_id":"ws_2"}`)
	vev, ok := ParseWebhookEvent(vaultBody)
	if !ok || vev.VaultID != "vault_9" {
		t.Fatalf("ParseWebhookEvent(vault.*) = (%+v, %v), want ok with vault_9", vev, ok)
	}

	if _, ok := ParseWebhookEvent([]byte(`{not-json`)); ok {
		t.Fatal("malformed JSON must return ok=false")
	}
	if _, ok := ParseWebhookEvent([]byte(`{"type":"billing.invoice.paid"}`)); ok {
		t.Fatal("unrecognized webhook family must return ok=false")
	}
}

func TestWebhookObservationsAndHITLPendingFindingP50(t *testing.T) {
	fallbackAt := time.Date(2026, 7, 2, 10, 0, 0, 0, time.UTC)

	vaultEv := WebhookEvent{
		Type:         "vault.credential.added",
		VaultID:      "vault_abc",
		WorkspaceRef: "ws_1",
		CreatedAt:    "2026-07-01T08:30:00Z",
	}
	obs := WebhookObservations(vaultEv, fallbackAt)
	if len(obs) != 1 {
		t.Fatalf("len(WebhookObservations(vault)) = %d, want 1", len(obs))
	}
	vf, ok := obs[0].(model.FindingReport)
	if !ok {
		t.Fatalf("expected FindingReport, got %T", obs[0])
	}
	if vf.Kind != "governance" || vf.Severity != model.SeverityInfo || vf.SubjectRef != "vault_abc" {
		t.Fatalf("unexpected vault finding: %+v", vf)
	}
	if vf.OccurredAt.Equal(fallbackAt) {
		t.Fatalf("expected CreatedAt timestamp to override fallback, got %v", vf.OccurredAt)
	}

	sessEv := WebhookEvent{
		Type:      "session.started",
		SessionID: "sess_xyz",
		CreatedAt: "invalid-timestamp",
	}
	sobs := WebhookObservations(sessEv, fallbackAt)
	if len(sobs) != 1 {
		t.Fatalf("len(WebhookObservations(session)) = %d, want 1", len(sobs))
	}
	sf := sobs[0].(model.FindingReport)
	if sf.Kind != "forensic" || sf.SubjectRef != "sess_xyz" || !sf.OccurredAt.Equal(fallbackAt) {
		t.Fatalf("unexpected session finding: %+v", sf)
	}

	if got := WebhookObservations(WebhookEvent{Type: "other.event"}, fallbackAt); got != nil {
		t.Fatalf("unrecognized event type = %v, want nil", got)
	}

	nonHITL := MessageResponse{ID: "msg_1", Model: "claude-sonnet-4-6", StopReason: "end_turn"}
	if _, ok := nonHITL.HITLPendingFinding("sess_1", fallbackAt); ok {
		t.Fatal("non-requires_action stop reason must return ok=false")
	}
	hitl := MessageResponse{ID: "msg_2", Model: "claude-sonnet-4-6", StopReason: StopRequiresAction}
	hf, ok := hitl.HITLPendingFinding("sess_2", fallbackAt)
	if !ok {
		t.Fatal("StopRequiresAction must return ok=true")
	}
	if hf.Kind != "governance" || hf.Severity != model.SeverityInfo || hf.SubjectRef != "sess_2" || !hf.OccurredAt.Equal(fallbackAt) {
		t.Fatalf("unexpected HITL finding: %+v", hf)
	}
	hfFallback, ok := hitl.HITLPendingFinding("", fallbackAt)
	if !ok || hfFallback.SubjectRef != "msg_2" {
		t.Fatalf("empty sessionRef should fall back to response ID msg_2, got %+v (%v)", hfFallback, ok)
	}
}

func TestKnownBetaHeadersReturnsDefensiveCopyP50(t *testing.T) {
	first := KnownBetaHeaders()
	if len(first) == 0 {
		t.Fatal("KnownBetaHeaders() returned empty slice")
	}
	orig0 := first[0]
	first[0] = "mutated-header-p50"

	second := KnownBetaHeaders()
	if second[0] != orig0 {
		t.Fatalf("mutating returned slice affected package state: got %q, want %q", second[0], orig0)
	}
}

func TestValidateForwardableGuardsP50(t *testing.T) {
	base := MessageRequest{
		Model:       "claude-sonnet-4-6",
		ServiceTier: ServiceTierAuto,
		Messages:    []Message{{Role: "user", Content: []ContentBlock{{Type: "text", Text: "hello"}}}},
	}
	if err := ValidateForwardable(base); err != nil {
		t.Fatalf("valid request rejected: %v", err)
	}

	cases := []struct {
		name string
		mut  func(*MessageRequest)
	}{
		{
			name: "invalid service tier",
			mut:  func(r *MessageRequest) { r.ServiceTier = "priority" },
		},
		{
			name: "invalid task budget type",
			mut: func(r *MessageRequest) {
				r.OutputConfig = &OutputConfig{TaskBudget: &TaskBudget{Type: "dollars", Total: MinTaskBudgetTokens}}
			},
		},
		{
			name: "sub-floor task budget",
			mut: func(r *MessageRequest) {
				r.OutputConfig = &OutputConfig{TaskBudget: TokenTaskBudget(MinTaskBudgetTokens - 1)}
			},
		},
		{
			name: "fallbacks with credit token",
			mut: func(r *MessageRequest) {
				r.Fallbacks = []Fallback{{Model: "claude-opus-4-6"}}
				r.FallbackCreditToken = "cred_tok_1"
			},
		},
		{
			name: "tool_choice tool missing name",
			mut: func(r *MessageRequest) {
				r.ToolChoice = &ToolChoice{Type: ToolChoiceTypeTool}
			},
		},
		{
			name: "advisor tool missing model",
			mut: func(r *MessageRequest) {
				r.Tools = []any{map[string]any{"type": advisorToolType, "name": "advisor"}}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := base
			tc.mut(&req)
			if err := ValidateForwardable(req); err == nil {
				t.Fatalf("ValidateForwardable(%s) = nil, want error", tc.name)
			}
		})
	}
}
