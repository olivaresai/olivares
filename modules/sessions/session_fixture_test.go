// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func newSessionPeersFixture(t *testing.T, templated bool, opts ...Option) (*orchestrationFixture, auth.Principal, string) {
	t.Helper()
	// The shared session credential carries the launcher's narrowed authority; these
	// ordinary sessions need no orchestration grant, which only Business mints.
	f := newOrchestrationFixture(t, nil, opts...)
	// Relaunch the sender in a registered folder so the peer choice matches the
	// console's same-folder candidates; the initial fixture run had its own folder.
	if _, err := f.h.m.stopRun(t.Context(), f.tenant, f.run, "fixture", model.ActorSystem); err != nil {
		t.Fatal(err)
	}
	folder := f.h.doJSON("POST", "/v1/m/sessions/workspaces", f.admin, map[string]any{"root_path": t.TempDir(), "name": "Peer folder"}, tenantHdr(f.tenant))
	if folder.code != http.StatusCreated {
		t.Fatalf("peer folder = %d", folder.code)
	}
	// These module-level process doubles need no provider conversation frame;
	// canonical session identity and liveness still come from the real runtime.
	f.h.m.rt.Runner.(*fakeRunner).initSID = ""
	templateID := ""
	if templated {
		tpl := f.h.doJSON("POST", "/v1/m/sessions/templates", f.admin, map[string]any{"name": "Peer cohort", "body": map[string]any{}}, tenantHdr(f.tenant))
		if tpl.code != http.StatusCreated {
			t.Fatalf("peer template = %d %s", tpl.code, tpl.raw)
		}
		templateID = tpl.body["id"].(string)
	}
	sender, err := f.h.m.createRun(t.Context(), f.tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: f.source.actor.Actor(), ActorKind: model.ActorSystem,
		WorkspaceRef: folder.body["workspace_ref"].(string), ProviderProfileRef: f.profile, TemplateID: templateID,
	})
	if err != nil {
		t.Fatal(err)
	}
	f.run, f.sid = sender.RunRef, f.source.last.SessionRef
	f.resolver.admit("session", f.sid)
	a := auth.NewAuthenticator(f.h.st, nil)
	launcher, err := a.Authenticate(t.Context(), f.admin)
	if err != nil {
		t.Fatal(err)
	}
	// The fixture starts its sessions in process, which records no launcher. They are the
	// administrator's, whose credential the sender's session carries: record it, as a
	// person's launch does (launcher_user_id).
	setRunColumns(t, f.h.m, f.tenant, f.run, model.Record{colRunLauncherUserID: launcher.UserID.String()})
	live, _ := f.h.m.rt.getLive(f.tenant, f.run)
	issuer := auth.NewSessionCredentials(a, func(context.Context, auth.SessionScope) error { return nil })
	bearer, err := issuer.Mint(t.Context(), launcher, auth.SessionScope{
		TenantID: f.tenant, WorkspaceID: f.workspace, FolderRef: "test-folder", FolderPath: live.companion.Dir,
		SessionRef: f.sid, RunRef: f.run, AgentRef: live.agentRef, Holder: live.claim.Holder, Fence: live.claim.Fence,
	})
	if err != nil {
		t.Fatal(err)
	}
	p, err := issuer.Authenticate(t.Context(), bearer)
	if err != nil {
		t.Fatal(err)
	}
	return f, p, templateID
}

// Separate account homes give each fixture process its own provider identity;
// these are empty owned directories, never signed-in vendor accounts.
func newSessionPeer(t *testing.T, f *orchestrationFixture, templateID, folderRef string) (string, string) {
	t.Helper()
	created := f.h.doJSON("POST", "/v1/m/sessions/provider-profiles", f.admin, map[string]any{
		"driver": "claude", "config_home": t.TempDir(), "user_home": t.TempDir(),
	}, tenantHdr(f.tenant))
	if created.code != http.StatusCreated {
		t.Fatalf("peer profile = %d", created.code)
	}
	actor, err := auth.NewSystemOperator("test:peer-runtime", "exercise the run peer API with owned protocol fixtures")
	if err != nil {
		t.Fatal(err)
	}
	sender := f.h.do("GET", "/v1/m/sessions/runs/"+f.run, f.admin, tenantHdr(f.tenant))
	if sender.code != http.StatusOK {
		t.Fatalf("sender folder read = %d", sender.code)
	}
	if folderRef == "" {
		folderRef = sender.body["workspace_ref"].(string)
	}
	run, err := f.h.m.createRun(t.Context(), f.tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: actor.Actor(), ActorKind: model.ActorSystem,
		WorkspaceRef: folderRef, ProviderProfileRef: created.body["profile_ref"].(string), TemplateID: templateID,
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := f.source.last.SessionRef
	f.resolver.admit("session", sid)
	// The administrator's session too (see newSessionPeersFixture).
	launcher, err := auth.NewAuthenticator(f.h.st, nil).Authenticate(t.Context(), f.admin)
	if err != nil {
		t.Fatal(err)
	}
	setRunColumns(t, f.h.m, f.tenant, run.RunRef, model.Record{colRunLauncherUserID: launcher.UserID.String()})
	return sid, run.RunRef
}

// setRunColumns writes columns on a stored run, as a fixture's seed.
func setRunColumns(t *testing.T, m *Module, tenant model.TenantID, runRef string, columns model.Record) {
	t.Helper()
	ctx := context.Background()
	if err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		rec, err := findRunRec(ctx, repo, runRef)
		if err != nil {
			return err
		}
		for k, v := range columns {
			rec[k] = v
		}
		_, err = repo.Update(ctx, rec)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

type orchestrationTestScope struct{ h *harness }

type orchestrationTestCredentials struct {
	m     *Module
	a     *auth.Authenticator
	actor auth.Principal
	last  WorkSessionCredential
}

type orchestrationFixture struct {
	h                               *harness
	resolver                        *k2WorkIdentity
	source                          *orchestrationTestCredentials
	tenant                          model.TenantID
	workspace                       model.ID
	profile, admin, token, run, sid string
}

// newOrchestrationFixture launches one session on a Claude profile. With capabilities, the
// profile carries an orchestrator session work grant of them (an orchestration credential,
// Olivares AI Business); nil carries none, so the launch holds the worker's own
// credential, as every edition issues.
func newOrchestrationFixture(t *testing.T, capabilities []string, opts ...Option) *orchestrationFixture {
	return newOrchestrationFixtureInWorkspace(t, capabilities, false, opts...)
}

func (f *orchestrationFixture) patchGrant(t *testing.T, grant any) { //nolint:unused // used by modules/sessions/orchestration_work_test.go (//go:build enterprise)
	t.Helper()
	r := f.h.doJSON(http.MethodPatch, "/v1/m/sessions/provider-profiles/"+f.profile, f.admin, map[string]any{"session_work_grant": grant}, tenantHdr(f.tenant))
	if r.code != http.StatusOK {
		t.Fatalf("patch grant = %d %s", r.code, r.raw)
	}
}

func newOrchestrationFixtureInWorkspace(t *testing.T, capabilities []string, nondefault bool, opts ...Option) *orchestrationFixture {
	t.Helper()
	resolver := newK2WorkIdentity()
	baseOpts := []Option{WithRunner(&fakeRunner{initSID: "orchestration-provider-fixture"}), WithCredentialSource(staticCred()), WithWorkIdentityResolver(resolver), WithWorkContentGuard(allowWorkContent{})}
	m := New(append(baseOpts, opts...)...)
	m.UseExecutionEnvironmentRef(testEnvRef)
	m.UseSessionWorkspaceRoot(t.TempDir())
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "orchestration-loop")
	workspace := workAPIWorkspace(t, h, tenant)
	if nondefault {
		if err := h.st.Mutate(context.Background(), tenant, func(sc store.Scope) error {
			ws, err := sc.Workspaces().Create(context.Background(), model.Workspace{Name: "Project", Slug: "project", Status: model.StatusActive})
			workspace = ws.ID
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	actor, err := auth.NewSystemOperator("test:orchestration-runtime", "exercise profile-bound orchestration credentials")
	if err != nil {
		t.Fatal(err)
	}
	source := &orchestrationTestCredentials{m: m, a: auth.NewAuthenticator(h.st, nil), actor: actor}
	m.WorkSessionCreds = source
	m.OrchestrationScopes = orchestrationTestScope{h}
	body := map[string]any{"driver": "claude", "config_home": t.TempDir(), "user_home": t.TempDir()}
	if capabilities != nil {
		body["session_work_grant"] = map[string]any{"role": "orchestrator", "workspace_id": workspace, "capabilities": capabilities}
	}
	created := h.doJSON(http.MethodPost, "/v1/m/sessions/provider-profiles", admin, body, tenantHdr(tenant))
	if created.code != http.StatusCreated {
		t.Fatalf("profile = %d %s", created.code, created.raw)
	}
	profile := created.body["profile_ref"].(string)
	run, err := m.createRun(context.Background(), tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: actor.Actor(), ActorKind: model.ActorSystem, AgentRef: "orchestrator:" + model.NewID().String(), ProviderProfileRef: profile})
	if err != nil {
		t.Fatalf("orchestrator launch: %v", err)
	}
	credential := source.last
	if credential.Token == "" {
		t.Fatal("orchestrator launch did not inject a credential")
	}
	resolver.admit("session", credential.SessionRef)
	f := &orchestrationFixture{h: h, resolver: resolver, source: source, tenant: tenant, workspace: workspace, profile: profile, admin: admin, token: credential.Token, run: run.RunRef, sid: credential.SessionRef}
	return f
}

func (s orchestrationTestScope) WithScope(ctx context.Context, p auth.Principal, tenant model.TenantID, mutate bool, fn func(store.Scope) error) error {
	op := s.h.st.View
	if mutate {
		op = s.h.st.Mutate
	}
	return op(ctx, tenant, func(sc store.Scope) error { return s.h.m.WithOrchestrationWorkScope(ctx, sc, p, tenant, mutate, fn) })
}

func (s *orchestrationTestCredentials) Mint(ctx context.Context, req WorkSessionCredentialRequest) (WorkSessionCredential, error) {
	spec, err := s.m.OrchestrationCredentialSpec(ctx, req, true)
	if err != nil {
		return WorkSessionCredential{}, err
	}
	var c WorkSessionCredential
	if spec != nil {
		issued, err := s.a.IssueOrchestrationSessionCredential(ctx, s.actor, *spec)
		if err != nil {
			return c, err
		}
		c = WorkSessionCredential{ID: issued.ID, Token: issued.Token, Tenant: issued.Tenant, SessionRef: issued.SessionRef, RunRef: issued.RunRef, AgentRef: issued.AgentRef, ClaimFence: issued.ClaimFence, NotAfter: issued.ExpiresAt}
	} else {
		issued, err := s.a.IssueWorkSessionCredential(ctx, s.actor, auth.WorkSessionCredentialSpec{Tenant: req.Tenant, SessionRef: req.SessionRef, RunRef: req.RunRef, AgentRef: req.AgentRef, ClaimFence: req.ClaimFence})
		if err != nil {
			return c, err
		}
		c = WorkSessionCredential{ID: issued.ID, Token: issued.Token, Tenant: issued.Tenant, SessionRef: issued.SessionRef, RunRef: issued.RunRef, AgentRef: issued.AgentRef, ClaimFence: issued.ClaimFence, NotAfter: issued.ExpiresAt}
	}
	s.last = c
	return c, nil
}

func (s *orchestrationTestCredentials) Renew(ctx context.Context, id model.ID, req WorkSessionCredentialRequest) (time.Time, error) {
	spec, err := s.m.OrchestrationCredentialSpec(ctx, req, false)
	if err != nil {
		return time.Time{}, err
	}
	if spec != nil {
		return s.a.RenewOrchestrationSessionCredential(ctx, s.actor, id, *spec)
	}
	return s.a.RenewWorkSessionCredential(ctx, s.actor, id, auth.WorkSessionCredentialSpec{Tenant: req.Tenant, SessionRef: req.SessionRef, RunRef: req.RunRef, AgentRef: req.AgentRef, ClaimFence: req.ClaimFence})
}

func (s *orchestrationTestCredentials) Revoke(ctx context.Context, id model.ID, req WorkSessionCredentialRequest) error {
	spec := auth.WorkSessionCredentialSpec{Tenant: req.Tenant, SessionRef: req.SessionRef, RunRef: req.RunRef, AgentRef: req.AgentRef, ClaimFence: req.ClaimFence}
	err := s.a.RevokeWorkSessionCredential(ctx, s.actor, id, spec)
	if errors.Is(err, auth.ErrUnauthenticated) {
		return s.a.RevokeOrchestrationRuntimeCredential(ctx, s.actor, id, spec)
	}
	return err
}
