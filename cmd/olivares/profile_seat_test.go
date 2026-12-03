// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A subscription seat runs for one person, on the real engine and through the real routes. A
// provider profile on a tool's own login (a subscription) is one person's seat: the vendors
// forbid sharing a subscription between people, and the tool keeps its transcripts beside the
// login, so a second person on it would read the first one's sessions. An assignment to a group
// or a department stored before this rule shares it with nobody, an administrator does not run
// on a seat nobody was given, and the one person assigned it does.

// seat is an own-login profile of the organization: nobody owns it.
func (d departmentEngine) seat(home, name string) string {
	d.t.Helper()
	got := d.s.do("POST", "/v1/m/sessions/provider-profiles", map[string]any{
		"driver": "claude", "config_home": home, "user_home": home, "auth_source": "provider_account_home", "display_name": name,
	}, http.StatusCreated)
	return got["profile_ref"].(string)
}

// assignPerson stores the assignment of a source to one person, as a Business install does.
func (d departmentEngine) assignPerson(sourceType, sourceRef string, person model.ID) {
	d.t.Helper()
	// A row naming an account is written under that account's directory authority, as every writer does.
	mutate := func(fn func(store.Scope) error) error { return d.s.eng.store.Mutate(d.t.Context(), d.tenant, fn) }
	if err := auth.FencedWrite(d.t.Context(), d.s.eng.authr, d.tenant, []model.ID{person}, auth.FenceDirectory, mutate, func(sc store.Scope, _ bool) error {
		repo, err := sc.Ext("sourcescope.binding")
		if err != nil {
			return err
		}
		_, err = repo.Create(d.t.Context(), model.Record{
			"source_type": sourceType, "source_ref": sourceRef, "scope_tree": "user", "scope_ref": person.String(),
			"enabled": true, "created_by": "fixture", "effect": "allow",
		})
		return err
	}); err != nil {
		d.t.Fatal(err)
	}
}

func refusedAsSomeoneElsesSeat(t *testing.T, what string, code int, raw string) {
	t.Helper()
	if code != http.StatusForbidden || !strings.Contains(raw, "subscription") || !strings.Contains(raw, "seat") {
		t.Errorf("%s = %d %s, want 403 saying a subscription is one person's seat", what, code, raw)
	}
}

func TestASubscriptionSeatRunsForOnePersonOnly(t *testing.T) {
	d := newDepartmentEngine(t)
	grouped, personal := d.seat(t.TempDir(), "Team subscription"), d.seat(t.TempDir(), "Ana's seat")
	ana, luis := d.user("ana@example.invalid"), d.user("luis@example.invalid")
	sales := d.group("sales", "", ana, luis)
	// Stored before the rule: one subscription assigned to a whole group.
	d.assign("profile", grouped, sales)
	d.assignPerson("profile", personal, ana)
	anaToken, luisToken := d.login("ana@example.invalid"), d.login("luis@example.invalid")
	adminToken := d.login("dormant@olivares.ai")

	for who, token := range map[string]string{"Ana": anaToken, "Luis": luisToken, "the administrator": adminToken} {
		code, raw := d.launch(token, grouped)
		refusedAsSomeoneElsesSeat(t, who+" launching on a subscription a group was given", code, raw)
	}
	if code, raw := d.launch(anaToken, personal); code != http.StatusCreated {
		t.Fatalf("Ana launching on the seat assigned to her = %d %s, want 201", code, raw)
	}
	for who, token := range map[string]string{"Luis": luisToken, "the administrator": adminToken} {
		code, raw := d.launch(token, personal)
		refusedAsSomeoneElsesSeat(t, who+" launching on Ana's seat", code, raw)
	}
}
