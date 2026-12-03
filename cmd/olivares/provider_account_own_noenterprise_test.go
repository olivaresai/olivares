// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"encoding/json"
	"net/http"
	"testing"
)

// EDITIONS P1 and P2: in Olivares AI Community a person makes their own provider account,
// finds it in the list and reads it, and it is theirs alone. A shared provider, an account
// nobody owns (EDITIONS P5), is Engineer's. This test runs on every tree, and it is the one
// that holds the Community export (the community-functional job): there the own-account
// routes are served only if Community places their code, because the export withholds what
// is placed above Community and the debt no longer names it.
func TestCommunityServesAPersonTheirOwnProviderAccount(t *testing.T) {
	// The package runs its tests without the Community route gate (beforeTests); the refusal
	// below is the gate's, so this test boots behind the gate the Community binary ships.
	saved := thisEdition.routeGate
	t.Cleanup(func() { thisEdition.routeGate = saved })
	thisEdition.routeGate = editionPortsForBuild().routeGate
	s := bootStubSessionEngine(t, false)
	code, login, raw := doDemoViewJSON(t, s.eng.api.Handler(), "POST", "/v1/auth/login", "", "", map[string]any{"email": "dormant@olivares.ai", "password": "fixture-password-2026!"})
	if code != http.StatusOK {
		t.Fatalf("login = %d %s", code, raw)
	}
	token, _ := login["token"].(string)
	p, err := s.eng.authr.Authenticate(t.Context(), token)
	if err != nil {
		t.Fatal(err)
	}
	me := p.UserID.String()
	const base = "/v1/m/sessions/provider-accounts"

	// The build is Community: creating a shared provider account answers the edition refusal
	// naming Engineer.
	code, _, raw = doDemoViewJSON(t, s.eng.api.Handler(), "POST", base, token, s.tenant, map[string]any{"driver": "claude", "name": "shared-claude"})
	var refusal routeRefusal
	_ = json.Unmarshal([]byte(raw), &refusal)
	if code != http.StatusForbidden || refusal.Error.Code != "edition_required" || refusal.Error.Edition != "engineer" {
		t.Fatalf("POST %s in Community = %d %s; want 403 edition_required naming Engineer", base, code, raw)
	}

	// The person makes their own account: it is theirs, with its home.
	made := s.do("POST", base+"/mine", map[string]any{"driver": "claude"}, http.StatusCreated)
	ref, _ := made["account_ref"].(string)
	home, _ := made["home_relative"].(string)
	if ref == "" || made["owner_id"] != me || home == "" {
		t.Fatalf("POST %s/mine = %v; want an account owned by %s with its home", base, made, me)
	}
	// Asking again answers the same account.
	if again := s.do("POST", base+"/mine", map[string]any{"driver": "claude"}, http.StatusOK); again["account_ref"] != ref {
		t.Fatalf("POST %s/mine again = %v; want the account %s", base, again, ref)
	}

	// The list holds it once, as theirs.
	list := s.do("GET", base, nil, http.StatusOK)
	items, _ := list["items"].([]any)
	found := 0
	for _, item := range items {
		if row, _ := item.(map[string]any); row["account_ref"] == ref {
			found++
			if row["owner_id"] != me {
				t.Errorf("the list shows %s owned by %v, want %s", ref, row["owner_id"], me)
			}
		}
	}
	if found != 1 {
		t.Fatalf("GET %s lists %s %d times, want once: %v", base, ref, found, list)
	}

	// The read answers it whole to its owner.
	got := s.do("GET", base+"/"+ref, nil, http.StatusOK)
	if got["account_ref"] != ref || got["owner_id"] != me || got["home_relative"] != home {
		t.Fatalf("GET %s/%s = %v; want the account as it was made, %v", base, ref, got, made)
	}

	// Claiming one's own account answers it unchanged.
	if claimed := s.do("POST", base+"/"+ref+"/claim", map[string]any{}, http.StatusOK); claimed["account_ref"] != ref || claimed["owner_id"] != me {
		t.Fatalf("POST %s/%s/claim = %v; want the person's own account", base, ref, claimed)
	}
}

// EDITIONS P2: in Olivares AI Community a person adds a second profile of Claude Code and of
// Codex, each their own with its own home. It is not a shared provider (P5), so the
// Community route gate lets it through.
func TestCommunityServesAPersonAnotherProfileOfTheirOwn(t *testing.T) {
	saved := thisEdition.routeGate
	t.Cleanup(func() { thisEdition.routeGate = saved })
	thisEdition.routeGate = editionPortsForBuild().routeGate
	s := bootStubSessionEngine(t, false)
	code, login, raw := doDemoViewJSON(t, s.eng.api.Handler(), "POST", "/v1/auth/login", "", "", map[string]any{"email": "dormant@olivares.ai", "password": "fixture-password-2026!"})
	if code != http.StatusOK {
		t.Fatalf("login = %d %s", code, raw)
	}
	token, _ := login["token"].(string)
	p, err := s.eng.authr.Authenticate(t.Context(), token)
	if err != nil {
		t.Fatal(err)
	}
	me := p.UserID.String()
	const base = "/v1/m/sessions/provider-accounts"

	for _, driver := range []string{"claude", "codex"} {
		first := s.do("POST", base+"/mine", map[string]any{"driver": driver}, http.StatusCreated)
		second := s.do("POST", base+"/mine", map[string]any{"driver": driver, "new_profile": true}, http.StatusCreated)
		if second["account_ref"] == "" || second["account_ref"] == first["account_ref"] || second["owner_id"] != me ||
			second["home_relative"] == "" || second["home_relative"] == first["home_relative"] {
			t.Fatalf("a second %s profile in Community = %v; want a new account owned by %s with a home of its own (the first: %v)", driver, second, me, first)
		}
	}
}
