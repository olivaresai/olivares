// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package approvalcore

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"testing"
	"time"

	claudeapi "github.com/olivaresai/olivares/connectors/claude-api"
	claudecompliance "github.com/olivaresai/olivares/connectors/claude-compliance"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/governance"
)

func p41DiscardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func p41ParseTenant(_, raw string) (model.TenantID, bool, error) {
	if raw == "" {
		return "", false, nil
	}
	tid, err := model.ParseTenantID(raw)
	return tid, err == nil, err
}

func p41MustTenant(t *testing.T, raw string) model.TenantID {
	t.Helper()
	tid, err := model.ParseTenantID(raw)
	if err != nil {
		t.Fatalf("parse tenant %q: %v", raw, err)
	}
	return tid
}

func TestEraseStatusMappingP41(t *testing.T) {
	cases := []struct {
		neutral string
		want    claudecompliance.EraseStatus
	}{
		{Approved, claudecompliance.EraseApproved},
		{Pending, claudecompliance.ErasePending},
		{BreakGlass, claudecompliance.ErasePending},
		{Rejected, claudecompliance.EraseRejected},
		{Canceled, claudecompliance.EraseRejected},
		{Expired, claudecompliance.EraseExpired},
		{NoGate, claudecompliance.EraseNoGate},
		{"", claudecompliance.EraseNoGate},
		{"unexpected", claudecompliance.EraseNoGate},
	}
	for _, tc := range cases {
		if got := eraseStatusOf(tc.neutral); got != tc.want {
			t.Errorf("eraseStatusOf(%q) = %q, want %q", tc.neutral, got, tc.want)
		}
	}
}

func TestLifecycleGateNilAndStatusMappingP41(t *testing.T) {
	var nilBridge *Bridge
	if got := nilBridge.LifecycleGate(); got != nil {
		t.Fatalf("(*Bridge)(nil).LifecycleGate() = %#v, want nil", got)
	}

	b := NewWithCreds(map[model.TenantID]ServiceCred{}, time.Now, p41DiscardLogger())
	gate := b.LifecycleGate()
	if gate == nil {
		t.Fatal("non-nil Bridge.LifecycleGate() returned nil")
	}

	cases := []struct {
		neutral string
		want    string
	}{
		{Approved, governance.GateStatusApproved},
		{BreakGlass, governance.GateStatusBreakGlass},
		{Pending, governance.GateStatusPending},
		{Rejected, governance.GateStatusRejected},
		{Canceled, governance.GateStatusRejected},
		{Expired, governance.GateStatusExpired},
		{NoGate, governance.GateStatusNoGate},
		{"unknown", governance.GateStatusNoGate},
	}
	for _, tc := range cases {
		if got := lifecycleGateStatus(tc.neutral); got != tc.want {
			t.Errorf("lifecycleGateStatus(%q) = %q, want %q", tc.neutral, got, tc.want)
		}
	}

	tid := p41MustTenant(t, "11111111-1111-1111-1111-111111111111")
	dec, err := gate.Authorize(context.Background(), tid, governance.LifecycleGateRequest{
		Action:          "nhi.credential.finalize",
		SubjectKind:     "credential",
		SubjectRef:      "cred-1",
		PlanHash:        "plan-lifecycle-1",
		AllowBreakGlass: false,
	})
	if err != nil {
		t.Fatalf("unconfigured LifecycleGate.Authorize returned error: %v", err)
	}
	if dec.Status != governance.GateStatusNoGate || dec.ApprovalRef != NoGateRefPrefix+"plan-lifecycle-1" || dec.PlanHash != "plan-lifecycle-1" {
		t.Fatalf("unexpected unconfigured decision: %+v", dec)
	}
}

func TestAdminGateMismatchedTenantAndNoGateShapeP41(t *testing.T) {
	pinned := p41MustTenant(t, "11111111-1111-1111-1111-111111111111")
	other := p41MustTenant(t, "22222222-2222-2222-2222-222222222222")
	b := NewWithCreds(map[model.TenantID]ServiceCred{
		pinned: {Tenant: pinned, TenantStr: pinned.String(), Token: "svc-token", ExpiresIn: 3600},
	}, time.Now, p41DiscardLogger())
	b.parseTenant = p41ParseTenant

	gate := b.AdminGate(pinned)
	for _, badTenant := range []string{"", "not-a-uuid", other.String()} {
		dec, err := gate.Authorize(context.Background(), claudeapi.AdminActionRequest{
			Tenant:      badTenant,
			Action:      claudeapi.ActionDeactivateKey,
			SubjectKind: "api_key",
			SubjectRef:  "key-1",
			PlanHash:    "plan-hash-41",
		})
		if err != nil {
			t.Fatalf("Authorize(tenant=%q) returned error: %v", badTenant, err)
		}
		if dec.Allowed() || dec.Status != claudeapi.AdminNoGate {
			t.Fatalf("Authorize(tenant=%q) = %+v, want AdminNoGate denial", badTenant, dec)
		}
		if dec.ApprovalRef != NoGateRefPrefix+"plan-hash-41" || dec.PlanHash != "plan-hash-41" {
			t.Errorf("Authorize(tenant=%q) ref/plan = (%q, %q), want (%q, %q)",
				badTenant, dec.ApprovalRef, dec.PlanHash, NoGateRefPrefix+"plan-hash-41", "plan-hash-41")
		}
	}
}

func TestEraseGateMismatchedAndUnconfiguredTenantP41(t *testing.T) {
	pinned := p41MustTenant(t, "11111111-1111-1111-1111-111111111111")
	other := p41MustTenant(t, "22222222-2222-2222-2222-222222222222")
	b := NewWithCreds(map[model.TenantID]ServiceCred{}, time.Now, p41DiscardLogger())
	b.parseTenant = p41ParseTenant

	gate := b.EraseGate(pinned)
	for _, tenantStr := range []string{"", "invalid-tenant", other.String(), pinned.String()} {
		dec, err := gate.Authorize(context.Background(), claudecompliance.EraseRequest{
			Tenant:     tenantStr,
			SubjectRef: "subj-1",
			PlanHash:   "erase-plan-41",
			CaseRef:    "case-41",
		})
		if err != nil {
			t.Fatalf("EraseGate.Authorize(tenant=%q) returned error: %v", tenantStr, err)
		}
		if dec.Status != claudecompliance.EraseNoGate {
			t.Fatalf("EraseGate.Authorize(tenant=%q) status = %q, want %q", tenantStr, dec.Status, claudecompliance.EraseNoGate)
		}
		if dec.ApprovalRef != NoGateRefPrefix+"erase-plan-41" || dec.PlanHash != "erase-plan-41" {
			t.Errorf("EraseGate.Authorize(tenant=%q) ref/plan = (%q, %q)", tenantStr, dec.ApprovalRef, dec.PlanHash)
		}
	}
}

func TestApprovalApproverEvidenceDeduplicationAndUnattributedP41(t *testing.T) {
	tid := p41MustTenant(t, "11111111-1111-1111-1111-111111111111")
	cred := ServiceCred{Tenant: tid, TenantStr: tid.String(), Token: "svc-token-41", ExpiresIn: 3600}
	b := NewWithCreds(map[model.TenantID]ServiceCred{tid: cred}, time.Now, p41DiscardLogger())

	b.UseHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"items": []map[string]any{
				{"decision": "approve", "decider": "user:u1", "decider_user": "u1"},
				{"decision": "approve", "decider": "token:tok1", "decider_user": "u1"},
				{"decision": "approve", "decider": "user:u1", "decider_user": "u1"},
				{"decision": "reject", "decider": "user:u2", "decider_user": "u2"},
				{"decision": "approve", "decider": "token:anon", "decider_user": "   "},
				{"decision": "approve", "decider": "user:u3", "decider_user": "u3"},
			},
		})
	}))

	ev := b.ApprovalApproverEvidence(context.Background(), cred, "appr-41")
	wantActors := []string{"user:u1", "token:tok1", "token:anon", "user:u3"}
	wantPersons := []string{"u1", "u3"}
	if !slices.Equal(ev.Actors, wantActors) {
		t.Errorf("Actors = %v, want %v", ev.Actors, wantActors)
	}
	if !slices.Equal(ev.Persons, wantPersons) {
		t.Errorf("Persons = %v, want %v", ev.Persons, wantPersons)
	}
	if ev.Unattributed != 1 {
		t.Errorf("Unattributed = %d, want 1", ev.Unattributed)
	}

	b.UseHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	empty := b.ApprovalApproverEvidence(context.Background(), cred, "appr-41")
	if len(empty.Actors) != 0 || len(empty.Persons) != 0 || empty.Unattributed != 0 {
		t.Errorf("failed decision read must return zero evidence, got %+v", empty)
	}
}
