// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/auth/authtest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// groupPeople is an organization with an owner, an administrator, and a viewer whose groups
// give them more.
type groupPeople struct {
	h            *harness
	tenant       model.TenantID
	owner, admin string // their sessions
	person       model.ID
	personAt     string // their session
}

func newGroupPeople(h *harness, slug string) groupPeople {
	root := h.elevatedAdmin()
	p := groupPeople{h: h, tenant: h.createOrg(root, slug)}
	_, p.owner = h.guardMember(root, p.tenant, "owner@"+slug+".test", auth.RoleOwner)
	_, p.admin = h.guardMember(root, p.tenant, "admin@"+slug+".test", auth.RoleAdmin)
	p.person, p.personAt = h.guardMember(root, p.tenant, "person@"+slug+".test", auth.RoleViewer)
	h.requireStepUp(auth.StepUpNone)
	return p
}

// group stores a group of origin that holds the person alone and gives role.
func (p groupPeople) group(origin, role string) model.UserGroup {
	p.h.t.Helper()
	g := authtest.Group(p.h.t, p.h.st, p.tenant, "Directors", "ext-directors", p.person).Group
	return authtest.Edit(p.h.t, p.h.st, g.ID, func(g *model.UserGroup) { g.ProvisionedBy, g.MappedRole = origin, role })
}

// empty removes the groups a request left.
func (p groupPeople) empty() {
	p.h.t.Helper()
	groups, err := p.h.authr.SCIMListGroups(context.Background(), p.tenant)
	if err != nil {
		p.h.t.Fatal(err)
	}
	for _, g := range groups {
		authtest.Delete(p.h.t, p.h.st, g.Group.ID)
	}
}

// role is what the person may do now.
func (p groupPeople) role() string {
	p.h.t.Helper()
	role, _ := p.h.principalOf(p.personAt).RoleIn(p.tenant)
	return role
}

// events are the ledger's, of the group id.
func (p groupPeople) events(id model.ID) []string {
	p.h.t.Helper()
	var out []string
	if err := p.h.st.AuthView(context.Background(), func(as store.AuthScope) error {
		return as.Audit().(store.CanonicalWalker).WalkCanonical(context.Background(), 1, func(e model.AuditEvent, _ string, _ []byte) error {
			if e.TargetID == id {
				out = append(out, e.Action)
			}
			return nil
		})
	}); err != nil {
		p.h.t.Fatal(err)
	}
	return out
}

// groupTaking is a request that takes from a group's people the role it gives them.
type groupTaking struct {
	name, method, path string // path is under the group's own
	body               any
	done               int
	event, refused     string
	origins            []string // whose groups the console does it to
}

func (g groupTaking) ask(p groupPeople, credential string, group model.ID) resp {
	p.h.t.Helper()
	return p.h.do(g.method, "/v1/groups/"+group.String()+g.path, credential, g.body, tenantHdr(p.tenant))
}

func (p groupPeople) takings() []groupTaking {
	const operator, signIn, directory = auth.GroupProvisionerOperator, auth.GroupProvisionerSignIn, ""
	return []groupTaking{
		{"take the person out", http.MethodDelete, "/members/" + p.person.String(), nil, http.StatusNoContent, "group.member.remove",
			"auth: cannot take a person out of a group that gives a role above your own", []string{operator}},
		{"remove the group", http.MethodDelete, "", nil, http.StatusNoContent, "group.delete",
			"auth: cannot remove a group that gives a role above your own", []string{operator, signIn}},
		{"clear its role", http.MethodPut, "/role", map[string]any{"role": ""}, http.StatusOK, "scim.group.role.map",
			"auth: cannot change the role of a group that gives a role above your own", []string{operator, signIn, directory}},
	}
}

func localGroupDepartments(o *api.Options) {
	o.Departments = engineLocalGroups{storeDepartments{o.Store}, o.Authenticator}
}

// The role a group gives a person is theirs as one given to them directly is, so an
// administrator takes away through the group only what they could take from the person: a role
// up to their own. The owner role a group gives stays with its people whichever way an
// administrator or their API token asks, whoever fills the group, and the refusal says what
// it refused. An owner does each, and the person is back to their own role.
func TestAnAdministratorDoesNotTakeAwayTheOwnerRoleAGroupGives(t *testing.T) {
	onEachEngine(t, localGroupDepartments, func(t *testing.T, h *harness) {
		p := newGroupPeople(h, "group-ceiling")
		issued := h.do(http.MethodPost, "/v1/tokens", p.owner, map[string]any{"name": "ci", "tenant": p.tenant.String(), "role": auth.RoleAdmin}, nil)
		if issued.code != http.StatusCreated {
			t.Fatalf("issue an API token = %d %s, want 201", issued.code, issued.raw)
		}
		apiToken, _ := issued.body["token"].(string)

		for _, taking := range p.takings() {
			for _, origin := range taking.origins {
				for _, who := range []struct{ name, credential string }{{"an administrator", p.admin}, {"an administrator's API token", apiToken}} {
					g := p.group(origin, auth.RoleOwner)
					if role := p.role(); role != auth.RoleOwner {
						t.Fatalf("the person's role in the group = %q, want owner", role)
					}
					act := who.name + " asks to " + taking.name + ", a group of origin \"" + origin + "\""

					r := taking.ask(p, who.credential, g.ID)
					code, message, remedy, key := refusalOf(r)
					if r.code != http.StatusForbidden || code != "role_ceiling" {
						t.Errorf("%s = %d %s, want 403 role_ceiling", act, r.code, r.raw)
					} else if message != taking.refused || key != "role_ceiling_group_above" ||
						remedy != "Ask someone whose role is at least the one this group gives to make this change." {
						t.Errorf("%s: message %q, remedy %q, key %q", act, message, remedy, key)
					}
					if role := p.role(); role != auth.RoleOwner {
						t.Errorf("%s: the person's role is now %q, want owner still", act, role)
					}
					if events := p.events(g.ID); len(events) != 0 {
						t.Errorf("%s: the ledger holds %v, want nothing", act, events)
					}
					if r.code != http.StatusForbidden {
						p.empty()
						continue
					}

					if r := taking.ask(p, p.owner, g.ID); r.code != taking.done {
						t.Fatalf("an owner asks to %s = %d %s, want %d", taking.name, r.code, r.raw, taking.done)
					}
					if role := p.role(); role != auth.RoleViewer {
						t.Errorf("after an owner asked to %s the person's role = %q, want their own, viewer", taking.name, role)
					}
					if events := p.events(g.ID); len(events) != 1 || events[0] != taking.event {
						t.Errorf("after an owner asked to %s the ledger holds %v, want one %s", taking.name, events, taking.event)
					}
					p.empty()
				}
			}
		}
	})
}

// Up to their own role an administrator does each as before, and a request that takes a role
// from nobody is not refused: a group that gives none, a person who is not in the group.
func TestAnAdministratorTakesAwayARoleUpToTheirOwnThroughAGroup(t *testing.T) {
	onEachEngine(t, localGroupDepartments, func(t *testing.T, h *harness) {
		p := newGroupPeople(h, "group-below-ceiling")
		for _, taking := range p.takings() {
			for _, role := range []string{auth.RoleAdmin, auth.RoleEditor, ""} {
				g := p.group(auth.GroupProvisionerOperator, role)
				if r := taking.ask(p, p.admin, g.ID); r.code != taking.done {
					t.Errorf("%s that gives %q = %d %s, want %d", taking.name, role, r.code, r.raw, taking.done)
				}
				if got := p.role(); got != auth.RoleViewer {
					t.Errorf("%s that gives %q left the person %q, want viewer", taking.name, role, got)
				}
				p.empty()
			}
		}

		directors := p.group(auth.GroupProvisionerOperator, auth.RoleOwner)
		authtest.SetMembers(t, h.st, directors.ID)
		if r := p.takings()[0].ask(p, p.admin, directors.ID); r.code != http.StatusNoContent {
			t.Errorf("take out a person who is not in the group = %d %s, want 204 as before", r.code, r.raw)
		}
	})
}
