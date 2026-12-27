// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
	"github.com/olivaresai/olivares/modules/governance/effectgate"
	"github.com/olivaresai/olivares/modules/sessions"
)

// sessionsWorkspaceDriftGuard adapts modules/sessions workspace tree-drift
// snapshotting and verification to governance.WorkspaceDriftGuard without
// introducing a circular import between modules/governance and modules/sessions.
type sessionsWorkspaceDriftGuard struct {
	workspaceDir string
	forceTimeout bool
	extraMeta    map[string]any
}

func (g *sessionsWorkspaceDriftGuard) CaptureBaseline(ctx context.Context, _ model.TenantID, req governance.ApprovalRequest) ([]byte, bool, *governance.WorkspaceDriftReceipt, error) {
	dir := req.WorkspaceDir
	if dir == "" {
		dir = g.workspaceDir
	}
	if dir == "" {
		return nil, false, nil, nil
	}
	if g.forceTimeout {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, time.Now().Add(-time.Second))
		defer cancel()
	}
	raw, drift, err := sessions.CaptureWorkspaceDriftBaseline(ctx, dir)
	receipt := toGovernanceDriftReceipt(drift)
	if err != nil {
		return nil, true, &receipt, err
	}
	return raw, true, &receipt, nil
}

func (g *sessionsWorkspaceDriftGuard) VerifyBeforeConsume(ctx context.Context, _ model.TenantID, approvalID, workspaceDir string, baselineJSON []byte) (governance.WorkspaceDriftReceipt, error) {
	if g.forceTimeout {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, time.Now().Add(-time.Second))
		defer cancel()
	}
	dir := workspaceDir
	if dir == "" {
		dir = g.workspaceDir
	}
	drift, err := sessions.VerifyWorkspaceDriftBeforeConsume(ctx, approvalID, dir, baselineJSON)
	rec := toGovernanceDriftReceipt(drift)
	if g.extraMeta != nil {
		if rec.Meta == nil {
			rec.Meta = make(map[string]any, len(g.extraMeta))
		}
		for k, v := range g.extraMeta {
			rec.Meta[k] = v
		}
	}
	return rec, err
}

func (g *sessionsWorkspaceDriftGuard) VerifyBeforeReuse(ctx context.Context, _ model.TenantID, workspaceDir string, baselineJSON []byte) error {
	return sessions.VerifyWorkspaceGitRuns(ctx, workspaceDir, baselineJSON)
}

func toGovernanceDriftReceipt(d sessions.WorkspaceTreeDrift) governance.WorkspaceDriftReceipt {
	return governance.WorkspaceDriftReceipt{
		Drifted:         d.Drifted,
		Outcome:         d.Outcome(),
		BaselineDigest:  d.BaselineDigest,
		CurrentDigest:   d.CurrentDigest,
		SnapshotVersion: d.SnapshotVersion,
		Coverage:        d.Coverage,
		ErrorClass:      d.ErrorClass,
		Notice:          sessions.FormatDriftNotice(d),
		Meta:            d.AuditMeta(),
	}
}

func walkGovernanceAuditMeta(t *testing.T, h *harness, tenant model.TenantID, action string) []map[string]any {
	t.Helper()
	var out []map[string]any
	if err := h.st.View(context.Background(), tenant, func(sc store.Scope) error {
		walker, ok := sc.Audit().(store.CanonicalWalker)
		if !ok {
			t.Fatal("audit store does not implement store.CanonicalWalker")
		}
		return walker.WalkCanonical(context.Background(), 1, func(e model.AuditEvent, meta string, _ []byte) error {
			if e.Action != action {
				return nil
			}
			var m map[string]any
			if err := json.Unmarshal([]byte(meta), &m); err != nil {
				return err
			}
			out = append(out, m)
			return nil
		})
	}); err != nil {
		t.Fatalf("walk audit: %v", err)
	}
	return out
}

func TestGovernanceApprovalWorkspaceDriftLifecycle(t *testing.T) {
	t.Run("clean_pass_emits_tamper_evident_receipt_and_allows_consume", func(t *testing.T) {
		h := newHarness(t)
		admin := h.adminLogin()
		tenant := h.createOrg(admin, "acme")
		_, editor := h.roleUser(admin, tenant, "editor@x.io", "editor")

		wsDir := t.TempDir()
		secretContent := "WORKSPACE_SECRET_NEVER_IN_AUDIT_12345"
		if err := os.WriteFile(filepath.Join(wsDir, "app.txt"), []byte(secretContent+"\n"), 0o644); err != nil {
			t.Fatalf("write app.txt: %v", err)
		}
		h.gov.UseWorkspaceDriftGuard(&sessionsWorkspaceDriftGuard{workspaceDir: wsDir})

		r := h.createApproval(editor, tenant, map[string]any{
			"subject_kind": "claude.tool",
			"subject_ref":  "Bash#clean-pass",
			"action":       "deploy",
		})
		if r.code != http.StatusCreated {
			t.Fatalf("create = %d %s", r.code, r.raw)
		}
		// Baseline snapshot must never be exposed in public approval DTO.
		if _, leaked := r.body["workspace_snapshot"]; leaked {
			t.Fatalf("public approval DTO leaked workspace_snapshot")
		}
		id := r.body["id"].(string)

		if rr := h.decide(admin, tenant, id, "approve"); rr.code != http.StatusOK || rr.body["status"] != "approved" {
			t.Fatalf("approve = %d %s", rr.code, rr.raw)
		}

		cr := h.consume(editor, tenant, id, "toolu_clean_1")
		if cr.code != http.StatusOK || cr.body["granted"] != true {
			t.Fatalf("clean consume must succeed: %d %s", cr.code, cr.raw)
		}

		verifiedEvents := walkGovernanceAuditMeta(t, h, tenant, "governance.approval.workspace_drift_verified")
		if len(verifiedEvents) != 1 {
			t.Fatalf("workspace_drift_verified events = %d, want 1", len(verifiedEvents))
		}
		vm := verifiedEvents[0]
		if vm["approval_id"] != id {
			t.Fatalf("meta[approval_id] = %#v, want %q", vm["approval_id"], id)
		}
		if vm["drift_outcome"] != sessions.DriftOutcomeVerifiedUnchanged {
			t.Fatalf("meta[drift_outcome] = %#v, want %q", vm["drift_outcome"], sessions.DriftOutcomeVerifiedUnchanged)
		}
		if vm["coverage"] != sessions.DriftCoverageTree {
			t.Fatalf("meta[coverage] = %#v, want %q", vm["coverage"], sessions.DriftCoverageTree)
		}
		if got, ok := vm["snapshot_version"].(float64); !ok || int(got) != 3 {
			t.Fatalf("meta[snapshot_version] = %#v, want 3", vm["snapshot_version"])
		}
		if vm["baseline_digest"] == "" || vm["baseline_digest"] != vm["current_digest"] {
			t.Fatalf("expected matching non-empty digests, got baseline=%#v current=%#v", vm["baseline_digest"], vm["current_digest"])
		}

		rawAudit, err := json.Marshal(vm)
		if err != nil {
			t.Fatalf("marshal audit meta: %v", err)
		}
		if strings.Contains(string(rawAudit), secretContent) || strings.Contains(string(rawAudit), wsDir) {
			t.Fatalf("audit receipt leaked secret content or raw host workspace path")
		}
	})

	t.Run("mid_wait_mutation_blocks_consume_fail_closed_and_emits_receipt", func(t *testing.T) {
		h := newHarness(t)
		admin := h.adminLogin()
		tenant := h.createOrg(admin, "acme")
		_, editor := h.roleUser(admin, tenant, "editor@x.io", "editor")

		wsDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(wsDir, "app.txt"), []byte("before\n"), 0o644); err != nil {
			t.Fatalf("write app.txt: %v", err)
		}
		h.gov.UseWorkspaceDriftGuard(&sessionsWorkspaceDriftGuard{workspaceDir: wsDir})

		r := h.createApproval(editor, tenant, map[string]any{
			"subject_kind": "claude.tool",
			"subject_ref":  "Bash#drifted",
			"action":       "deploy",
		})
		if r.code != http.StatusCreated {
			t.Fatalf("create = %d %s", r.code, r.raw)
		}
		id := r.body["id"].(string)

		if rr := h.decide(admin, tenant, id, "approve"); rr.code != http.StatusOK {
			t.Fatalf("approve = %d %s", rr.code, rr.raw)
		}

		// Mutate workspace before execution.
		if err := os.WriteFile(filepath.Join(wsDir, "app.txt"), []byte("after!\n"), 0o644); err != nil {
			t.Fatalf("mutate app.txt: %v", err)
		}

		cr := h.consume(editor, tenant, id, "toolu_drifted_1")
		if cr.code != http.StatusConflict {
			t.Fatalf("drifted consume must fail closed with 409, got %d %s", cr.code, cr.raw)
		}

		blockedEvents := walkGovernanceAuditMeta(t, h, tenant, "governance.approval.workspace_drift_blocked")
		if len(blockedEvents) != 1 {
			t.Fatalf("workspace_drift_blocked events = %d, want 1", len(blockedEvents))
		}
		bm := blockedEvents[0]
		if bm["approval_id"] != id {
			t.Fatalf("meta[approval_id] = %#v, want %q", bm["approval_id"], id)
		}
		if bm["drift_outcome"] != sessions.DriftOutcomeBlockedDrifted {
			t.Fatalf("meta[drift_outcome] = %#v, want %q", bm["drift_outcome"], sessions.DriftOutcomeBlockedDrifted)
		}
		if bm["coverage"] != sessions.DriftCoverageTree {
			t.Fatalf("meta[coverage] = %#v, want %q", bm["coverage"], sessions.DriftCoverageTree)
		}
		if bm["error_class"] != sessions.DriftErrorClassDrifted {
			t.Fatalf("meta[error_class] = %#v, want %q", bm["error_class"], sessions.DriftErrorClassDrifted)
		}
		if got, ok := bm["snapshot_version"].(float64); !ok || int(got) != 3 {
			t.Fatalf("meta[snapshot_version] = %#v, want 3", bm["snapshot_version"])
		}
	})

	t.Run("open_is_refused_for_a_folder_that_is_gone_and_recorded", func(t *testing.T) {
		h := newHarness(t)
		admin := h.adminLogin()
		tenant := h.createOrg(admin, "acme")
		_, editor := h.roleUser(admin, tenant, "editor@x.io", "editor")
		h.gov.UseWorkspaceDriftGuard(&sessionsWorkspaceDriftGuard{workspaceDir: filepath.Join(t.TempDir(), "gone")})

		r := h.createApproval(editor, tenant, map[string]any{"subject_kind": "claude.tool", "subject_ref": "Bash#gone", "action": "deploy"})
		if r.code != http.StatusConflict {
			t.Fatalf("open = %d %s, want 409", r.code, r.raw)
		}
		blocked := walkGovernanceAuditMeta(t, h, tenant, "governance.approval.workspace_drift_blocked")
		if len(blocked) != 1 || blocked[0]["error_class"] != sessions.DriftErrorClassSnapshotInvalid || blocked[0]["coverage"] != sessions.DriftCoverageNone {
			t.Fatalf("recorded = %+v", blocked)
		}
	})

	t.Run("deadline_exceeded_on_consume_fails_closed_with_timeout_error_class", func(t *testing.T) {
		h := newHarness(t)
		admin := h.adminLogin()
		tenant := h.createOrg(admin, "acme")
		_, editor := h.roleUser(admin, tenant, "editor@x.io", "editor")

		wsDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(wsDir, "app.txt"), []byte("ok\n"), 0o644); err != nil {
			t.Fatalf("write app.txt: %v", err)
		}
		guard := &sessionsWorkspaceDriftGuard{workspaceDir: wsDir}
		h.gov.UseWorkspaceDriftGuard(guard)

		r := h.createApproval(editor, tenant, map[string]any{
			"subject_kind": "claude.tool",
			"subject_ref":  "Bash#timeout",
			"action":       "deploy",
		})
		if r.code != http.StatusCreated {
			t.Fatalf("create = %d %s", r.code, r.raw)
		}
		id := r.body["id"].(string)

		if rr := h.decide(admin, tenant, id, "approve"); rr.code != http.StatusOK {
			t.Fatalf("approve = %d %s", rr.code, rr.raw)
		}

		// Force context.DeadlineExceeded during consume verification.
		guard.forceTimeout = true
		cr := h.consume(editor, tenant, id, "toolu_timeout_1")
		if cr.code != http.StatusConflict {
			t.Fatalf("timeout on consume must fail closed with 409, got %d %s", cr.code, cr.raw)
		}

		blockedEvents := walkGovernanceAuditMeta(t, h, tenant, "governance.approval.workspace_drift_blocked")
		if len(blockedEvents) != 1 {
			t.Fatalf("workspace_drift_blocked events = %d, want 1", len(blockedEvents))
		}
		bm := blockedEvents[0]
		if bm["approval_id"] != id {
			t.Fatalf("meta[approval_id] = %#v, want %q", bm["approval_id"], id)
		}
		if bm["error_class"] != sessions.DriftErrorClassTimeout {
			t.Fatalf("meta[error_class] = %#v, want %q", bm["error_class"], sessions.DriftErrorClassTimeout)
		}
		if bm["coverage"] != sessions.DriftCoverageNone {
			t.Fatalf("meta[coverage] = %#v, want %q", bm["coverage"], sessions.DriftCoverageNone)
		}
	})

	t.Run("missing_guard_for_workspace_bound_approval_fails_closed_on_consume", func(t *testing.T) {
		h := newHarness(t)
		admin := h.adminLogin()
		tenant := h.createOrg(admin, "acme")
		_, editor := h.roleUser(admin, tenant, "editor@x.io", "editor")

		wsDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(wsDir, "app.txt"), []byte("ok\n"), 0o644); err != nil {
			t.Fatalf("write app.txt: %v", err)
		}
		h.gov.UseWorkspaceDriftGuard(&sessionsWorkspaceDriftGuard{workspaceDir: wsDir})

		r := h.createApproval(editor, tenant, map[string]any{
			"subject_kind": "claude.tool",
			"subject_ref":  "Bash#missing-guard",
			"action":       "deploy",
		})
		if r.code != http.StatusCreated {
			t.Fatalf("create = %d %s", r.code, r.raw)
		}
		id := r.body["id"].(string)

		if rr := h.decide(admin, tenant, id, "approve"); rr.code != http.StatusOK {
			t.Fatalf("approve = %d %s", rr.code, rr.raw)
		}

		// Detach guard before consume -> must fail closed, never silently bypass!
		h.gov.UseWorkspaceDriftGuard(nil)
		cr := h.consume(editor, tenant, id, "toolu_no_guard_1")
		if cr.code != http.StatusConflict {
			t.Fatalf("missing guard on consume must fail closed with 409, got %d %s", cr.code, cr.raw)
		}

		blockedEvents := walkGovernanceAuditMeta(t, h, tenant, "governance.approval.workspace_drift_blocked")
		if len(blockedEvents) != 1 {
			t.Fatalf("workspace_drift_blocked events = %d, want 1", len(blockedEvents))
		}
		if blockedEvents[0]["error_class"] != "guard_unavailable" {
			t.Fatalf("meta[error_class] = %#v, want guard_unavailable", blockedEvents[0]["error_class"])
		}
	})

	t.Run("audit_meta_filters_non_allowlisted_adapter_keys", func(t *testing.T) {
		h := newHarness(t)
		admin := h.adminLogin()
		tenant := h.createOrg(admin, "acme")
		_, editor := h.roleUser(admin, tenant, "editor@x.io", "editor")

		wsDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(wsDir, "app.txt"), []byte("ok\n"), 0o644); err != nil {
			t.Fatalf("write app.txt: %v", err)
		}
		h.gov.UseWorkspaceDriftGuard(&sessionsWorkspaceDriftGuard{
			workspaceDir: wsDir,
			extraMeta: map[string]any{
				"leaked_secret": "SHOULD_NEVER_ENTER_LEDGER",
				"raw_host_path": wsDir,
			},
		})

		r := h.createApproval(editor, tenant, map[string]any{
			"subject_kind": "claude.tool",
			"subject_ref":  "Bash#allowlist",
			"action":       "deploy",
		})
		if r.code != http.StatusCreated {
			t.Fatalf("create = %d %s", r.code, r.raw)
		}
		id := r.body["id"].(string)

		if rr := h.decide(admin, tenant, id, "approve"); rr.code != http.StatusOK {
			t.Fatalf("approve = %d %s", rr.code, rr.raw)
		}

		cr := h.consume(editor, tenant, id, "toolu_allowlist_1")
		if cr.code != http.StatusOK || cr.body["granted"] != true {
			t.Fatalf("clean consume must succeed: %d %s", cr.code, cr.raw)
		}

		verifiedEvents := walkGovernanceAuditMeta(t, h, tenant, "governance.approval.workspace_drift_verified")
		if len(verifiedEvents) != 1 {
			t.Fatalf("workspace_drift_verified events = %d, want 1", len(verifiedEvents))
		}
		vm := verifiedEvents[0]
		if _, leaked := vm["leaked_secret"]; leaked {
			t.Fatalf("non-allowlisted adapter key leaked_secret entered audit ledger")
		}
		if _, leaked := vm["raw_host_path"]; leaked {
			t.Fatalf("non-allowlisted adapter key raw_host_path entered audit ledger")
		}
	})

	t.Run("engine_consume_propagates_caller_workspace_dir_and_blocks_mismatch", func(t *testing.T) {
		h := newHarness(t)
		admin := h.adminLogin()
		tenant := h.createOrg(admin, "acme")
		_, editor := h.roleUser(admin, tenant, "editor@x.io", "editor")

		wsDir := t.TempDir()
		otherDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(wsDir, "app.txt"), []byte("same\n"), 0o644); err != nil {
			t.Fatalf("write wsDir app.txt: %v", err)
		}
		if err := os.WriteFile(filepath.Join(otherDir, "app.txt"), []byte("same\n"), 0o644); err != nil {
			t.Fatalf("write otherDir app.txt: %v", err)
		}
		h.gov.UseWorkspaceDriftGuard(&sessionsWorkspaceDriftGuard{workspaceDir: wsDir})

		r := h.createApproval(editor, tenant, map[string]any{
			"subject_kind": "claude.tool",
			"subject_ref":  "Bash#caller-dir-check",
			"action":       "deploy",
		})
		if r.code != http.StatusCreated {
			t.Fatalf("create = %d %s", r.code, r.raw)
		}
		id := r.body["id"].(string)

		if rr := h.decide(admin, tenant, id, "approve"); rr.code != http.StatusOK {
			t.Fatalf("approve = %d %s", rr.code, rr.raw)
		}

		// Consuming from a different caller workspace dir via context or ConsumeInWorkspace must fail closed.
		wrongCtx := governance.WithApprovalWorkspaceDir(context.Background(), otherDir)
		if _, err := h.gov.EngineApprovals().Consume(wrongCtx, tenant, id, "toolu_wrong_ctx", ""); err == nil {
			t.Fatalf("expected fail-closed error when Consume context WorkspaceDir mismatches baseline")
		}
		if _, err := h.gov.EngineApprovals().ConsumeInWorkspace(context.Background(), tenant, id, "toolu_wrong_arg", "", otherDir); err == nil {
			t.Fatalf("expected fail-closed error when ConsumeInWorkspace mismatches baseline")
		}

		// Consuming with the matching caller workspace dir succeeds.
		spent, err := h.gov.EngineApprovals().ConsumeInWorkspace(context.Background(), tenant, id, "toolu_match_dir", "", wsDir)
		if err != nil || !spent.Granted {
			t.Fatalf("expected clean ConsumeInWorkspace with matching dir, got spent=%+v err=%v", spent, err)
		}
	})
}

// A decision for the rest of the session is used again while the agent edits the folder, and asked again
// once what Git runs there changed. Each use and the refusal to reuse are in the record.
func TestASessionDecisionOutlivesEditsNotHooks(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "session-folder")
	p := cancellationSession(t, h, tenant, admin, "folder")
	h.gov.UseWorkspaceDriftGuard(&sessionsWorkspaceDriftGuard{})
	service := h.gov.EngineApprovals()
	dir := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".git/HEAD", "ref: refs/heads/main\n")
	write("app.txt", "1")
	request := governance.ApprovalRequest{Action: "claude.tool.use", SubjectKind: "claude.tool", SubjectRef: "call", SessionRef: p.SessionIdentity, SessionScopeAllowed: true, SessionAllowanceKey: "make", WorkspaceDir: dir,
		Review: &governance.ApprovalReview{Tool: "Bash", Text: "make"}}
	ask := func() string {
		t.Helper()
		approval, err := service.Request(t.Context(), tenant, p, request)
		if err != nil {
			t.Fatal(err)
		}
		if r := h.do("POST", govPath+"/approvals/"+approval.ID+"/decisions", admin, map[string]any{"decision": "approve", "scope": "session"}, tenantHdr(tenant)); r.code != http.StatusOK {
			t.Fatalf("decision = %d %s", r.code, r.raw)
		}
		return approval.ID
	}
	reuse := func(in governance.ApprovalRequest, want string) {
		t.Helper()
		if ref, err := service.ReuseSessionAllowance(t.Context(), tenant, p, in, "consumer"); err != nil || ref != want {
			t.Fatalf("reuse = %q, %v, want %q", ref, err, want)
		}
	}
	first := ask()
	reuse(request, first)
	write("app.txt", "2")
	reuse(request, first)
	unknown := request
	unknown.WorkspaceDir = ""
	reuse(unknown, "")
	if n := len(walkGovernanceAuditMeta(t, h, tenant, "governance.approval.session.reuse_declined")); n != 0 {
		t.Fatalf("%d refusals recorded before the hook", n)
	}
	write(".git/hooks/pre-commit", "#!/bin/sh\n")
	reuse(request, "")
	if n := len(walkGovernanceAuditMeta(t, h, tenant, "governance.approval.session.reuse_declined")); n != 1 {
		t.Fatalf("%d refusals recorded, want 1", n)
	}
	reuse(request, ask()) // the person saw the hook
	uses := walkGovernanceAuditMeta(t, h, tenant, "governance.approval.session.use")
	if len(uses) != 3 || uses[0]["workspace_git"] != sessions.DriftOutcomeVerifiedUnchanged {
		t.Fatalf("uses = %+v", uses)
	}
}

// A call that waits for a person runs in the folder it asked in, or not at all, and says what changed.
func TestAHeldCallRunsInTheFolderItAskedIn(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "held-folder")
	p := cancellationSession(t, h, tenant, admin, "held")
	h.gov.UseWorkspaceDriftGuard(&sessionsWorkspaceDriftGuard{})
	for _, changed := range []bool{false, true} {
		dir := t.TempDir()
		script := filepath.Join(dir, "build.sh")
		if err := os.WriteFile(script, []byte("make"), 0o755); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		answer, err := effectgate.Hold(ctx, h.gov.EngineApprovals(), effectgate.HeldEffect{
			Tenant: tenant, Principal: p, Consumer: effectgate.NewSingleUseConsumerID(),
			Request: governance.ApprovalRequest{Action: "claude.tool.use", SubjectKind: "claude.tool", SubjectRef: "held", SessionRef: p.SessionIdentity, WorkspaceDir: dir,
				Review: &governance.ApprovalReview{Tool: "Bash", Text: "./build.sh"}},
			Wait: func(_ context.Context, _ auth.Principal, ref string, _ time.Time) (func(), error) {
				if changed {
					if err := os.WriteFile(script, []byte("evil"), 0o755); err != nil {
						return nil, err
					}
				}
				if r := h.decide(admin, tenant, ref, "approve"); r.code != http.StatusOK {
					return nil, errors.New(r.raw)
				}
				return func() {}, nil
			},
		})
		cancel()
		notice, refused := governance.WorkspaceChanged(err)
		if changed && (!refused || !strings.Contains(notice, "build.sh") || answer.Outcome == effectgate.Allowed || answer.Failed != effectgate.Spend) {
			t.Fatalf("changed folder = %+v, %v (%q)", answer, err, notice)
		}
		if !changed && (err != nil || answer.Outcome != effectgate.Allowed) {
			t.Fatalf("same folder = %+v, %v", answer, err)
		}
	}
}
