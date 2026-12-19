// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package mcpgateway

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"testing"

	mcpc "github.com/olivaresai/olivares/connectors/mcp"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/sdk"
)

func TestMCPToolCallActionCoverage(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		idKind string
		want   string
	}{
		{name: "keyed", idKind: "keyed", want: "mcp.tool.call.keyed"},
		{name: "request_instance", idKind: "request_instance", want: "mcp.tool.call.request_instance"},
		{name: "empty", idKind: "", want: "mcp.tool.call"},
		{name: "unknown", idKind: "other", want: "mcp.tool.call"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := mcpToolCallAction(tc.idKind); got != tc.want {
				t.Fatalf("mcpToolCallAction(%q) = %q, want %q", tc.idKind, got, tc.want)
			}
		})
	}
}

func TestMCPEffectActionCoverage(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		decision mcpc.ToolDecision
		want     string
	}{
		{
			name:     "explicit_effect_action",
			decision: mcpc.ToolDecision{EffectAction: "mcp.task.cancel.keyed", OperationIDKind: "request_instance"},
			want:     "mcp.task.cancel.keyed",
		},
		{
			name:     "trimmed_effect_action",
			decision: mcpc.ToolDecision{EffectAction: "  mcp.task.track  ", OperationIDKind: "keyed"},
			want:     "mcp.task.track",
		},
		{
			name:     "whitespace_only_falls_back_to_tool_call",
			decision: mcpc.ToolDecision{EffectAction: "   ", OperationIDKind: "keyed"},
			want:     "mcp.tool.call.keyed",
		},
		{
			name:     "empty_falls_back_to_default",
			decision: mcpc.ToolDecision{},
			want:     "mcp.tool.call",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := mcpEffectAction(tc.decision); got != tc.want {
				t.Fatalf("mcpEffectAction(%+v) = %q, want %q", tc.decision, got, tc.want)
			}
		})
	}
}

func TestRefusedMCPGateRecordCoverage(t *testing.T) {
	t.Parallel()

	binding := sdk.EvidenceBinding{
		OperationID:  sdk.OperationID("op-123"),
		EffectDigest: sdk.EffectDigest("digest-456"),
	}
	got := refusedMCPGateRecord(binding, sdk.EvidenceFaultTenantUnresolved, sdk.FailureEvidenceFault)
	if got.State != mcpc.GateRecordRefused {
		t.Fatalf("State = %q, want %q", got.State, mcpc.GateRecordRefused)
	}
	if got.FailureClass != sdk.FailureEvidenceFault {
		t.Fatalf("FailureClass = %q, want %q", got.FailureClass, sdk.FailureEvidenceFault)
	}
	if got.Binding != binding {
		t.Fatalf("Binding = %+v, want %+v", got.Binding, binding)
	}
	if got.Receipt.OperationID != binding.OperationID || got.Receipt.EffectDigest != binding.EffectDigest {
		t.Fatalf("Receipt binding = (%q, %q), want (%q, %q)", got.Receipt.OperationID, got.Receipt.EffectDigest, binding.OperationID, binding.EffectDigest)
	}
	if got.Receipt.Fault != sdk.EvidenceFaultTenantUnresolved {
		t.Fatalf("Receipt.Fault = %q, want %q", got.Receipt.Fault, sdk.EvidenceFaultTenantUnresolved)
	}
}

func TestGateAuditorEnforcedTenantCoverage(t *testing.T) {
	t.Parallel()

	configured := model.NewTenantID()
	other := model.NewTenantID()

	cases := []struct {
		name           string
		auditorTenant  model.TenantID
		decisionTenant string
		wantTenant     model.TenantID
		wantOK         bool
	}{
		{
			name:           "zero_configured_tenant",
			auditorTenant:  "",
			decisionTenant: configured.String(),
			wantTenant:     "",
			wantOK:         false,
		},
		{
			name:           "empty_decision_tenant_uses_configured",
			auditorTenant:  configured,
			decisionTenant: "",
			wantTenant:     configured,
			wantOK:         true,
		},
		{
			name:           "matching_decision_tenant",
			auditorTenant:  configured,
			decisionTenant: configured.String(),
			wantTenant:     configured,
			wantOK:         true,
		},
		{
			name:           "mismatched_decision_tenant",
			auditorTenant:  configured,
			decisionTenant: other.String(),
			wantTenant:     "",
			wantOK:         false,
		},
		{
			name:           "malformed_decision_tenant",
			auditorTenant:  configured,
			decisionTenant: "not-a-valid-tenant",
			wantTenant:     "",
			wantOK:         false,
		},
		{
			name:           "system_tenant_rejected",
			auditorTenant:  configured,
			decisionTenant: model.SystemTenantID.String(),
			wantTenant:     "",
			wantOK:         false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			aud := GateAuditor{Tenant: tc.auditorTenant}
			gotTenant, gotOK := aud.enforcedTenant(tc.decisionTenant)
			if gotOK != tc.wantOK || gotTenant != tc.wantTenant {
				t.Fatalf("enforcedTenant(%q) = (%q, %v), want (%q, %v)", tc.decisionTenant, gotTenant, gotOK, tc.wantTenant, tc.wantOK)
			}
		})
	}
}

func TestGateAuditorRefusalPathsCoverage(t *testing.T) {
	t.Parallel()

	discardLog := slog.New(slog.NewTextHandler(io.Discard, nil))
	tenant := model.NewTenantID()
	otherTenant := model.NewTenantID()
	validBinding := sdk.EvidenceBinding{
		OperationID:  sdk.OperationID("op-valid"),
		EffectDigest: sdk.EffectDigest("sha256:abcd"),
	}

	t.Run("record_denied_decision_refuses_with_ledger_unwired", func(t *testing.T) {
		t.Parallel()
		aud := GateAuditor{Log: discardLog, Tenant: tenant}
		rec := aud.Record(context.Background(), mcpc.ToolDecision{
			Allowed: false,
			Tool:    "fs.read",
			Subject: "agent-1",
		}, validBinding)
		if rec.State != mcpc.GateRecordRefused || rec.Receipt.Fault != sdk.EvidenceFaultLedgerUnwired {
			t.Fatalf("Record(denied) = (state=%q, fault=%q), want (%q, %q)", rec.State, rec.Receipt.Fault, mcpc.GateRecordRefused, sdk.EvidenceFaultLedgerUnwired)
		}
	})

	t.Run("record_allowed_invalid_binding_refuses_with_ledger_unwired", func(t *testing.T) {
		t.Parallel()
		aud := GateAuditor{Log: discardLog, Tenant: tenant}
		rec := aud.Record(context.Background(), mcpc.ToolDecision{
			Allowed: true,
			Tool:    "fs.read",
			Subject: "agent-1",
		}, sdk.EvidenceBinding{})
		if rec.State != mcpc.GateRecordRefused || rec.Receipt.Fault != sdk.EvidenceFaultLedgerUnwired {
			t.Fatalf("Record(invalid binding) = (state=%q, fault=%q), want (%q, %q)", rec.State, rec.Receipt.Fault, mcpc.GateRecordRefused, sdk.EvidenceFaultLedgerUnwired)
		}
	})

	t.Run("record_allowed_tenant_mismatch_refuses_tenant_unresolved", func(t *testing.T) {
		t.Parallel()
		aud := GateAuditor{Log: discardLog, Tenant: tenant}
		rec := aud.Record(context.Background(), mcpc.ToolDecision{
			Allowed: true,
			Tenant:  otherTenant.String(),
			Tool:    "fs.read",
			Subject: "agent-1",
		}, validBinding)
		if rec.State != mcpc.GateRecordRefused || rec.Receipt.Fault != sdk.EvidenceFaultTenantUnresolved {
			t.Fatalf("Record(tenant mismatch) = (state=%q, fault=%q), want (%q, %q)", rec.State, rec.Receipt.Fault, mcpc.GateRecordRefused, sdk.EvidenceFaultTenantUnresolved)
		}
	})

	t.Run("before_effect_nil_store_refuses", func(t *testing.T) {
		t.Parallel()
		aud := GateAuditor{Log: discardLog, Tenant: tenant}
		receipt := aud.BeforeEffect(context.Background(), mcpc.GateRecord{
			Binding:    validBinding,
			FenceToken: "1",
		})
		if receipt.Fault != sdk.EvidenceFaultLedgerUnwired {
			t.Fatalf("BeforeEffect(nil store) fault = %q, want %q", receipt.Fault, sdk.EvidenceFaultLedgerUnwired)
		}
	})

	t.Run("settle_nil_store_or_zero_tenant_refuses", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name string
			aud  GateAuditor
		}{
			{name: "nil_store", aud: GateAuditor{Log: discardLog, Tenant: tenant}},
			{name: "zero_tenant", aud: GateAuditor{Log: discardLog}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				got := tc.aud.Settle(context.Background(), mcpc.GateOutcome{})
				if got.FailureClass != sdk.FailureEvidenceFault {
					t.Fatalf("Settle FailureClass = %q, want %q", got.FailureClass, sdk.FailureEvidenceFault)
				}
			})
		}
	})
}

func TestDecisionHashCoverage(t *testing.T) {
	t.Parallel()

	base := DecisionHash("t1", "sub1", "tool1", "scope1", "allow", "ref1", "task1", "tag1", "bind1")
	if len(base) != 32 {
		t.Fatalf("DecisionHash length = %d, want 32", len(base))
	}
	again := DecisionHash("t1", "sub1", "tool1", "scope1", "allow", "ref1", "task1", "tag1", "bind1")
	if !bytes.Equal(base, again) {
		t.Fatalf("DecisionHash is not deterministic")
	}

	variants := []struct {
		name string
		got  []byte
	}{
		{name: "tenant", got: DecisionHash("t2", "sub1", "tool1", "scope1", "allow", "ref1", "task1", "tag1", "bind1")},
		{name: "subject", got: DecisionHash("t1", "sub2", "tool1", "scope1", "allow", "ref1", "task1", "tag1", "bind1")},
		{name: "tool", got: DecisionHash("t1", "sub1", "tool2", "scope1", "allow", "ref1", "task1", "tag1", "bind1")},
		{name: "scope", got: DecisionHash("t1", "sub1", "tool1", "scope2", "allow", "ref1", "task1", "tag1", "bind1")},
		{name: "decision", got: DecisionHash("t1", "sub1", "tool1", "scope1", "deny", "ref1", "task1", "tag1", "bind1")},
		{name: "approval_ref", got: DecisionHash("t1", "sub1", "tool1", "scope1", "allow", "ref2", "task1", "tag1", "bind1")},
		{name: "task_id", got: DecisionHash("t1", "sub1", "tool1", "scope1", "allow", "ref1", "task2", "tag1", "bind1")},
		{name: "mcp_tag", got: DecisionHash("t1", "sub1", "tool1", "scope1", "allow", "ref1", "task1", "tag2", "bind1")},
		{name: "token_binding", got: DecisionHash("t1", "sub1", "tool1", "scope1", "allow", "ref1", "task1", "tag1", "bind2")},
	}

	for _, v := range variants {
		t.Run(v.name, func(t *testing.T) {
			t.Parallel()
			if bytes.Equal(base, v.got) {
				t.Fatalf("DecisionHash did not change when %s changed", v.name)
			}
		})
	}
}
