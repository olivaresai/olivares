// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The upgrade of a subscription assigned to several people. On the first start after the
// upgrade, a seat a person owns stays with that person and every other assignment of it is
// retired; a seat nobody owns that was assigned to more than one person (a group, a department, a
// second person) is assigned to nobody until an administrator picks; a seat assigned to exactly
// one person stays theirs. Each retirement is in the audit log, and the profile tells an
// administrator who was given the subscription and needs a seat of their own.

const seatRetiredAction = "sessions.provider_profile.seat_assignments_retired"

func TestTheUpgradeKeepsASharedSubscriptionWithOnePersonOrNobody(t *testing.T) {
	d := newDepartmentEngine(t)
	grouped, owned, single := d.seat(t.TempDir(), "Team subscription"), d.seat(t.TempDir(), "Ana's subscription"), d.seat(t.TempDir(), "Luis's subscription")
	ana, luis := d.user("ana@example.invalid"), d.user("luis@example.invalid")
	sales := d.group("sales", "", ana, luis)
	d.assign("profile", grouped, sales)
	d.assignPerson("profile", grouped, luis)
	setProfileOwner(t, d, owned, ana)
	d.assign("profile", owned, sales)
	d.assignPerson("profile", owned, ana)
	d.assignPerson("profile", single, luis)

	// The engine starts again on the same data, as `olivares serve` does after the package upgrade.
	dir := d.s.eng.dataDir
	if err := d.s.eng.Close(); err != nil {
		t.Fatal(err)
	}
	eng, err := boot(t.Context(), bootConfig{DataDir: dir, Engine: "sqlite", Version: version, Logger: discardLogger(), ApplyModuleProfile: true, ServeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	d.s.eng = eng

	enabled := func(ref string) []string {
		t.Helper()
		var out []string
		if err := eng.store.View(t.Context(), d.tenant, func(sc store.Scope) error {
			repo, err := sc.Ext("sourcescope.binding")
			if err != nil {
				return err
			}
			rows, _, err := repo.List(t.Context(), model.Query{Filters: []model.Filter{
				{Column: "source_type", Op: model.OpEq, Value: "profile"}, {Column: "source_ref", Op: model.OpEq, Value: ref},
			}, Limit: 50})
			for _, row := range rows {
				if row.Bool("enabled") {
					out = append(out, row.String("scope_tree")+":"+row.String("scope_ref"))
				}
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		slices.Sort(out)
		return out
	}
	if got := enabled(grouped); len(got) != 0 {
		t.Errorf("a subscription nobody owns that a group and a person shared keeps %v after the upgrade, want no assignment", got)
	}
	if got := enabled(owned); !slices.Equal(got, []string{"user:" + ana.String()}) {
		t.Errorf("Ana's own subscription keeps %v after the upgrade, want only Ana's assignment", got)
	}
	if got := enabled(single); !slices.Equal(got, []string{"user:" + luis.String()}) {
		t.Errorf("a subscription assigned to one person keeps %v after the upgrade, want that person's assignment", got)
	}

	records := seatRetirements(t, eng, d.tenant)
	if len(records) != 2 || records[grouped] == nil || records[owned] == nil {
		t.Fatalf("retirement records = %v, want one for each shared subscription", records)
	}
	admin := d.login("dormant@olivares.ai")
	needs := func(path string) []string {
		t.Helper()
		code, body, raw := doDemoViewJSON(t, eng.api.Handler(), "GET", "/v1/m/sessions/"+path, admin, d.s.tenant, nil)
		if code != http.StatusOK {
			t.Fatalf("the administrator reads %s = %d %s", path, code, raw)
		}
		var out []string
		items, _ := body["seat_needed_by"].([]any)
		for _, it := range items {
			m, _ := it.(map[string]any)
			out = append(out, m["scope_tree"].(string)+":"+m["scope_ref"].(string))
		}
		slices.Sort(out)
		return out
	}
	want := []string{"user:" + luis.String(), "user_group:" + sales.String()}
	slices.Sort(want)
	if got := needs("provider-profiles/" + grouped); !slices.Equal(got, want) {
		t.Errorf("the team subscription tells the administrator %v need a seat, want %v", got, want)
	}
	// Ana's own subscription is an account: the administrator reads it as one.
	if got := needs("provider-accounts/" + owned); !slices.Equal(got, []string{"user_group:" + sales.String()}) {
		t.Errorf("Ana's subscription tells the administrator %v need a seat, want the sales group", got)
	}
	if got := needs("provider-profiles/" + single); len(got) != 0 {
		t.Errorf("a subscription that was one person's tells the administrator %v need a seat, want none", got)
	}
}

// setProfileOwner makes ref the named account of owner, as their own create leaves it.
func setProfileOwner(t *testing.T, d departmentEngine, ref string, owner model.ID) {
	t.Helper()
	mutate := func(fn func(store.Scope) error) error { return d.s.eng.store.Mutate(t.Context(), d.tenant, fn) }
	if err := auth.FencedWrite(t.Context(), d.s.eng.authr, d.tenant, []model.ID{owner}, auth.FenceDirectory, mutate, func(sc store.Scope, _ bool) error {
		repo, err := sc.Ext("sessions.provider_profile")
		if err != nil {
			return err
		}
		rows, _, err := repo.List(t.Context(), model.Query{Filters: []model.Filter{{Column: "profile_ref", Op: model.OpEq, Value: ref}}, Limit: 1})
		if err != nil || len(rows) != 1 {
			t.Fatalf("profile %s: %d rows, %v", ref, len(rows), err)
		}
		rows[0]["owner_ref"] = owner.String()
		rows[0]["account_name"] = "ana-claude" // a person's own login is a named account
		_, err = repo.Update(t.Context(), rows[0])
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// seatRetirements are the upgrade's records, by profile, with what each says was retired.
func seatRetirements(t *testing.T, eng *engine, tenant model.TenantID) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	if err := eng.store.View(t.Context(), tenant, func(sc store.Scope) error {
		walker, ok := sc.Audit().(store.CanonicalWalker)
		if !ok {
			t.Fatal("canonical audit read unavailable")
		}
		return walker.WalkCanonical(t.Context(), 0, func(ev model.AuditEvent, meta string, _ []byte) error {
			if ev.Action != seatRetiredAction {
				return nil
			}
			m := map[string]any{}
			if err := json.Unmarshal([]byte(meta), &m); err != nil {
				return err
			}
			ref, _ := m["profile_ref"].(string)
			out[ref] = m
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	return out
}
