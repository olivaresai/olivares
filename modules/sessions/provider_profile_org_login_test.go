// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// errCodeOf is the code of a module error answer.
func errCodeOf(r resp) string {
	e, _ := r.body["error"].(map[string]any)
	code, _ := e["code"].(string)
	return code
}

// TestTheOrganisationsLoginIsNobodysOnServersOfSeveral (B8 P4 and P10, rows 15, 18 and 46; a
// subscription seat is one person's): on a server of two or more people the tool's login this
// server keeps for the organization (<data>/tool-logins/<tenant>/<driver>, the one AI tools signs
// in) is nobody's own and nobody was assigned it, so it runs for nobody, its administrators
// included, with no assignment port wired as with one: a subscription is never shared between
// people, and an administrator who runs on it would share it with the person it is later given
// to. A developer's session that names no account runs on their own account of the tool; with
// none, the answer is 409 sign_in_required and nothing is made for them. Nobody can start a
// session on that login by its reference, and a developer can neither read it nor see it listed.
// On a server of one person, that person keeps it.
func TestTheOrganisationsLoginIsNobodysOnServersOfSeveral(t *testing.T) {
	p := newAccountPeople(t)
	m := p.m
	m.UseToolLoginsRoot(t.TempDir())
	m.UseProfileHomesRoot(t.TempDir())
	m.ToolLogin = func(context.Context, model.TenantID, string) (bool, bool, error) { return true, true, nil }
	m.ProfileLogin = func(context.Context, model.TenantID, string, string) (bool, bool, error) { return true, true, nil }
	tool := toolForPeople(t, p.h, p.tenant, acctHomeDriver, p.ana, p.luis, p.marta)
	m.rt.ProfileAccess = nil
	resolve := func(token string) resp {
		return p.h.doJSON("POST", "/v1/m/sessions/provider-profiles/resolve", token, map[string]any{"driver": acctHomeDriver}, p.hdr)
	}
	profileOf := func(r resp) map[string]any {
		prof, _ := r.body["profile"].(map[string]any)
		return prof
	}
	profiles := func() int {
		t.Helper()
		n := 0
		if err := m.Data.View(context.Background(), p.tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(providerProfileKind)
			if err != nil {
				return err
			}
			rows, _, err := repo.List(context.Background(), model.Query{Limit: 100})
			n = len(rows)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return n
	}
	launch := func(token, ref string) resp {
		return p.h.doJSON("POST", "/v1/m/sessions/runs", token, map[string]any{"provider_profile_ref": ref, "transport": "stream-json", "permission_mode": "default", "isolation": "native"}, p.hdr)
	}

	// While the server had one person, the organisation's login was made for them.
	several := m.ActiveUserCount
	m.ActiveUserCount = func(context.Context, int) (int, bool, error) { return 1, false, nil }
	org := resolve(p.marta)
	orgRef, _ := profileOf(org)["profile_ref"].(string)
	if org.code != http.StatusOK || org.body["reason"] != ResolveOwnLogin || orgRef == "" || orgRef == p.ref {
		t.Fatalf("the only person resolves %s = %d %s, want the organisation's login", acctHomeDriver, org.code, org.raw)
	}
	m.ActiveUserCount = several

	// Ana has an account of her own: her session runs on it.
	if r := resolve(p.ana); r.code != http.StatusOK || profileOf(r)["profile_ref"] != p.ref {
		t.Fatalf("Ana resolves %s = %d %s, want her own account %s", acctHomeDriver, r.code, r.raw, p.ref)
	}

	// The assignment port wired, as the engine wires it (dependencyChecks requires one): the tool is
	// assigned to the three of them (the default-deny of what nobody was given: a tool nobody was
	// given is refused before any sign-in question), and nobody was assigned the organisation's login,
	// a subscription seat that is nobody's here.
	m.rt.ProfileAccess = tool
	// Luis and the administrator have none: they are told to sign in first, and nothing is made.
	before := profiles()
	for who, token := range map[string]string{"Luis": p.luis, "the administrator": p.marta} {
		if r := resolve(token); r.code != http.StatusConflict || errCodeOf(r) != "sign_in_required" {
			t.Fatalf("%s resolves %s = %d %s, want 409 sign_in_required", who, acctHomeDriver, r.code, r.raw)
		}
		// Nor does the organisation's login reach them by its reference.
		if r := launch(token, orgRef); r.code != http.StatusForbidden || !strings.Contains(r.raw, "subscription seat") {
			t.Errorf("%s starts a session on the organisation's login = %d %s, want 403 naming the subscription seat", who, r.code, r.raw)
		}
	}
	if after := profiles(); after != before {
		t.Fatalf("the resolves made %d profiles, want none", after-before)
	}
	if r := p.h.do("GET", "/v1/m/sessions/provider-profiles/"+orgRef, p.luis, p.hdr); r.code != http.StatusNotFound {
		t.Errorf("Luis reads the organisation's login = %d %s, want 404", r.code, r.raw)
	}
	if r := p.h.do("GET", "/v1/m/sessions/provider-profiles", p.luis, p.hdr); r.code != http.StatusOK || listed(r, orgRef) {
		t.Errorf("Luis lists profiles = %d %s, want 200 without the organisation's login", r.code, r.raw)
	}
	// The administrator still prepares it: they read it.
	if r := p.h.do("GET", "/v1/m/sessions/provider-profiles/"+orgRef, p.marta, p.hdr); r.code != http.StatusOK {
		t.Errorf("the administrator reads the organisation's login = %d %s, want 200", r.code, r.raw)
	}

	m.rt.ProfileAccess = nil

	// On a server of one person, that person keeps it.
	m.ActiveUserCount = func(context.Context, int) (int, bool, error) { return 1, false, nil }
	if r := resolve(p.luis); r.code != http.StatusOK || profileOf(r)["profile_ref"] != orgRef {
		t.Fatalf("the only person resolves %s = %d %s, want the organisation's login", acctHomeDriver, r.code, r.raw)
	}
}

// TestADeveloperWithNothingToRunOnIsToldToSignInFirst (B8 P4, row 18): with an assignment
// port wired, as the engine wires it, and neither the organisation's login signed in nor a
// key in Providers, a developer who has no account of their own is told to sign in to one
// first (409 sign_in_required), as with no port; so is the administrator, for whom the
// organisation's login is no seat either (a subscription is one person's), and a developer with
// an account of her own runs on it.
func TestADeveloperWithNothingToRunOnIsToldToSignInFirst(t *testing.T) {
	p := newAccountPeople(t)
	m := p.m
	m.UseToolLoginsRoot(t.TempDir())
	m.UseProfileHomesRoot(t.TempDir())
	m.ToolLogin = func(context.Context, model.TenantID, string) (bool, bool, error) { return true, false, nil }
	m.ProfileLogin = func(context.Context, model.TenantID, string, string) (bool, bool, error) { return true, true, nil }
	m.rt.ProfileAccess = toolForPeople(t, p.h, p.tenant, acctHomeDriver, p.ana, p.luis, p.marta)
	resolve := func(token string) resp {
		return p.h.doJSON("POST", "/v1/m/sessions/provider-profiles/resolve", token, map[string]any{"driver": acctHomeDriver}, p.hdr)
	}
	if r := resolve(p.luis); r.code != http.StatusConflict || errCodeOf(r) != "sign_in_required" {
		t.Fatalf("Luis resolves %s = %d %s, want 409 sign_in_required", acctHomeDriver, r.code, r.raw)
	}
	if r := resolve(p.marta); r.code != http.StatusConflict || errCodeOf(r) != "sign_in_required" {
		t.Fatalf("the administrator resolves %s = %d %s, want 409 sign_in_required", acctHomeDriver, r.code, r.raw)
	}
	r := resolve(p.ana)
	prof, _ := r.body["profile"].(map[string]any)
	if r.code != http.StatusOK || prof["profile_ref"] != p.ref {
		t.Fatalf("Ana resolves %s = %d %s, want her own account %s", acctHomeDriver, r.code, r.raw, p.ref)
	}
}

// TestAMemberWithNoAccountOfAToolNobodyIsAssignedIsToldToSignInFirst (J5): with the assignment
// port wired as a Community server wires it, where no tool is assigned to anyone, a member who
// names no account and has none of their own is told to sign in first (409 sign_in_required),
// not refused the tool: the organisation's login is not theirs, but the tool is not withdrawn
// from them. A member with an account of her own runs on it, and the administrator on the
// organisation's login. A tool limited to other people still refuses the member (403).
func TestAMemberWithNoAccountOfAToolNobodyIsAssignedIsToldToSignInFirst(t *testing.T) {
	p := newAccountPeople(t)
	m := p.m
	m.UseToolLoginsRoot(t.TempDir())
	m.UseProfileHomesRoot(t.TempDir())
	m.ToolLogin = func(context.Context, model.TenantID, string) (bool, bool, error) { return true, true, nil }
	m.ProfileLogin = func(context.Context, model.TenantID, string, string) (bool, bool, error) { return true, true, nil }
	m.rt.ProfileAccess = fixtureToolAssignment{tenant: p.tenant}
	resolve := func(token string) resp {
		return p.h.doJSON("POST", "/v1/m/sessions/provider-profiles/resolve", token, map[string]any{"driver": acctHomeDriver}, p.hdr)
	}
	profileOf := func(r resp) string {
		prof, _ := r.body["profile"].(map[string]any)
		ref, _ := prof["profile_ref"].(string)
		return ref
	}

	if r := resolve(p.luis); r.code != http.StatusConflict || errCodeOf(r) != "sign_in_required" {
		t.Fatalf("Luis resolves %s = %d %s, want 409 sign_in_required", acctHomeDriver, r.code, r.raw)
	}
	if r := resolve(p.ana); r.code != http.StatusOK || profileOf(r) != p.ref {
		t.Fatalf("Ana resolves %s = %d %s, want her own account %s", acctHomeDriver, r.code, r.raw, p.ref)
	}
	// The organisation's own login of a vendor is a subscription seat, one person's (EDITIONS
	// P5): on a server of several people it is nobody's until it is assigned to one, the
	// administrator's included, so they too are told to sign in to their own account first.
	if r := resolve(p.marta); r.code != http.StatusConflict || errCodeOf(r) != "sign_in_required" {
		t.Fatalf("the administrator resolves %s with no seat = %d %s, want 409 sign_in_required", acctHomeDriver, r.code, r.raw)
	}

	m.rt.ProfileAccess = toolForPeople(t, p.h, p.tenant, acctHomeDriver, p.marta)
	if r := resolve(p.luis); r.code != http.StatusForbidden {
		t.Fatalf("Luis resolves %s, limited to the administrator, = %d %s, want 403", acctHomeDriver, r.code, r.raw)
	}
}
