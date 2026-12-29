// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secure"
)

type classifiedRestartGate struct {
	requireApproval atomic.Bool
	approved        atomic.Bool
	chainApproved   atomic.Bool
	outcome         atomic.Pointer[string]
	ref             string
	chainRef        string
	mu              sync.Mutex
	calls           int
}

func (g *classifiedRestartGate) Authorize(_ context.Context, _ model.TenantID, intent LaunchIntent) (LaunchDecision, error) {
	g.mu.Lock()
	g.calls++
	g.mu.Unlock()
	if intent.Actor == "" || intent.LauncherPrincipal.Actor() != intent.Actor {
		return LaunchDecision{}, auth.ErrUnauthenticated
	}
	if !g.requireApproval.Load() {
		return LaunchDecision{Allowed: true}, nil
	}
	if !g.approved.Load() {
		return LaunchDecision{
			Allowed:      false,
			DeniedStatus: http.StatusAccepted,
			ApprovalRef:  g.ref,
			Critical:     true,
			RecordIO:     true,
		}, nil
	}
	if g.chainRef != "" && !g.chainApproved.Load() {
		return LaunchDecision{
			Allowed:      false,
			DeniedStatus: http.StatusAccepted,
			ApprovalRef:  g.chainRef,
			Critical:     true,
			RecordIO:     true,
		}, nil
	}
	ref := g.ref
	if g.chainRef != "" {
		ref = g.chainRef
	}
	return LaunchDecision{Allowed: true, ApprovalRef: ref, Critical: true, RecordIO: true}, nil
}

func (g *classifiedRestartGate) ApprovalStatus(_ context.Context, _ model.TenantID, intent LaunchIntent, ref string) (string, error) {
	if ref == g.ref {
		if s := g.outcome.Load(); s != nil {
			return *s, nil
		}
		if g.approved.Load() && intent.LauncherPrincipal.Actor() == intent.Actor {
			return "approved", nil
		}
		return "pending", nil
	}
	if g.chainRef != "" && ref == g.chainRef {
		if g.chainApproved.Load() && intent.LauncherPrincipal.Actor() == intent.Actor {
			return "approved", nil
		}
		return "pending", nil
	}
	return "not_found", nil
}

// classifiedRestartNoReaderGate enforces the same approval policy without exposing
// LaunchApprovalReader, forcing a human resume after out-of-band approval.
type classifiedRestartNoReaderGate struct {
	inner *classifiedRestartGate
}

func (g *classifiedRestartNoReaderGate) Authorize(ctx context.Context, tenant model.TenantID, intent LaunchIntent) (LaunchDecision, error) {
	return g.inner.Authorize(ctx, tenant, intent)
}

func restartHTTPModule(t *testing.T, prev *harness, tenant model.TenantID, opts ...Option) *harness {
	t.Helper()
	m := New(opts...)
	m.UseExecutionEnvironmentRef(prev.m.rt.environmentRef)
	m.UseData(api.NewModuleData(prev.st))
	bindStoreStanding(m, prev.st)
	stopModuleAtCleanup(t, m)
	issuer := auth.NewAuthenticator(prev.st, nil)
	m.QueuedCredentialCapture = issuer.BindQueuedCredential
	m.QueuedLaunchAuthorization = func(ctx context.Context, _ model.TenantID, credential auth.QueuedCredential, _ string, _ model.ID) (auth.Principal, error) {
		return issuer.RevalidateQueuedCredential(ctx, credential)
	}
	m.ApprovalRecoveryTenants = func(context.Context) ([]model.TenantID, error) {
		return []model.TenantID{tenant}, nil
	}
	_, priv, _ := ed25519.GenerateKey(nil)
	signer, _ := audit.NewSigner(priv)
	tok := secure.NewSetupToken(filepath.Join(t.TempDir(), "setup.token"))
	plaintext, _, err := tok.Ensure()
	if err != nil {
		t.Fatal(err)
	}
	authorizer := auth.NewAuthorizer(nil)
	WithWorkAuthorizer(authorizer)(m)
	m.CommunicationAuthority = NewCommunicationRequestAuthority(issuer, authorizer) // as boot.go binds it
	srv, err := api.New(api.Options{
		Store:         prev.st,
		Authenticator: issuer,
		Authorizer:    authorizer,
		Signer:        signer,
		SetupToken:    tok,
		Version:       "test",
		Modules:       []api.Module{m},
	})
	if err != nil {
		t.Fatal(err)
	}
	m.ActiveUserCount = issuer.ActiveUserCount
	return &harness{t: t, m: m, srv: srv, st: prev.st, setupTok: plaintext}
}

func startClassifiedOpenCodeHarness(t *testing.T, gate LaunchGate) (*harness, string, model.TenantID, ProviderProfile, []Option) {
	t.Helper()
	root := t.TempDir()
	opts := openCodeRuntimeOptions(
		WithSessionWorkspaceRoot(root),
		WithCredentialSource(staticCred()),
		WithLaunchGate(gate),
	)
	m := New(opts...)
	m.UseExecutionEnvironmentRef(testEnvRef)
	h := newHarness(t, m)
	issuer := auth.NewAuthenticator(h.st, nil)
	h.m.QueuedCredentialCapture = issuer.BindQueuedCredential
	h.m.QueuedLaunchAuthorization = func(ctx context.Context, _ model.TenantID, credential auth.QueuedCredential, _ string, _ model.ID) (auth.Principal, error) {
		return issuer.RevalidateQueuedCredential(ctx, credential)
	}
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "classified-restart")
	prof := newOpenCodeProfile(t, h.m, tenant, "opencode-classified", AuthSourceAccountHome)
	return h, admin, tenant, prof, opts
}

func TestClassifiedOpenCodeRestartAwaitsApprovalThenAutoResumesAndInterrupts(t *testing.T) {
	gate := &classifiedRestartGate{ref: "apr-restart-auto"}
	h, admin, tenant, prof, opts := startClassifiedOpenCodeHarness(t, gate)
	releaseFile := filepath.Join(t.TempDir(), "release")
	recPath := setOpenCodeFixture(t, prof, openCodeFixture{
		SessionID:         "ses-classified-1",
		PromptMode:        "hold",
		PromptReleasePath: releaseFile,
	})

	created := h.doJSON(http.MethodPost, "/v1/m/sessions/runs", admin, map[string]any{
		"provider_profile_ref": prof.Ref,
		"permission_mode":      "default",
		"name":                 "classified-turn",
	}, tenantHdr(tenant))
	if created.code != http.StatusCreated {
		t.Fatalf("create = %d %s", created.code, created.raw)
	}
	runRef, _ := created.body["run_ref"].(string)
	waitFor(t, "initial provider conversation id", func() bool {
		d := h.do(http.MethodGet, "/v1/m/sessions/runs/"+runRef, admin, tenantHdr(tenant))
		return d.body["provider_conversation_id"] == "ses-classified-1"
	})

	sent := h.doJSON(http.MethodPost, "/v1/m/sessions/runs/"+runRef+"/input", admin, map[string]any{
		"text": "SLOW 90",
	}, tenantHdr(tenant))
	if sent.code != http.StatusOK && sent.code != http.StatusAccepted {
		t.Fatalf("input = %d %s", sent.code, sent.raw)
	}
	waitFor(t, "open turn before engine restart", func() bool {
		d := h.do(http.MethodGet, "/v1/m/sessions/runs/"+runRef, admin, tenantHdr(tenant))
		lt, _ := d.body["last_turn"].(map[string]any)
		return d.body["state"] == stateRunning && lt["state"] == "open"
	})

	// Clean engine restart while classified folder policy now requires approval to relaunch.
	gate.requireApproval.Store(true)
	if err := h.m.Stop(context.Background()); err != nil {
		t.Fatalf("stop engine: %v", err)
	}

	h2 := restartHTTPModule(t, h, tenant, opts...)
	if err := h2.m.Start(context.Background()); err != nil {
		t.Fatalf("start restarted engine: %v", err)
	}

	// Both the detail endpoint and the list endpoint must show stopped + cut turn + pending resume_approval_ref.
	waitFor(t, "stopped run surfaces cut turn and resume_approval_ref", func() bool {
		detail := h2.do(http.MethodGet, "/v1/m/sessions/runs/"+runRef, admin, tenantHdr(tenant))
		if detail.code != http.StatusOK {
			return false
		}
		lt, _ := detail.body["last_turn"].(map[string]any)
		if detail.body["state"] != stateStopped || lt["state"] != "cut" || detail.body["resume_approval_ref"] != "apr-restart-auto" {
			return false
		}
		list := itemsOf(t, h2.do(http.MethodGet, "/v1/m/sessions/runs", admin, tenantHdr(tenant)))
		if len(list) != 1 {
			return false
		}
		listLT, _ := list[0]["last_turn"].(map[string]any)
		return list[0]["state"] == stateStopped && listLT["state"] == "cut" && list[0]["resume_approval_ref"] == "apr-restart-auto"
	})

	// Once the approval is granted, the engine automatically resumes the session, clears
	// resume_approval_ref, and sends the [Engine restart] continuation prompt.
	gate.approved.Store(true)
	waitFor(t, "approved run auto-resumes to running and clears resume_approval_ref", func() bool {
		d := h2.do(http.MethodGet, "/v1/m/sessions/runs/"+runRef, admin, tenantHdr(tenant))
		_, hasRef := d.body["resume_approval_ref"]
		return d.body["state"] == stateRunning && !hasRef
	})
	waitFor(t, "continuation prompt reaches OpenCode child", func() bool {
		raw, err := os.ReadFile(recPath)
		if err != nil {
			return false
		}
		var rec openCodeFixtureRecord
		if json.Unmarshal(raw, &rec) != nil {
			return false
		}
		for _, txt := range rec.PromptTexts {
			if strings.Contains(txt, "[Engine restart]") {
				return true
			}
		}
		return false
	})

	// Pressing Stop/Interrupt on the resumed turn must succeed (never 409) and settle to idle.
	interrupted := h2.doJSON(http.MethodPost, "/v1/m/sessions/runs/"+runRef+"/interrupt", admin, map[string]any{}, tenantHdr(tenant))
	if interrupted.code != http.StatusOK {
		t.Fatalf("interrupt after auto-resume = %d %s (want 200)", interrupted.code, interrupted.raw)
	}
	waitFor(t, "interrupted run settles to idle", func() bool {
		d := h2.do(http.MethodGet, "/v1/m/sessions/runs/"+runRef, admin, tenantHdr(tenant))
		return d.body["state"] == stateIdle
	})
}

func TestHumanResumeOnEngineCutOpenCodeRunContinuesTurnAndAllowsInterrupt(t *testing.T) {
	inner := &classifiedRestartGate{ref: "apr-manual-resume"}
	gate := &classifiedRestartNoReaderGate{inner: inner}
	h, admin, tenant, prof, opts := startClassifiedOpenCodeHarness(t, gate)
	releaseFile := filepath.Join(t.TempDir(), "release")
	recPath := setOpenCodeFixture(t, prof, openCodeFixture{
		SessionID:         "ses-classified-2",
		PromptMode:        "hold",
		PromptReleasePath: releaseFile,
	})

	created := h.doJSON(http.MethodPost, "/v1/m/sessions/runs", admin, map[string]any{
		"provider_profile_ref": prof.Ref,
		"permission_mode":      "default",
	}, tenantHdr(tenant))
	if created.code != http.StatusCreated {
		t.Fatalf("create = %d %s", created.code, created.raw)
	}
	runRef := created.body["run_ref"].(string)
	waitFor(t, "conversation id", func() bool {
		d := h.do(http.MethodGet, "/v1/m/sessions/runs/"+runRef, admin, tenantHdr(tenant))
		return d.body["provider_conversation_id"] == "ses-classified-2"
	})
	_ = h.doJSON(http.MethodPost, "/v1/m/sessions/runs/"+runRef+"/input", admin, map[string]any{"text": "SLOW 90"}, tenantHdr(tenant))
	waitFor(t, "open turn", func() bool {
		d := h.do(http.MethodGet, "/v1/m/sessions/runs/"+runRef, admin, tenantHdr(tenant))
		lt, _ := d.body["last_turn"].(map[string]any)
		return d.body["state"] == stateRunning && lt["state"] == "open"
	})

	inner.requireApproval.Store(true)
	if err := h.m.Stop(context.Background()); err != nil {
		t.Fatalf("stop: %v", err)
	}

	h2 := restartHTTPModule(t, h, tenant, opts...)
	if err := h2.m.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "cut run records resume_approval_ref without reader", func() bool {
		d := h2.do(http.MethodGet, "/v1/m/sessions/runs/"+runRef, admin, tenantHdr(tenant))
		lt, _ := d.body["last_turn"].(map[string]any)
		return d.body["state"] == stateStopped && lt["state"] == "cut" && d.body["resume_approval_ref"] == "apr-manual-resume"
	})

	// Grant out-of-band, then click Resume as the initiator.
	inner.approved.Store(true)
	resumed := h2.doJSON(http.MethodPost, "/v1/m/sessions/runs/"+runRef+"/resume", admin, nil, tenantHdr(tenant))
	if resumed.code != http.StatusOK || resumed.body["state"] != stateRunning {
		t.Fatalf("manual resume = %d %s; want 200 running", resumed.code, resumed.raw)
	}
	if _, ok := resumed.body["resume_approval_ref"]; ok {
		t.Fatalf("resumed run kept stale resume_approval_ref: %s", resumed.raw)
	}
	waitFor(t, "continuation prompt after human resume reaches OpenCode", func() bool {
		raw, err := os.ReadFile(recPath)
		if err != nil {
			return false
		}
		var rec openCodeFixtureRecord
		if json.Unmarshal(raw, &rec) != nil {
			return false
		}
		for _, txt := range rec.PromptTexts {
			if strings.Contains(txt, "[Engine restart]") {
				return true
			}
		}
		return false
	})
	interrupted := h2.doJSON(http.MethodPost, "/v1/m/sessions/runs/"+runRef+"/interrupt", admin, map[string]any{}, tenantHdr(tenant))
	if interrupted.code != http.StatusOK {
		t.Fatalf("interrupt after human resume = %d %s (want 200)", interrupted.code, interrupted.raw)
	}
	waitFor(t, "interrupted human-resumed run settles to idle", func() bool {
		d := h2.do(http.MethodGet, "/v1/m/sessions/runs/"+runRef, admin, tenantHdr(tenant))
		return d.body["state"] == stateIdle
	})
}

func TestHumanResumeOnStoppedOpenCodeRunWithNoCutTurnStartsIdle(t *testing.T) {
	gate := &classifiedRestartGate{ref: "apr-idle"}
	h, admin, tenant, prof, _ := startClassifiedOpenCodeHarness(t, gate)
	setOpenCodeFixture(t, prof, openCodeFixture{SessionID: "ses-idle-resume"})

	created := h.doJSON(http.MethodPost, "/v1/m/sessions/runs", admin, map[string]any{
		"provider_profile_ref": prof.Ref,
		"permission_mode":      "default",
	}, tenantHdr(tenant))
	if created.code != http.StatusCreated {
		t.Fatalf("create = %d %s", created.code, created.raw)
	}
	runRef := created.body["run_ref"].(string)
	waitFor(t, "initial OpenCode session", func() bool {
		d := h.do(http.MethodGet, "/v1/m/sessions/runs/"+runRef, admin, tenantHdr(tenant))
		return d.body["provider_conversation_id"] == "ses-idle-resume"
	})
	if stopped := h.doJSON(http.MethodPost, "/v1/m/sessions/runs/"+runRef+"/stop", admin, nil, tenantHdr(tenant)); stopped.code != http.StatusOK {
		t.Fatalf("stop = %d %s", stopped.code, stopped.raw)
	}
	resumed := h.doJSON(http.MethodPost, "/v1/m/sessions/runs/"+runRef+"/resume", admin, nil, tenantHdr(tenant))
	if resumed.code != http.StatusOK {
		t.Fatalf("resume = %d %s", resumed.code, resumed.raw)
	}
	if resumed.body["state"] != stateIdle {
		t.Fatalf("resumed OpenCode run with no turn started has state=%v, want %q: %s", resumed.body["state"], stateIdle, resumed.raw)
	}
}

func TestResumeApprovalRejectionAndStopClearPendingResumeAndBreakLoop(t *testing.T) {
	t.Run("rejection", func(t *testing.T) {
		gate := &classifiedRestartGate{ref: "apr-reject"}
		h, admin, tenant, prof, opts := startClassifiedOpenCodeHarness(t, gate)
		setOpenCodeFixture(t, prof, openCodeFixture{
			SessionID:         "ses-reject",
			PromptMode:        "hold",
			PromptReleasePath: filepath.Join(t.TempDir(), "release"),
		})
		created := h.doJSON(http.MethodPost, "/v1/m/sessions/runs", admin, map[string]any{"provider_profile_ref": prof.Ref}, tenantHdr(tenant))
		runRef := created.body["run_ref"].(string)
		waitFor(t, "cid", func() bool {
			return h.do(http.MethodGet, "/v1/m/sessions/runs/"+runRef, admin, tenantHdr(tenant)).body["provider_conversation_id"] == "ses-reject"
		})
		_ = h.doJSON(http.MethodPost, "/v1/m/sessions/runs/"+runRef+"/input", admin, map[string]any{"text": "SLOW 90"}, tenantHdr(tenant))
		waitFor(t, "open turn", func() bool {
			lt, _ := h.do(http.MethodGet, "/v1/m/sessions/runs/"+runRef, admin, tenantHdr(tenant)).body["last_turn"].(map[string]any)
			return lt["state"] == "open"
		})
		gate.requireApproval.Store(true)
		_ = h.m.Stop(context.Background())

		h2 := restartHTTPModule(t, h, tenant, opts...)
		if err := h2.m.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "pending resume_approval_ref", func() bool {
			d := h2.do(http.MethodGet, "/v1/m/sessions/runs/"+runRef, admin, tenantHdr(tenant))
			return d.body["resume_approval_ref"] == "apr-reject"
		})

		rejected := "rejected"
		gate.outcome.Store(&rejected)
		waitFor(t, "rejection clears resume_approval_ref and engine stop reason", func() bool {
			d := h2.do(http.MethodGet, "/v1/m/sessions/runs/"+runRef, admin, tenantHdr(tenant))
			_, hasRef := d.body["resume_approval_ref"]
			reason, _ := d.body["reason"].(string)
			return d.body["state"] == stateStopped && !hasRef && !endedByTheEngine(reason)
		})

		// Another engine restart must not re-open an approval or auto-resume the rejected session.
		_ = h2.m.Stop(context.Background())
		gate.mu.Lock()
		callsBefore := gate.calls
		gate.mu.Unlock()
		h3 := restartHTTPModule(t, h2, tenant, opts...)
		if err := h3.m.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		h3.m.rt.approvalWG.Wait()
		gate.mu.Lock()
		callsAfter := gate.calls
		gate.mu.Unlock()
		if callsAfter != callsBefore {
			t.Fatalf("third start called LaunchGate %d times after rejection; want 0", callsAfter-callsBefore)
		}
	})

	t.Run("stop", func(t *testing.T) {
		gate := &classifiedRestartGate{ref: "apr-stop"}
		h, admin, tenant, prof, opts := startClassifiedOpenCodeHarness(t, gate)
		setOpenCodeFixture(t, prof, openCodeFixture{
			SessionID:         "ses-stop",
			PromptMode:        "hold",
			PromptReleasePath: filepath.Join(t.TempDir(), "release"),
		})
		created := h.doJSON(http.MethodPost, "/v1/m/sessions/runs", admin, map[string]any{"provider_profile_ref": prof.Ref}, tenantHdr(tenant))
		runRef := created.body["run_ref"].(string)
		waitFor(t, "cid", func() bool {
			return h.do(http.MethodGet, "/v1/m/sessions/runs/"+runRef, admin, tenantHdr(tenant)).body["provider_conversation_id"] == "ses-stop"
		})
		_ = h.doJSON(http.MethodPost, "/v1/m/sessions/runs/"+runRef+"/input", admin, map[string]any{"text": "SLOW 90"}, tenantHdr(tenant))
		waitFor(t, "open turn", func() bool {
			lt, _ := h.do(http.MethodGet, "/v1/m/sessions/runs/"+runRef, admin, tenantHdr(tenant)).body["last_turn"].(map[string]any)
			return lt["state"] == "open"
		})
		gate.requireApproval.Store(true)
		_ = h.m.Stop(context.Background())

		h2 := restartHTTPModule(t, h, tenant, opts...)
		if err := h2.m.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "pending resume_approval_ref", func() bool {
			d := h2.do(http.MethodGet, "/v1/m/sessions/runs/"+runRef, admin, tenantHdr(tenant))
			return d.body["resume_approval_ref"] == "apr-stop"
		})

		stopped := h2.doJSON(http.MethodPost, "/v1/m/sessions/runs/"+runRef+"/stop", admin, nil, tenantHdr(tenant))
		if stopped.code != http.StatusOK {
			t.Fatalf("stop = %d %s", stopped.code, stopped.raw)
		}
		if _, hasRef := stopped.body["resume_approval_ref"]; hasRef {
			t.Fatalf("stop kept resume_approval_ref: %s", stopped.raw)
		}
		reason, _ := stopped.body["reason"].(string)
		if endedByTheEngine(reason) {
			t.Fatalf("stop kept engine reason=%q", reason)
		}
	})
}

func startCutClassifiedOpenCodeRun(t *testing.T, gate *classifiedRestartGate, sid string) (*harness, string, model.TenantID, string, string, []Option) {
	t.Helper()
	h, admin, tenant, prof, opts := startClassifiedOpenCodeHarness(t, gate)
	recPath := setOpenCodeFixture(t, prof, openCodeFixture{
		SessionID:         sid,
		PromptMode:        "hold",
		PromptReleasePath: filepath.Join(t.TempDir(), "release"),
	})
	created := h.doJSON(http.MethodPost, "/v1/m/sessions/runs", admin, map[string]any{
		"provider_profile_ref": prof.Ref,
		"permission_mode":      "default",
	}, tenantHdr(tenant))
	if created.code != http.StatusCreated {
		t.Fatalf("create = %d %s", created.code, created.raw)
	}
	runRef := created.body["run_ref"].(string)
	waitFor(t, "cid", func() bool {
		return h.do(http.MethodGet, "/v1/m/sessions/runs/"+runRef, admin, tenantHdr(tenant)).body["provider_conversation_id"] == sid
	})
	sent := h.doJSON(http.MethodPost, "/v1/m/sessions/runs/"+runRef+"/input", admin, map[string]any{"text": "SLOW 90"}, tenantHdr(tenant))
	if sent.code != http.StatusOK && sent.code != http.StatusAccepted {
		t.Fatalf("input = %d %s", sent.code, sent.raw)
	}
	waitFor(t, "open turn", func() bool {
		d := h.do(http.MethodGet, "/v1/m/sessions/runs/"+runRef, admin, tenantHdr(tenant))
		lt, _ := d.body["last_turn"].(map[string]any)
		return d.body["state"] == stateRunning && lt["state"] == "open"
	})
	gate.requireApproval.Store(true)
	if err := h.m.Stop(context.Background()); err != nil {
		t.Fatalf("stop engine: %v", err)
	}
	h2 := restartHTTPModule(t, h, tenant, opts...)
	if err := h2.m.Start(context.Background()); err != nil {
		t.Fatalf("start restarted engine: %v", err)
	}
	waitFor(t, "pending resume_approval_ref", func() bool {
		d := h2.do(http.MethodGet, "/v1/m/sessions/runs/"+runRef, admin, tenantHdr(tenant))
		return d.body["state"] == stateStopped && d.body["resume_approval_ref"] == gate.ref
	})
	return h2, admin, tenant, runRef, recPath, opts
}

func TestResumeApprovalRevokedCredentialCancelsPendingResume(t *testing.T) {
	gate := &classifiedRestartGate{ref: "apr-revoked"}
	h2, admin, tenant, runRef, recPath, opts := startCutClassifiedOpenCodeRun(t, gate, "ses-revoked")

	// Revoke the launcher's session credential before the pending approval is granted.
	if out := h2.doJSON(http.MethodPost, "/v1/auth/logout", admin, nil, nil); out.code != http.StatusNoContent {
		t.Fatalf("logout = %d %s", out.code, out.raw)
	}
	login := h2.doJSON(http.MethodPost, "/v1/auth/login", "", map[string]any{"email": "root@x.io", "password": "supersecret1"}, nil)
	if login.code != http.StatusOK {
		t.Fatalf("login = %d %s", login.code, login.raw)
	}
	fresh := login.body["token"].(string)

	gate.approved.Store(true)
	waitFor(t, "revoked credential cancels pending resume approval", func() bool {
		d := h2.do(http.MethodGet, "/v1/m/sessions/runs/"+runRef, fresh, tenantHdr(tenant))
		_, hasRef := d.body["resume_approval_ref"]
		reason, _ := d.body["reason"].(string)
		return d.body["state"] == stateStopped && !hasRef && !endedByTheEngine(reason)
	})

	events := itemsOf(t, h2.do(http.MethodGet, "/v1/m/sessions/runs/"+runRef+"/events", fresh, tenantHdr(tenant)))
	sawCancelled := false
	for _, ev := range events {
		if ev["event"] == "resume_cancelled" { //nolint:misspell // stored value, kept for compatibility
			sawCancelled = true
			break
		}
	}
	if !sawCancelled {
		t.Fatalf("expected resume_cancelled event in lifecycle events, got %v", events) //nolint:misspell // stored value, kept for compatibility
	}
	if raw, err := os.ReadFile(recPath); err == nil {
		var rec openCodeFixtureRecord
		if json.Unmarshal(raw, &rec) == nil {
			for _, txt := range rec.PromptTexts {
				if strings.Contains(txt, "[Engine restart]") {
					t.Fatalf("revoked launcher reached OpenCode tool with continuation prompt: %q", txt)
				}
			}
		}
	}

	// A subsequent restart must keep the run stopped and not launch or re-request approval.
	_ = h2.m.Stop(context.Background())
	gate.mu.Lock()
	callsBefore := gate.calls
	gate.mu.Unlock()
	h3 := restartHTTPModule(t, h2, tenant, opts...)
	if err := h3.m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	h3.m.rt.approvalWG.Wait()
	gate.mu.Lock()
	callsAfter := gate.calls
	gate.mu.Unlock()
	if callsAfter != callsBefore {
		t.Fatalf("restart called LaunchGate %d times after credential revocation; want 0", callsAfter-callsBefore)
	}
}

func TestResumeApprovalChainedGateUpdatesRefAndAutoResumes(t *testing.T) {
	gate := &classifiedRestartGate{ref: "apr-chain-1", chainRef: "apr-chain-2"}
	h2, admin, tenant, runRef, recPath, _ := startCutClassifiedOpenCodeRun(t, gate, "ses-chain")

	// Approving the first gate triggers a second gate; abortReservation must record the new ref on the row
	// so watchResumeApproval stays attached and resumes once the second gate is approved.
	gate.approved.Store(true)
	waitFor(t, "row records second chained resume_approval_ref", func() bool {
		d := h2.do(http.MethodGet, "/v1/m/sessions/runs/"+runRef, admin, tenantHdr(tenant))
		return d.body["state"] == stateStopped && d.body["resume_approval_ref"] == "apr-chain-2"
	})

	gate.chainApproved.Store(true)
	waitFor(t, "chained approval auto-resumes run and clears resume_approval_ref", func() bool {
		d := h2.do(http.MethodGet, "/v1/m/sessions/runs/"+runRef, admin, tenantHdr(tenant))
		_, hasRef := d.body["resume_approval_ref"]
		return d.body["state"] == stateRunning && !hasRef
	})
	waitFor(t, "continuation prompt after chained approval reaches OpenCode child", func() bool {
		raw, err := os.ReadFile(recPath)
		if err != nil {
			return false
		}
		var rec openCodeFixtureRecord
		if json.Unmarshal(raw, &rec) != nil {
			return false
		}
		for _, txt := range rec.PromptTexts {
			if strings.Contains(txt, "[Engine restart]") {
				return true
			}
		}
		return false
	})
	if interrupted := h2.doJSON(http.MethodPost, "/v1/m/sessions/runs/"+runRef+"/interrupt", admin, map[string]any{}, tenantHdr(tenant)); interrupted.code != http.StatusOK {
		t.Fatalf("interrupt after chained auto-resume = %d %s (want 200)", interrupted.code, interrupted.raw)
	}
	waitFor(t, "interrupted run settles to idle", func() bool {
		return h2.do(http.MethodGet, "/v1/m/sessions/runs/"+runRef, admin, tenantHdr(tenant)).body["state"] == stateIdle
	})
}
