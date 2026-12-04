// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package approvalcore

import (
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

// --- unit: deny-closed encoding + status mapping ----------------------------------

func TestApprovalBridgePlanBindingRoundTrip(t *testing.T) {
	cases := []struct{ subject, plan string }{
		{"svc/api", "a1b2c3d4e5f6"},
		{"agent-7", ""},                    // security posture: no plan hash
		{"weird#plan=looking", "deadbeef"}, // subject contains the marker; the appended hash still wins
	}
	for _, c := range cases {
		enc := EncodeSubjectRef(c.subject, c.plan)
		if got := DecodePlanHash(enc); got != c.plan {
			t.Fatalf("DecodePlanHash(encode(%q,%q))=%q, want %q", c.subject, c.plan, got, c.plan)
		}
	}
	// With no plan hash the subject is stored verbatim (so a human sees a clean subject).
	if enc := EncodeSubjectRef("pii", ""); enc != "pii" {
		t.Fatalf("empty-plan encode = %q, want verbatim", enc)
	}
}

func TestApprovalBridgeApprovedGrantWindow(t *testing.T) {
	base := time.Date(2026, 6, 7, 12, 0, 0, 0, time.UTC)
	b := &Bridge{Clock: func() time.Time { return base }}
	cred := ServiceCred{ExpiresIn: 3600} // 1h grant window
	fresh := ApprovalView{Status: Approved, DecidedAt: model.NewTimestamp(base.Add(-30 * time.Minute)).String()}
	stale := ApprovalView{Status: Approved, DecidedAt: model.NewTimestamp(base.Add(-2 * time.Hour)).String()}

	// Pending is always reusable (idempotent open). Approved is reusable ONLY for the
	// one-shot security gate (ReuseApproved) AND only inside its grant window.
	if !b.Reusable(cred, ApprovalView{Status: Pending}, ReuseNone) {
		t.Fatal("pending must be reusable")
	}
	if b.Reusable(cred, fresh, ReuseNone) {
		t.Fatal("two-phase gate must NOT reuse an approved approval")
	}
	if !b.Reusable(cred, fresh, ReuseApproved) {
		t.Fatal("security gate must reuse a fresh approved grant")
	}
	if b.Reusable(cred, stale, ReuseApproved) {
		t.Fatal("an approved grant past its window must NOT be reused (time-box)")
	}
	// Fail-closed: an unparseable/empty decided_at or a zero window is never reusable.
	if b.Reusable(cred, ApprovalView{Status: Approved, DecidedAt: "garbage"}, ReuseApproved) {
		t.Fatal("unparseable decided_at must fail closed")
	}
	if b.Reusable(cred, ApprovalView{Status: Approved, DecidedAt: ""}, ReuseApproved) {
		t.Fatal("empty decided_at must fail closed")
	}
	if b.Reusable(ServiceCred{ExpiresIn: 0}, fresh, ReuseApproved) {
		t.Fatal("a zero grant window must never reuse an approved approval")
	}
	// Terminal states are never reusable.
	for _, s := range []string{Rejected, Expired, Canceled, "garbage", ""} {
		if b.Reusable(cred, ApprovalView{Status: s, DecidedAt: fresh.DecidedAt}, ReuseApproved) {
			t.Fatalf("status %q must not be reusable", s)
		}
	}
}

// A grant a consumer already spent is still reusable by a caller that can spend it again
// (the same tool-call retrying inside the engine's retry window), and never by a caller
// that spends under a fresh consumer each time: that one is refused as replayed, so it
// needs a request of its own.
func TestApprovalBridgeSpentGrantIsReusedOnlyByACallerThatCanSpendIt(t *testing.T) {
	base := time.Date(2026, 6, 7, 12, 0, 0, 0, time.UTC)
	b := &Bridge{Clock: func() time.Time { return base }}
	cred := ServiceCred{ExpiresIn: 3600}
	decided := model.NewTimestamp(base.Add(-time.Minute)).String()
	unspent := ApprovalView{Status: Approved, DecidedAt: decided}
	spent := ApprovalView{Status: Approved, DecidedAt: decided, Consumed: true}

	if !b.Reusable(cred, spent, ReuseApproved) {
		t.Fatal("a caller that may re-spend its own grant must still find the spent one")
	}
	if b.Reusable(cred, spent, ReuseUnspent) {
		t.Fatal("a caller under a fresh consumer must not be handed a spent grant")
	}
	if !b.Reusable(cred, unspent, ReuseUnspent) {
		t.Fatal("a caller under a fresh consumer must still find an unspent grant")
	}
}
