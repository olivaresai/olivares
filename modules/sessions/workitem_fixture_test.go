// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type allowWorkIdentity struct{}

func (allowWorkIdentity) ResolveParticipant(_ context.Context, _ model.TenantID, _ model.ID, kind, ref string) (Participant, error) {
	return Participant{Kind: kind, CanonicalRef: ref, Active: true, WorkspaceEligible: true}, nil
}

func (allowWorkIdentity) SessionActsForAgent(context.Context, model.TenantID, string, string) (bool, error) {
	return true, nil
}

func (allowWorkIdentity) ObserveAgentWorkAuthority(
	context.Context, model.TenantID, model.ID, string, string,
) (WorkAgentAuthoritySnapshot, error) {
	return WorkAgentAuthoritySnapshot{Eligible: true, Digest: "test-authority", Token: true}, nil
}

func (allowWorkIdentity) LockAgentWorkAuthority(
	context.Context, store.Scope, WorkAgentAuthoritySnapshot,
) error {
	return nil
}

func (allowWorkIdentity) ValidateAgentWorkAuthorityInScope(
	context.Context, store.Scope, WorkAgentAuthoritySnapshot,
) error {
	return nil
}

type allowWorkContent struct{}

func (allowWorkContent) Inspect(context.Context, model.TenantID, model.ID, string, []byte) (ContentDecision, error) {
	return ContentDecision{Allowed: true, Code: "clean"}, nil
}

type recordingWorkSink struct { //nolint:unused // used by modules/sessions/communication_schema_test.go (//go:build enterprise)
	mu       sync.Mutex
	events   []WorkEventEnvelope
	attempts []WorkEventEnvelope
	err      error
}

func (s *recordingWorkSink) IngestDurable(_ context.Context, e WorkEventEnvelope) error { //nolint:unused // used by modules/sessions/joined_apply_postcommit_drain_test.go (//go:build enterprise)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.attempts = append(s.attempts, e)
	if s.err != nil {
		return s.err
	}
	s.events = append(s.events, e)
	return nil
}

type workFixture struct {
	m         *Module
	st        store.Store
	tenant    model.TenantID
	workspace model.ID
	principal WorkPrincipal
}

func newWorkFixture(t *testing.T, dsn string, config func(*store.Config)) workFixture {
	t.Helper()
	m := New(WithWorkIdentityResolver(allowWorkIdentity{}), WithWorkContentGuard(allowWorkContent{}))
	cfg := store.Config{Engine: store.EngineSQLite, DSN: dsn, Debug: true}
	if config != nil {
		config(&cfg)
	}
	st, err := engine.Open(context.Background(), cfg, m.RegisterSchema)
	if err != nil {
		t.Fatal(err)
	}
	var tenant model.TenantID
	if err := st.System(context.Background(), func(sc store.SystemScope) error {
		if _, err := sc.EnsureSystemTenant(context.Background()); err != nil {
			return err
		}
		org, err := sc.CreateOrg(context.Background(), model.Org{Name: "work", Slug: "work", Status: model.StatusActive})
		tenant = org.TenantID
		return err
	}); err != nil {
		_ = st.Close()
		t.Fatal(err)
	}
	var workspace model.ID
	if err := st.View(context.Background(), tenant, func(sc store.Scope) error {
		ws, err := sc.DefaultWorkspace(context.Background())
		workspace = ws.ID
		return err
	}); err != nil {
		_ = st.Close()
		t.Fatal(err)
	}
	m.UseData(api.NewModuleData(st))
	bindStoreStanding(m, st)
	return workFixture{
		m: m, st: st, tenant: tenant, workspace: workspace,
		principal: WorkPrincipal{ActorKind: model.ActorUser, ActorRef: model.NewID().String(), Actor: "user:" + model.NewID().String(), Admin: true},
	}
}

type permissionSetWorkAuthorizer map[auth.Permission]bool

func (a permissionSetWorkAuthorizer) Authorize(_ context.Context, req auth.Request) auth.Decision {
	return auth.Decision{Allow: a[req.Permission]}
}

func workAPIWorkspace(t *testing.T, h *harness, tenant model.TenantID) model.ID {
	t.Helper()
	var id model.ID
	if err := h.st.View(context.Background(), tenant, func(sc store.Scope) error {
		workspace, err := sc.DefaultWorkspace(context.Background())
		if err == nil {
			id = workspace.ID
		}
		return err
	}); err != nil {
		t.Fatalf("default workspace: %v", err)
	}
	return id
}

func workAPIRoleTokenIn(t *testing.T, h *harness, admin string, tenant model.TenantID, role, email string, workspace model.ID) string {
	t.Helper()
	const password = "work-api-pass1"
	user := map[string]any{
		"email": email, "password": password, "tenant": tenant.String(), "role": role,
	}
	if !workspace.IsZero() {
		user["workspace_id"] = workspace.String()
	}
	created := h.doJSON(http.MethodPost, "/v1/users", admin, user, nil)
	if created.code != http.StatusCreated {
		t.Fatalf("create %s user = %d %s", role, created.code, created.raw)
	}
	login := h.doJSON(http.MethodPost, "/v1/auth/login", "", map[string]any{
		"email": email, "password": password,
	}, nil)
	if login.code != http.StatusOK {
		t.Fatalf("login %s = %d %s", role, login.code, login.raw)
	}
	token, _ := login.body["token"].(string)
	return token
}

func workAPICreateWorkspace(t *testing.T, h *harness, tenant model.TenantID, slug string) model.ID {
	t.Helper()
	var id model.ID
	if err := h.st.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		created, err := sc.Workspaces().Create(context.Background(), model.Workspace{
			Name: strings.ToUpper(slug), Slug: slug, Status: model.StatusActive,
		})
		if err == nil {
			id = created.ID
		}
		return err
	}); err != nil {
		t.Fatalf("create workspace %s: %v", slug, err)
	}
	return id
}

// k2WorkIdentity is a DENY-CLOSED resolver with the same shape as the
// production one (cmd/olivares/workkernel.go:53-187): a participant is eligible
// only if registered, and a session acts for an agent only if that exact agent
// identity drives it. allowWorkIdentity says yes to everything, so a test built
// on it cannot tell an identity check from its absence.
type k2WorkIdentity struct {
	mu sync.Mutex
	// drives maps a canonical sid onto the agent identity ref that runs it,
	// mirroring session.AgentID -> agent.IdentityID in the real resolver.
	drives map[string]string
	// eligible holds "<kind>|<ref>" for every registered participant.
	eligible map[string]bool
}

func newK2WorkIdentity() *k2WorkIdentity {
	return &k2WorkIdentity{drives: map[string]string{}, eligible: map[string]bool{}}
}

func (r *k2WorkIdentity) admit(kind, ref string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.eligible[kind+"|"+ref] = true
}

func (r *k2WorkIdentity) ResolveParticipant(
	_ context.Context, _ model.TenantID, _ model.ID, kind, ref string,
) (Participant, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.eligible[kind+"|"+ref] {
		return Participant{Kind: kind, CanonicalRef: ref}, nil
	}
	return Participant{Kind: kind, CanonicalRef: ref, Active: true, WorkspaceEligible: true}, nil
}

func (r *k2WorkIdentity) SessionActsForAgent(
	_ context.Context, _ model.TenantID, sid, agentRef string,
) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return agentRef != "" && r.drives[sid] == agentRef, nil
}

func (r *k2WorkIdentity) ObserveAgentWorkAuthority(
	_ context.Context,
	_ model.TenantID,
	_ model.ID,
	canonicalRef string,
	_ string,
) (WorkAgentAuthoritySnapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	eligible := canonicalRef != "" && r.eligible["agent|"+canonicalRef]
	return WorkAgentAuthoritySnapshot{
		Eligible: eligible, Digest: "test-authority:" + canonicalRef, Token: canonicalRef,
	}, nil
}

func (r *k2WorkIdentity) LockAgentWorkAuthority(
	_ context.Context,
	_ store.Scope,
	snapshot WorkAgentAuthoritySnapshot,
) error {
	canonicalRef, ok := snapshot.Token.(string)
	if !ok {
		return store.ErrRowLockUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.eligible["agent|"+canonicalRef] {
		return store.ErrConflict
	}
	return nil
}

func (r *k2WorkIdentity) ValidateAgentWorkAuthorityInScope(
	ctx context.Context,
	sc store.Scope,
	snapshot WorkAgentAuthoritySnapshot,
) error {
	return r.LockAgentWorkAuthority(ctx, sc, snapshot)
}

func (r *k2WorkIdentity) AuthenticatedAgentMatches(
	_ context.Context,
	_ model.TenantID,
	canonicalRef string,
	authenticatedRef string,
) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return canonicalRef != "" && r.drives["principal:"+authenticatedRef] == canonicalRef, nil
}

func (r *k2WorkIdentity) authenticate(externalRef, canonicalRef string) { //nolint:unused // used by modules/sessions/communication_authority_test.go (//go:build enterprise)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.drives["principal:"+externalRef] = canonicalRef
}

// k2AgentToken uses the production exact-session issuer whenever sessionRef is
// present. The empty-session branch remains an ordinary agent token for launch
// preflight tests: a launcher has no canonical SID until the runtime admits it.
// Nothing here fabricates a Principal; the HTTP middleware authenticates the
// bearer and applies core/auth's private permission ceiling.
func k2AgentToken(
	t *testing.T,
	h *harness,
	tenant model.TenantID,
	agentRef, sessionRef, role string,
) string {
	return k2AgentTokenAtFence(t, h, tenant, agentRef, sessionRef, role, 1)
}

type workSchemaCaptureRegistry struct {
	descriptors []model.EntityDescriptor
}

func k2AgentTokenAtFence(
	t *testing.T,
	h *harness,
	tenant model.TenantID,
	agentRef, sessionRef, role string,
	claimFence int64,
) string {
	return k2AgentTokenForRunAtFence(
		t, h, tenant, agentRef, sessionRef, role, model.NewID().String(), claimFence,
	)
}

func k2AgentTokenForRunAtFence(
	t *testing.T,
	h *harness,
	tenant model.TenantID,
	agentRef, sessionRef, role, runRef string,
	claimFence int64,
) string {
	t.Helper()
	if sessionRef != "" {
		actor, err := auth.NewSystemOperator("test:sessions-runtime", "mint an admitted test session credential")
		if err != nil {
			t.Fatalf("build runtime issuer: %v", err)
		}
		issued, err := auth.NewAuthenticator(h.st, nil).IssueWorkSessionCredential(
			context.Background(), actor, auth.WorkSessionCredentialSpec{
				Tenant: tenant, SessionRef: sessionRef, RunRef: runRef,
				AgentRef: agentRef, ClaimFence: claimFence,
			})
		if err != nil {
			t.Fatalf("mint work-session credential: %v", err)
		}
		return issued.Token
	}
	cred, err := auth.NewCredential(auth.PrefixToken)
	if err != nil {
		t.Fatalf("mint agent credential: %v", err)
	}
	if err := h.st.AuthMutate(context.Background(), func(as store.AuthScope) error {
		_, err := as.Tokens().Create(context.Background(), model.APIToken{
			Name: "k2-agent-" + agentRef, Selector: cred.Selector, SecretHash: cred.SecretHash,
			BoundTenantID: tenant, Role: role, AgentRef: agentRef,
		})
		return err
	}); err != nil {
		t.Fatalf("store agent token: %v", err)
	}
	return cred.Token
}
