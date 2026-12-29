// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type stubModelAccess struct {
	allow func(modelRef string) bool
}

func (s stubModelAccess) MayRunModel(_ context.Context, _ model.TenantID, _ auth.Principal, modelRef string) (bool, error) {
	return s.allow(modelRef), nil
}

type switchApprovalGate struct {
	mu           sync.Mutex
	approvalRef  string
	require      bool
	status       string
	statuses     map[string]string
	lastIntent   LaunchIntent
	dryRunCalled bool
}

func (g *switchApprovalGate) Authorize(_ context.Context, _ model.TenantID, intent LaunchIntent) (LaunchDecision, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.lastIntent = intent
	if intent.DryRun {
		g.dryRunCalled = true
	}
	if g.require {
		ref := g.approvalRef
		if intent.DryRun {
			ref = ""
		}
		return LaunchDecision{Allowed: false, DeniedStatus: http.StatusAccepted, ApprovalRef: ref, Reason: "human approval required"}, nil
	}
	return LaunchDecision{Allowed: true}, nil
}

func (g *switchApprovalGate) ApprovalStatus(_ context.Context, _ model.TenantID, _ LaunchIntent, ref string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.statuses != nil {
		if st, ok := g.statuses[ref]; ok {
			return st, nil
		}
	}
	if ref != g.approvalRef {
		return "not_found", nil
	}
	if g.status != "" {
		return g.status, nil
	}
	if !g.require {
		return "approved", nil
	}
	return "pending", nil
}

func (g *switchApprovalGate) setState(require bool, status string) {
	g.mu.Lock()
	g.require = require
	g.status = status
	g.mu.Unlock()
}

func (g *switchApprovalGate) setApproval(ref string, require bool, status string) {
	g.mu.Lock()
	if g.statuses == nil {
		g.statuses = map[string]string{}
	}
	g.approvalRef = ref
	g.require = require
	g.status = status
	g.statuses[ref] = status
	g.mu.Unlock()
}

type failingBudgetFacts struct {
	err error
}

func (f failingBudgetFacts) UserNames(context.Context, model.TenantID, []string) (map[string]string, error) {
	return nil, nil
}
func (f failingBudgetFacts) ApprovedActions(context.Context, model.TenantID, []string) (map[string]int64, error) {
	return nil, nil
}
func (f failingBudgetFacts) BudgetLimits(context.Context, model.TenantID, []SessionBudgetSubject) (map[string]SessionBudgetLimit, error) {
	return nil, f.err
}

// TestSwitchDryRunAndTier1ClaudeHotModelSwitch verifies:
//   - dry_run: true previews mode_applied ("live_hot" for Claude model-only, "in_place_relaunch"
//     for Claude effort or cross-account) without mutating the run.
//   - Live Claude model switch resolves aliases ("opus" -> exact model ID), sends
//     engine-authored control_request set_model, awaits control_response, updates model_ref,
//     seals sessions.run.switched, and keeps raw user /input control_request blocked.
//   - Full launch governance (LaunchGate approval requirement on model change) blocks
//     live_hot rather than bypassing model-bound human approval.
func TestSwitchDryRunAndTier1ClaudeHotModelSwitch(t *testing.T) {
	f := newMoveFixture(t)

	// 1. dry_run for Claude model-only -> live_hot, allowed=true, no mutation. The model is not
	// the one that the session runs already (a launch without a model takes the default).
	before, err := f.m.getRun(t.Context(), f.tenant, f.runRef)
	if err != nil || before.ModelRef == claudeModelID("sonnet") {
		t.Fatalf("model_ref before the dry_run = %q (err=%v), want another model than the one asked for", before.ModelRef, err)
	}
	dryModel := f.post(t, "switch", map[string]any{"model": "sonnet", "dry_run": true})
	if dryModel.code != http.StatusOK || dryModel.body["mode_applied"] != switchModeLiveHot || dryModel.body["allowed"] != true || dryModel.body["dry_run"] != true {
		t.Fatalf("dry_run model switch = %d %s", dryModel.code, dryModel.raw)
	}
	if cur, err := f.m.getRun(t.Context(), f.tenant, f.runRef); err != nil || cur.ModelRef != before.ModelRef {
		t.Fatalf("dry_run mutated model_ref: %q -> %q (err=%v)", before.ModelRef, cur.ModelRef, err)
	}

	// 2. dry_run for Claude effort -> in_place_relaunch (not live_hot).
	dryEffort := f.post(t, "switch", map[string]any{"effort": "high", "dry_run": true})
	if dryEffort.code != http.StatusOK || dryEffort.body["mode_applied"] != switchModeInPlaceRelaunch || dryEffort.body["allowed"] != true {
		t.Fatalf("dry_run effort switch = %d %s, want in_place_relaunch allowed=true", dryEffort.code, dryEffort.raw)
	}

	// 3. LaunchGate requiring human approval on model switch blocks live_hot (no bypass!).
	f.m.rt.LaunchGate = &switchApprovalGate{approvalRef: "apr-model-switch", require: true}
	blockedHot := f.post(t, "switch", map[string]any{"model": "opus"})
	if blockedHot.code != http.StatusConflict || !strings.Contains(blockedHot.raw, "approval") {
		t.Fatalf("live_hot under approval-requiring LaunchGate = %d %s, want 409 approval_required", blockedHot.code, blockedHot.raw)
	}
	f.m.rt.LaunchGate = allowLaunchGate{}

	// 4. Real Tier 1 live_hot Claude model switch with alias "opus": must resolve to exact ID.
	proc := f.fr.lastProc()
	gotModelCh := make(chan string, 1)
	go func() {
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			proc.mu.Lock()
			sent := append([][]byte(nil), proc.sent...)
			proc.mu.Unlock()
			for _, line := range sent {
				var req struct {
					Type      string `json:"type"`
					RequestID string `json:"request_id"`
					Request   struct {
						Subtype string `json:"subtype"`
						Model   string `json:"model"`
					} `json:"request"`
				}
				if json.Unmarshal(line, &req) == nil && req.Type == "control_request" && req.Request.Subtype == "set_model" {
					gotModelCh <- req.Request.Model
					resp := `{"type":"control_response","response":{"subtype":"success","request_id":"` + req.RequestID + `"}}`
					proc.out <- OutputFrame{Stream: streamStdout, Data: []byte(resp)}
					return
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()

	sw := f.post(t, "switch", map[string]any{"model": "opus"})
	if sw.code != http.StatusOK || sw.body["mode_applied"] != switchModeLiveHot || sw.body["allowed"] != true {
		t.Fatalf("live_hot switch = %d %s", sw.code, sw.raw)
	}
	wantExact := claudeModelID("opus")
	if sentModel := <-gotModelCh; sentModel != wantExact {
		t.Fatalf("set_model sent %q, want resolved exact id %q", sentModel, wantExact)
	}
	updated, err := f.m.getRun(t.Context(), f.tenant, f.runRef)
	if err != nil || updated.ModelRef != wantExact {
		t.Fatalf("model_ref after live_hot switch = %q (err=%v), want %q", updated.ModelRef, err, wantExact)
	}

	// Verify sealed audit event sessions.run.switched was recorded.
	foundAudit := false
	if err := f.h.st.View(t.Context(), f.tenant, func(sc store.Scope) error {
		return sc.Audit().Walk(t.Context(), 0, func(ev model.AuditEvent) error {
			if ev.Action == auditRunSwitched {
				foundAudit = true
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if !foundAudit {
		t.Fatal("expected sealed audit event sessions.run.switched")
	}

	// Raw user /input control_request remains strictly blocked by controlFrame!
	rawCtrl := f.post(t, "input", map[string]any{"line": `{"type":"control_request","request_id":"evil","request":{"subtype":"set_model","model":"evil-model"}}`})
	if rawCtrl.code != http.StatusBadRequest {
		t.Fatalf("raw user control_request via /input = %d %s, want 400", rawCtrl.code, rawCtrl.raw)
	}
}

// TestSwitchTier2RelaunchPreValidationAndUsageLimit verifies:
//   - Invalid effort ("bogus") is refused in both dry_run and execution BEFORE stopping.
//   - Valid Tier 2 in-place relaunch (Claude effort change and cross-account move+resume)
//     stops, relaunches with the new effort/profile, and atomically seals sessions.run.switched.
//   - Switching profile while held by a usage/quota limit is allowed (not blocked by queueHold).
func TestSwitchTier2RelaunchPreValidationAndUsageLimit(t *testing.T) {
	f := newMoveFixture(t)
	// Mark the first turn settled so the live session is idle and ready for Tier 2 relaunch.
	f.fr.lastProc().out <- OutputFrame{Stream: streamStdout, Data: []byte(`{"type":"result","subtype":"success"}`)}
	lr, _ := f.m.rt.getLive(f.tenant, f.runRef)
	waitFor(t, "settled turn", lr.waitingForInput)

	// 1. Invalid effort refuses dry_run AND execution with 400 WITHOUT stopping the live run.
	dryBogus := f.post(t, "switch", map[string]any{"effort": "bogus", "dry_run": true})
	if dryBogus.code != http.StatusOK || dryBogus.body["allowed"] != false {
		t.Fatalf("dry_run bogus effort = %d %s, want 200 allowed=false", dryBogus.code, dryBogus.raw)
	}
	realBogus := f.post(t, "switch", map[string]any{"effort": "bogus"})
	if realBogus.code != http.StatusBadRequest {
		t.Fatalf("real bogus effort = %d %s, want 400", realBogus.code, realBogus.raw)
	}
	if stillLive, _ := f.m.getRun(t.Context(), f.tenant, f.runRef); stillLive.State != stateRunning && stillLive.State != stateIdle {
		t.Fatalf("bogus effort stopped the running session: state=%q", stillLive.State)
	}

	// 2. Active usage/quota limit hold MUST still allow switching account via Tier 2.
	futureReset := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	setRunColumn(t, f, colRunUsageLimit, `{"kind":"usage_limit","resets_at":"`+futureReset+`"}`)
	sw := f.post(t, "switch", map[string]any{"provider_profile_ref": f.b, "effort": "high"})
	if sw.code != http.StatusOK || sw.body["mode_applied"] != switchModeInPlaceRelaunch || sw.body["allowed"] != true {
		t.Fatalf("Tier 2 cross-account+effort switch under usage limit = %d %s, want 200 in_place_relaunch", sw.code, sw.raw)
	}
	after, err := f.m.getRun(t.Context(), f.tenant, f.runRef)
	if err != nil || after.ProviderProfileRef != f.b || after.Effort != "high" || after.State != stateRunning {
		t.Fatalf("after Tier 2 switch: profile=%q effort=%q state=%q (err=%v)", after.ProviderProfileRef, after.Effort, after.State, err)
	}
	foundAudit := false
	if err := f.h.st.View(t.Context(), f.tenant, func(sc store.Scope) error {
		return sc.Audit().Walk(t.Context(), 0, func(ev model.AuditEvent) error {
			if ev.Action == auditRunSwitched {
				foundAudit = true
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if !foundAudit {
		t.Fatal("expected atomic sessions.run.switched audit on Tier 2 relaunch")
	}
}

// TestSwitchWorkBoundDryRunAndExecutionAgree verifies that a work-bound session refuses
// Tier 2 in-place relaunch in BOTH dry_run and real execution BEFORE stopping the process,
// never stranding a stopped work-bound session.
func TestSwitchWorkBoundDryRunAndExecutionAgree(t *testing.T) {
	f := newMoveFixture(t)
	f.fr.lastProc().out <- OutputFrame{Stream: streamStdout, Data: []byte(`{"type":"result","subtype":"success"}`)}
	lr, _ := f.m.rt.getLive(f.tenant, f.runRef)
	waitFor(t, "settled turn", lr.waitingForInput)

	// Stamp a work binding onto the run row.
	setRunColumn(t, f, colRunWorkItemID, model.NewID().String())
	setRunColumn(t, f, colRunWorkLeaseFence, int64(7))
	setRunColumn(t, f, colRunWorkDispatchKey, "disp-work-switch")
	setRunColumn(t, f, colRunWorkOwnerEpoch, int64(1))
	setRunColumn(t, f, colRunWorkLaunchSpecHash, "hash-work-switch")

	// Stale fence refuses live_hot with stale_fence.
	stale := f.post(t, "switch", map[string]any{"model": "claude-opus-5-5", "work_lease_fence": 3, "dry_run": true})
	if stale.code != http.StatusOK || stale.body["allowed"] != false || stale.body["refusal_code"] != "stale_fence" {
		t.Fatalf("stale fence dry_run = %d %s, want allowed=false stale_fence", stale.code, stale.raw)
	}

	// Tier 2 effort change on work-bound run refuses BEFORE stopping in BOTH dry_run and execution.
	dryT2 := f.post(t, "switch", map[string]any{"effort": "high", "work_lease_fence": 7, "dry_run": true})
	if dryT2.code != http.StatusOK || dryT2.body["allowed"] != false || dryT2.body["refusal_code"] != "work_bound_relaunch_unsupported" {
		t.Fatalf("work-bound Tier 2 dry_run = %d %s, want allowed=false work_bound_relaunch_unsupported", dryT2.code, dryT2.raw)
	}
	realT2 := f.post(t, "switch", map[string]any{"effort": "high", "work_lease_fence": 7})
	if realT2.code != http.StatusConflict {
		t.Fatalf("work-bound Tier 2 execution = %d %s, want 409", realT2.code, realT2.raw)
	}
	if cur, _ := f.m.getRun(t.Context(), f.tenant, f.runRef); cur.State != stateRunning && cur.State != stateIdle {
		t.Fatalf("work-bound Tier 2 switch killed the live session: state=%q", cur.State)
	}
}

// TestSwitchDryRunWritesZeroDiskFiles verifies that dry_run: true on a shared target profile
// never creates private home directories or files on disk.
func TestSwitchDryRunWritesZeroDiskFiles(t *testing.T) {
	vault := newFakeVault()
	f := newMoveFixture(t, WithProviderSecretVault(vault))
	f.fr.lastProc().out <- OutputFrame{Stream: streamStdout, Data: []byte(`{"type":"result","subtype":"success"}`)}
	lr, _ := f.m.rt.getLive(f.tenant, f.runRef)
	waitFor(t, "settled turn", lr.waitingForInput)

	sharedUserHome := filepath.Join(t.TempDir(), "shared-user-home")
	sharedConfigHome := filepath.Join(t.TempDir(), "shared-config-home")
	if err := os.MkdirAll(sharedUserHome, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sharedConfigHome, 0o700); err != nil {
		t.Fatal(err)
	}
	rec := mustCreateRecord(t, f.m, f.tenant, CreateProviderRecordInput{
		Kind: ProviderKindAnthropic, DisplayName: "Shared Key", APIKey: testProviderKey,
	})
	sharedProf, err := f.m.CreateProfile(t.Context(), f.tenant, CreateProfileInput{
		Driver:            providerDriverClaude,
		DisplayName:       "Shared Claude Profile",
		AuthSource:        AuthSourceManagedInjection,
		ProviderRecordRef: rec.Ref,
		ConfigHome:        sharedConfigHome,
		UserHome:          sharedUserHome,
	})
	if err != nil {
		t.Fatalf("create shared profile: %v", err)
	}

	// Saving the profile already made the folder of its people's homes (namePersonsRootOf).
	onDisk := func() []string {
		t.Helper()
		var paths []string
		for _, home := range []string{sharedUserHome, sharedConfigHome} {
			if err := filepath.WalkDir(home, func(path string, _ os.DirEntry, err error) error {
				paths = append(paths, path)
				return err
			}); err != nil {
				t.Fatal(err)
			}
		}
		return paths
	}
	before := onDisk()
	dry := f.post(t, "switch", map[string]any{"provider_profile_ref": sharedProf.Ref, "dry_run": true})
	if dry.code != http.StatusOK || dry.body["dry_run"] != true || dry.body["allowed"] != true {
		t.Fatalf("dry_run on shared profile = %d %s", dry.code, dry.raw)
	}
	if after := onDisk(); !slices.Equal(before, after) {
		t.Fatalf("dry_run changed what is on disk: %q -> %q", before, after)
	}
}

// TestSwitchGovernanceGates verifies launcher-only ownership (404), provider_model_access (403),
// data-class ceiling (403), cost cap (409), fail-closed BudgetLimits (503), and refuseSecretBearing (409).
func TestSwitchGovernanceGates(t *testing.T) {
	f := newMoveFixture(t)

	// 1. Non-launcher (even admin under Business oversight) gets concealed 404.
	f.m.rt.SteerOthers = steerOthersLicensed
	otherAdmin := f.h.userToken(f.admin, f.tenant, "other-switch-admin@test.io", auth.RoleAdmin)
	if r := f.h.doJSON(http.MethodPost, "/v1/m/sessions/runs/"+f.runRef+"/switch", otherAdmin, map[string]any{"model": "claude-opus-5-6"}, f.hdr); r.code != http.StatusNotFound {
		t.Fatalf("non-launcher admin switch = %d %s, want 404", r.code, r.raw)
	}

	// 2. provider_model_access refusal: 403 on real switch, allowed=false on dry_run.
	f.m.rt.ModelAccess = stubModelAccess{allow: func(modelRef string) bool { return modelRef != "forbidden-model" }}
	dryDenied := f.post(t, "switch", map[string]any{"model": "forbidden-model", "dry_run": true})
	if dryDenied.code != http.StatusOK || dryDenied.body["allowed"] != false || dryDenied.body["refusal_reason"] == "" {
		t.Fatalf("dry_run denied model = %d %s", dryDenied.code, dryDenied.raw)
	}
	realDenied := f.post(t, "switch", map[string]any{"model": "forbidden-model"})
	if realDenied.code != http.StatusForbidden {
		t.Fatalf("denied model switch = %d %s, want 403", realDenied.code, realDenied.raw)
	}
	f.m.rt.ModelAccess = nil

	// 3. refuseSecretBearing on cross-account switch -> 409 (and dry_run allowed=false).
	setRunColumn(t, f, colRunSecretEnv, `[{"env":"MY_SECRET","secret":"env/my-secret"}]`)
	drySec := f.post(t, "switch", map[string]any{"provider_profile_ref": f.b, "dry_run": true})
	if drySec.code != http.StatusOK || drySec.body["allowed"] != false || !strings.Contains(drySec.raw, "secret") {
		t.Fatalf("dry_run secret-bearing cross-account = %d %s", drySec.code, drySec.raw)
	}
	realSec := f.post(t, "switch", map[string]any{"provider_profile_ref": f.b})
	if realSec.code != http.StatusConflict {
		t.Fatalf("secret-bearing cross-account switch = %d %s, want 409", realSec.code, realSec.raw)
	}
	setRunColumn(t, f, colRunSecretEnv, "")

	// 4. Cost cap reached -> 409.
	setRunColumn(t, f, colRunCostCap, int64(1000))
	setRunColumn(t, f, colRunCostMicroUSD, int64(1000))
	if r := f.post(t, "switch", map[string]any{"model": "claude-opus-5-6"}); r.code != http.StatusConflict {
		t.Fatalf("cost-cap reached switch = %d %s, want 409", r.code, r.raw)
	}
	setRunColumn(t, f, colRunCostCap, int64(0))

	// 5. BudgetLimits error fails closed (503) instead of allowing switch.
	f.m.rt.SessionFacts = failingBudgetFacts{err: errors.New("finops down")}
	if r := f.post(t, "switch", map[string]any{"model": "claude-opus-5-6"}); r.code != http.StatusServiceUnavailable {
		t.Fatalf("BudgetLimits error switch = %d %s, want 503 fail-closed", r.code, r.raw)
	}
	f.m.rt.SessionFacts = nil

	// 6. Data-class ceiling: workspace "confidential" cannot switch to profile max_data_class "public".
	ws := f.h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", f.admin, map[string]any{
		"name": "confidential-ws", "root_path": t.TempDir(), "data_class": "confidential",
	}, f.hdr)
	if ws.code != http.StatusCreated {
		t.Fatalf("create workspace = %d %s", ws.code, ws.raw)
	}
	setRunColumn(t, f, colWorkspaceRef, ws.body["workspace_ref"].(string))
	if err := f.h.st.Mutate(t.Context(), f.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(providerProfileKind)
		if err != nil {
			return err
		}
		rows, _, err := repo.List(t.Context(), model.Query{Filters: []model.Filter{eq(colPPRef, f.b)}, Limit: 1})
		if err != nil || len(rows) == 0 {
			return err
		}
		rows[0][colPPMaxDataClass] = "public"
		_, err = repo.Update(t.Context(), rows[0])
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if r := f.post(t, "switch", map[string]any{"provider_profile_ref": f.b}); r.code != http.StatusForbidden {
		t.Fatalf("data-class ceiling switch = %d %s, want 403", r.code, r.raw)
	}
}

// TestCodexLiveSettingsNextTurnModelAndEffort verifies that codexSession implements
// LiveSettingsSession, does NOT mutate s.model during an in-flight turn (preserving accurate
// metering), and sends the switched model/effort on the next turn/start.
func TestCodexLiveSettingsNextTurnModelAndEffort(t *testing.T) {
	var sent []map[string]any
	s := (codexDriver{}).OpenSession(DriverSessionConfig{
		Effort: "medium",
		Send: func(_ context.Context, line []byte) error {
			var m map[string]any
			if err := json.Unmarshal(line, &m); err == nil {
				sent = append(sent, m)
			}
			return nil
		},
	}).(*codexSession)
	s.mu.Lock()
	s.threadID = "thr_live_switch"
	s.model = "gpt-5-codex"
	s.mu.Unlock()

	ls, ok := DriverSession(s).(LiveSettingsSession)
	if !ok {
		t.Fatal("codexSession must implement LiveSettingsSession")
	}
	caps := ls.LiveSettingsCapabilities()
	if !caps.Model || !caps.Effort {
		t.Fatalf("codex caps = %+v, want Model=true Effort=true", caps)
	}
	if err := ls.ApplyLiveSettings(t.Context(), LiveSettingsRequest{Model: "o3-pro", Effort: "high"}); err != nil {
		t.Fatalf("ApplyLiveSettings = %v", err)
	}
	s.mu.Lock()
	gotNextModel, gotNextEffort, gotMeterModel := s.nextModel, s.nextEffort, s.model
	s.mu.Unlock()
	if gotNextModel != "o3-pro" || gotNextEffort != "high" {
		t.Fatalf("nextModel=%q nextEffort=%q, want o3-pro / high", gotNextModel, gotNextEffort)
	}
	if gotMeterModel != "gpt-5-codex" {
		t.Fatalf("s.model changed mid-flight to %q, want gpt-5-codex until next turn starts", gotMeterModel)
	}
}

// TestSwitchTier2ApprovalGrantedAndRejected verifies B3:
//   - A Tier-2 in_place_relaunch switch requiring human approval returns 202 Accepted with
//     Location + resume_approval_ref and does NOT mutate committed profile/model/effort yet.
//   - (a) When granted, watchResumeApproval applies the target profile/model/effort AND
//     atomically seals sessions.run.switched in the signed audit ledger.
//   - (b) When rejected, cancelPendingResumeApproval clears the pending switch and leaves
//     the original committed profile/model/effort completely intact for subsequent resumes.
func TestSwitchTier2ApprovalGrantedAndRejected(t *testing.T) {
	f := newMoveFixture(t)
	issuer := auth.NewAuthenticator(f.h.st, nil)
	f.m.QueuedCredentialCapture = issuer.BindQueuedCredential
	f.m.QueuedLaunchAuthorization = func(ctx context.Context, _ model.TenantID, cred auth.QueuedCredential, _ string, _ model.ID) (auth.Principal, error) {
		return issuer.RevalidateQueuedCredential(ctx, cred)
	}
	f.fr.lastProc().out <- OutputFrame{Stream: streamStdout, Data: []byte(`{"type":"result","subtype":"success"}`)}
	lr, _ := f.m.rt.getLive(f.tenant, f.runRef)
	waitFor(t, "settled turn", lr.waitingForInput)

	origModel := claudeModelID("sonnet")
	setRunColumn(t, f, colRunModelRef, origModel)
	setRunColumn(t, f, colEffort, "medium")

	// (a) Tier-2 cross-account + model + effort switch -> 202 -> granted -> sessions.run.switched sealed!
	gateGrant := &switchApprovalGate{approvalRef: "apr-t2-grant", require: true, status: "pending"}
	f.m.rt.LaunchGate = gateGrant

	sw := f.post(t, "switch", map[string]any{
		"provider_profile_ref": f.b,
		"model":                "opus",
		"effort":               "high",
	})
	if sw.code != http.StatusAccepted ||
		sw.body["mode_applied"] != switchModeInPlaceRelaunch ||
		sw.body["waiting_approval"] != true ||
		sw.body["resume_approval_ref"] != "apr-t2-grant" ||
		sw.header.Get("Location") != "/v1/m/governance/approvals/apr-t2-grant" {
		t.Fatalf("Tier-2 waiting approval = %d loc=%q %s, want 202 with apr-t2-grant", sw.code, sw.header.Get("Location"), sw.raw)
	}
	// While waiting, committed profile/model/effort on the row MUST stay at original values!
	whileWaiting, err := f.m.getRun(t.Context(), f.tenant, f.runRef)
	if err != nil || whileWaiting.ProviderProfileRef != f.a || whileWaiting.ModelRef != origModel || whileWaiting.Effort != "medium" || whileWaiting.ResumeApprovalRef != "apr-t2-grant" {
		t.Fatalf("while waiting approval: profile=%q model=%q effort=%q ref=%q, want original %q/%q/medium + apr-t2-grant",
			whileWaiting.ProviderProfileRef, whileWaiting.ModelRef, whileWaiting.Effort, whileWaiting.ResumeApprovalRef, f.a, origModel)
	}

	procsBeforeGrant := launchCount(f.fr)
	wantModel := claudeModelID("opus")
	gateGrant.setState(false, "approved")
	waitFor(t, "granted Tier-2 switch resumes with target settings", func() bool {
		if launchCount(f.fr) <= procsBeforeGrant {
			return false
		}
		d, err := f.m.getRun(t.Context(), f.tenant, f.runRef)
		return err == nil && d.State == stateRunning &&
			d.ProviderProfileRef == f.b &&
			d.ModelRef == wantModel &&
			d.Effort == "high" &&
			d.ResumeApprovalRef == ""
	})

	switchedAudits := 0
	if err := f.h.st.View(t.Context(), f.tenant, func(sc store.Scope) error {
		return sc.Audit().Walk(t.Context(), 0, func(ev model.AuditEvent) error {
			if ev.Action == auditRunSwitched {
				switchedAudits++
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if switchedAudits != 1 {
		t.Fatalf("after granted Tier-2 switch, sessions.run.switched audit count = %d, want 1", switchedAudits)
	}

	// (b) Tier-2 switch -> 202 -> rejected -> original profile/model/effort stay intact!
	f.fr.lastProc().out <- OutputFrame{Stream: streamStdout, Data: []byte(`{"type":"result","subtype":"success"}`)}
	lr2, _ := f.m.rt.getLive(f.tenant, f.runRef)
	waitFor(t, "settled turn after grant", lr2.waitingForInput)

	gateReject := &switchApprovalGate{approvalRef: "apr-t2-reject", require: true, status: "pending"}
	f.m.rt.LaunchGate = gateReject
	sw2 := f.post(t, "switch", map[string]any{
		"provider_profile_ref": f.a,
		"model":                "sonnet",
		"effort":               "low",
	})
	if sw2.code != http.StatusAccepted || sw2.body["resume_approval_ref"] != "apr-t2-reject" {
		t.Fatalf("second Tier-2 waiting approval = %d %s, want 202 apr-t2-reject", sw2.code, sw2.raw)
	}

	gateReject.setState(false, "rejected")
	waitFor(t, "rejected Tier-2 switch clears pending approval and preserves original settings", func() bool {
		d, err := f.m.getRun(t.Context(), f.tenant, f.runRef)
		return err == nil && d.State == stateStopped && d.ResumeApprovalRef == ""
	})
	afterReject, err := f.m.getRun(t.Context(), f.tenant, f.runRef)
	if err != nil || afterReject.ProviderProfileRef != f.b || afterReject.ModelRef != wantModel || afterReject.Effort != "high" {
		t.Fatalf("after rejected Tier-2 switch: profile=%q model=%q effort=%q, want preserved %q/%q/high",
			afterReject.ProviderProfileRef, afterReject.ModelRef, afterReject.Effort, f.b, wantModel)
	}
	// A subsequent plain resume MUST resume with the preserved pre-rejection settings.
	resumed := f.post(t, "resume", map[string]any{})
	if resumed.code != http.StatusOK {
		t.Fatalf("resume after rejected switch = %d %s", resumed.code, resumed.raw)
	}
	afterResume, _ := f.m.getRun(t.Context(), f.tenant, f.runRef)
	if afterResume.ProviderProfileRef != f.b || afterResume.ModelRef != wantModel || afterResume.Effort != "high" {
		t.Fatalf("resumed run picked up rejected settings: profile=%q model=%q effort=%q, want %q/%q/high",
			afterResume.ProviderProfileRef, afterResume.ModelRef, afterResume.Effort, f.b, wantModel)
	}
}

// TestSwitchTier2PreStopChecksAndDryRunAgreement verifies R2 & R3:
//   - R2: a non-critical run with a historical colApprovalRef is allowed in dry_run (not
//     falsely flagged as approval_required), and dry_run routes through LaunchGate.Authorize
//     with DryRun=true.
//   - R3: preventable Tier-2 refusals (e.g. per-person session cap exceeded by another run,
//     unsupported isolation) refuse in BOTH dry_run and execution BEFORE stopping the live run.
func TestSwitchTier2PreStopChecksAndDryRunAgreement(t *testing.T) {
	f := newMoveFixture(t)
	f.fr.lastProc().out <- OutputFrame{Stream: streamStdout, Data: []byte(`{"type":"result","subtype":"success"}`)}
	lr, _ := f.m.rt.getLive(f.tenant, f.runRef)
	waitFor(t, "settled turn", lr.waitingForInput)

	// R2: historical colApprovalRef on a non-critical session must NOT cause dry_run to refuse.
	setRunColumn(t, f, colApprovalRef, "apr-historical-granted")
	gate := &switchApprovalGate{require: false}
	f.m.rt.LaunchGate = gate
	dryHist := f.post(t, "switch", map[string]any{"model": "opus", "dry_run": true})
	if dryHist.code != http.StatusOK || dryHist.body["allowed"] != true {
		t.Fatalf("dry_run with historical approval_ref = %d %s, want allowed=true", dryHist.code, dryHist.raw)
	}
	gate.mu.Lock()
	sawDryRun := gate.dryRunCalled
	gate.mu.Unlock()
	if !sawDryRun {
		t.Fatal("expected dry_run to route through LaunchGate.Authorize with DryRun=true")
	}

	// R3: per-person session cap already satisfied by a second running session (cap=1, 2 running)
	// MUST refuse Tier-2 switch in BOTH dry_run and execution WITHOUT stopping the live run.
	second := f.h.doJSON(http.MethodPost, "/v1/m/sessions/runs", f.admin, map[string]any{
		"transport": "stream-json", "provider_profile_ref": f.a,
	}, f.hdr)
	if second.code != http.StatusCreated {
		t.Fatalf("create second run = %d %s", second.code, second.raw)
	}
	secondRef := second.body["run_ref"].(string)
	t.Cleanup(func() {
		f.h.doJSON(http.MethodPost, "/v1/m/sessions/runs/"+secondRef+"/stop", f.admin, nil, f.hdr)
	})
	f.m.rt.limits.MaxPerUser = 1
	defer func() { f.m.rt.limits.MaxPerUser = 0 }()

	dryCap := f.post(t, "switch", map[string]any{"effort": "high", "dry_run": true})
	if dryCap.code != http.StatusOK || dryCap.body["allowed"] != false {
		t.Fatalf("dry_run over session cap = %d %s, want allowed=false", dryCap.code, dryCap.raw)
	}
	realCap := f.post(t, "switch", map[string]any{"effort": "high"})
	if realCap.code != http.StatusTooManyRequests {
		t.Fatalf("real Tier-2 switch over session cap = %d %s, want 429 before stopping", realCap.code, realCap.raw)
	}
	if cur, _ := f.m.getRun(t.Context(), f.tenant, f.runRef); cur.State != stateRunning && cur.State != stateIdle {
		t.Fatalf("pre-stop session cap refusal stopped the live session: state=%q", cur.State)
	}
}

// TestSwitchClientDisconnectAndUnknownTimeout verifies B4:
//   - (a) live_hot: canceling the request context after set_model is transmitted still
//     completes the DB update and seals sessions.run.switched on a detached context.
//   - (b) live_hot timeout: when the tool never answers control_response within claudeSetModelWait,
//     switch returns 504, does NOT silently overwrite model_ref, and seals an honest unknown
//     outcome in sessions.run.switched.
//   - (c) Tier-2: canceling the request context after stop begins still completes the relaunch
//     and seals sessions.run.switched instead of stranding the session stopped.
func TestSwitchClientDisconnectAndUnknownTimeout(t *testing.T) {
	f := newMoveFixture(t)
	postWithCtx := func(reqCtx context.Context, body any) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "/v1/m/sessions/runs/"+f.runRef+"/switch", bytes.NewReader(b)).WithContext(reqCtx)
		req.RemoteAddr = "10.0.0.1:1234"
		req.Header.Set("Authorization", "Bearer "+f.admin)
		for k, v := range f.hdr {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		f.h.srv.Handler().ServeHTTP(rec, req)
		return rec
	}

	// (a) live_hot client disconnect after set_model is sent.
	reqCtx, cancelReq := context.WithCancel(t.Context())
	proc := f.fr.lastProc()
	go func() {
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			proc.mu.Lock()
			sent := append([][]byte(nil), proc.sent...)
			proc.mu.Unlock()
			for _, line := range sent {
				var req struct {
					Type      string `json:"type"`
					RequestID string `json:"request_id"`
					Request   struct {
						Subtype string `json:"subtype"`
					} `json:"request"`
				}
				if json.Unmarshal(line, &req) == nil && req.Type == "control_request" && req.Request.Subtype == "set_model" {
					// Simulate browser disconnect BEFORE tool confirmation arrives.
					cancelReq()
					time.Sleep(20 * time.Millisecond)
					proc.out <- OutputFrame{Stream: streamStdout, Data: []byte(`{"type":"control_response","response":{"subtype":"success","request_id":"` + req.RequestID + `"}}`)}
					return
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()

	recHot := postWithCtx(reqCtx, map[string]any{"model": "opus"})
	if recHot.Code != http.StatusOK || !strings.Contains(recHot.Body.String(), `"mode_applied":"live_hot"`) {
		t.Fatalf("live_hot switch after mid-flight client disconnect = %d %s", recHot.Code, recHot.Body.String())
	}
	wantModel := claudeModelID("opus")
	if cur, _ := f.m.getRun(t.Context(), f.tenant, f.runRef); cur.ModelRef != wantModel {
		t.Fatalf("model_ref after disconnected live_hot = %q, want %q", cur.ModelRef, wantModel)
	}

	// (b) live_hot wire timeout -> 504, model_ref unchanged, unknown outcome recorded in audit.
	oldWait := claudeSetModelWait
	claudeSetModelWait = 50 * time.Millisecond
	t.Cleanup(func() { claudeSetModelWait = oldWait })

	timedOut := f.post(t, "switch", map[string]any{"model": "sonnet"})
	if timedOut.code != http.StatusGatewayTimeout {
		t.Fatalf("live_hot wire timeout = %d %s, want 504", timedOut.code, timedOut.raw)
	}
	if cur, _ := f.m.getRun(t.Context(), f.tenant, f.runRef); cur.ModelRef != wantModel {
		t.Fatalf("timed-out switch mutated model_ref to %q, want unchanged %q", cur.ModelRef, wantModel)
	}
	foundUnknownAudit := false
	if err := f.h.st.View(t.Context(), f.tenant, func(sc store.Scope) error {
		cw, ok := sc.Audit().(store.CanonicalWalker)
		if !ok {
			return nil
		}
		return cw.WalkCanonical(t.Context(), 0, func(ev model.AuditEvent, meta string, _ []byte) error {
			if ev.Action == auditRunSwitched && strings.Contains(meta, `"outcome":"unknown"`) {
				foundUnknownAudit = true
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if !foundUnknownAudit {
		t.Fatal("expected sessions.run.switched audit entry with outcome=unknown after wire timeout")
	}

	// (c) Tier-2 client disconnect once stop starts still finishes relaunch (not stranded stopped).
	claudeSetModelWait = oldWait
	f.fr.lastProc().out <- OutputFrame{Stream: streamStdout, Data: []byte(`{"type":"result","subtype":"success"}`)}
	lr, _ := f.m.rt.getLive(f.tenant, f.runRef)
	waitFor(t, "settled turn before Tier-2 disconnect test", lr.waitingForInput)

	t2Ctx, cancelT2 := context.WithCancel(t.Context())
	oldProc := f.fr.lastProc()
	oldProc.mu.Lock()
	oldProc.onStop = cancelT2
	oldProc.mu.Unlock()
	recT2 := postWithCtx(t2Ctx, map[string]any{"effort": "high"})
	if recT2.Code != http.StatusOK || !strings.Contains(recT2.Body.String(), `"mode_applied":"in_place_relaunch"`) {
		t.Fatalf("Tier-2 switch after disconnect during stop = %d %s", recT2.Code, recT2.Body.String())
	}
	afterT2, err := f.m.getRun(t.Context(), f.tenant, f.runRef)
	if err != nil || afterT2.State != stateRunning || afterT2.Effort != "high" {
		t.Fatalf("Tier-2 switch stranded session after disconnect: state=%q effort=%q (err=%v)", afterT2.State, afterT2.Effort, err)
	}
}

// TestSwitchTier2FromDisabledSourceProfile verifies N1 (disabled source):
// when the source provider profile is disabled, both dry_run and execution of a
// Tier-2 profile switch to an active target profile agree (allowed=true) and the
// session ends running on the target profile.
func TestSwitchTier2FromDisabledSourceProfile(t *testing.T) {
	f := newMoveFixture(t)
	f.fr.lastProc().out <- OutputFrame{Stream: streamStdout, Data: []byte(`{"type":"result","subtype":"success"}`)}
	lr, _ := f.m.rt.getLive(f.tenant, f.runRef)
	waitFor(t, "settled turn", lr.waitingForInput)

	disabled := ProfileDisabled
	if _, err := f.m.PatchProfile(t.Context(), f.tenant, f.a, ProfilePatch{State: &disabled}); err != nil {
		t.Fatalf("disable source profile: %v", err)
	}

	dry := f.post(t, "switch", map[string]any{"provider_profile_ref": f.b, "dry_run": true})
	if dry.code != http.StatusOK || dry.body["mode_applied"] != switchModeInPlaceRelaunch || dry.body["allowed"] != true || dry.body["dry_run"] != true {
		t.Fatalf("dry_run switch away from disabled source = %d %s, want 200 in_place_relaunch allowed=true", dry.code, dry.raw)
	}

	sw := f.post(t, "switch", map[string]any{"provider_profile_ref": f.b})
	if sw.code != http.StatusOK || sw.body["mode_applied"] != switchModeInPlaceRelaunch || sw.body["allowed"] != true {
		t.Fatalf("switch away from disabled source = %d %s, want 200 in_place_relaunch allowed=true", sw.code, sw.raw)
	}
	after, err := f.m.getRun(t.Context(), f.tenant, f.runRef)
	if err != nil || after.State != stateRunning || after.ProviderProfileRef != f.b {
		t.Fatalf("after switch away from disabled source: state=%q profile=%q (err=%v), want running on %q", after.State, after.ProviderProfileRef, err, f.b)
	}
}

// TestSwitchTier2FromWithdrawnSourceProfileAssignment verifies N1 (withdrawn source assignment):
// when the caller's assignment to the source profile is withdrawn while the target profile
// remains assigned, a same-profile switch is refused, while dry_run and execution of a
// Tier-2 profile switch to the assigned target agree (allowed=true) and leave the session
// running on the target profile.
func TestSwitchTier2FromWithdrawnSourceProfileAssignment(t *testing.T) {
	f, access := assignedFixture(t)
	f.fr.lastProc().out <- OutputFrame{Stream: streamStdout, Data: []byte(`{"type":"result","subtype":"success"}`)}
	lr, _ := f.m.rt.getLive(f.tenant, f.runRef)
	waitFor(t, "settled turn", lr.waitingForInput)

	access.deny(f.a)

	// Same-profile Tier-2 switch still enforces revalidateResumeProfile on the withdrawn source.
	sameDry := f.post(t, "switch", map[string]any{"effort": "high", "dry_run": true})
	if sameDry.code != http.StatusOK || sameDry.body["allowed"] != false {
		t.Fatalf("dry_run same-profile switch on withdrawn source = %d %s, want allowed=false", sameDry.code, sameDry.raw)
	}

	// Cross-profile Tier-2 switch away from the withdrawn source succeeds in both dry_run and execution.
	dry := f.post(t, "switch", map[string]any{"provider_profile_ref": f.b, "dry_run": true})
	if dry.code != http.StatusOK || dry.body["mode_applied"] != switchModeInPlaceRelaunch || dry.body["allowed"] != true || dry.body["dry_run"] != true {
		t.Fatalf("dry_run switch away from withdrawn source = %d %s, want 200 in_place_relaunch allowed=true", dry.code, dry.raw)
	}

	sw := f.post(t, "switch", map[string]any{"provider_profile_ref": f.b})
	if sw.code != http.StatusOK || sw.body["mode_applied"] != switchModeInPlaceRelaunch || sw.body["allowed"] != true {
		t.Fatalf("switch away from withdrawn source = %d %s, want 200 in_place_relaunch allowed=true", sw.code, sw.raw)
	}
	after, err := f.m.getRun(t.Context(), f.tenant, f.runRef)
	if err != nil || after.State != stateRunning || after.ProviderProfileRef != f.b {
		t.Fatalf("after switch away from withdrawn source: state=%q profile=%q (err=%v), want running on %q", after.State, after.ProviderProfileRef, err, f.b)
	}
}

// TestSwitchFailedSessionApprovalGrantRejectAndReplacement verifies F1 and F4:
//   - A Tier-2 switch opened on a failed session that waits for approval:
//     (a) clears resume_approval_ref and pending_switch on rejection while preserving
//     state=failed, failure reason, and original committed settings;
//     (b) when superseded by a newer switch approval while the first still waits (F4),
//     watches and executes the newer approval on grant, leaving the session running on
//     the target settings with sessions.run.switched sealed;
//     (c) clears resume_approval_ref and pending_switch on Stop while in state=failed.
func TestSwitchFailedSessionApprovalGrantRejectAndReplacement(t *testing.T) {
	f := newMoveFixture(t)
	issuer := auth.NewAuthenticator(f.h.st, nil)
	f.m.QueuedCredentialCapture = issuer.BindQueuedCredential
	f.m.QueuedLaunchAuthorization = func(ctx context.Context, _ model.TenantID, cred auth.QueuedCredential, _ string, _ model.ID) (auth.Principal, error) {
		return issuer.RevalidateQueuedCredential(ctx, cred)
	}

	origModel := claudeModelID("sonnet")
	f.stop(t)
	setRunColumn(t, f, colState, stateFailed)
	setRunColumn(t, f, colReason, "provider crashed")
	setRunColumn(t, f, colRunModelRef, origModel)
	setRunColumn(t, f, colEffort, "medium")

	// (a) Rejection on a failed session clears resume_approval_ref and pending_switch.
	gate := &switchApprovalGate{}
	gate.setApproval("apr-failed-reject", true, "pending")
	f.m.rt.LaunchGate = gate

	swReject := f.post(t, "switch", map[string]any{
		"provider_profile_ref": f.b,
		"model":                "opus",
		"effort":               "high",
	})
	if swReject.code != http.StatusAccepted || swReject.body["resume_approval_ref"] != "apr-failed-reject" {
		t.Fatalf("failed session waiting approval = %d %s, want 202 apr-failed-reject", swReject.code, swReject.raw)
	}
	gate.setApproval("apr-failed-reject", false, "rejected")
	waitFor(t, "rejected switch on failed session clears pending approval", func() bool {
		rec, err := f.m.loadRun(t.Context(), f.tenant, f.runRef)
		return err == nil && rec.String(colState) == stateFailed &&
			rec.String(colRunResumeApprovalRef) == "" &&
			rec.String(colRunPendingSwitch) == ""
	})
	afterReject, err := f.m.getRun(t.Context(), f.tenant, f.runRef)
	if err != nil || afterReject.State != stateFailed || afterReject.Reason != "provider crashed" ||
		afterReject.ProviderProfileRef != f.a || afterReject.ModelRef != origModel || afterReject.Effort != "medium" {
		t.Fatalf("after rejected switch on failed session: state=%q reason=%q profile=%q model=%q effort=%q (err=%v)",
			afterReject.State, afterReject.Reason, afterReject.ProviderProfileRef, afterReject.ModelRef, afterReject.Effort, err)
	}

	// (b) F4 + grant on a failed session: second switch replaces pending approval while first still waits.
	gate.setApproval("apr-failed-first", true, "pending")
	swFirst := f.post(t, "switch", map[string]any{
		"model":  "opus",
		"effort": "low",
	})
	if swFirst.code != http.StatusAccepted || swFirst.body["resume_approval_ref"] != "apr-failed-first" {
		t.Fatalf("first switch on failed session = %d %s, want 202 apr-failed-first", swFirst.code, swFirst.raw)
	}

	gate.setApproval("apr-failed-second", true, "pending")
	swSecond := f.post(t, "switch", map[string]any{
		"provider_profile_ref": f.b,
		"model":                "opus",
		"effort":               "high",
	})
	if swSecond.code != http.StatusAccepted || swSecond.body["resume_approval_ref"] != "apr-failed-second" {
		t.Fatalf("replacement switch on failed session = %d %s, want 202 apr-failed-second", swSecond.code, swSecond.raw)
	}

	procsBeforeGrant := launchCount(f.fr)
	wantModel := claudeModelID("opus")
	// Keep apr-failed-first pending and approve only apr-failed-second so the test proves the
	// watcher follows the replacement reference instead of exiting or polling the old one.
	gate.setApproval("apr-failed-second", false, "approved")
	waitFor(t, "granted replacement switch on failed session resumes with target settings", func() bool {
		if launchCount(f.fr) <= procsBeforeGrant {
			return false
		}
		d, err := f.m.getRun(t.Context(), f.tenant, f.runRef)
		return err == nil && d.State == stateRunning &&
			d.ProviderProfileRef == f.b &&
			d.ModelRef == wantModel &&
			d.Effort == "high" &&
			d.ResumeApprovalRef == ""
	})
	foundAudit := false
	if err := f.h.st.View(t.Context(), f.tenant, func(sc store.Scope) error {
		return sc.Audit().Walk(t.Context(), 0, func(ev model.AuditEvent) error {
			if ev.Action == auditRunSwitched {
				foundAudit = true
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if !foundAudit {
		t.Fatal("expected sealed audit event sessions.run.switched after granted switch on failed session")
	}

	// (c) Stop on a failed session with a pending switch approval cancels and clears both columns.
	f.stop(t)
	setRunColumn(t, f, colState, stateFailed)
	setRunColumn(t, f, colReason, "failed again")
	gate.setApproval("apr-failed-stop", true, "pending")
	swStop := f.post(t, "switch", map[string]any{"effort": "low"})
	if swStop.code != http.StatusAccepted || swStop.body["resume_approval_ref"] != "apr-failed-stop" {
		t.Fatalf("switch before stop on failed session = %d %s, want 202 apr-failed-stop", swStop.code, swStop.raw)
	}
	f.stop(t)
	afterStop, err := f.m.loadRun(t.Context(), f.tenant, f.runRef)
	if err != nil || afterStop.String(colRunResumeApprovalRef) != "" || afterStop.String(colRunPendingSwitch) != "" {
		t.Fatalf("stop on failed session left pending approval/switch: ref=%q sw=%q (err=%v)",
			afterStop.String(colRunResumeApprovalRef), afterStop.String(colRunPendingSwitch), err)
	}

	// (d) N2: An approved relaunch that fails to launch clears pending_switch and
	// resume_approval_ref so the watcher attempts only one launch and opens no second approval.
	setRunColumn(t, f, colState, stateFailed)
	setRunColumn(t, f, colReason, "failed before relaunch")
	gate.setApproval("apr-failed-launch", true, "pending")
	swLaunchFail := f.post(t, "switch", map[string]any{"effort": "medium"})
	if swLaunchFail.code != http.StatusAccepted || swLaunchFail.body["resume_approval_ref"] != "apr-failed-launch" {
		t.Fatalf("switch before launch failure = %d %s, want 202 apr-failed-launch", swLaunchFail.code, swLaunchFail.raw)
	}
	f.fr.mu.Lock()
	specsBefore := len(f.fr.specs)
	f.fr.launchErr = os.ErrNotExist
	f.fr.mu.Unlock()
	t.Cleanup(func() {
		f.fr.mu.Lock()
		f.fr.launchErr = nil
		f.fr.mu.Unlock()
	})
	gate.setApproval("apr-failed-launch", false, "approved")
	waitFor(t, "approved switch whose launch fails settles once and clears pending columns", func() bool {
		f.fr.mu.Lock()
		attempted := len(f.fr.specs) - specsBefore
		f.fr.mu.Unlock()
		if attempted < 1 {
			return false
		}
		rec, rerr := f.m.loadRun(t.Context(), f.tenant, f.runRef)
		return rerr == nil && rec.String(colState) == stateFailed &&
			rec.String(colRunResumeApprovalRef) == "" &&
			rec.String(colRunPendingSwitch) == ""
	})
	time.Sleep(600 * time.Millisecond)
	f.fr.mu.Lock()
	finalAttempts := len(f.fr.specs) - specsBefore
	f.fr.mu.Unlock()
	if finalAttempts != 1 {
		t.Fatalf("approved switch with failing runner attempted %d launches, want 1", finalAttempts)
	}
}

type acpLiveTimeoutTestSession struct {
	*geminiSession
}

func (s *acpLiveTimeoutTestSession) Handshake(context.Context) (DriverHandshake, error) {
	s.mu.Lock()
	s.sessionID = "gem-live-timeout"
	s.offeredModels = []string{"gemini-2.5-flash", "gemini-2.5-pro"}
	s.mu.Unlock()
	return DriverHandshake{ConversationID: "gem-live-timeout", AuthState: AuthStateReady}, nil
}

type acpLiveTimeoutTestDriver struct {
	callTimeout time.Duration
}

func (d acpLiveTimeoutTestDriver) Key() string                      { return "acp-timeout-test" }
func (d acpLiveTimeoutTestDriver) ConfigHomeEnv() string            { return "ACP_TIMEOUT_HOME" }
func (d acpLiveTimeoutTestDriver) DefaultProgram() string           { return "acp-timeout-test" }
func (d acpLiveTimeoutTestDriver) LaunchArgs(DriverLaunch) []string { return nil }
func (d acpLiveTimeoutTestDriver) OpenSession(cfg DriverSessionConfig) DriverSession {
	cfg.CallTimeout = d.callTimeout
	return &acpLiveTimeoutTestSession{geminiSession: geminiDriver{}.OpenSession(cfg).(*geminiSession)}
}

// TestSwitchACPLiveTimeoutRecordsUnknownOutcome verifies F2:
//   - When rpcConn.call times out (504 gateway timeout or context.DeadlineExceeded) during a
//     live setting switch on ACP tools (Gemini CLI, Cursor CLI, generic ACP agents) or OpenCode,
//     settingRaw / openCodeSession.setConfigOption preserves the 504 timeout classification so
//     isUncertainLiveSwitchErr returns true instead of wrapping into 422.
//   - End-to-end POST /runs/{ref}/switch returns 504, leaves model_ref unchanged, and records
//     sessions.run.switched with outcome="unknown".
func TestSwitchACPLiveTimeoutRecordsUnknownOutcome(t *testing.T) {
	assertUncertain504 := func(t *testing.T, label string, err error) {
		t.Helper()
		if err == nil {
			t.Fatalf("%s: expected timeout error, got nil", label)
		}
		if !isUncertainLiveSwitchErr(err) {
			t.Fatalf("%s: isUncertainLiveSwitchErr(%v) = false, want true", label, err)
		}
		var re *runErr
		if !errors.As(err, &re) || re.status != http.StatusGatewayTimeout {
			t.Fatalf("%s: err = %v, want 504 gateway timeout (not 422)", label, err)
		}
	}

	// (a) Direct ACP settingRaw timeouts (Gemini/Cursor/ACP): CallTimeout (504) and context.DeadlineExceeded.
	gemTimeoutPeer := newGeminiPeer(t, func(c *DriverSessionConfig) { c.CallTimeout = 40 * time.Millisecond })
	gs1 := gemTimeoutPeer.session.(*geminiSession)
	gs1.mu.Lock()
	gs1.sessionID = "gem-call-timeout"
	gs1.offeredModels = []string{"gemini-2.5-flash", "gemini-2.5-pro"}
	gs1.mu.Unlock()
	assertUncertain504(t, "ACP CallTimeout", gs1.ApplyLiveSettings(t.Context(), LiveSettingsRequest{Model: "gemini-2.5-pro"}))

	gemDeadlinePeer := newGeminiPeer(t, func(c *DriverSessionConfig) { c.CallTimeout = 5 * time.Second })
	gs2 := gemDeadlinePeer.session.(*geminiSession)
	gs2.mu.Lock()
	gs2.sessionID = "gem-ctx-deadline"
	gs2.offeredModels = []string{"gemini-2.5-flash", "gemini-2.5-pro"}
	gs2.mu.Unlock()
	dctx1, cancel1 := context.WithTimeout(t.Context(), 40*time.Millisecond)
	defer cancel1()
	assertUncertain504(t, "ACP context.DeadlineExceeded", gs2.ApplyLiveSettings(dctx1, LiveSettingsRequest{Model: "gemini-2.5-pro"}))

	// (b) Direct OpenCode setConfigOption timeouts: CallTimeout (504) and context.DeadlineExceeded.
	ocOpts := []openCodeConfigOption{{
		ID:           openCodeConfigIDModel,
		CurrentValue: json.RawMessage(`"anthropic/claude-sonnet-4"`),
		Options: []openCodeConfigOption{
			{Value: "anthropic/claude-sonnet-4"},
			{Value: "anthropic/claude-opus-4"},
		},
	}}
	ocTimeoutPeer := newOpenCodePeer(t, func(c *DriverSessionConfig) { c.CallTimeout = 40 * time.Millisecond })
	oc1 := ocTimeoutPeer.session.(*openCodeSession)
	oc1.mu.Lock()
	oc1.sessionID = "oc-call-timeout"
	oc1.currentOptions = append([]openCodeConfigOption(nil), ocOpts...)
	oc1.mu.Unlock()
	assertUncertain504(t, "OpenCode CallTimeout", oc1.ApplyLiveSettings(t.Context(), LiveSettingsRequest{Model: "anthropic/claude-opus-4"}))

	ocDeadlinePeer := newOpenCodePeer(t, func(c *DriverSessionConfig) { c.CallTimeout = 5 * time.Second })
	oc2 := ocDeadlinePeer.session.(*openCodeSession)
	oc2.mu.Lock()
	oc2.sessionID = "oc-ctx-deadline"
	oc2.currentOptions = append([]openCodeConfigOption(nil), ocOpts...)
	oc2.mu.Unlock()
	dctx2, cancel2 := context.WithTimeout(t.Context(), 40*time.Millisecond)
	defer cancel2()
	assertUncertain504(t, "OpenCode context.DeadlineExceeded", oc2.ApplyLiveSettings(dctx2, LiveSettingsRequest{Model: "anthropic/claude-opus-4"}))

	// (c) End-to-end HTTP live_hot switch on an ACP session that times out after transmitting.
	f := newMoveFixture(t, WithProviderDriver(acpLiveTimeoutTestDriver{callTimeout: 40 * time.Millisecond}))
	acpCfg, acpUser, _, _ := twoHomes(t)
	acpProf := f.h.doJSON(http.MethodPost, "/v1/m/sessions/provider-profiles", f.admin, map[string]any{
		"driver":       "acp-timeout-test",
		"config_home":  acpCfg,
		"user_home":    acpUser,
		"display_name": "ACP Timeout Test",
		"auth_source":  AuthSourceAccountHome,
	}, f.hdr)
	if acpProf.code != http.StatusCreated {
		t.Fatalf("create ACP profile = %d %s", acpProf.code, acpProf.raw)
	}
	acpRef := acpProf.body["profile_ref"].(string)
	launched := f.h.doJSON(http.MethodPost, "/v1/m/sessions/runs", f.admin, map[string]any{
		"transport":            "stream-json",
		"permission_mode":      "default",
		"isolation":            "native",
		"provider_profile_ref": acpRef,
		"model":                "gemini-2.5-flash",
	}, f.hdr)
	if launched.code != http.StatusCreated {
		t.Fatalf("launch ACP run = %d %s", launched.code, launched.raw)
	}
	acpRunRef := launched.body["run_ref"].(string)
	t.Cleanup(func() {
		f.h.doJSON(http.MethodPost, "/v1/m/sessions/runs/"+acpRunRef+"/stop", f.admin, nil, f.hdr)
	})

	timedOut := f.h.doJSON(http.MethodPost, "/v1/m/sessions/runs/"+acpRunRef+"/switch", f.admin, map[string]any{
		"model": "gemini-2.5-pro",
	}, f.hdr)
	if timedOut.code != http.StatusGatewayTimeout {
		t.Fatalf("ACP live_hot switch timeout = %d %s, want 504", timedOut.code, timedOut.raw)
	}
	cur, err := f.m.getRun(t.Context(), f.tenant, acpRunRef)
	if err != nil || cur.ModelRef != "gemini-2.5-flash" {
		t.Fatalf("timed-out ACP switch mutated model_ref to %q (err=%v), want unchanged gemini-2.5-flash", cur.ModelRef, err)
	}
	foundUnknownAudit := false
	if err := f.h.st.View(t.Context(), f.tenant, func(sc store.Scope) error {
		cw, ok := sc.Audit().(store.CanonicalWalker)
		if !ok {
			return nil
		}
		return cw.WalkCanonical(t.Context(), 0, func(ev model.AuditEvent, meta string, _ []byte) error {
			if ev.Action == auditRunSwitched && strings.Contains(meta, `"outcome":"unknown"`) && strings.Contains(meta, acpRunRef) {
				foundUnknownAudit = true
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if !foundUnknownAudit {
		t.Fatal("expected sessions.run.switched audit entry with outcome=unknown after ACP wire timeout")
	}
}
