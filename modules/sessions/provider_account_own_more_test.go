// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
)

// EDITIONS P2: a provider profile is the home of a tool, private to its owner, in every
// edition, and a person may keep several of one tool (claude, claude-2, …). A person adds
// another profile of their own with new_profile: it is a new account with its own home,
// owned by them, which nobody else reads. Asking for one's own account without new_profile
// still answers the first one, as before.
func TestPersonAddsAnotherProfileOfTheirOwn(t *testing.T) {
	m := New()
	m.UseExecutionEnvironmentRef(testEnvRef)
	h := newHarness(t, m)
	acctHomeRoot(t, m)
	root := h.adminLogin()
	tenant := h.createOrg(root, "larkspur")
	noah := h.userToken(root, tenant, "noah.bennett@larkspur.example", auth.RoleEditor)
	emma := h.userToken(root, tenant, "emma.carter@larkspur.example", auth.RoleOwner)
	viewer := h.viewerToken(root, tenant, "vera@larkspur.example")
	// A person's own account of a tool is still the organization's tool to assign
	// (provider_profile_access.go): Noah and Emma are given both tools.
	tools := toolForPeople(t, h, tenant, "claude", noah, emma)
	tools.drivers = append(tools.drivers, "codex")
	m.rt.ProfileAccess = tools
	hdr := tenantHdr(tenant)
	const base = "/v1/m/sessions/provider-accounts"
	owners := map[string]string{}

	for _, who := range []struct {
		name, token, stem string
	}{{"Noah", noah, "noah"}, {"Emma", emma, "emma"}} {
		first := h.doJSON("POST", base+"/mine", who.token, map[string]any{"driver": "claude"}, hdr)
		if first.code != http.StatusCreated {
			t.Fatalf("%s's own Claude Code account = %d %s, want 201", who.name, first.code, first.raw)
		}
		firstRef, _ := first.body["account_ref"].(string)
		owner, _ := first.body["owner_id"].(string)
		owners[who.name] = owner

		ask := map[string]any{"driver": "claude", "new_profile": true, "name": who.stem + "-claude-2", "idempotency_key": who.stem + "-claude-2"}
		second := h.doJSON("POST", base+"/mine", who.token, ask, hdr)
		if second.code != http.StatusCreated {
			t.Fatalf("%s adds a second Claude Code profile = %d %s, want 201", who.name, second.code, second.raw)
		}
		ref, _ := second.body["account_ref"].(string)
		if ref == "" || ref == firstRef || second.body["owner_id"] != owner || second.body["name"] != who.stem+"-claude-2" {
			t.Fatalf("%s's second profile = %s; want a new account named %s-claude-2, owned by %s", who.name, second.raw, who.stem, owner)
		}
		if home, _ := second.body["home_relative"].(string); home == "" || home == first.body["home_relative"] {
			t.Fatalf("%s's second profile has home %q; want a home of its own, not %v", who.name, home, first.body["home_relative"])
		}
		// A retry of the same ask answers the same profile.
		if again := h.doJSON("POST", base+"/mine", who.token, ask, hdr); again.code != http.StatusCreated || again.body["account_ref"] != ref {
			t.Fatalf("%s retries the ask = %d %s, want 201 with %s", who.name, again.code, again.raw, ref)
		}
		// Asking for one's own account, as before, still answers the first.
		if plain := h.doJSON("POST", base+"/mine", who.token, map[string]any{"driver": "claude"}, hdr); plain.code != http.StatusOK || plain.body["account_ref"] != firstRef {
			t.Fatalf("%s asks for their own account = %d %s, want 200 with the first, %s", who.name, plain.code, plain.raw, firstRef)
		}
		// The name is the engine's to give: a taken one is refused, a missing one is the next free.
		if taken := h.doJSON("POST", base+"/mine", who.token, map[string]any{"driver": "claude", "new_profile": true, "name": who.stem + "-claude-2", "idempotency_key": who.stem + "-again"}, hdr); taken.code != http.StatusConflict {
			t.Fatalf("%s adds a profile under a taken name = %d %s, want 409", who.name, taken.code, taken.raw)
		}
		// Codex, twice, with the names the engine picks.
		var codex []string
		for range 2 {
			r := h.doJSON("POST", base+"/mine", who.token, map[string]any{"driver": "codex", "new_profile": true}, hdr)
			if r.code != http.StatusCreated || r.body["owner_id"] != owner {
				t.Fatalf("%s adds a Codex profile = %d %s, want 201 owned by %s", who.name, r.code, r.raw, owner)
			}
			got, _ := r.body["account_ref"].(string)
			codex = append(codex, got)
		}
		if codex[0] == codex[1] {
			t.Fatalf("%s's two Codex profiles are one account, %s", who.name, codex[0])
		}
		// The list holds both Claude Code profiles as theirs.
		list := h.do("GET", base, who.token, hdr)
		if list.code != http.StatusOK || !listed(list, firstRef) || !listed(list, ref) || !listed(list, codex[0]) || !listed(list, codex[1]) {
			t.Fatalf("%s lists their accounts = %d %s, want both Claude Code and both Codex profiles", who.name, list.code, list.raw)
		}
	}

	// Each person's profiles are their own: the other reads none of them.
	noahs := h.do("GET", base, noah, hdr)
	emmas := h.do("GET", base, emma, hdr)
	for _, item := range noahs.body["items"].([]any) {
		row := item.(map[string]any)
		ref, _ := row["account_ref"].(string)
		if r := h.do("GET", base+"/"+ref, emma, hdr); r.code == http.StatusOK && r.body["home_relative"] != "" {
			t.Fatalf("Emma reads Noah's profile %s with its home: %s", ref, r.raw)
		}
	}
	// Emma, an owner of the organization, lists everyone's accounts as metadata: the ones
	// that are hers are the ones Noah must not read.
	for _, item := range emmas.body["items"].([]any) {
		row := item.(map[string]any)
		if row["owner_id"] != owners["Emma"] {
			continue
		}
		ref, _ := row["account_ref"].(string)
		if r := h.do("GET", base+"/"+ref, noah, hdr); r.code != http.StatusNotFound {
			t.Fatalf("Noah reads Emma's profile %s = %d %s, want 404", ref, r.code, r.raw)
		}
	}

	// A name or a retry key belongs to a new profile; a viewer adds none.
	if r := h.doJSON("POST", base+"/mine", noah, map[string]any{"driver": "claude", "name": "noah-claude-3"}, hdr); r.code != http.StatusBadRequest {
		t.Fatalf("a name without new_profile = %d %s, want 400", r.code, r.raw)
	}
	if r := h.doJSON("POST", base+"/mine", viewer, map[string]any{"driver": "claude", "new_profile": true}, hdr); r.code != http.StatusForbidden {
		t.Fatalf("a viewer adds a profile = %d %s, want 403", r.code, r.raw)
	}
}
