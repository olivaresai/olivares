// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// ReachesRun is the owner rule git publication asks (gitpublish SessionFolders): the real
// one, not the gitpublish tests' stand-in.
func TestReachesRunIsTheSessionOwnerRule(t *testing.T) {
	m, _, tenant, _ := newSess(t)
	alpha, bravo := launchTargetWorkspaces(t, m, tenant)
	ana, luis := model.NewID(), model.NewID()
	seedLaunchTargetRun(t, m, tenant, alpha, "run-ana", nil, func(rec model.Record) { rec[colRunLauncherUserID] = ana.String() })
	seedLaunchTargetRun(t, m, tenant, alpha, "run-nobody", nil, nil)
	boom := errors.New("authority unavailable")
	for _, tc := range []struct {
		name      string
		run       string
		workspace model.ID
		person    model.ID
		admits    bool
		admitErr  error
		oversight bool
		want      model.ID
		wantErr   error
		wantAsked int
	}{
		{name: "the launcher", run: "run-ana", workspace: alpha, person: ana, want: ana},
		{name: "a colleague", run: "run-ana", workspace: alpha, person: luis, wantErr: store.ErrNotFound, wantAsked: 1},
		{name: "a Community administrator", run: "run-ana", workspace: alpha, person: luis, admits: true, wantErr: store.ErrNotFound, wantAsked: 1},
		{name: "an administrator under oversight", run: "run-ana", workspace: alpha, person: luis, admits: true, oversight: true, want: ana, wantAsked: 1},
		{name: "oversight without administration", run: "run-ana", workspace: alpha, person: luis, oversight: true, wantErr: store.ErrNotFound, wantAsked: 1},
		{name: "no person", run: "run-ana", workspace: alpha, admits: true, oversight: true, wantErr: store.ErrNotFound},
		{name: "another workspace", run: "run-ana", workspace: bravo, person: ana, wantErr: store.ErrNotFound},
		{name: "nobody's run, an administrator", run: "run-nobody", workspace: alpha, person: luis, admits: true, wantAsked: 1},
		{name: "nobody's run, a colleague", run: "run-nobody", workspace: alpha, person: luis, wantErr: store.ErrNotFound, wantAsked: 1},
		{name: "nobody's run, no person", run: "run-nobody", workspace: alpha, wantErr: store.ErrNotFound},
		{name: "the administration question fails", run: "run-ana", workspace: alpha, person: luis, admitErr: boom, oversight: true, wantErr: boom, wantAsked: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m.rt.SteerOthers = nil
			if tc.oversight {
				m.rt.SteerOthers = steerOthersLicensed
			}
			asked := 0
			got, err := m.ReachesRun(context.Background(), tenant, tc.workspace, tc.run, tc.person, func(context.Context) (bool, error) {
				asked++
				return tc.admits, tc.admitErr
			})
			if got != tc.want || !errors.Is(err, tc.wantErr) || (tc.wantErr == nil && err != nil) || asked != tc.wantAsked {
				t.Errorf("ReachesRun = %q, %v, asked %d; want %q, %v, asked %d", got, err, asked, tc.want, tc.wantErr, tc.wantAsked)
			}
		})
	}
}

// A credential with no account is a token minted with the host operator's own credential
// (the CLI's, ensureLocalOperatorToken), for example a CI token: its launches record no
// launcher, only the claim they ran under ("token:<id>"). On the run routes and lists it
// reaches the runs it launched and nothing else that records no person's account: not
// another credential's run, not an agent's, not a session a person started before the
// launcher was recorded, and not a person's session whatever its claim names. An empty
// launcher is not its empty account. An administrator reaches those runs, as it reads them.
func TestACredentialWithNoAccountReachesOnlyTheRunsItLaunched(t *testing.T) {
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(&fakeRunner{initSID: "no-account-launch"}), WithCredentialSource(staticCred()))
	h := newHarness(t, m)
	ctx := context.Background()
	root := h.adminLogin()
	tenant := h.createOrg(root, "no-account")
	hdr := tenantHdr(tenant)
	authr := auth.NewAuthenticator(h.st, nil)
	ana, err := authr.Authenticate(ctx, h.userToken(root, tenant, "ana@no-account.test", auth.RoleEditor))
	if err != nil {
		t.Fatal(err)
	}
	system, err := auth.NewSystemOperator("test:local-operator", "mint the host CLI's credential")
	if err != nil {
		t.Fatal(err)
	}
	operator, _, err := authr.IssueToken(ctx, system, auth.TokenSpec{Name: "local-operator-test", Superadmin: true})
	if err != nil {
		t.Fatal(err)
	}
	operatorP, err := authr.Authenticate(ctx, operator)
	if err != nil {
		t.Fatal(err)
	}
	mint := func(name string) (string, auth.Principal) {
		t.Helper()
		bearer, _, err := authr.IssueToken(ctx, operatorP, auth.TokenSpec{Name: name, BoundTenant: tenant, Role: auth.RoleEditor})
		if err != nil {
			t.Fatal(err)
		}
		p, err := authr.Authenticate(ctx, bearer)
		if err != nil {
			t.Fatal(err)
		}
		if !p.UserID.IsZero() || p.Kind != auth.KindToken {
			t.Fatalf("fixture: %s carries account %q, want none", name, p.UserID)
		}
		return bearer, p
	}
	ci, ciP := mint("ci")
	ref := ensureRuntimeTestProfileRef(t, m, tenant)
	m.rt.ProfileAccess = fixtureToolAssignment{tenant: tenant, drivers: []string{"claude"}, profiles: []string{ref}, credential: ciP.CredID}
	_, otherP := mint("other-ci")

	// The CI token launches its own run, as a CI job does.
	launched := h.doJSON("POST", "/v1/m/sessions/runs", ci, map[string]any{
		"provider_profile_ref": ref,
		"transport":            "stream-json",
		"permission_mode":      "default",
		"isolation":            "native",
	}, hdr)
	own, _ := launched.body["run_ref"].(string)
	if launched.code != http.StatusCreated || own == "" {
		t.Fatalf("the CI token's launch = %d %s", launched.code, launched.raw)
	}
	t.Cleanup(func() { _, _ = m.stopRun(context.Background(), tenant, own, "user:cleanup", model.ActorUser) })
	if err := h.m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		rec, err := findRunRec(ctx, repo, own)
		if err != nil {
			return err
		}
		if rec.String(colRunLauncherUserID) != "" || rec.String(colClaimHolder) != ciP.Actor() {
			t.Errorf("the CI token's run records launcher %q and claim %q, want none and %q", rec.String(colRunLauncherUserID), rec.String(colClaimHolder), ciP.Actor())
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Runs the CI token did not launch, seeded as they are stored. The last is Ana's session
	// under a claim that names the CI token: a person's session stays hers.
	others := map[string]model.Record{
		"run-other-ci":          {colClaimHolder: otherP.Actor()},
		"run-before-stamp":      {colClaimHolder: "user:" + ana.UserID.String()},
		"run-agent":             {colClaimHolder: "agent:build"},
		"run-ana":               {colClaimHolder: "user:" + ana.UserID.String(), colRunLauncherUserID: ana.UserID.String()},
		"run-ana-claimed-by-ci": {colClaimHolder: ciP.Actor(), colRunLauncherUserID: ana.UserID.String()},
	}
	if err := h.m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		for ref, extra := range others {
			row := model.Record{colRunRef: ref, colTransport: "stream-json", colPermissionMode: "default",
				colIsolation: "native", colState: stateStopped, colLastEventSeq: int64(0)}
			for k, v := range extra {
				row[k] = v
			}
			if _, err := repo.Create(ctx, row); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	for ref := range others {
		if got := h.do("GET", "/v1/m/sessions/runs/"+ref, ci, hdr); got.code != http.StatusNotFound {
			t.Errorf("the CI token: GET %s = %d %s, want 404", ref, got.code, got.raw)
		}
		if got := h.doJSON("POST", "/v1/m/sessions/runs/"+ref+"/archive", ci, map[string]any{}, hdr); got.code != http.StatusNotFound {
			t.Errorf("the CI token: archive %s = %d %s, want 404", ref, got.code, got.raw)
		}
	}
	list := h.do("GET", "/v1/m/sessions/runs", ci, hdr)
	if list.code != http.StatusOK || !strings.Contains(list.raw, `"`+own+`"`) {
		t.Errorf("the CI token: list = %d %s, want its own run listed", list.code, list.raw)
	}
	for ref := range others {
		if strings.Contains(list.raw, `"`+ref+`"`) {
			t.Errorf("the CI token: list carries %s: %s", ref, list.raw)
		}
	}
	if got := h.do("GET", "/v1/m/sessions/runs/"+own, ci, hdr); got.code != http.StatusOK {
		t.Errorf("the CI token: GET its own run = %d %s, want 200", got.code, got.raw)
	}
	if got := h.doJSON("POST", "/v1/m/sessions/runs/"+own+"/stop", ci, map[string]any{}, hdr); got.code != http.StatusOK {
		t.Errorf("the CI token: stop its own run = %d %s, want 200", got.code, got.raw)
	}
	// The operator's own credential is an administrator: it reaches the runs no person's
	// account is recorded on, and in Community not a session Ana's account launched.
	for ref, want := range map[string]int{"run-before-stamp": http.StatusOK, "run-other-ci": http.StatusOK, "run-agent": http.StatusOK, "run-ana": http.StatusNotFound, "run-ana-claimed-by-ci": http.StatusNotFound} {
		if got := h.do("GET", "/v1/m/sessions/runs/"+ref, operator, hdr); got.code != want {
			t.Errorf("the operator's credential: GET %s = %d %s, want %d", ref, got.code, got.raw, want)
		}
	}
}
