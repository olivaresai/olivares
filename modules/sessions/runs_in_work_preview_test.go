// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// TestRunsListOwnOnlyAndAuditPollDedup verifies:
//   - own_only=true and scope=mine return only the caller's own runs for an administrator
//     under Business oversight without writing sessions.run.oversight_list entries.
//   - Organization view passive refresh (?audit=poll) deduplicates repeated polls within
//     oversightListPollWindow ONLY when the exact sorted set of visible non-owned run_refs
//     is unchanged; paging or narrowed filters showing a different other-person run ALWAYS
//     record a new oversight entry even when the visible count is equal.
func TestRunsListOwnOnlyAndAuditPollDedup(t *testing.T) {
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	clk := &testClock{now: time.Now().UTC()}
	m := New(WithClock(clk), WithSessionWorkspaceRoot(t.TempDir()), WithRunner(&fakeRunner{}), WithCredentialSource(staticCred()))
	h := newHarness(t, m)
	root := h.adminLogin()
	tenant := h.createOrg(root, "rail-filter-org")
	hdr := tenantHdr(tenant)

	mkUser := func(email, role string) (string, string) {
		t.Helper()
		r := h.doJSON(http.MethodPost, "/v1/users", root, map[string]any{
			"email": email, "password": "rail-filter-pass1", "tenant": tenant.String(), "role": role,
		}, nil)
		if r.code != http.StatusCreated {
			t.Fatalf("create %s = %d %s", email, r.code, r.raw)
		}
		id, _ := r.body["id"].(string)
		l := h.doJSON(http.MethodPost, "/v1/auth/login", "", map[string]any{"email": email, "password": "rail-filter-pass1"}, nil)
		if l.code != http.StatusOK {
			t.Fatalf("login %s = %d %s", email, l.code, l.raw)
		}
		return id, l.body["token"].(string)
	}
	anaID, _ := mkUser("ana-rail@test.io", auth.RoleEditor)
	martaID, marta := mkUser("marta-rail@test.io", auth.RoleAdmin)

	now := model.NewTimestamp(clk.get()).String()
	seedUsageRuns(t, h, tenant, []model.Record{
		{colRunLauncherUserID: anaID, colState: stateRunning, colLastActivityAt: now, colClaudeSessionID: "legacy-sid-a"},
		{colRunLauncherUserID: martaID, colState: stateRunning, colLastActivityAt: now},
		{colRunLauncherUserID: anaID, colState: stateRunning, colLastActivityAt: now, colClaudeSessionID: "legacy-sid-b"},
	})
	m.rt.SteerOthers = steerOthersLicensed

	oversightListCount := func() int {
		t.Helper()
		n := 0
		if err := h.st.View(context.Background(), tenant, func(sc store.Scope) error {
			return sc.Audit().Walk(context.Background(), 0, func(ev model.AuditEvent) error {
				if ev.Action == auditRunOversightList {
					n++
				}
				return nil
			})
		}); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// own_only=true and scope=mine return only Marta's own run and write ZERO oversight entries.
	for _, query := range []string{"?own_only=true", "?scope=mine"} {
		r := h.do(http.MethodGet, "/v1/m/sessions/runs"+query, marta, hdr)
		if r.code != http.StatusOK {
			t.Fatalf("GET /runs%s = %d %s", query, r.code, r.raw)
		}
		items := runItemsOf(t, r)
		if len(items) != 1 || items["run-usage-0001"] == nil {
			t.Fatalf("GET /runs%s returned %v, want only Marta's run-usage-0001", query, items)
		}
	}
	if got := oversightListCount(); got != 0 {
		t.Fatalf("own_only/scope=mine wrote %d oversight_list entries, want 0", got)
	}

	// Validation rejects bad query params and contradictory combinations.
	for _, bad := range []string{"?own_only=maybe", "?scope=everyone", "?own_only=true&scope=org", "?audit=silent"} {
		if r := h.do(http.MethodGet, "/v1/m/sessions/runs"+bad, marta, hdr); r.code != http.StatusBadRequest {
			t.Fatalf("GET /runs%s = %d %s, want 400", bad, r.code, r.raw)
		}
	}

	// First passive poll (?scope=org&audit=poll) records 1 oversight entry; repeated polls
	// within oversightListPollWindow do NOT bloat the ledger.
	for i := 0; i < 5; i++ {
		r := h.do(http.MethodGet, "/v1/m/sessions/runs?scope=org&audit=poll", marta, hdr)
		if r.code != http.StatusOK {
			t.Fatalf("poll %d = %d %s", i, r.code, r.raw)
		}
		if len(runItemsOf(t, r)) != 3 {
			t.Fatalf("poll %d items = %d, want 3", i, len(runItemsOf(t, r)))
		}
	}
	if got := oversightListCount(); got != 1 {
		t.Fatalf("5 passive polls within window wrote %d entries, want 1", got)
	}

	// Narrowing to different non-owned sessions with equal count (others=1 each) MUST record
	// a new oversight entry whenever the returned set of non-owned run_refs changes.
	if r := h.do(http.MethodGet, "/v1/m/sessions/runs?scope=org&audit=poll&claude_session_id=legacy-sid-a", marta, hdr); r.code != http.StatusOK || len(runItemsOf(t, r)) != 1 {
		t.Fatalf("poll sid-a = %d %s", r.code, r.raw)
	}
	if got := oversightListCount(); got != 2 {
		t.Fatalf("poll showing sid-a wrote %d entries, want 2", got)
	}
	if r := h.do(http.MethodGet, "/v1/m/sessions/runs?scope=org&audit=poll&claude_session_id=legacy-sid-b", marta, hdr); r.code != http.StatusOK || len(runItemsOf(t, r)) != 1 {
		t.Fatalf("poll sid-b = %d %s", r.code, r.raw)
	}
	if got := oversightListCount(); got != 3 {
		t.Fatalf("poll showing different non-owned run sid-b (same count=1) wrote %d entries, want 3", got)
	}
	// Repeating the exact same sid-b poll within the window deduplicates cleanly.
	if r := h.do(http.MethodGet, "/v1/m/sessions/runs?scope=org&audit=poll&claude_session_id=legacy-sid-b", marta, hdr); r.code != http.StatusOK {
		t.Fatalf("repeat poll sid-b = %d %s", r.code, r.raw)
	}
	if got := oversightListCount(); got != 3 {
		t.Fatalf("repeat poll sid-b wrote %d entries, want 3", got)
	}

	// Explicit open (?scope=org&audit=open) always appends an audit entry immediately.
	if r := h.do(http.MethodGet, "/v1/m/sessions/runs?scope=org&audit=open", marta, hdr); r.code != http.StatusOK {
		t.Fatalf("open = %d %s", r.code, r.raw)
	}
	if got := oversightListCount(); got != 4 {
		t.Fatalf("after explicit audit=open, oversight entries = %d, want 4", got)
	}

	// Advancing past oversightListPollWindow lets the next passive poll record again.
	clk.advance(oversightListPollWindow + time.Second)
	if r := h.do(http.MethodGet, "/v1/m/sessions/runs?scope=org&audit=poll", marta, hdr); r.code != http.StatusOK {
		t.Fatalf("post-window poll = %d %s", r.code, r.raw)
	}
	if got := oversightListCount(); got != 5 {
		t.Fatalf("post-window poll oversight entries = %d, want 5", got)
	}
}

// TestRunsInWorkTailLivePreviewDiffContextAndApproval verifies:
//   - GET /v1/m/sessions/cockpit?tail=16 populates redacted live_preview (<=16 lines, <=2 KiB),
//     diff_stats, context_percent (never falling back to cumulative multi-turn tokens), and
//     pending_approval with requested_at and accurate decidable flags.
//   - Callers without sessions:output:read (viewer) never receive content fields.
func TestRunsInWorkTailLivePreviewDiffContextAndApproval(t *testing.T) {
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	clk := &testClock{now: time.Now().UTC()}
	m := New(WithClock(clk), WithSessionWorkspaceRoot(t.TempDir()), WithRunner(&fakeRunner{}), WithCredentialSource(staticCred()))
	h := newHarness(t, m)
	root := h.adminLogin()
	tenant := h.createOrg(root, "runs-in-work-preview")
	hdr := tenantHdr(tenant)

	mkUser := func(email, role string) (string, string) {
		t.Helper()
		r := h.doJSON(http.MethodPost, "/v1/users", root, map[string]any{
			"email": email, "password": "preview-pass-1", "tenant": tenant.String(), "role": role,
		}, nil)
		if r.code != http.StatusCreated {
			t.Fatalf("create %s = %d %s", email, r.code, r.raw)
		}
		l := h.doJSON(http.MethodPost, "/v1/auth/login", "", map[string]any{"email": email, "password": "preview-pass-1"}, nil)
		if l.code != http.StatusOK {
			t.Fatalf("login %s = %d %s", email, l.code, l.raw)
		}
		return r.body["id"].(string), l.body["token"].(string)
	}
	anaID, ana := mkUser("ana-preview@test.io", auth.RoleEditor)
	viewerID, viewer := mkUser("viewer-preview@test.io", auth.RoleViewer)

	now := model.NewTimestamp(clk.get()).String()
	launchA := model.NewID()
	launchV := model.NewID()
	seedUsageRuns(t, h, tenant, []model.Record{
		{
			colRunLauncherUserID: anaID,
			colState:             stateRunning,
			colLastActivityAt:    now,
			colRuntimeLaunchID:   launchA.String(),
			colRunClaimSID:       "osn_ana_preview",
			colClaimFence:        int64(1),
			colRunWorktreeBranch: "feat/live-preview",
			colRunModelRef:       "claude-sonnet-5-5",
			colRunContextWindows: `{"claude-sonnet-5-5":200000}`,
		},
		{
			colRunLauncherUserID: viewerID,
			colState:             stateRunning,
			colLastActivityAt:    now,
			colRuntimeLaunchID:   launchV.String(),
			colRunClaimSID:       "osn_viewer_preview",
			colClaimFence:        int64(1),
			colRunWorktreeBranch: "feat/viewer-branch",
			colRunModelRef:       "claude-sonnet-5-5",
			colRunContextWindows: `{"claude-sonnet-5-5":200000}`,
		},
		{
			// Waiting launch approval with cumulative multi-turn input_tokens and no live
			// ring frames: context_percent must be omitted (not 100%) and launch approval
			// must NOT be marked decidable for its own launcher.
			colRunLauncherUserID: anaID,
			colState:             stateWaitingApproval,
			colApprovalRef:       "apr-launch-self-1",
			colLastActivityAt:    now,
			colRunModelRef:       "claude-sonnet-5-5",
			colRunContextWindows: `{"claude-sonnet-5-5":200000}`,
			colRunInputTokens:    int64(250000),
		},
	})

	attachLiveRing := func(ref string, launch model.ID, sid string, secret string) *liveRun {
		ring := newOutputRing(64, 1<<20)
		redact := newSecretRedactor([]SecretEnvRef{{Env: "SECRET_TOKEN", Secret: "env/secret"}}, []EnvVar{{Name: "SECRET_TOKEN", Value: secret}})
		ring.append(streamStdout, redact.apply([]byte(`{"type":"assistant","message":{"model":"claude-sonnet-5-5","usage":{"input_tokens":40000,"cache_read_input_tokens":10000},"content":[{"type":"tool_use","name":"Edit","input":{"file_path":"main.go","old_string":"a\nb","new_string":"x\ny\nz"}},{"type":"text","text":"Working with token `+secret+`\nline two\nline three"}]}}`)), clk.get())
		lr := &liveRun{
			tenant:           tenant,
			runRef:           ref,
			launchID:         launch,
			claim:            Lease{SID: sid, Fence: 1},
			ring:             ring,
			redact:           redact,
			pendingApprovals: []*runApprovalWait{{ref: "apr-oldest-1", requestedAt: clk.get().Add(-2 * time.Minute), expiresAt: clk.get().Add(10 * time.Minute)}},
		}
		m.rt.putLive(lr)
		// It has no process: the module's own stop at the end of the test must not find it.
		t.Cleanup(func() { m.rt.dropLive(tenant, ref) })
		return lr
	}
	attachLiveRing("run-usage-0000", launchA, "osn_ana_preview", "TOP_SECRET_VALUE_999")
	attachLiveRing("run-usage-0001", launchV, "osn_viewer_preview", "VIEWER_SECRET_888")

	// Negative tail returns 400.
	if r := h.do(http.MethodGet, "/v1/m/sessions/cockpit?tail=-1", ana, hdr); r.code != http.StatusBadRequest {
		t.Fatalf("negative tail = %d %s, want 400", r.code, r.raw)
	}

	// Ana gets live_preview (redacted!), diff_stats, context_percent (25%), and pending_approval.
	r := h.do(http.MethodGet, "/v1/m/sessions/cockpit?tail=16", ana, hdr)
	if r.code != http.StatusOK {
		t.Fatalf("Ana GET /cockpit?tail=16 = %d %s", r.code, r.raw)
	}
	if strings.Contains(r.raw, "TOP_SECRET_VALUE_999") {
		t.Fatalf("secret leaked in live_preview: %s", r.raw)
	}
	items := r.body["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("Ana items = %d, want 2", len(items))
	}
	byRef := map[string]map[string]any{}
	for _, raw := range items {
		mItem := raw.(map[string]any)
		byRef[mItem["run_ref"].(string)] = mItem
	}
	card := byRef["run-usage-0000"]
	if card == nil {
		t.Fatalf("missing run-usage-0000 in %v", items)
	}
	lp, ok := card["live_preview"].(map[string]any)
	if !ok || lp["summary_line"] == "" {
		t.Fatalf("expected live_preview on Ana's card: %v", card["live_preview"])
	}
	lines, _ := lp["lines"].([]any)
	if len(lines) == 0 || len(lines) > 16 {
		t.Fatalf("live_preview.lines len = %d, want 1..16", len(lines))
	}
	ds, ok := card["diff_stats"].(map[string]any)
	if !ok || ds["files"] != float64(1) || ds["added"] != float64(3) || ds["removed"] != float64(2) || ds["branch"] != "feat/live-preview" {
		t.Fatalf("unexpected diff_stats: %v", card["diff_stats"])
	}
	if card["context_percent"] != float64(25) {
		t.Fatalf("context_percent = %v, want 25", card["context_percent"])
	}
	pa, ok := card["pending_approval"].(map[string]any)
	if !ok || pa["approval_ref"] != "apr-oldest-1" || pa["requested_at"] == "" || pa["decidable"] != true {
		t.Fatalf("unexpected pending_approval: %v", card["pending_approval"])
	}

	// Launch-approval card: cumulative input_tokens must NOT produce a bogus 100% context_percent,
	// and a launcher's own launch approval must NOT be marked decidable.
	launchCard := byRef["run-usage-0002"]
	if launchCard == nil {
		t.Fatalf("missing run-usage-0002 in %v", items)
	}
	if _, hasPct := launchCard["context_percent"]; hasPct {
		t.Fatalf("cumulative input_tokens without live frame produced bogus context_percent: %v", launchCard["context_percent"])
	}
	lpa, ok := launchCard["pending_approval"].(map[string]any)
	if !ok || lpa["approval_ref"] != "apr-launch-self-1" || lpa["decidable"] != false {
		t.Fatalf("launcher's own launch approval must have decidable=false, got %v", launchCard["pending_approval"])
	}

	// Viewer lacks sessions:output:read -> live_preview, diff_stats, context_percent MUST be omitted.
	vr := h.do(http.MethodGet, "/v1/m/sessions/cockpit?tail=16", viewer, hdr)
	if vr.code != http.StatusOK {
		t.Fatalf("Viewer GET /cockpit?tail=16 = %d %s", vr.code, vr.raw)
	}
	vItems := vr.body["items"].([]any)
	if len(vItems) != 1 {
		t.Fatalf("Viewer items = %d, want 1", len(vItems))
	}
	vCard := vItems[0].(map[string]any)
	for _, field := range []string{"live_preview", "diff_stats", "context_percent"} {
		if _, present := vCard[field]; present {
			t.Errorf("viewer without output:read received forbidden content field %s: %v", field, vCard[field])
		}
	}
}
