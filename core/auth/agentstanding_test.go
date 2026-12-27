// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/auth/authtest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// agentLifecycle is an agent lifecycle whose answers a test changes. Each answer reads the
// authenticator's own store, as the governance module's does. The embedded store has one
// connection: a question asked inside an auth view would wait for itself, so the bound
// below turns that into a failure instead of a test that never ends.
type agentLifecycle struct {
	st      store.Store
	sponsor string          // external_id of every agent's sponsor
	stopped map[string]bool // the registered agents, and whether each was stopped by a decision
	blocked string          // the agent that the lifecycle blocks by itself
	broken  error           // set: the lifecycle cannot be read
}

func (l *agentLifecycle) read(ctx context.Context, tenant model.TenantID) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := l.st.View(ctx, tenant, func(sc store.Scope) error {
		_, err := sc.DefaultWorkspace(ctx)
		return err
	}); err != nil {
		return err
	}
	return l.broken
}

func (l *agentLifecycle) CheckAgentForExchange(ctx context.Context, tenant model.TenantID, agentRef, sponsorRef string) error {
	if err := l.read(ctx, tenant); err != nil {
		return err
	}
	if stopped, known := l.stopped[agentRef]; !known || stopped || agentRef == l.blocked || sponsorRef != l.sponsor {
		return errors.New("the agent is unknown, stopped or another person's")
	}
	return nil
}

func (l *agentLifecycle) AgentStanding(ctx context.Context, tenant model.TenantID, agentRef string, heldBy []string) (registered bool, stopped string, err error) {
	stopped, err = l.AgentStopped(ctx, tenant, agentRef)
	_, registered = l.stopped[agentRef]
	if err != nil || !registered || stopped != "" {
		return registered && err == nil, stopped, err
	}
	switch {
	case agentRef == l.blocked:
		stopped = "is blocked"
	case heldBy != nil && !slices.Contains(heldBy, l.sponsor):
		stopped = auth.AgentOfAnotherSponsor
	}
	return true, stopped, nil
}

func (l *agentLifecycle) AgentStopped(ctx context.Context, tenant model.TenantID, agentRef string) (why string, err error) {
	if err := l.read(ctx, tenant); err != nil {
		return "", err
	}
	if l.stopped[agentRef] {
		return "is offboarded", nil
	}
	return "", nil
}

const (
	standingAgent       = "agent:night-reports"
	standingOtherAgent  = "agent:day-reports"
	standingSponsor     = "idp-sponsor-of-reports"
	standingNextSponsor = "idp-next-sponsor-of-reports"
)

// standingFixture is a tenant with two registered agents and their sponsor, an administrator.
type standingFixture struct {
	t         *testing.T
	ctx       context.Context
	st        store.Store
	a         *auth.Authenticator
	super     auth.Principal
	tenant    model.TenantID
	workspace model.ID
	lifecycle *agentLifecycle
	login     string // the sponsor's own sign-in
	sponsor   auth.Principal
}

func newStandingFixture(t *testing.T) *standingFixture {
	t.Helper()
	f := &standingFixture{t: t, ctx: t.Context(), st: testStore(t)}
	f.a = auth.NewAuthenticator(f.st, nil)
	f.super = mustSuperadmin(t, f.ctx, f.a)
	f.tenant = provisionTenant(t, f.st, "agent-standing")
	if err := f.st.View(f.ctx, f.tenant, func(sc store.Scope) error {
		ws, err := sc.DefaultWorkspace(f.ctx)
		f.workspace = ws.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	f.lifecycle = &agentLifecycle{
		st: f.st, sponsor: standingSponsor,
		stopped: map[string]bool{standingAgent: false, standingOtherAgent: false},
	}
	f.a.SetAgentLifecycleChecker(f.lifecycle)
	f.login = f.administrator("sponsor@standing.test", standingSponsor)
	f.sponsor = f.authenticate(f.login)
	return f
}

// administrator creates an administrator of the tenant that the identity provider knows as
// externalID, and returns its sign-in.
func (f *standingFixture) administrator(email, externalID string) string {
	f.t.Helper()
	return f.person(email, externalID, auth.RoleAdmin)
}

// person is administrator for any role.
func (f *standingFixture) person(email, externalID, role string) string {
	f.t.Helper()
	const password = "standing-pass-123"
	user, err := f.a.CreateUser(f.ctx, f.super, auth.NewUser{Email: email, Password: password, Tenant: f.tenant, Role: role})
	if err != nil {
		f.t.Fatalf("create %s: %v", email, err)
	}
	authtest.EditUser(f.t, f.st, user.ID, func(u *model.User) { u.ExternalID = externalID })
	login, _, err := f.a.Login(f.ctx, email, password, "127.0.0.1")
	if err != nil {
		f.t.Fatalf("sign %s in: %v", email, err)
	}
	return login
}

func (f *standingFixture) authenticate(token string) auth.Principal {
	f.t.Helper()
	p, err := f.a.Authenticate(f.ctx, token)
	if err != nil {
		f.t.Fatalf("authenticate: %v", err)
	}
	return p
}

// exchange exchanges subject as change shapes the request.
func (f *standingFixture) exchange(subject string, change func(*auth.ExchangeRequest)) auth.ExchangeResult {
	f.t.Helper()
	req := accessReq(subject)
	if change != nil {
		change(&req)
	}
	res, err := f.a.ExchangeToken(f.ctx, f.sponsor, req)
	if err != nil {
		f.t.Fatalf("exchange: %v", err)
	}
	return res
}

// agentToken is a token the sponsor obtained for agentRef, with all of the sponsor's
// authority.
func (f *standingFixture) agentToken(agentRef string) auth.ExchangeResult {
	f.t.Helper()
	return f.exchange(f.login, func(r *auth.ExchangeRequest) {
		r.RequestedActorRef, r.Scope = agentRef, []string{auth.VerbAdmin}
	})
}

// endsWithTheAgent proves that token works while agentRef may act, is refused as soon as it
// may not, and works again if it is given back.
func (f *standingFixture) endsWithTheAgent(token, agentRef string) {
	f.t.Helper()
	if _, err := f.a.Authenticate(f.ctx, token); err != nil {
		f.t.Fatalf("a credential of an agent that may act = %v", err)
	}
	f.lifecycle.stopped[agentRef] = true
	if _, err := f.a.Authenticate(f.ctx, token); !errors.Is(err, auth.ErrUnauthenticated) {
		f.t.Fatalf("a credential of the stopped agent = %v, want it refused", err)
	}
	f.lifecycle.stopped[agentRef] = false
	if _, err := f.a.Authenticate(f.ctx, token); err != nil {
		f.t.Fatalf("a credential of the agent given back = %v", err)
	}
}

// The token an agent holds stops with the agent wherever a principal is rebuilt from it, and
// not when the token expires. It stops too when the person it was made for sponsors the
// agent no more.
func TestAStoppedAgentsTokenIsRefusedWhereverItIsRead(t *testing.T) {
	f := newStandingFixture(t)
	issued := f.agentToken(standingAgent)
	p := f.authenticate(issued.AccessToken)
	ref, ok := p.Ref()
	if !ok || p.AgentIdentity != standingAgent {
		t.Fatalf("the agent's principal = %+v", p)
	}
	queued, ok := auth.QueuedCredentialFrom(p)
	if !ok {
		t.Fatal("the agent's token has no durable reference")
	}
	queued, err := f.a.BindQueuedCredential(f.ctx, queued)
	if err != nil {
		t.Fatal(err)
	}
	found := func(p auth.Principal, found bool, err error) error {
		if err == nil && !found {
			return auth.ErrUnauthenticated
		}
		return err
	}
	for name, read := range map[string]func(context.Context) error{
		"authentication": func(ctx context.Context) error {
			_, err := f.a.Authenticate(ctx, issued.AccessToken)
			return err
		},
		"the evidence of a mutation": func(ctx context.Context) error {
			_, err := f.a.ResolvePrincipalScope(ctx, ref, f.tenant)
			return err
		},
		"a request resumed from the queue": func(ctx context.Context) error {
			_, err := f.a.RevalidateQueuedCredential(ctx, queued)
			return err
		},
		"the token by its id": func(ctx context.Context) error {
			return found(f.a.PrincipalForToken(ctx, issued.Stored.ID))
		},
		"an access evaluation": func(ctx context.Context) error {
			return found(f.a.TenantEvaluationPrincipal(ctx, f.tenant, f.sponsor, auth.KindToken, issued.Stored.ID.String(), false, auth.AAL1))
		},
		"the effective rights": func(ctx context.Context) error {
			return found(f.a.EffectiveRightsPrincipal(ctx, f.tenant, f.sponsor, auth.KindToken, issued.Stored.ID))
		},
		"the tenant's principals": func(ctx context.Context) error {
			all, err := f.a.TenantPrincipals(ctx, f.tenant, auth.AAL1)
			for _, one := range all {
				if one.CredID == issued.Stored.ID {
					return nil
				}
			}
			return found(auth.Principal{}, false, err)
		},
	} {
		t.Run(name, func(t *testing.T) {
			// ResolvePrincipalScope asks its caller for a deadline.
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			if err := read(ctx); err != nil {
				t.Fatalf("while the agent may act = %v", err)
			}
			f.lifecycle.stopped[standingAgent] = true
			if err := read(ctx); !errors.Is(err, auth.ErrUnauthenticated) {
				t.Errorf("once the agent may not act = %v, want it refused", err)
			}
			f.lifecycle.stopped[standingAgent] = false
			if err := read(ctx); err != nil {
				t.Errorf("once the agent may act again = %v", err)
			}
			f.lifecycle.sponsor = standingNextSponsor
			if err := read(ctx); !errors.Is(err, auth.ErrUnauthenticated) {
				t.Errorf("once another person sponsors the agent = %v, want it refused", err)
			}
			f.lifecycle.sponsor, f.lifecycle.blocked = standingSponsor, standingAgent
			if err := read(ctx); !errors.Is(err, auth.ErrUnauthenticated) {
				t.Errorf("once the lifecycle blocks the agent = %v, want it refused", err)
			}
			f.lifecycle.blocked = ""
			if err := read(ctx); err != nil {
				t.Errorf("once its sponsor has the agent back = %v", err)
			}
		})
	}
	// Another agent of the same sponsor, and the sponsor, are not touched.
	f.lifecycle.stopped[standingAgent] = true
	f.authenticate(f.agentToken(standingOtherAgent).AccessToken)
	f.authenticate(f.login)
}

// What an agent may do is asked for by name: its token reads unless the exchange names more,
// whichever way the exchange names the agent. A person's own token keeps the person's
// authority.
func TestAnAgentsTokenReadsUnlessMoreIsNamed(t *testing.T) {
	f := newStandingFixture(t)
	agent := f.agentToken(standingAgent).AccessToken
	forAgent := func(r *auth.ExchangeRequest) { r.RequestedActorRef = standingAgent }
	for name, tc := range map[string]struct {
		subject     string
		change      func(*auth.ExchangeRequest)
		role, scope string
	}{
		"the sponsor asks for the agent":            {f.login, forAgent, auth.RoleViewer, "read"},
		"the agent asks with its own token":         {agent, nil, auth.RoleViewer, "read"},
		"the agent acts for a person":               {f.login, func(r *auth.ExchangeRequest) { r.ActorToken, r.ActorTokenType = agent, auth.TokenTypeAccessToken }, auth.RoleViewer, "read"},
		"the sponsor asks for the agent to write":   {f.login, func(r *auth.ExchangeRequest) { forAgent(r); r.Scope = []string{auth.VerbWrite} }, auth.RoleEditor, "read write"},
		"the sponsor asks for a token of their own": {f.login, nil, auth.RoleAdmin, "read write admin"},
	} {
		t.Run(name, func(t *testing.T) {
			res := f.exchange(tc.subject, tc.change)
			if got := strings.Join(res.Scope, " "); got != tc.scope || res.Stored.Scope != tc.scope || res.Stored.Role != tc.role {
				t.Errorf("the token is a %s of %q (stored %q), want a %s of %q", res.Stored.Role, got, res.Stored.Scope, tc.role, tc.scope)
			}
			if role, _ := f.authenticate(res.AccessToken).RoleIn(f.tenant); role != tc.role {
				t.Errorf("the token acts as a %s, want a %s", role, tc.role)
			}
		})
	}
}

// Whoever asks for an agent's token and does not get it is told why. A role that reads no
// identities is refused for its role, and learns nothing of the agent it names.
func TestARefusedAgentTokenSaysWhy(t *testing.T) {
	f := newStandingFixture(t)
	f.a.SetMemberRoleGate(func() error { return nil })
	const (
		night   = `agent "` + standingAgent + `" `
		another = night + "is sponsored by another person: a sponsor is matched by the external id of the account, and this account has "
		itsRole = `role "member" cannot be exchanged`
	)
	stranger := f.administrator("stranger@standing.test", "idp-another-person")
	local := f.administrator("local@standing.test", "")
	member := f.person("member@standing.test", standingNextSponsor, auth.RoleMember)
	for name, tc := range map[string]struct {
		login, agent string
		arrange      func()
		refusal      error
		says         string
	}{
		"an agent nobody registered":       {f.login, "agent:unknown", nil, auth.ErrAgentBlocked, `agent "agent:unknown" is not registered`},
		"an agent stopped by a decision":   {f.login, standingAgent, func() { f.lifecycle.stopped[standingAgent] = true }, auth.ErrAgentBlocked, night + "is offboarded"},
		"an agent the lifecycle blocks":    {f.login, standingAgent, func() { f.lifecycle.blocked = standingAgent }, auth.ErrAgentBlocked, night + "is blocked"},
		"another person's agent":           {stranger, standingAgent, nil, auth.ErrAgentBlocked, another + "another"},
		"an account without external id":   {local, standingAgent, nil, auth.ErrAgentBlocked, another + "none"},
		"a member and another's agent":     {member, standingAgent, nil, auth.ErrInvalidExchange, itsRole},
		"a member and an agent not there":  {member, "agent:unknown", nil, auth.ErrInvalidExchange, itsRole},
		"a member and an agent of its own": {member, standingAgent, func() { f.lifecycle.sponsor = standingNextSponsor }, auth.ErrInvalidExchange, itsRole},
	} {
		t.Run(name, func(t *testing.T) {
			if tc.arrange != nil {
				tc.arrange()
				defer func() {
					f.lifecycle.stopped[standingAgent], f.lifecycle.blocked, f.lifecycle.sponsor = false, "", standingSponsor
				}()
			}
			req := accessReq(tc.login)
			req.RequestedActorRef = tc.agent
			_, err := f.a.ExchangeToken(f.ctx, f.authenticate(tc.login), req)
			var said *auth.ClientError
			if want := tc.refusal.Error() + ": " + tc.says; !errors.Is(err, tc.refusal) || !errors.As(err, &said) || said.ClientMessage() != want {
				t.Errorf("the refusal = %v, want the caller told %q", err, want)
			}
		})
	}
}

// A lifecycle that cannot be read refuses the request as an outage: the token is not called
// invalid and nothing that runs on it ends.
func TestAnUnreadableAgentLifecycleIsAnOutage(t *testing.T) {
	f := newStandingFixture(t)
	issued := f.agentToken(standingAgent)
	credentials := auth.NewSessionCredentials(f.a, func(context.Context, auth.SessionScope) error { return nil })
	session, err := credentials.Mint(f.ctx, f.authenticate(issued.AccessToken), f.sessionScope("run-outage", standingAgent))
	if err != nil {
		t.Fatal(err)
	}
	f.lifecycle.broken = errors.New("the disk is gone")
	outage := func(what string, err error) {
		t.Helper()
		refused := errors.Is(err, auth.ErrUnauthenticated) || errors.Is(err, auth.ErrAgentBlocked) || errors.Is(err, auth.ErrInvalidToken)
		if !errors.Is(err, store.ErrStoreUnavailable) || refused {
			t.Errorf("%s = %v, want the outage and not a refusal", what, err)
		}
	}
	_, err = f.a.Authenticate(f.ctx, issued.AccessToken)
	outage("authentication", err)
	another := accessReq(f.login)
	another.RequestedActorRef = standingAgent
	_, err = f.a.ExchangeToken(f.ctx, f.sponsor, another)
	outage("a token for the agent", err)
	_, _, err = f.a.RotateToken(f.ctx, f.sponsor, issued.Stored)
	outage("the rotation of the agent's token", err)
	_, _, err = credentials.Resolve(f.ctx, session)
	outage("the session's credential", err)
	_, _, err = credentials.CheckOwnerAccess(f.ctx, f.tenant, "run-outage")
	outage("the running session's check", err)
	// The people's own credentials name no agent, so they ask nothing.
	f.authenticate(f.login)

	f.lifecycle.broken = nil
	if _, _, err := credentials.Resolve(f.ctx, session); err != nil {
		t.Errorf("the session after the outage = %v, want it still running", err)
	}
}

// Without a lifecycle nobody can say whether an agent may act, so its token is not admitted.
func TestAnAgentsTokenNeedsALifecycle(t *testing.T) {
	f := newStandingFixture(t)
	issued := f.agentToken(standingAgent)
	_, err := auth.NewAuthenticator(f.st, nil).Authenticate(f.ctx, issued.AccessToken)
	if !errors.Is(err, store.ErrStoreUnavailable) {
		t.Fatalf("an agent's token with no lifecycle = %v, want an outage", err)
	}
	delete(f.lifecycle.stopped, standingAgent)
	if _, err := f.a.Authenticate(f.ctx, issued.AccessToken); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Fatalf("the token of an agent the lifecycle no longer knows = %v, want it refused", err)
	}
}

func (f *standingFixture) sessionScope(run, agentRef string) auth.SessionScope {
	return auth.SessionScope{
		TenantID: f.tenant, WorkspaceID: f.workspace, FolderRef: "folder", SessionRef: "session-" + run,
		RunRef: run, AgentRef: agentRef,
	}
}

// A session that runs as an agent ends with the agent, whoever started it, and says so. A
// session under a name of its own, which no lifecycle knows, runs on.
func TestAStoppedAgentsSessionEnds(t *testing.T) {
	f := newStandingFixture(t)
	credentials := auth.NewSessionCredentials(f.a, func(context.Context, auth.SessionScope) error { return nil })
	agent := f.authenticate(f.agentToken(standingAgent).AccessToken)
	for name, start := range map[string]struct {
		launcher auth.Principal
		runsAs   string
	}{
		"started with the agent's token":             {agent, standingAgent},
		"started by its sponsor":                     {f.sponsor, standingAgent},
		"started by the agent under a name of a run": {agent, "reports of tonight"},
	} {
		t.Run(name, func(t *testing.T) {
			scope := f.sessionScope(model.NewID().String(), start.runsAs)
			session, err := credentials.Mint(f.ctx, start.launcher, scope)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := credentials.Resolve(f.ctx, session); err != nil {
				t.Fatalf("the session while the agent may act = %v", err)
			}
			f.lifecycle.stopped[standingAgent] = true
			defer func() { f.lifecycle.stopped[standingAgent] = false }()
			_, whose, err := credentials.CheckOwnerAccess(f.ctx, f.tenant, scope.RunRef)
			if !errors.Is(err, auth.ErrSessionAccessEnded) || whose != "agent "+standingAgent+", which is offboarded" {
				t.Errorf("the runtime's check = %q, %v, want the agent's access ended and why", whose, err)
			}
			if _, _, err := credentials.Resolve(f.ctx, session); !errors.Is(err, auth.ErrUnauthenticated) {
				t.Errorf("the session's credential = %v, want it refused", err)
			}
			if _, err := credentials.Mint(f.ctx, start.launcher, f.sessionScope("next-"+scope.RunRef, start.runsAs)); !errors.Is(err, auth.ErrUnauthenticated) {
				t.Errorf("a new session = %v, want it refused", err)
			}
			// The same session starts again once the agent may act.
			f.lifecycle.stopped[standingAgent] = false
			again, err := credentials.Mint(f.ctx, start.launcher, scope)
			if err != nil {
				t.Fatalf("the session started again = %v", err)
			}
			if _, _, err := credentials.Resolve(f.ctx, again); err != nil {
				t.Errorf("its credential = %v", err)
			}
		})
	}
	// Nobody decided about an agent that the lifecycle blocks by itself: its own token stops,
	// with the session that token started, and the session a person started as it runs on.
	t.Run("a block that the lifecycle sets by itself", func(t *testing.T) {
		start := func(run string, launcher auth.Principal) string {
			t.Helper()
			session, err := credentials.Mint(f.ctx, launcher, f.sessionScope(run, standingAgent))
			if err != nil {
				t.Fatal(err)
			}
			return session
		}
		theAgents, aPersons := start("run-blocked-agent", agent), start("run-blocked-person", f.sponsor)
		f.lifecycle.blocked = standingAgent
		defer func() { f.lifecycle.blocked = "" }()
		if _, _, err := credentials.Resolve(f.ctx, theAgents); !errors.Is(err, auth.ErrUnauthenticated) {
			t.Errorf("the session the agent started = %v, want it refused with the agent's token", err)
		}
		if _, _, err := credentials.Resolve(f.ctx, aPersons); err != nil {
			t.Errorf("the session a person started = %v, want it still running", err)
		}
	})
	t.Run("a name no lifecycle knows", func(t *testing.T) {
		session, err := credentials.Mint(f.ctx, f.sponsor, f.sessionScope("run-named", "my helper"))
		if err != nil {
			t.Fatal(err)
		}
		f.lifecycle.stopped[standingAgent] = true
		if _, _, err := credentials.Resolve(f.ctx, session); err != nil {
			t.Fatalf("a session under a name of its own = %v", err)
		}
	})
}

// A session launched with the agent's token ends when the person that token was made for
// sponsors the agent no more. The session of the agent's work that a person started with
// their own sign-in was made for nobody's agent: it runs on.
func TestAFormerSponsorsAgentSessionEnds(t *testing.T) {
	f := newStandingFixture(t)
	credentials := auth.NewSessionCredentials(f.a, func(context.Context, auth.SessionScope) error { return nil })
	start := func(run string, launcher auth.Principal) string {
		t.Helper()
		session, err := credentials.Mint(f.ctx, launcher, f.sessionScope(run, standingAgent))
		if err != nil {
			t.Fatal(err)
		}
		return session
	}
	theAgents := start("run-of-the-agent", f.authenticate(f.agentToken(standingAgent).AccessToken))
	aPersons := start("run-of-a-person", f.sponsor)
	f.lifecycle.sponsor = standingNextSponsor
	if _, whose, err := credentials.CheckOwnerAccess(f.ctx, f.tenant, "run-of-the-agent"); !errors.Is(err, auth.ErrSessionAccessEnded) || whose != "agent "+standingAgent+", which is sponsored by another person" {
		t.Errorf("the runtime's check = %q, %v, want the agent's access ended and why", whose, err)
	}
	if _, _, err := credentials.Resolve(f.ctx, theAgents); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Errorf("the agent's session = %v, want it refused", err)
	}
	if _, _, err := credentials.Resolve(f.ctx, aPersons); err != nil {
		t.Errorf("the session a person started = %v, want it still running", err)
	}
}

// A credential the runtime issued to a session of the agent ends with the agent too.
func TestAStoppedAgentsRuntimeCredentialIsRefused(t *testing.T) {
	f := newStandingFixture(t)
	system, err := auth.NewSystemOperator("test:agent-standing", "issue a work credential as the runtime does")
	if err != nil {
		t.Fatal(err)
	}
	issue := func(agentRef string) string {
		t.Helper()
		issued, err := f.a.IssueWorkSessionCredential(f.ctx, system, auth.WorkSessionCredentialSpec{
			Tenant: f.tenant, SessionRef: "osn_" + model.NewID().String(), RunRef: model.NewID().String(),
			AgentRef: agentRef, ClaimFence: 1,
		})
		if err != nil {
			t.Fatal(err)
		}
		return issued.Token
	}
	f.endsWithTheAgent(issue(standingAgent), standingAgent)
	unknown := issue("agent:of-the-run")
	f.lifecycle.stopped[standingAgent] = true
	f.authenticate(unknown)
}

// What a person or the agent exchanges the agent's token for ends with the agent, however
// the exchange names, or does not name, who acts.
func TestATokenExchangedFromAnAgentsEndsWithIt(t *testing.T) {
	f := newStandingFixture(t)
	agent := f.agentToken(standingAgent)

	t.Run("exchanged without naming an agent", func(t *testing.T) {
		child := f.exchange(agent.AccessToken, func(r *auth.ExchangeRequest) { r.Scope = []string{"read"} })
		if child.Stored.AgentRef != standingAgent {
			t.Errorf("the child acts as %q, want the agent of the token it came from", child.Stored.AgentRef)
		}
		f.endsWithTheAgent(child.AccessToken, standingAgent)
		f.endsWithTheAgent(f.exchange(child.AccessToken, nil).AccessToken, standingAgent)
	})
	t.Run("exchanged for another agent of the sponsor", func(t *testing.T) {
		child := f.exchange(agent.AccessToken, func(r *auth.ExchangeRequest) { r.RequestedActorRef = standingOtherAgent })
		if child.Stored.AgentRef != standingOtherAgent {
			t.Errorf("the child acts as %q, want the agent it was asked for", child.Stored.AgentRef)
		}
		f.endsWithTheAgent(child.AccessToken, standingOtherAgent)
		// It was obtained with the first agent's token: a child ends with its parent.
		f.endsWithTheAgent(child.AccessToken, standingAgent)
	})
	t.Run("delegated to the agent by its own token", func(t *testing.T) {
		delegate := func(r *auth.ExchangeRequest) {
			r.ActorToken, r.ActorTokenType = agent.AccessToken, auth.TokenTypeAccessToken
		}
		child := f.exchange(f.login, delegate)
		if child.Stored.AgentRef != standingAgent {
			t.Errorf("the child acts as %q, want the agent whose token acts", child.Stored.AgentRef)
		}
		f.endsWithTheAgent(child.AccessToken, standingAgent)

		crossed := accessReq(f.login)
		delegate(&crossed)
		crossed.RequestedActorRef = standingOtherAgent
		if _, err := f.a.ExchangeToken(f.ctx, f.sponsor, crossed); !errors.Is(err, auth.ErrInvalidExchange) {
			t.Errorf("an exchange that names another agent than its actor token = %v, want it refused", err)
		}
	})
	t.Run("delegated to the agent for another person", func(t *testing.T) {
		login := f.administrator("reader@standing.test", "idp-reader-of-reports")
		reader := f.authenticate(login).UserID
		// The agent's sponsor owns the token and the reader is who it acts for, and what it
		// is exchanged for, or issues, acts for the reader too.
		child := f.exchange(login, func(r *auth.ExchangeRequest) {
			r.ActorToken, r.ActorTokenType = agent.AccessToken, auth.TokenTypeAccessToken
			r.Scope = []string{auth.VerbAdmin}
		})
		again := f.exchange(child.AccessToken, nil)
		issued, stored, err := f.a.IssueToken(f.ctx, f.authenticate(child.AccessToken), auth.TokenSpec{
			Name: "for the reader", BoundTenant: f.tenant, Role: auth.RoleViewer,
		})
		if err != nil {
			t.Fatal(err)
		}
		for token, row := range map[string]model.APIToken{
			child.AccessToken: child.Stored, again.AccessToken: again.Stored, issued: stored,
		} {
			if row.UserID != f.sponsor.UserID || row.ActAsUserID != reader || row.AgentRef != standingAgent {
				t.Errorf("token %q is %s's, acts for %s as %q; want the sponsor's, for the reader, as the agent", row.Name, row.UserID, row.ActAsUserID, row.AgentRef)
			}
			f.endsWithTheAgent(token, standingAgent)
		}
	})
}

// The exchanges behind a token are read at each use, so they are bounded.
func TestExchangesInARowAreBounded(t *testing.T) {
	f := newStandingFixture(t)
	token, _, err := f.a.IssueToken(f.ctx, f.sponsor, auth.TokenSpec{Name: "root", BoundTenant: f.tenant, Role: auth.RoleViewer})
	if err != nil {
		t.Fatal(err)
	}
	const most = 32
	for range most {
		token = f.exchange(token, nil).AccessToken
	}
	f.authenticate(token)
	if _, err := f.a.ExchangeToken(f.ctx, f.sponsor, accessReq(token)); !errors.Is(err, auth.ErrInvalidExchange) {
		t.Fatalf("exchange %d in a row = %v, want it refused", most+1, err)
	}
}

// A token an agent issues or rotates is a token of the agent: a standing token that named
// no agent would keep the agent's rights after it.
func TestATokenAnAgentIssuesOrRotatesIsTheAgents(t *testing.T) {
	f := newStandingFixture(t)
	issued := f.agentToken(standingAgent)
	agent := f.authenticate(issued.AccessToken)
	spec := func(name string) auth.TokenSpec {
		return auth.TokenSpec{Name: name, BoundTenant: f.tenant, Role: auth.RoleEditor}
	}

	t.Run("issued", func(t *testing.T) {
		token, stored, err := f.a.IssueToken(f.ctx, agent, spec("standing"))
		if err != nil {
			t.Fatal(err)
		}
		if stored.AgentRef != standingAgent {
			t.Errorf("the token acts as %q, want the agent that issued it", stored.AgentRef)
		}
		// It carries the evidence a mutation asks for, as the agent's first token does.
		ref, ok := f.authenticate(token).Ref()
		if !ok {
			t.Fatal("the token has no reference")
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		if _, err := f.a.ResolvePrincipalScope(ctx, ref, f.tenant); err != nil {
			t.Errorf("the evidence of the token = %v", err)
		}
		f.endsWithTheAgent(token, standingAgent)
	})
	t.Run("a person's token rotated by the agent", func(t *testing.T) {
		_, stored, err := f.a.IssueToken(f.ctx, f.sponsor, spec("a person's"))
		if err != nil {
			t.Fatal(err)
		}
		token, rotated, err := f.a.RotateToken(f.ctx, agent, stored)
		if err != nil {
			t.Fatal(err)
		}
		if rotated.AgentRef != standingAgent {
			t.Errorf("the token acts as %q, want the agent that holds its secret now", rotated.AgentRef)
		}
		f.endsWithTheAgent(token, standingAgent)
	})
	t.Run("the agent's token rotated by its sponsor", func(t *testing.T) {
		narrow := f.exchange(issued.AccessToken, func(r *auth.ExchangeRequest) {
			r.Scope, r.Audiences = []string{"read"}, []string{"ledger"}
		})
		token, rotated, err := f.a.RotateToken(f.ctx, f.sponsor, narrow.Stored)
		if err != nil {
			t.Fatal(err)
		}
		if rotated.AgentRef != standingAgent || rotated.Audience != narrow.Stored.Audience ||
			rotated.Scope != narrow.Stored.Scope || rotated.ParentTokenID != narrow.Stored.ParentTokenID {
			t.Errorf("the replacement is bound to %+v, want what the token was bound to: %+v", rotated, narrow.Stored)
		}
		f.endsWithTheAgent(token, standingAgent)
	})
	t.Run("the agent's token rotated by another administrator", func(t *testing.T) {
		other := f.authenticate(f.administrator("other@standing.test", "idp-another-person"))
		_, _, err := f.a.RotateToken(f.ctx, other, issued.Stored)
		if !errors.Is(err, auth.ErrInvalidToken) || !strings.Contains(err.Error(), auth.AgentOfAnotherSponsor) {
			t.Fatalf("a rotation by a person who does not answer for the agent = %v, want it refused, and why", err)
		}
		f.authenticate(issued.AccessToken) // and nothing was revoked
	})
	t.Run("the stopped agent's token rotated by its sponsor", func(t *testing.T) {
		f.lifecycle.stopped[standingAgent] = true
		defer func() { f.lifecycle.stopped[standingAgent] = false }()
		if _, _, err := f.a.RotateToken(f.ctx, f.sponsor, issued.Stored); !errors.Is(err, auth.ErrInvalidToken) || !strings.Contains(err.Error(), "is offboarded") {
			t.Fatalf("a rotation for a stopped agent = %v, want it refused, and why", err)
		}
	})
	t.Run("a person's token", func(t *testing.T) {
		token, stored, err := f.a.IssueToken(f.ctx, f.sponsor, spec("the sponsor's own"))
		if err != nil {
			t.Fatal(err)
		}
		f.lifecycle.stopped[standingAgent] = true
		if stored.AgentRef != "" {
			t.Errorf("a person's token acts as %q", stored.AgentRef)
		}
		f.authenticate(token)
	})
}
