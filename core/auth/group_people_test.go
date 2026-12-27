// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// groupWorld is one tenant's directory, written straight to the store so a test can also hold
// the shapes the management API refuses to make (a cycle, a parent of another tenant).
type groupWorld struct {
	t      *testing.T
	st     store.Store
	tenant model.TenantID
	people map[string]model.ID
	groups map[string]model.ID
}

func newGroupWorld(t *testing.T) *groupWorld {
	st := grantTestStore(t)
	return &groupWorld{t: t, st: st, tenant: grantTestTenant(t, st, "group-people"), people: map[string]model.ID{}, groups: map[string]model.ID{}}
}

func (w *groupWorld) auth(fn func(as store.AuthScope) error) {
	w.t.Helper()
	if err := w.st.AuthMutate(context.Background(), fn); err != nil {
		w.t.Fatal(err)
	}
}

func (w *groupWorld) organization() model.ID {
	w.t.Helper()
	var id model.ID
	if err := w.st.View(context.Background(), w.tenant, func(sc store.Scope) error {
		ws, err := sc.DefaultWorkspace(context.Background())
		id = ws.ID
		return err
	}); err != nil {
		w.t.Fatal(err)
	}
	return id
}

func (w *groupWorld) department(slug string, parent model.ID) model.ID {
	w.t.Helper()
	var id model.ID
	if err := w.st.Mutate(context.Background(), w.tenant, func(sc store.Scope) error {
		ws, err := sc.Workspaces().Create(context.Background(), model.Workspace{Name: slug, Slug: slug, Status: model.StatusActive, ParentID: parent})
		id = ws.ID
		return err
	}); err != nil {
		w.t.Fatal(err)
	}
	return id
}

func (w *groupWorld) group(name string, tenant model.TenantID, parent, place model.ID) model.ID {
	w.t.Helper()
	w.auth(func(as store.AuthScope) error {
		g, err := as.Groups().Create(context.Background(), model.UserGroup{TargetTenantID: tenant, DisplayName: name, ParentGroupID: parent, WorkspaceID: place})
		w.groups[name] = g.ID
		return err
	})
	return w.groups[name]
}

// person creates an account with a membership of role in the tenant ("" for none), placed in
// place, and a row in each of groups.
func (w *groupWorld) person(name string, superadmin bool, role string, place model.ID, groups ...model.ID) model.ID {
	w.t.Helper()
	ctx := context.Background()
	w.auth(func(as store.AuthScope) error {
		u, err := as.Users().Create(ctx, model.User{Email: name + "@example.test", DisplayName: name, Status: model.StatusActive, IsSuperadmin: superadmin})
		if err != nil {
			return err
		}
		w.people[name] = u.ID
		if role != "" {
			if _, err := as.Memberships().Create(ctx, model.Membership{UserID: u.ID, TargetTenantID: w.tenant, Role: role, WorkspaceID: place}); err != nil {
				return err
			}
		}
		for _, g := range groups {
			if _, err := as.GroupMembers().Create(ctx, model.UserGroupMember{GroupID: g, UserID: u.ID}); err != nil {
				return err
			}
		}
		return nil
	})
	return w.people[name]
}

func (w *groupWorld) peopleOf(group model.ID) []model.ID {
	w.t.Helper()
	var people []model.ID
	if err := w.st.AuthView(context.Background(), func(as store.AuthScope) error {
		var err error
		people, err = PeopleOfGroup(context.Background(), as, w.tenant, group)
		return err
	}); err != nil {
		w.t.Fatalf("people of %s: %v", group, err)
	}
	return people
}

// agree compares the two reads for every person and every group of the tenant: a group is in
// GroupsIn(person) if and only if the person is in PeopleOfGroup(group). It returns how many
// pairs hold.
func (w *groupWorld) agree() int {
	w.t.Helper()
	held := map[string][]string{}
	a := NewAuthenticator(w.st, nil)
	for name, id := range w.people {
		p, found, err := a.PrincipalForUser(context.Background(), id.String(), AAL1)
		if err != nil || !found {
			w.t.Fatalf("principal of %s: %v, found %v", name, err, found)
		}
		held[name] = p.GroupsIn(w.tenant)
	}
	pairs := 0
	for group, gid := range w.groups {
		var tenant model.TenantID
		w.auth(func(as store.AuthScope) error {
			g, err := as.Groups().Get(context.Background(), gid)
			tenant = g.TargetTenantID
			return err
		})
		if tenant != w.tenant {
			continue
		}
		people := w.peopleOf(gid)
		for name, id := range w.people {
			holds, counted := slices.Contains(held[name], gid.String()), slices.Contains(people, id)
			if holds != counted {
				w.t.Errorf("%s holds %s: %v; %s's people include %s: %v", name, group, holds, group, name, counted)
			}
			if holds {
				pairs++
			}
		}
	}
	return pairs
}

// A rule on a group binds everyone who holds it, so what the group spent is what all of them
// spent. Who holds a group is decided when a person signs in (loadGrants); PeopleOfGroup is the
// same decision read from the group's side.
func TestAGroupsPeopleAreThoseWhoHoldIt(t *testing.T) {
	w := newGroupWorld(t)
	other := grantTestTenant(t, w.st, "group-people-other")
	organization := w.organization()
	operations := w.department("operations", organization)
	finance := w.department("finance", operations)
	payroll := w.department("payroll", finance)
	sales := w.department("sales", operations)

	everyone := w.group("everyone", w.tenant, "", "")
	engineering := w.group("engineering", w.tenant, everyone, "")
	backend := w.group("backend", w.tenant, engineering, "")
	financeTeam := w.group("finance team", w.tenant, everyone, finance)
	executives := w.group("executives", w.tenant, "", organization) // the organization is no department
	foreign := w.group("foreign", other, everyone, "")              // another tenant's, under this one's
	w.group("empty", w.tenant, "", "")

	w.person("ada", false, RoleEditor, "", engineering)
	w.person("ben", false, RoleViewer, "", backend)
	w.person("olivia", false, RoleEditor, finance)
	w.person("pat", false, RoleEditor, payroll, engineering)
	w.person("sam", false, RoleEditor, sales)
	w.person("noah", false, RoleEditor, organization)
	w.person("gone", false, "", "", backend)            // a row and no membership
	w.person("odd", false, "not-a-role", finance)       // a membership that admits nothing
	w.person("root", true, "", "", backend)             // a superadmin needs none
	w.person("guest", false, RoleEditor, "", foreign)   // in the other tenant's group only
	w.person("chief", false, RoleOwner, "", executives) // a member, not a placement

	for _, tc := range []struct {
		group model.ID
		name  string
		want  []string
	}{
		{backend, "backend", []string{"ben", "root"}},
		{engineering, "engineering", []string{"ada", "ben", "pat", "root"}},
		{financeTeam, "finance team", []string{"olivia", "pat"}},
		{everyone, "everyone", []string{"ada", "ben", "olivia", "pat", "root"}},
		{executives, "executives", []string{"chief"}},
		{w.groups["empty"], "empty", nil},
	} {
		var want []model.ID
		for _, name := range tc.want {
			want = append(want, w.people[name])
		}
		slices.Sort(want)
		if got := w.peopleOf(tc.group); !slices.Equal(got, want) {
			t.Errorf("people of %s = %v, want %v (%v)", tc.name, got, want, tc.want)
		}
	}
	w.agree()

	// A cycle the store was left with ends on both sides, with everyone in it counted.
	w.auth(func(as store.AuthScope) error {
		g, err := as.Groups().Get(context.Background(), everyone)
		if err != nil {
			return err
		}
		g.ParentGroupID = backend
		_, err = as.Groups().Update(context.Background(), g)
		return err
	})
	if got := w.peopleOf(backend); len(got) != 5 {
		t.Errorf("people of a group in a cycle = %v, want the five of the cycle", got)
	}
	w.agree()

	for _, group := range []model.ID{foreign, model.NewID()} {
		err := w.st.AuthView(context.Background(), func(as store.AuthScope) error {
			_, err := PeopleOfGroup(context.Background(), as, w.tenant, group)
			return err
		})
		if !errors.Is(err, store.ErrNotFound) {
			t.Errorf("people of a group that is not the tenant's: %v, want not found", err)
		}
	}
}

// The same over directories nobody drew by hand: departments and groups nested at random, and
// people with any mix of role, place and groups.
func TestAGroupsPeopleAreThoseWhoHoldItInAnyDirectory(t *testing.T) {
	for seed := int64(1); seed <= 6; seed++ {
		t.Run(fmt.Sprintf("seed %d", seed), func(t *testing.T) {
			w := newGroupWorld(t)
			r := rand.New(rand.NewSource(seed)) //nolint:gosec // a fixed seed makes the directory the same on every run
			pick := func(ids []model.ID, never int) model.ID {
				if len(ids) == 0 || r.Intn(10) < never {
					return ""
				}
				return ids[r.Intn(len(ids))]
			}
			organization := w.organization()
			places := []model.ID{organization}
			for i := range 8 {
				places = append(places, w.department(fmt.Sprintf("d%d", i), places[r.Intn(len(places))]))
			}
			var groups []model.ID
			for i := range 14 {
				groups = append(groups, w.group(fmt.Sprintf("g%d", i), w.tenant, pick(groups, 3), pick(places, 6)))
			}
			for i := range 25 {
				in := map[model.ID]bool{}
				for range r.Intn(4) {
					in[groups[r.Intn(len(groups))]] = true
				}
				var rows []model.ID
				for g := range in {
					rows = append(rows, g)
				}
				role := []string{RoleViewer, RoleEditor, RoleAdmin, "not-a-role", ""}[r.Intn(5)]
				w.person(fmt.Sprintf("p%d", i), r.Intn(8) == 0, role, pick(places, 4), rows...)
			}
			if pairs := w.agree(); pairs == 0 {
				t.Fatal("nobody holds a group: the directory proves nothing")
			}
		})
	}
}

// Everyone counts, however many they are: the reads go in chunks, and none is dropped.
func TestAGroupsPeopleAreNotBounded(t *testing.T) {
	w := newGroupWorld(t)
	place := w.department("large", w.organization())
	parent := w.group("parent", w.tenant, "", place)
	child := w.group("child", w.tenant, parent, "")
	ctx := context.Background()
	const members, placed = 1100, 30
	var want []model.ID
	w.auth(func(as store.AuthScope) error {
		var people []model.ID // the accounts first: the store takes them before a tenant's rows
		for i := range members + placed + 1 {
			u, err := as.Users().Create(ctx, model.User{Email: fmt.Sprintf("n%d@example.test", i), Status: model.StatusActive})
			if err != nil {
				return err
			}
			people = append(people, u.ID)
		}
		var others []model.ID // a member with no role in the tenant, a superadmin who is a member and one who is not
		for _, u := range []model.User{{Email: "norole@example.test"}, {Email: "root@example.test", IsSuperadmin: true}, {Email: "outside@example.test", IsSuperadmin: true}} {
			u.Status = model.StatusActive
			u, err := as.Users().Create(ctx, u)
			if err != nil {
				return err
			}
			others = append(others, u.ID)
		}
		want = append(slices.Clone(people[:members+placed]), others[1])
		for i, id := range people { // the last one is in the tenant and not in the group
			m := model.Membership{UserID: id, TargetTenantID: w.tenant, Role: RoleViewer}
			if i >= members && i < members+placed {
				m.WorkspaceID = place
			}
			if _, err := as.Memberships().Create(ctx, m); err != nil {
				return err
			}
		}
		for _, id := range append(slices.Clone(people[:members]), others[:2]...) {
			if _, err := as.GroupMembers().Create(ctx, model.UserGroupMember{GroupID: child, UserID: id}); err != nil {
				return err
			}
		}
		return nil
	})
	slices.Sort(want)
	if got := w.peopleOf(parent); !slices.Equal(got, want) {
		t.Errorf("people = %d, want the %d who hold the group", len(got), len(want))
	}
}
