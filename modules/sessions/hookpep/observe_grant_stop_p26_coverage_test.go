// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package hookpep

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/claude"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/governance"
)

type stubKillSwitchGuardP26 struct {
	state governance.StopState
	err   error
}

func (s stubKillSwitchGuardP26) KillSwitchState(context.Context, model.TenantID) (governance.StopState, error) {
	return s.state, s.err
}

func TestResolveEnforcementModeAndParseObserveUntilP26(t *testing.T) {
	modeCases := []struct {
		in   string
		want hookEnforcementMode
	}{
		{"observe", modeObserve},
		{"  OBSERVE ", modeObserve},
		{"enforce", modeEnforce},
		{"", modeEnforce},
		{"shadow", modeEnforce},
		{"obsrve", modeEnforce},
	}
	for _, tc := range modeCases {
		if got := resolveEnforcementMode(tc.in); got != tc.want {
			t.Errorf("resolveEnforcementMode(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}

	if _, err := parseObserveUntil(""); err == nil {
		t.Error("parseObserveUntil('') = nil, want error")
	}
	if _, err := parseObserveUntil("   "); err == nil {
		t.Error("parseObserveUntil('   ') = nil, want error")
	}
	if _, err := parseObserveUntil("not-a-timestamp"); err == nil {
		t.Error("parseObserveUntil(invalid) = nil, want error")
	}
	got, err := parseObserveUntil("2026-12-20T12:00:00Z")
	if err != nil {
		t.Fatalf("parseObserveUntil(valid) = %v, want nil", err)
	}
	want := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Errorf("parseObserveUntil(valid) = %v, want %v", got, want)
	}
}

func TestObserveGrantActiveP26(t *testing.T) {
	boot := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	until := boot.Add(10 * time.Minute)
	tid := model.TenantID("tn_p26")

	rt := ResolvedTenant{
		tenant:          tid,
		mode:            modeObserve,
		observeUntil:    until,
		observeBootMono: boot,
		observeWindow:   10 * time.Minute,
	}

	// Nil clock fails closed.
	decNilClock := &Decider{}
	if decNilClock.observeGrantActive(rt) {
		t.Error("observeGrantActive(nil clock) = true, want false")
	}

	// Zero observeUntil fails closed.
	now := boot.Add(2 * time.Minute)
	dec := &Decider{Clock: func() time.Time { return now }}
	if dec.observeGrantActive(ResolvedTenant{tenant: tid}) {
		t.Error("observeGrantActive(zero observeUntil) = true, want false")
	}

	// Inside window -> active.
	if !dec.observeGrantActive(rt) {
		t.Error("observeGrantActive(inside window) = false, want true")
	}

	// Reaching expiry -> inactive and latched.
	now = until
	if dec.observeGrantActive(rt) {
		t.Error("observeGrantActive(at expiry) = true, want false")
	}

	// Clock rollback after latch stays inactive.
	now = boot.Add(1 * time.Minute)
	if dec.observeGrantActive(rt) {
		t.Error("observeGrantActive(after clock rollback) = true, want false")
	}
}

func TestValidateHookPolicyP26(t *testing.T) {
	valid := PolicyDoc{
		Version: "v1",
		Default: "deny",
		Rules: []PolicyRule{
			{
				Tool:     "Read",
				Paths:    []string{"/workspace/project/*"},
				Subtree:  "/workspace/project",
				Decision: "allow",
			},
		},
	}
	if err := validateHookPolicy(valid); err != nil {
		t.Errorf("validateHookPolicy(valid) = %v, want nil", err)
	}

	relPath := PolicyDoc{
		Rules: []PolicyRule{{Paths: []string{"relative/path/*"}, Decision: "allow"}},
	}
	if err := validateHookPolicy(relPath); err == nil {
		t.Error("validateHookPolicy(relative path) = nil, want error")
	}

	relSubtree := PolicyDoc{
		Rules: []PolicyRule{{Subtree: "relative/subtree", Decision: "allow"}},
	}
	if err := validateHookPolicy(relSubtree); err == nil {
		t.Error("validateHookPolicy(relative subtree) = nil, want error")
	}
}

func TestHookPolicyFingerprintAndObserveGrantIDP26(t *testing.T) {
	tid := model.TenantID("tn_p26")
	until := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	pol1 := PolicyDoc{Version: "v1", Default: "deny"}
	pol2 := PolicyDoc{Version: "v1", Default: "allow"}

	fp1 := hookPolicyFingerprint(pol1)
	fp2 := hookPolicyFingerprint(pol2)
	if !strings.HasPrefix(fp1, "pf-") || fp1 == fp2 {
		t.Errorf("hookPolicyFingerprint mismatch: fp1=%q fp2=%q", fp1, fp2)
	}

	id1 := observeGrantID(tid, until, fp1)
	id2 := observeGrantID(tid, until, fp2)
	if !strings.HasPrefix(id1, "obsgrant-") || id1 == id2 {
		t.Errorf("observeGrantID mismatch: id1=%q id2=%q", id1, id2)
	}
}

func TestStopReasonP26(t *testing.T) {
	tid := model.TenantID("tn_p26")
	in := claude.HookDecisionInput{Tool: "Bash"}

	// Store error propagates.
	wantErr := errors.New("stop store down")
	dErr := &Decider{Stops: stubKillSwitchGuardP26{err: wantErr}}
	if _, err := dErr.stopReason(context.Background(), tid, "ag-1", in, "user:alice"); !errors.Is(err, wantErr) {
		t.Errorf("stopReason(err) = %v, want %v", err, wantErr)
	}

	// Not stopped -> empty reason, nil error.
	dClear := &Decider{Stops: stubKillSwitchGuardP26{state: governance.StopState{}}}
	if reason, err := dClear.stopReason(context.Background(), tid, "ag-1", in, "user:alice"); err != nil || reason != "" {
		t.Errorf("stopReason(clear) = (%q, %v), want ('', nil)", reason, err)
	}

	// Agent-scoped stop -> returns reason and invokes StopDeny callback.
	var deniedSurface, deniedSubject, deniedActor string
	var deniedStopID model.ID
	dStopped := &Decider{
		Stops: stubKillSwitchGuardP26{
			state: governance.StopState{
				AgentRefs: map[string]model.ID{"ag-1": model.ID("stop-42")},
			},
		},
		StopDeny: func(_ context.Context, _ model.TenantID, stopID model.ID, surface, subject, actor string) {
			deniedStopID, deniedSurface, deniedSubject, deniedActor = stopID, surface, subject, actor
		},
	}
	reason, err := dStopped.stopReason(context.Background(), tid, "ag-1", in, "user:alice")
	if err != nil {
		t.Fatalf("stopReason(stopped) error = %v, want nil", err)
	}
	if !strings.Contains(reason, "stop-42") {
		t.Errorf("stopReason(stopped) = %q, want mention of stop-42", reason)
	}
	if deniedStopID != "stop-42" || deniedSurface != "hooks-pep" || deniedSubject != "ag-1" || deniedActor != "user:alice" {
		t.Errorf("StopDeny called with (%q, %q, %q, %q), want (stop-42, hooks-pep, ag-1, user:alice)",
			deniedStopID, deniedSurface, deniedSubject, deniedActor)
	}
}
