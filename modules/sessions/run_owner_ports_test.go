// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The in-process ports the Business session cockpit calls from its person routes
// (DeliverRuntimeInput*, InterruptRuntimeAttemptFor, StopManagedRun) ask the session's owner
// rule of the person, as the run routes do: the launcher, or an administrator under Business
// oversight. A colleague who passes every other question is refused, and so is a call that
// carries no person. They asked only the owned-login rule, so on a login nobody owns a
// colleague steered, interrupted and stopped another person's session through them.

// stampLauncher records person as the account that launched runRef.
func stampLauncher(t *testing.T, m *Module, tenant model.TenantID, runRef string, person model.ID) {
	t.Helper()
	if err := mutateRunForWorkTest(m, tenant, runRef, func(r model.Record) { r[colRunLauncherUserID] = person.String() }); err != nil {
		t.Fatal(err)
	}
}

// administratorOf answers the administration question (sessions:run:admin) yes for one
// person only.
type administratorOf struct{ person model.ID }

func (a administratorOf) Authorize(_ context.Context, req auth.Request) auth.Decision {
	return auth.Decision{Allow: req.Permission == permRunAdmin && req.Principal.UserID == a.person}
}

// launcherFor records a new person as the launcher of runRef and returns that person, the
// one the output port follows the run for.
func launcherFor(t *testing.T, m *Module, tenant model.TenantID, runRef string) auth.Principal {
	t.Helper()
	p := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID()}
	stampLauncher(t, m, tenant, runRef, p.UserID)
	return p
}

// runtimeInputAuthorityAs is runtimeInputAuthorityForActionTest for a given operator.
func runtimeInputAuthorityAs(t *testing.T, f *managedStopFixture, target RuntimeInputTarget, p auth.Principal) RuntimeInputAuthority {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ref, _ := p.Ref()
	p, err := f.authr.ResolvePrincipalScope(ctx, ref, f.tenant)
	if err != nil {
		t.Fatal(err)
	}
	var fact store.AuthorizationFactRef
	if err := f.st.View(ctx, f.tenant, func(sc store.Scope) error {
		var err error
		fact, err = sc.(store.AuthorizationEpochReader).ReadAuthorizationEpoch(ctx)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	scoped := &communicationAuthorityScopedEvidenceAuthorizer{decision: auth.ScopedEvidenceDecision{
		Effect:        auth.EffectGrant,
		ResourceGuard: auth.CheckEvidence{Verdict: auth.CheckClean, Code: "resource_guard_clean"},
		ForbidAbsence: auth.CheckEvidence{Verdict: auth.CheckClean, Code: "scoped_forbid_absent"},
		Facts:         []store.AuthorizationFactRef{fact}, ObservedAt: now.Add(-time.Second), FreshUntil: now.Add(time.Minute),
	}}
	az := auth.NewAuthorizer(nil, auth.WithScopedGrants(scoped))
	entry := auth.Request{Principal: p, Tenant: f.tenant, Permission: permRunWrite,
		Resource: auth.ResourceAttrs{Kind: "run", ID: target.RunRef, WorkspaceID: target.WorkspaceID},
		Route:    auth.RouteMetadata{CedarAction: "input:write", MinimumAAL: auth.AAL3, RequireScopedGrant: true, RBACMinimumRole: auth.RoleEditor}}
	entryProof, err := az.AuthorizeRouteMutation(ctx, entry)
	if err != nil {
		t.Fatal(err)
	}
	runProof, err := az.AuthorizeRouteMutation(ctx, RuntimeInputRunQuestion(p, target))
	if err != nil {
		t.Fatal(err)
	}
	f.clock.set(time.Now().UTC())
	return RuntimeInputAuthority{Entry: entry, EntryAuthorization: entryProof, RunAuthorization: runProof}
}

func TestTheInputPortAppliesTheSessionOwnerRule(t *testing.T) {
	runner := &workControlRunner{}
	f := newManagedStopFixtureWith(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true}, WithRunner(runner), WithCredentialSource(staticCred()))
	f.m.WorkAuthorizer = f.authz // the engine's authorizer, as boot.go wires it
	ana := f.operator("ana@ports.test", auth.RoleEditor, true, 30*time.Second)
	luis := f.operator("luis@ports.test", auth.RoleEditor, true, 30*time.Second)
	marta := f.operator("marta@ports.test", auth.RoleAdmin, true, 30*time.Second)
	dto, err := createProfiledTestRun(t, f.m, context.Background(), f.tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: "user:launch", ActorKind: model.ActorUser})
	if err != nil {
		t.Fatal(err)
	}
	stampLauncher(t, f.m, f.tenant, dto.RunRef, ana.UserID)
	target := runtimeInputTargetForTest(t, f, dto.RunRef)
	proc := runner.lastProc(t)
	send := func(p auth.Principal) (RuntimeInputResult, error) {
		return f.m.DeliverRuntimeInput(context.Background(), RuntimeInputRequest{Target: target, Authority: runtimeInputAuthorityAs(t, f, target, p), Mode: RuntimeInputRaw, Raw: []byte(`{"type":"user"}`)})
	}

	for who, p := range map[string]auth.Principal{"colleague": luis, "administrator without oversight": marta} {
		if result, err := send(p); !errors.Is(err, ErrRuntimeInputTarget) || result.Attempted || proc.sentCount() != 0 {
			t.Errorf("%s: input on Ana's session = %+v %v, want refused as a run it does not reach", who, result, err)
		}
	}
	f.m.rt.SteerOthers = steerOthersLicensed
	if result, err := send(luis); !errors.Is(err, ErrRuntimeInputTarget) || result.Attempted || proc.sentCount() != 0 {
		t.Errorf("colleague under Business: input = %+v %v, want refused", result, err)
	}
	if result, err := send(marta); err != nil || result.Outcome != RuntimeInputAccepted || proc.sentCount() != 1 {
		t.Errorf("administrator under oversight: input = %+v %v, want accepted", result, err)
	}
	f.m.rt.SteerOthers = nil
	if result, err := send(ana); err != nil || result.Outcome != RuntimeInputAccepted || proc.sentCount() != 2 {
		t.Errorf("launcher: input = %+v %v, want accepted", result, err)
	}
	// A call that carries no person is refused before the run is touched (deny closed), at
	// both input ports.
	anon := runtimeInputAuthorityAs(t, f, target, ana)
	anon.Entry.Principal.UserID = ""
	noPerson := RuntimeInputRequest{Target: target, Authority: anon, Mode: RuntimeInputRaw, Raw: []byte(`{"type":"user"}`)}
	if result, err := f.m.DeliverRuntimeInput(context.Background(), noPerson); !errors.Is(err, ErrRuntimeInputAuthority) || !errors.Is(err, errRunPersonRequired) || result.Attempted || proc.sentCount() != 2 {
		t.Errorf("no person: input = %+v %v, want refused as carrying no person", result, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), CheckedRuntimeInputCeiling()/2)
	defer cancel()
	if result, err := f.m.DeliverRuntimeInputChecked(ctx, noPerson, runtimeInputChecksAllowForTest()); !errors.Is(err, ErrRuntimeInputAuthority) || !errors.Is(err, errRunPersonRequired) || result.Attempted || proc.sentCount() != 2 {
		t.Errorf("no person: checked input = %+v %v, want refused as carrying no person", result, err)
	}
}

func TestTheInterruptPortAppliesTheSessionOwnerRule(t *testing.T) {
	m, st, tenant, profile := codexHarness(t, AuthSourceAccountHome, WithClock(&testClock{now: time.Now().UTC()}))
	setCodexFixture(t, profile, codexFixture{ThreadID: "thread-owner-rule-interrupt", Account: "apikey"})
	dto, err := codexLaunch(t, m, tenant, profile)
	if err != nil {
		t.Fatal(err)
	}
	identity, _ := dto.Completion.Identity()
	live, _ := m.rt.getLive(tenant, dto.RunRef)
	ana := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID()}
	stampLauncher(t, m, tenant, dto.RunRef, ana.UserID)
	if err = m.sendTextInput(context.Background(), tenant, dto.RunRef, "long task"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "active provider turn", func() bool { return live.session.ActiveTurn() != "" })
	target := RuntimeInputTarget{Tenant: tenant, WorkspaceID: identity.WorkspaceID, RunRef: identity.RunRef, RunID: model.ID(storedRunIDForTest(t, st, tenant, identity.RunRef)), ExpectedLaunch: identity.RuntimeLaunchID, ExpectedSID: identity.SessionSID}

	luis := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID()}
	if result, err := m.InterruptRuntimeAttemptFor(context.Background(), target, luis, "not mine"); !errors.Is(err, ErrRuntimeInputTarget) || result.Attempted {
		t.Errorf("colleague: interrupt = %+v %v, want refused as a run it does not reach", result, err)
	}
	// A call that names only an actor carries no person: refused, deny closed.
	if result, err := m.InterruptRuntimeAttempt(context.Background(), target, "user:"+ana.UserID.String(), model.ActorUser, "actor only"); !errors.Is(err, ErrRuntimeInputAuthority) || result.Attempted {
		t.Errorf("actor string: interrupt = %+v %v, want refused as no person", result, err)
	}
	if live.session.ActiveTurn() == "" {
		t.Fatal("a refused interrupt ended the turn")
	}
	if result, err := m.InterruptRuntimeAttemptFor(context.Background(), target, ana, "my wrong turn"); err != nil || result.Outcome != RuntimeInputAccepted || !result.Attempted {
		t.Fatalf("launcher: interrupt = %+v %v, want accepted", result, err)
	}
}

func TestTheManagedStopPortAppliesTheSessionOwnerRule(t *testing.T) {
	for _, be := range managedStopBackends(t) {
		t.Run(be.name, func(t *testing.T) {
			f := newManagedStopFixture(t, be.config(t))
			f.m.WorkAuthorizer = f.authz // the engine's authorizer, as boot.go wires it
			ana := f.operator("ana@w2.test", auth.RoleEditor, true, 2*time.Minute)
			luis := f.operator("luis@w2.test", auth.RoleEditor, true, 2*time.Minute)
			marta := f.operator("marta@w2.test", auth.RoleAdmin, true, 2*time.Minute)

			dto, lr := f.launch("thread-owner-rule")
			stampLauncher(t, f.m, f.tenant, dto.RunRef, ana.UserID)
			// StopManagedRun asks this gate with the principal it reconstructed from the
			// credential: one that carries no account is refused, deny closed.
			if res, err := f.m.refuseAnotherPersonsStop(context.Background(), f.tenant, ManagedStopRequest{Principal: auth.Principal{Kind: auth.KindToken, CredID: model.NewID()}, RunRef: dto.RunRef}); err != nil || res.Outcome != ManagedStopForbidden {
				t.Errorf("no person: managed stop gate = %q (%s), %v; want forbidden", res.Outcome, res.Detail, err)
			}
			for who, p := range map[string]auth.Principal{"colleague": luis, "administrator without oversight": marta} {
				opID := "owner-rule-" + who
				res, err := f.call(f.request(p, dto, lr.launchID, opID))
				f.refuseWithNoJournalRow(res, err, opID, ManagedStopConcealed)
			}
			f.m.rt.SteerOthers = steerOthersLicensed
			res, err := f.call(f.request(luis, dto, lr.launchID, "owner-rule-business-colleague"))
			f.refuseWithNoJournalRow(res, err, "owner-rule-business-colleague", ManagedStopConcealed)
			if res, err := f.call(f.request(marta, dto, lr.launchID, "owner-rule-overseer")); err != nil || res.Outcome != ManagedStopStopped {
				t.Fatalf("administrator under oversight: outcome = %q (%s), %v; want stopped", res.Outcome, res.Detail, err)
			}
			f.m.rt.SteerOthers = nil

			own, ownLive := f.launch("thread-owner-rule-own")
			stampLauncher(t, f.m, f.tenant, own.RunRef, ana.UserID)
			if res, err := f.call(f.request(ana, own, ownLive.launchID, "owner-rule-launcher")); err != nil || res.Outcome != ManagedStopStopped {
				t.Fatalf("launcher: outcome = %q (%s), %v; want stopped", res.Outcome, res.Detail, err)
			}
		})
	}
}

// The output port the Business cockpit's stream follows a session through asks the owner
// rule too (AttachRuntimeOutputFor): a colleague does not follow another person's live
// output, an administrator under oversight and the launcher do, and a call that names only
// an actor (AttachRuntimeOutput) carries no person and is refused.
func TestTheOutputPortAppliesTheSessionOwnerRule(t *testing.T) {
	runner := &fakeRunner{initSID: "owner-rule-output"}
	m, _, tenant, _ := newRuntimeHarness(t, WithRunner(runner), WithCredentialSource(staticCred()))
	dto, err := createProfiledTestRun(t, m, context.Background(), tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: "user:launch", ActorKind: model.ActorUser})
	if err != nil {
		t.Fatal(err)
	}
	identity, _ := dto.Completion.Identity()
	ana := launcherFor(t, m, tenant, dto.RunRef)
	live, _ := m.rt.getLive(tenant, dto.RunRef)
	seq := live.ring.append("stdout", []byte("Ana's output"), time.Now())
	follow := func(attach func(emit func(RuntimeOutputEvent) error) error) (bool, error) {
		followed, enough := false, errors.New("followed one output")
		err := attach(func(ev RuntimeOutputEvent) error {
			if ev.Type == "output" {
				followed = true
				return enough
			}
			return nil
		})
		if errors.Is(err, enough) {
			err = nil
		}
		return followed, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	followed, err := follow(func(emit func(RuntimeOutputEvent) error) error {
		return m.AttachRuntimeOutput(ctx, identity, "user:"+model.NewID().String(), model.ActorUser, "follow another person's session", seq, emit)
	})
	if !errors.Is(err, ErrRuntimeInputAuthority) || followed {
		t.Errorf("actor string: attach = followed %v, %v; want refused as no person", followed, err)
	}
	luis := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID()}
	as := func(p auth.Principal) (bool, error) {
		return follow(func(emit func(RuntimeOutputEvent) error) error {
			return m.AttachRuntimeOutputFor(ctx, identity, p, "follow the session", seq, emit)
		})
	}
	if followed, err := as(luis); !errors.Is(err, ErrRuntimeInputTarget) || followed {
		t.Errorf("colleague: attach = followed %v, %v; want refused as a run it does not reach", followed, err)
	}
	if followed, err := as(auth.Principal{Kind: auth.KindToken, CredID: model.NewID()}); !errors.Is(err, ErrRuntimeInputAuthority) || followed {
		t.Errorf("no person: attach = followed %v, %v; want refused", followed, err)
	}
	marta := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID()}
	m.WorkAuthorizer = administratorOf{marta.UserID}
	if followed, err := as(marta); !errors.Is(err, ErrRuntimeInputTarget) || followed {
		t.Errorf("administrator without oversight: attach = followed %v, %v; want refused", followed, err)
	}
	m.rt.SteerOthers = steerOthersLicensed
	if followed, err := as(marta); err != nil || !followed {
		t.Errorf("administrator under oversight: attach = followed %v, %v; want followed", followed, err)
	}
	m.rt.SteerOthers = nil
	if followed, err := as(ana); err != nil || !followed {
		t.Errorf("launcher: attach = followed %v, %v; want followed", followed, err)
	}
}
