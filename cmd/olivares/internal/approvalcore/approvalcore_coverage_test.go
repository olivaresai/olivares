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
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	claudecompliance "github.com/olivaresai/olivares/connectors/claude-compliance"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/governance"
)

func TestClampStrCoverage(t *testing.T) {
	cases := []struct {
		name   string
		in     string
		maxLen int
		want   string
	}{
		{name: "shorter than max", in: "hello", maxLen: 10, want: "hello"},
		{name: "equal to max", in: "hello", maxLen: 5, want: "hello"},
		{name: "ascii truncated", in: "hello world", maxLen: 5, want: "hello"},
		{name: "zero max", in: "hello", maxLen: 0, want: ""},
		{name: "empty input", in: "", maxLen: 5, want: ""},
		{name: "2-byte utf8 backs off boundary", in: "caf\u00e9", maxLen: 4, want: "caf"},
		{name: "3-byte utf8 backs off boundary", in: "a€b", maxLen: 3, want: "a"},
		{name: "4-byte emoji backs off boundary", in: "ok🚀!", maxLen: 4, want: "ok"},
		{name: "4-byte emoji exact fit", in: "ok🚀!", maxLen: 6, want: "ok🚀"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ClampStr(tc.in, tc.maxLen)
			if got != tc.want {
				t.Errorf("ClampStr(%q, %d) = %q, want %q", tc.in, tc.maxLen, got, tc.want)
			}
			if !utf8.ValidString(got) {
				t.Errorf("ClampStr(%q, %d) produced invalid UTF-8: %x", tc.in, tc.maxLen, got)
			}
			if len(got) > tc.maxLen {
				t.Errorf("len(ClampStr(%q, %d)) = %d > %d", tc.in, tc.maxLen, len(got), tc.maxLen)
			}
		})
	}
}

func TestBreakGlassRefRoundTripCoverage(t *testing.T) {
	cases := []struct {
		name      string
		ref       string
		wantGrant string
		wantHash  string
		wantBG    bool
	}{
		{
			name:      "encoded with plan hash",
			ref:       BreakGlassRef("bg-42", "abc123"),
			wantGrant: "bg-42",
			wantHash:  "abc123",
			wantBG:    true,
		},
		{
			name:      "encoded without plan hash",
			ref:       BreakGlassRef("bg-42", ""),
			wantGrant: "bg-42",
			wantHash:  "",
			wantBG:    true,
		},
		{
			name:      "grant containing plan marker",
			ref:       BreakGlassRef("bg#plan=inner", "outer"),
			wantGrant: "bg#plan=inner",
			wantHash:  "outer",
			wantBG:    true,
		},
		{
			name:      "normal approval ref",
			ref:       "appr-123",
			wantGrant: "",
			wantHash:  "",
			wantBG:    false,
		},
		{
			name:      "no-gate ref",
			ref:       NoGateRefPrefix + "abc123",
			wantGrant: "",
			wantHash:  "",
			wantBG:    false,
		},
		{
			name:      "empty ref",
			ref:       "",
			wantGrant: "",
			wantHash:  "",
			wantBG:    false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotGrant, gotHash, gotBG := DecodeBreakGlassRef(tc.ref)
			if gotGrant != tc.wantGrant || gotHash != tc.wantHash || gotBG != tc.wantBG {
				t.Errorf("DecodeBreakGlassRef(%q) = (%q, %q, %v), want (%q, %q, %v)",
					tc.ref, gotGrant, gotHash, gotBG, tc.wantGrant, tc.wantHash, tc.wantBG)
			}
		})
	}
}

func TestResolveWindowCoverage(t *testing.T) {
	cases := []struct {
		name                    string
		tenant, global, builtin int64
		want                    int64
	}{
		{name: "builtin fallback", tenant: 0, global: 0, builtin: 3600, want: 3600},
		{name: "global overrides builtin", tenant: 0, global: 7200, builtin: 3600, want: 7200},
		{name: "tenant overrides global", tenant: 900, global: 7200, builtin: 3600, want: 900},
		{name: "negative builtin clamps to zero", tenant: 0, global: 0, builtin: -10, want: 0},
		{name: "negative overrides ignored", tenant: -5, global: -1, builtin: 600, want: 600},
		{name: "clamps to max approval window", tenant: maxApprovalWindowSeconds + 100, global: 0, builtin: 3600, want: maxApprovalWindowSeconds},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveWindow(tc.tenant, tc.global, tc.builtin); got != tc.want {
				t.Errorf("resolveWindow(%d, %d, %d) = %d, want %d", tc.tenant, tc.global, tc.builtin, got, tc.want)
			}
		})
	}
}

func TestApprovalWords(t *testing.T) {
	for _, tc := range []struct{ name, words, asker, want string }{
		{"the asker's words alone", " Voice session with OpenAI ", "", "Voice session with OpenAI"},
		{"who asked, on the last line", "rollout v2", "bob", "rollout v2\nAsked by bob"},
		{"no words", "", "bob", "Asked by bob"},
		{"nothing to say", "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := approvalWords(tc.words, tc.asker); got != tc.want {
				t.Errorf("approvalWords = %q, want %q", got, tc.want)
			}
		})
	}
	t.Run("a long text gives way to who asked", func(t *testing.T) {
		got := approvalWords(strings.Repeat("x", maxReasonChars+200), "bob")
		if len(got) != maxReasonChars || !strings.HasSuffix(got, "x\nAsked by bob") {
			t.Errorf("approvalWords = %d bytes ending %q, want %d ending in the asker", len(got), got[len(got)-20:], maxReasonChars)
		}
	})
}

// The words leave out who asked only when the engine's record of the request already names them,
// by the same account or the same credential. When that cannot be told, the words say it.
func TestRecordedAsNamesTheSameAccountOnly(t *testing.T) {
	person, another := model.NewID(), model.NewID()
	session := auth.Principal{Kind: auth.KindUser, UserID: person}
	token := auth.Principal{Kind: auth.KindToken, UserID: person, CredID: "cred-1"}
	for _, tc := range []struct {
		name   string
		caller auth.Principal
		asker  string
		want   bool
	}{
		{"their own session", session, session.Actor(), true},
		{"their own token", token, token.Actor(), true},
		{"their token, asked in their name", token, session.Actor(), true},
		{"another person", session, "user:" + another.String(), false},
		{"another credential, of nobody known", session, token.Actor(), false},
		{"an agent", session, "agent:deployer", false},
		{"nobody named", session, "", false},
		{"a service with no person", auth.Principal{Kind: auth.KindToken, CredID: "cred-1"}, token.Actor(), false},
	} {
		if got := recordedAs(tc.caller, tc.asker); got != tc.want {
			t.Errorf("%s: recordedAs(%s, %q) = %t, want %t", tc.name, tc.caller.Actor(), tc.asker, got, tc.want)
		}
	}
}

func TestLifecycleAndEraseStatusMappingDenyByDefault(t *testing.T) {
	lifecycleCases := []struct {
		in   string
		want string
	}{
		{Approved, governance.GateStatusApproved},
		{BreakGlass, governance.GateStatusBreakGlass},
		{Pending, governance.GateStatusPending},
		{Rejected, governance.GateStatusRejected},
		{Canceled, governance.GateStatusRejected},
		{Expired, governance.GateStatusExpired},
		{NoGate, governance.GateStatusNoGate},
		{"", governance.GateStatusNoGate},
		{"unexpected", governance.GateStatusNoGate},
	}

	for _, tc := range lifecycleCases {
		if got := lifecycleGateStatus(tc.in); got != tc.want {
			t.Errorf("lifecycleGateStatus(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	eraseCases := []struct {
		in   string
		want claudecompliance.EraseStatus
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

	for _, tc := range eraseCases {
		if got := eraseStatusOf(tc.in); got != tc.want {
			t.Errorf("eraseStatusOf(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestLifecycleGateAndEraseGateCoverage(t *testing.T) {
	if (*Bridge)(nil).LifecycleGate() != nil {
		t.Fatal("nil bridge must return nil LifecycleGate")
	}

	discardLog := slog.New(slog.NewTextHandler(io.Discard, nil))
	now := time.Date(2026, 6, 7, 12, 0, 0, 0, time.UTC)
	tenant := model.TenantID("tenant-cov")
	cred := ServiceCred{Tenant: tenant, TenantStr: tenant.String(), Token: "svc-tok", ExpiresIn: 3600}

	b := NewWithCreds(map[model.TenantID]ServiceCred{tenant: cred}, func() time.Time { return now }, discardLog)
	b.parseTenant = func(_ string, raw string) (model.TenantID, bool, error) {
		if raw == "" {
			return "", false, nil
		}
		return model.TenantID(raw), true, nil
	}

	t.Run("lifecycle gate unconfigured tenant returns no_gate", func(t *testing.T) {
		gate := b.LifecycleGate()
		for _, allowBG := range []bool{false, true} {
			dec, err := gate.Authorize(context.Background(), model.TenantID("other-tenant"), governance.LifecycleGateRequest{
				Action:          "agent.retire",
				SubjectKind:     "agent",
				SubjectRef:      "ag-1",
				PlanHash:        "plan-1",
				AllowBreakGlass: allowBG,
			})
			if err != nil {
				t.Fatalf("Authorize(allowBG=%v) error: %v", allowBG, err)
			}
			if dec.Status != governance.GateStatusNoGate || dec.ApprovalRef != NoGateRefPrefix+"plan-1" || dec.PlanHash != "plan-1" {
				t.Errorf("Authorize(allowBG=%v) = %+v, want no_gate for plan-1", allowBG, dec)
			}
		}
	})

	t.Run("erase gate refuses mismatched or empty tenant", func(t *testing.T) {
		gate := b.EraseGate(tenant)
		for _, badTenant := range []string{"", "other-tenant"} {
			dec, err := gate.Authorize(context.Background(), claudecompliance.EraseRequest{
				Tenant:   badTenant,
				PlanHash: "erase-plan-1",
			})
			if err != nil {
				t.Fatalf("Authorize(%q) error: %v", badTenant, err)
			}
			if dec.Status != claudecompliance.EraseNoGate || dec.ApprovalRef != "no-gate:erase-plan-1" {
				t.Errorf("Authorize(%q) = %+v, want EraseNoGate", badTenant, dec)
			}
		}
	})

	t.Run("erase gate approved collects dual-control approver evidence", func(t *testing.T) {
		decidedAt := model.NewTimestamp(now.Add(-5 * time.Minute)).String()
		encodedSubject := EncodeSubjectRef("doc-99", "erase-hash-99")
		b.UseHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/v1/m/governance/approvals":
				items := []map[string]any{}
				if r.URL.Query().Get("status") == Approved {
					items = append(items, map[string]any{
						"id":           "appr-erase-1",
						"subject_kind": "content.chat",
						"subject_ref":  encodedSubject,
						"status":       Approved,
						"decided_at":   decidedAt,
						"consumed":     false,
					})
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"items":    items,
					"has_more": false,
				})
			case r.Method == http.MethodGet && r.URL.Path == "/v1/m/governance/approvals/appr-erase-1/decisions":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"items": []governance.ApprovalDecision{
						{Decision: "approve", Decider: "user:alice", DeciderUser: "u-alice"},
						{Decision: "approve", Decider: "token:alice-tok", DeciderUser: "u-alice"},
						{Decision: "approve", Decider: "user:bob", DeciderUser: "u-bob"},
						{Decision: "reject", Decider: "user:carol", DeciderUser: "u-carol"},
						{Decision: "approve", Decider: "svc:legacy", DeciderUser: ""},
					},
				})
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))

		dec, err := b.EraseGate(tenant).Authorize(context.Background(), claudecompliance.EraseRequest{
			Tenant:      tenant.String(),
			Target:      claudecompliance.EraseTarget("chat"),
			SubjectRef:  "doc-99",
			CaseRef:     "CASE-1",
			PlanHash:    "erase-hash-99",
			RequestedBy: "operator-1",
		})
		if err != nil {
			t.Fatalf("EraseGate.Authorize error: %v", err)
		}
		if dec.Status != claudecompliance.EraseApproved || dec.ApprovalRef != "appr-erase-1" || dec.PlanHash != "erase-hash-99" {
			t.Fatalf("EraseGate.Authorize = %+v, want approved appr-erase-1", dec)
		}
		wantActors := []string{"user:alice", "token:alice-tok", "user:bob", "svc:legacy"}
		wantPersons := []string{"u-alice", "u-bob"}
		if !slices.Equal(dec.Approvers, wantActors) {
			t.Errorf("Approvers = %v, want %v", dec.Approvers, wantActors)
		}
		if !slices.Equal(dec.ApproverPersons, wantPersons) {
			t.Errorf("ApproverPersons = %v, want %v", dec.ApproverPersons, wantPersons)
		}

		ev := b.ApprovalApproverEvidence(context.Background(), cred, "appr-erase-1")
		if ev.Unattributed != 1 {
			t.Errorf("Unattributed = %d, want 1", ev.Unattributed)
		}
	})
}
