// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

func TestUseRefusedLedgerRateLimitAndForgetP50(t *testing.T) {
	var ledger useRefusedLedger
	base := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)

	if !ledger.take("folder-a", base) {
		t.Fatal("first take should return true")
	}
	if ledger.take("folder-a", base.Add(30*time.Minute)) {
		t.Fatal("take within record interval should return false")
	}
	if !ledger.take("folder-b", base.Add(30*time.Minute)) {
		t.Fatal("independent key should return true")
	}
	if !ledger.take("folder-a", base.Add(useRefusedRecordInterval)) {
		t.Fatal("take at interval boundary should return true")
	}
	if !ledger.take("folder-a", base.Add(-time.Minute)) {
		t.Fatal("take with backward clock should return true")
	}

	ledger.forget("folder-a")
	if !ledger.take("folder-a", base) {
		t.Fatal("take after forget should return true immediately")
	}
}

func TestUseRefusedLedgerConcurrentTakeP50(t *testing.T) {
	var ledger useRefusedLedger
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)

	const workers = 16
	var winners atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if ledger.take("folder-concurrent-p50", now) {
				winners.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()

	if got := winners.Load(); got != 1 {
		t.Fatalf("concurrent take winners = %d, want 1", got)
	}
}

func TestPathCrossesLinkDetectionP50(t *testing.T) {
	realRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}
	realDir := filepath.Join(realRoot, "workspace")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if pathCrossesLink(realDir) {
		t.Fatalf("pathCrossesLink(%q) = true, want false for canonical directory", realDir)
	}

	linkDir := filepath.Join(realRoot, "link-workspace")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	if !pathCrossesLink(linkDir) {
		t.Fatalf("pathCrossesLink(%q) = false, want true for symlink", linkDir)
	}
	nested := filepath.Join(linkDir, "sub", "leaf")
	if !pathCrossesLink(nested) {
		t.Fatalf("pathCrossesLink(%q) = false, want true for path beneath symlink", nested)
	}

	dangling := filepath.Join(realRoot, "dangling-link")
	if err := os.Symlink(filepath.Join(realRoot, "does-not-exist"), dangling); err != nil {
		t.Fatalf("Symlink dangling: %v", err)
	}
	if !pathCrossesLink(dangling) {
		t.Fatalf("pathCrossesLink(%q) = false, want true for dangling symlink", dangling)
	}
}

func TestCodexSessionObserveActivityPlanValidationAndNormalizationP50(t *testing.T) {
	sess := &codexSession{
		threadID: "thr_p50",
		turnID:   "trn_2",
		finished: []string{"trn_1"},
	}

	// Valid plan normalizes inProgress -> in_progress.
	validPayload := json.RawMessage(`{"threadId":"thr_p50","turnId":"trn_2","plan":[{"step":"Inspect code","status":"completed"},{"step":"Write tests","status":"inProgress"},{"step":"Verify","status":"pending"}]}`)
	sess.observeActivityPlan(validPayload)

	plan, at, seen, unreadable := sess.activityPlanSnapshot("thr_p50")
	if !seen || at.IsZero() || unreadable != 0 {
		t.Fatalf("snapshot metadata: seen=%v at=%v unreadable=%d", seen, at, unreadable)
	}
	if len(plan) != 3 || plan[1].Status != "in_progress" || plan[1].Content != "Write tests" {
		t.Fatalf("unexpected normalized plan: %+v", plan)
	}
	// Mutating returned snapshot must not mutate session state.
	plan[0].Status = "mutated"
	planAgain, _, _, _ := sess.activityPlanSnapshot("thr_p50")
	if planAgain[0].Status != "completed" {
		t.Fatalf("snapshot was not cloned: got %q, want completed", planAgain[0].Status)
	}

	// Mismatched threadID returns empty snapshot.
	if p, _, ok, _ := sess.activityPlanSnapshot("thr_other"); ok || len(p) != 0 {
		t.Fatalf("wrong thread snapshot: ok=%v len=%d", ok, len(p))
	}

	// Malformed JSON, wrong thread/turn, and finished turn are ignored without bumping unreadable.
	sess.observeActivityPlan(json.RawMessage(`{invalid`))
	sess.observeActivityPlan(json.RawMessage(`{"threadId":"thr_other","turnId":"trn_2","plan":[]}`))
	sess.observeActivityPlan(json.RawMessage(`{"threadId":"thr_p50","turnId":"trn_1","plan":[]}`))

	// Nil plan and invalid step status increment unreadable without overwriting prior valid plan.
	sess.observeActivityPlan(json.RawMessage(`{"threadId":"thr_p50","turnId":"trn_2"}`))
	sess.observeActivityPlan(json.RawMessage(`{"threadId":"thr_p50","turnId":"trn_2","plan":[{"step":"Bad","status":"unknown"}]}`))
	sess.observeActivityPlan(json.RawMessage(`{"threadId":"thr_p50","turnId":"trn_2","plan":[{"step":"","status":"pending"}]}`))

	planFinal, _, seenFinal, unreadableFinal := sess.activityPlanSnapshot("thr_p50")
	if !seenFinal || len(planFinal) != 3 {
		t.Fatalf("prior valid plan was lost: seen=%v plan=%+v", seenFinal, planFinal)
	}
	if unreadableFinal != 3 {
		t.Fatalf("activityPlanUnreadable = %d, want 3", unreadableFinal)
	}
}

func TestManagedStopActionsAndSessionLimitsOptionP50(t *testing.T) {
	m := New(WithProviderDriver(NewCodexDriver()))
	// What a tool does is asked under its driver's name, Claude Code's included, which is no
	// registered driver.
	if actions, want := m.Actions(), []auth.CedarAction{
		actionRunStop, actionLeaseStop,
		"claude.tool.use:read", "claude.tool.use:write", "claude.tool.use:use",
		"codex.tool.use:read", "codex.tool.use:write", "codex.tool.use:use",
	}; !slices.Equal(actions, want) {
		t.Fatalf("Actions() = %q, want %q", actions, want)
	}
	if managedRunStopMetadata.MinimumAAL != auth.AAL3 || managedRunStopMetadata.RBACMinimumRole != auth.RoleEditor {
		t.Errorf("unexpected managedRunStopMetadata: %+v", managedRunStopMetadata)
	}
	if managedStopLeaseMetadata.MinimumAAL != auth.AAL3 || managedStopLeaseMetadata.RBACMinimumRole != auth.RoleEditor {
		t.Errorf("unexpected managedStopLeaseMetadata: %+v", managedStopLeaseMetadata)
	}

	limits := SessionLimits{MaxPerUser: 4, MemoryMax: "8G", TasksMax: "4096"}
	WithSessionLimits(limits)(m)
	if m.rt.limits != limits {
		t.Fatalf("WithSessionLimits did not store limits: got %+v, want %+v", m.rt.limits, limits)
	}

	// Zero person (non-human launch) bypasses per-user cap without touching store.
	if err := m.refuseOverSessionCap(context.Background(), model.TenantID("tnt_p50"), model.ID("")); err != nil {
		t.Fatalf("refuseOverSessionCap with zero person returned error: %v", err)
	}
	// Non-positive MaxPerUser disables cap without touching store.
	WithSessionLimits(SessionLimits{MaxPerUser: 0})(m)
	if err := m.refuseOverSessionCap(context.Background(), model.TenantID("tnt_p50"), model.NewID()); err != nil {
		t.Fatalf("refuseOverSessionCap with MaxPerUser=0 returned error: %v", err)
	}
}
