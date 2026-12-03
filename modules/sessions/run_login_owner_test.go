// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// B1 6.3 and 6.6 (rows 22 and 25): whose own login a session runs on is what the session
// recorded when it was launched, not what the profile row says later. A session started on
// Ana's own account stays hers to act on when the row loses its owner (an erasure, a bad
// write) and when the row is gone altogether: the live process still holds her vendor
// login. Nobody else acts on it then, an administrator under Business oversight included;
// Ana still does. The owner is read from the run record the gate already holds, so no
// read of the profile row outside the run lock decides it.
func TestARunsLoginOwnerIsTheOneItWasLaunchedOn(t *testing.T) {
	ctx := context.Background()
	p := newAccountPeople(t, WithSessionWorkspaceRoot(t.TempDir()), WithRunner(&fakeRunner{}), WithCredentialSource(staticCred()))
	m, tenant := p.m, p.tenant
	m.ProfileLogin = func(context.Context, model.TenantID, string, string) (bool, bool, error) { return true, true, nil }
	launch := p.h.doJSON("POST", "/v1/m/sessions/runs", p.ana, map[string]any{"provider_profile_ref": p.ref, "transport": "stream-json", "permission_mode": "default", "isolation": "native"}, p.hdr)
	if launch.code != http.StatusCreated {
		t.Fatalf("Ana starts a session on her own account = %d %s", launch.code, launch.raw)
	}
	run := launch.body["run_ref"].(string)
	ana := auth.Principal{Kind: auth.KindUser, UserID: model.ID(p.owner), CredID: model.NewID()}
	someoneElse := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID()}
	gate := func(who auth.Principal) error {
		t.Helper()
		rec, err := m.loadRun(ctx, tenant, run)
		if err != nil {
			t.Fatal(err)
		}
		return m.refuseAnotherPersonsRun(ctx, tenant, rec, who)
	}
	// Business oversight on: the administrator reaches every session, and only the owned
	// login keeps them out of this one.
	m.rt.SteerOthers = steerOthersLicensed
	stop := func(token string) resp {
		return p.h.doJSON("POST", "/v1/m/sessions/runs/"+run+"/stop", token, nil, p.hdr)
	}
	check := func(when string) {
		t.Helper()
		if err := gate(someoneElse); !errors.Is(err, ErrProfileNotAssigned) {
			t.Errorf("%s: another person acts on Ana's session: %v, want %v", when, err, ErrProfileNotAssigned)
		}
		if err := gate(ana); err != nil {
			t.Errorf("%s: Ana acts on her own session: %v, want allowed", when, err)
		}
		if r := stop(p.marta); r.code != http.StatusForbidden {
			t.Errorf("%s: the administrator under oversight stops Ana's session = %d %s, want 403", when, r.code, r.raw)
		}
	}
	check("as launched")

	accountRetirementSet(t, p.h.st, tenant, providerProfileKind, "profile_ref", p.ref, colPPOwnerRef, nil)
	check("after the profile row lost its owner")

	if err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(providerProfileKind)
		if err != nil {
			return err
		}
		rec, err := findProfileRec(ctx, sc, p.ref)
		if err != nil {
			return err
		}
		return repo.Delete(ctx, model.ID(rec.String(model.ColID)))
	}); err != nil {
		t.Fatal(err)
	}
	check("after the profile row is gone")
}
