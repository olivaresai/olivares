// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestProfileAssignmentFollowsTheDepartmentTree(t *testing.T) {
	if thisEdition.name == "community" {
		saved := thisEdition.routeGate
		gate := editionPortsForBuild().routeGate
		thisEdition.routeGate = func(method, pattern string) error {
			if strings.HasPrefix(pattern, "/v1/m/sourcescope") {
				return gate(method, pattern)
			}
			return nil
		}
		t.Cleanup(func() { thisEdition.routeGate = saved })
	}
	d := newDepartmentEngine(t)
	forEngineering, forSales := d.keyProfile("engineering tools"), d.keyProfile("sales tools")

	// A build with no Business license does not write an assignment ...
	wantStatus, wantCodes := unlicensedBusinessWrite()
	refused := d.s.do("POST", "/v1/m/sourcescope/bindings", map[string]any{
		"source_type": "profile", "source_ref": forEngineering, "scope_tree": "user_group", "scope_ref": "any", "enabled": true,
	}, wantStatus)
	if e, _ := refused["error"].(map[string]any); !slices.Contains(wantCodes, fmt.Sprint(e["code"])) {
		t.Fatalf("assigning a profile with no Business license = %v, want one of %v", refused, wantCodes)
	}

	engineer, platformer, seller := d.user("engineer@example.invalid"), d.user("platform@example.invalid"), d.user("seller@example.invalid")
	d.user("outsider@example.invalid") // in no group
	engineering := d.group("engineering", "", engineer)
	d.group("platform", engineering, platformer) // nested under engineering: inside it
	sales := d.group("sales", "", seller)

	// ... and applies the ones a Business install stored.
	d.assign("profile", forEngineering, engineering)
	d.assign("profile", forSales, sales)

	engineerToken, platformToken, sellerToken, outsiderToken := d.login("engineer@example.invalid"), d.login("platform@example.invalid"), d.login("seller@example.invalid"), d.login("outsider@example.invalid")

	if refs := d.listed(engineerToken); !slices.Contains(refs, forEngineering) || slices.Contains(refs, forSales) {
		t.Errorf("a member of engineering lists %v, want only %s", refs, forEngineering)
	}
	if refs := d.listed(platformToken); !slices.Contains(refs, forEngineering) || slices.Contains(refs, forSales) {
		t.Errorf("a member of a group nested under engineering lists %v, want the engineering profile inherited and not %s", refs, forSales)
	}
	if refs := d.listed(sellerToken); slices.Contains(refs, forEngineering) || !slices.Contains(refs, forSales) {
		t.Errorf("a member of sales lists %v, want only %s", refs, forSales)
	}
	if refs := d.listed(outsiderToken); slices.Contains(refs, forEngineering) || slices.Contains(refs, forSales) {
		t.Errorf("a person in no group lists %v, want neither assigned profile", refs)
	}

	if code, _, raw := d.as(engineerToken, "GET", "/v1/m/sessions/provider-profiles/"+forSales, nil); code != http.StatusNotFound {
		t.Errorf("reading another department's profile = %d %s, want 404", code, raw)
	}
	for who, token := range map[string]string{"sales": sellerToken, "nobody": outsiderToken} {
		if code, raw := d.launch(token, forEngineering); code != http.StatusForbidden || !strings.Contains(raw, "not assigned") {
			t.Errorf("launch by %s under engineering's profile = %d %s, want 403 not assigned", who, code, raw)
		}
	}
	if code, raw := d.launch(platformToken, forSales); code != http.StatusForbidden || !strings.Contains(raw, "not assigned") {
		t.Errorf("launch by a nested group under a sales profile = %d %s, want 403 not assigned", code, raw)
	}
	if code, raw := d.launch(platformToken, forEngineering); code != http.StatusCreated {
		t.Fatalf("launch by a nested group under the inherited profile = %d %s, want 201", code, raw)
	}

	// The administrator keeps oversight of every profile.
	if refs := profileRefsOf(d.s.do("GET", "/v1/m/sessions/provider-profiles", nil, http.StatusOK)); !slices.Contains(refs, forEngineering) || !slices.Contains(refs, forSales) {
		t.Errorf("the administrator lists %v, want both", refs)
	}
	// So does a tenant administrator who is not the bootstrap superadmin. The superadmin passes
	// before the resolver reads sessions:profile:admin, so only this one proves that term.
	d.s.do("POST", "/v1/users", map[string]any{
		"email": "tenant-admin@example.invalid", "password": departmentPassword, "tenant": d.s.tenant, "role": "admin",
	}, http.StatusCreated)
	if refs := d.listed(d.login("tenant-admin@example.invalid")); !slices.Contains(refs, forEngineering) || !slices.Contains(refs, forSales) {
		t.Errorf("a tenant administrator lists %v, want both", refs)
	}
}

// A tool is assigned on its own, to a department, and a profile of it still has to be
// assigned too: both answers have to allow. This is the tool half and the AND of the two, on
// the real resolver, which the sessions tests only fake.
func TestToolAssignmentAndProfileAssignmentBothHaveToAllow(t *testing.T) {
	d := newDepartmentEngine(t)
	open := d.sharedProfile(d.s.home, "open tools")
	engineer, seller := d.user("engineer@example.invalid"), d.user("seller@example.invalid")
	engineering, sales := d.group("engineering", "", engineer), d.group("sales", "", seller)
	d.assign("tool", "claude", sales)
	engineerToken, sellerToken := d.login("engineer@example.invalid"), d.login("seller@example.invalid")

	// Claude Code is sales'. A profile nobody limited is open, but its tool is not.
	if code, raw := d.launch(engineerToken, open); code != http.StatusForbidden || !strings.Contains(raw, "not assigned") {
		t.Errorf("launch by engineering under an open profile of sales' tool = %d %s, want 403 not assigned", code, raw)
	}
	if code, raw := d.launch(sellerToken, open); code != http.StatusCreated {
		t.Errorf("launch by sales under an open profile of its tool = %d %s, want 201", code, raw)
	}
	if tools := d.readyTools(engineerToken); slices.Contains(tools, "claude") {
		t.Errorf("engineering is offered %v, want not Claude Code, which is sales'", tools)
	}
	if tools := d.readyTools(sellerToken); !slices.Contains(tools, "claude") {
		t.Errorf("sales is offered %v, want Claude Code", tools)
	}
	if refs := d.listed(engineerToken); len(refs) != 0 {
		t.Errorf("engineering lists %v, want no profile of a tool it was not assigned", refs)
	}

	// Engineering's profile is of sales' tool: the profile is engineering's and the tool is
	// not, so nobody but the administrator may start on it. It runs on a key, which a
	// department shares (a tool's own login is one person's seat).
	forEngineering := d.keyProfile("engineering tools")
	d.assign("profile", forEngineering, engineering)
	for who, token := range map[string]string{"engineering": engineerToken, "sales": sellerToken} {
		if code, raw := d.launch(token, forEngineering); code != http.StatusForbidden || !strings.Contains(raw, "not assigned") {
			t.Errorf("launch by %s under a profile and a tool assigned to different departments = %d %s, want 403 not assigned", who, code, raw)
		}
	}
	admin := d.s.do("POST", "/v1/m/sessions/runs", map[string]any{
		"transport": "stream-json", "permission_mode": "default", "isolation": "native", "provider_profile_ref": forEngineering,
	}, http.StatusCreated)
	d.s.do("POST", "/v1/m/sessions/runs/"+admin["run_ref"].(string)+"/stop", map[string]any{}, http.StatusOK)
}

// The model path stays with the assignment, on the real resolver: a provider key some
// assignment limits is the key of the people its profile was assigned to, so a profile made on
// it opens it to everyone who may run a session. Only a profile administrator does that, also
// when the caller may use the profile that runs on the key now.
func TestAKeyAnAssignmentLimitsIsSharedByProfileAdministratorsOnly(t *testing.T) {
	holdOrganizationKeys(t)
	d := newDepartmentEngine(t)
	key := d.s.do("POST", "/v1/m/sessions/providers", map[string]any{
		"kind": "anthropic", "display_name": "Finance key", "api_key": "sk-ant-fixture-0123456789", "organization": true,
	}, http.StatusCreated)["provider_ref"].(string)
	// Explicitly unshared: an unshared organization key nobody was given is its administrators'.
	d.s.do("PATCH", "/v1/m/sessions/providers/"+key, map[string]any{"shared": false}, http.StatusOK)
	onKey := map[string]any{"driver": "claude", "auth_source": "managed_injection", "provider_record_ref": key, "display_name": "On the key"}
	forEngineering := d.s.do("POST", "/v1/m/sessions/provider-profiles", onKey, http.StatusCreated)["profile_ref"].(string)

	engineer, seller := d.user("engineer@example.invalid"), d.user("seller@example.invalid")
	engineering := d.group("engineering", "", engineer)
	d.group("sales", "", seller)
	engineerToken, sellerToken := d.login("engineer@example.invalid"), d.login("seller@example.invalid")

	// An organization key nobody was given is its administrators': an editor puts no profile on it.
	if code, _, raw := d.as(engineerToken, "POST", "/v1/m/sessions/provider-profiles", onKey); code != http.StatusForbidden {
		t.Fatalf("a profile made by an editor on an organization key nobody was given = %d %s, want 403", code, raw)
	}

	d.assign("profile", forEngineering, engineering)
	for who, token := range map[string]string{"engineering, which may use the profile on it": engineerToken, "sales": sellerToken} {
		if code, _, raw := d.as(token, "POST", "/v1/m/sessions/provider-profiles", onKey); code != http.StatusForbidden {
			t.Errorf("a profile made on a limited key by %s = %d %s, want 403", who, code, raw)
		}
	}
	if code, _, raw := d.as(engineerToken, "GET", "/v1/m/sessions/provider-profiles/"+forEngineering, nil); code != http.StatusOK {
		t.Errorf("the profile on the key stays engineering's = %d %s, want 200", code, raw)
	}
	d.s.do("POST", "/v1/m/sessions/provider-profiles", onKey, http.StatusCreated)
}

// A forbid binds a profile without assigning it: the resolver calls the profile bound and lets
// everyone it does not name use it, but an ownerless login nobody assigned is still the
// administrators' on a server with several people. Only an allow assignment shares it.
func TestAForbidAloneDoesNotShareAnOwnerlessLogin(t *testing.T) {
	d := newDepartmentEngine(t)
	forbidOnly, assigned := d.profile(d.s.home, "forbid only"), d.profile(t.TempDir(), "assigned")
	engineer, seller := d.user("engineer@example.invalid"), d.user("seller@example.invalid")
	d.group("engineering", "", engineer)
	sales := d.group("sales", "", seller)
	d.forbid("profile", forbidOnly, sales)
	// A login is a subscription seat: it is given to one person (profile_seat_test.go).
	d.assignPerson("profile", assigned, engineer)
	engineerToken := d.login("engineer@example.invalid")

	if refs := d.listed(engineerToken); slices.Contains(refs, forbidOnly) || !slices.Contains(refs, assigned) {
		t.Errorf("a member of engineering lists %v, want the assigned login and not the one only a forbid binds", refs)
	}
	if code, raw := d.launch(engineerToken, forbidOnly); code != http.StatusForbidden {
		t.Errorf("launch under a login only a forbid binds = %d %s, want 403", code, raw)
	}
	if code, raw := d.launch(engineerToken, assigned); code != http.StatusCreated {
		t.Errorf("launch under the assigned login = %d %s, want 201", code, raw)
	}
}

// Business, on the real resolver and through the routes: an administrator
// adds an organization key, an explicit choice, and makes a profile on it. Until it is
// assigned nobody else reaches it; assigned to a department, a member of that department
// launches on it and a person of another department neither sees it nor launches on it. A
// person's own key stays theirs alone: the administrator and the department never reach it.
func TestBusinessAssignsAnOrganizationKeyToADepartment(t *testing.T) {
	holdOrganizationKeys(t)
	d := newDepartmentEngine(t)
	key := d.s.do("POST", "/v1/m/sessions/providers", map[string]any{
		"kind": "anthropic", "display_name": "Engineering key", "api_key": "sk-ant-fixture-0123456789", "organization": true,
	}, http.StatusCreated)
	if key["own"] == true {
		t.Fatalf("an organization key = %v, want it nobody's own", key)
	}
	keyRef := key["provider_ref"].(string)
	d.s.do("PATCH", "/v1/m/sessions/providers/"+keyRef, map[string]any{"shared": false}, http.StatusOK)
	profile := d.s.do("POST", "/v1/m/sessions/provider-profiles", map[string]any{
		"driver": "claude", "auth_source": "managed_injection", "provider_record_ref": keyRef, "display_name": "Engineering on the key",
	}, http.StatusCreated)["profile_ref"].(string)
	engineer, seller := d.user("engineer@example.invalid"), d.user("seller@example.invalid")
	engineering := d.group("engineering", "", engineer)
	d.group("sales", "", seller)
	engineerToken, sellerToken := d.login("engineer@example.invalid"), d.login("seller@example.invalid")
	listsKey := func(token, ref string) bool {
		code, _, raw := d.as(token, "GET", "/v1/m/sessions/providers", nil)
		if code != http.StatusOK {
			t.Fatalf("list providers = %d %s", code, raw)
		}
		return strings.Contains(raw, ref)
	}

	for who, token := range map[string]string{"engineering": engineerToken, "sales": sellerToken} {
		if listsKey(token, keyRef) {
			t.Errorf("%s is shown the organization key before it is assigned", who)
		}
		if code, raw := d.launch(token, profile); code == http.StatusCreated {
			t.Errorf("%s launches on the organization key before it is assigned = %d %s", who, code, raw)
		}
	}

	d.assign("profile", profile, engineering)
	if !listsKey(engineerToken, keyRef) {
		t.Error("engineering is not shown the key assigned to it")
	}
	if code, raw := d.launch(engineerToken, profile); code != http.StatusCreated {
		t.Errorf("engineering launches on the key assigned to it = %d %s, want 201", code, raw)
	}
	if listsKey(sellerToken, keyRef) {
		t.Error("sales is shown engineering's key")
	}
	if code, raw := d.launch(sellerToken, profile); code == http.StatusCreated {
		t.Errorf("sales launches on engineering's key = %d %s", code, raw)
	}

	// A person's own key, in the same edition: nobody else reaches it, the administrator included.
	code, own, raw := d.as(sellerToken, "POST", "/v1/m/sessions/providers", map[string]any{
		"kind": "anthropic", "display_name": "Seller's own", "api_key": "sk-ant-fixture-9876543210",
	})
	if code != http.StatusCreated || own["own"] != true {
		t.Fatalf("the seller's own key = %d %s", code, raw)
	}
	ownRef := own["provider_ref"].(string)
	d.s.do("GET", "/v1/m/sessions/providers/"+ownRef, nil, http.StatusNotFound)
	if listsKey(engineerToken, ownRef) {
		t.Error("engineering is shown the seller's own key")
	}
}

// On the real storedProfileAccess wiring (not a test fake): a shared organization key
// (shared=true, default on Engineer/Business) with no binding is open to everyone on the
// server; adding a key-level allow binding (source_type="profile", source_ref="prv_...")
// restricts it to that group alone even below Business (leftover Business binding); and a
// forbid binding on prv_... refuses the forbidden user while keeping others open.
func TestStoredProfileAccessEngineerSharedKeyAndLeftoverKeyBinding(t *testing.T) {
	holdOrganizationKeys(t)
	d := newDepartmentEngine(t)

	// Shared organization key + profile: open by default with no binding.
	key := d.s.do("POST", "/v1/m/sessions/providers", map[string]any{
		"kind": "anthropic", "display_name": "Shared Org Key", "api_key": "sk-ant-fixture-0000000001", "organization": true,
	}, http.StatusCreated)
	keyRef := key["provider_ref"].(string)
	if key["shared"] != true {
		t.Fatalf("created org key shared = %v, want true", key["shared"])
	}
	prof := d.s.do("POST", "/v1/m/sessions/provider-profiles", map[string]any{
		"driver": "claude", "auth_source": "managed_injection", "provider_record_ref": keyRef, "display_name": "Shared Claude",
	}, http.StatusCreated)["profile_ref"].(string)

	engineer, seller := d.user("eng-open@example.invalid"), d.user("sales-open@example.invalid")
	engineering := d.group("eng-open-grp", "", engineer)
	sales := d.group("sales-open-grp", "", seller)
	engTok, salesTok := d.login("eng-open@example.invalid"), d.login("sales-open@example.invalid")

	// Before any binding: both engineer and seller can resolve, list, read, and launch.
	for who, tok := range map[string]string{"engineer": engTok, "sales": salesTok} {
		if code, _, raw := d.as(tok, "GET", "/v1/m/sessions/provider-profiles/resolve?driver=claude", nil); code != http.StatusOK {
			t.Errorf("%s resolve on unassigned shared key = %d %s, want 200", who, code, raw)
		}
		if !slices.Contains(d.listed(tok), prof) {
			t.Errorf("%s profile list omits unassigned shared profile %s", who, prof)
		}
		if code, raw := d.launch(tok, prof); code != http.StatusCreated {
			t.Errorf("%s launch on unassigned shared key = %d %s, want 201", who, code, raw)
		}
	}

	// Store a leftover prv_... allow binding for engineering only: holds directly from the store
	// (no live Business license needed), restricting sales while keeping engineering open.
	d.assign("profile", keyRef, engineering)
	if code, raw := d.launch(engTok, prof); code != http.StatusCreated {
		t.Errorf("engineer launch with prv_ allow binding = %d %s, want 201", code, raw)
	}
	if code, raw := d.launch(salesTok, prof); code != http.StatusForbidden {
		t.Errorf("sales launch with prv_ allow binding for engineering = %d %s, want 403", code, raw)
	}
	if slices.Contains(d.listed(salesTok), prof) {
		t.Errorf("sales still lists profile %s after prv_ allow binding for engineering", prof)
	}

	// Second shared key on the same server stays open to sales (pure per-key isolation).
	key2 := d.s.do("POST", "/v1/m/sessions/providers", map[string]any{
		"kind": "anthropic", "display_name": "Second Shared Key", "api_key": "sk-ant-fixture-0000000002", "organization": true,
	}, http.StatusCreated)["provider_ref"].(string)
	prof2 := d.s.do("POST", "/v1/m/sessions/provider-profiles", map[string]any{
		"driver": "claude", "auth_source": "managed_injection", "provider_record_ref": key2, "display_name": "Second Claude",
	}, http.StatusCreated)["profile_ref"].(string)
	if code, raw := d.launch(salesTok, prof2); code != http.StatusCreated {
		t.Errorf("sales launch on separate unassigned shared key = %d %s, want 201", code, raw)
	}

	// Forbid sales on key2: sales is refused, engineer still launches.
	d.forbid("profile", key2, sales)
	if code, raw := d.launch(salesTok, prof2); code != http.StatusForbidden {
		t.Errorf("sales launch on forbidden key2 = %d %s, want 403", code, raw)
	}
	if code, raw := d.launch(engTok, prof2); code != http.StatusCreated {
		t.Errorf("engineer launch on key2 (sales forbidden) = %d %s, want 201", code, raw)
	}
}

// On the wiring of the build under test (the stored bindings in Community, the source-scoping
// resolver in the licensed one): a department has the organization's provider by its profile, as
// the command line and the API assign it, and another is then given the key, as the console's
// AI access page assigns it. The first keeps what it had; a forbid on the key takes it away.
func TestAssigningAKeyToOneDepartmentKeepsTheDepartmentsOfItsProfile(t *testing.T) {
	holdOrganizationKeys(t)
	d := newDepartmentEngine(t)
	key := d.s.do("POST", "/v1/m/sessions/providers", map[string]any{
		"kind": "anthropic", "display_name": "Organization key", "api_key": "sk-ant-fixture-0123456789", "organization": true,
	}, http.StatusCreated)["provider_ref"].(string)
	onKey := func(name string) string {
		return d.s.do("POST", "/v1/m/sessions/provider-profiles", map[string]any{
			"driver": "claude", "auth_source": "managed_injection", "provider_record_ref": key, "display_name": name,
		}, http.StatusCreated)["profile_ref"].(string)
	}
	forLegal, open := onKey("Legal"), onKey("Everyone of the key")
	legal := d.group("legal", "", d.user("legal@example.invalid"))
	support := d.group("support", "", d.user("support@example.invalid"))
	d.group("sales", "", d.user("sales@example.invalid"))
	tokens := map[string]string{}
	for _, who := range []string{"legal", "support", "sales"} {
		tokens[who] = d.login(who + "@example.invalid")
	}
	check := func(step, who, profile string, want bool) {
		t.Helper()
		launch, read := http.StatusCreated, http.StatusOK
		if !want {
			launch, read = http.StatusForbidden, http.StatusNotFound
		}
		if code, raw := d.launch(tokens[who], profile); code != launch {
			t.Errorf("%s: %s starts a session = %d %s, want %d", step, who, code, raw, launch)
		}
		if code, _, raw := d.as(tokens[who], "GET", "/v1/m/sessions/provider-profiles/"+profile, nil); code != read {
			t.Errorf("%s: %s reads the profile = %d %s, want %d", step, who, code, raw, read)
		}
		if got := slices.Contains(d.listed(tokens[who]), profile); got != want {
			t.Errorf("%s: %s is listed the profile = %v, want %v", step, who, got, want)
		}
	}
	keyRead := func(step, who string, want int) {
		t.Helper()
		if code, _, raw := d.as(tokens[who], "GET", "/v1/m/sessions/providers/"+key, nil); code != want {
			t.Errorf("%s: %s reads the key's record = %d %s, want %d", step, who, code, raw, want)
		}
	}

	d.assign("profile", forLegal, legal)
	check("the profile assigned to legal", "legal", forLegal, true)

	d.assign("profile", key, support)
	const step = "the key then assigned to support"
	check(step, "legal", forLegal, true)
	keyRead(step, "legal", http.StatusOK)
	check(step, "support", open, true)
	check(step, "support", forLegal, false) // legal's own profile stays legal's
	check(step, "legal", open, false)       // legal was given one profile, not the key
	check(step, "sales", open, false)
	keyRead(step, "sales", http.StatusNotFound)

	d.forbid("profile", key, legal)
	check("the key forbidden to legal", "legal", forLegal, false)
	keyRead("the key forbidden to legal", "legal", http.StatusNotFound)
	check("the key forbidden to legal", "support", open, true)
}
