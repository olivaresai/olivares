// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/auth/authtest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// placedPerson is an organization with an owner, an administrator, and a person who is a viewer
// of their own and whatever else a test makes them.
type placedPerson struct {
	h                      *harness
	tenant                 model.TenantID
	owner, admin, apiToken string // an owner's session, an administrator's, and their API token
	person                 model.ID
	email                  string
	workspace              model.ID
}

func newPlacedPerson(h *harness, slug string) placedPerson {
	h.t.Helper()
	root := h.elevatedAdmin()
	p := placedPerson{h: h, tenant: h.createOrg(root, slug), email: "person@" + slug + ".test"}
	_, p.owner = h.guardMember(root, p.tenant, "owner@"+slug+".test", auth.RoleOwner)
	_, p.admin = h.guardMember(root, p.tenant, "admin@"+slug+".test", auth.RoleAdmin)
	p.person, _ = h.guardMember(root, p.tenant, p.email, auth.RoleViewer)
	h.requireStepUp(auth.StepUpNone)
	issued := h.do(http.MethodPost, "/v1/tokens", p.admin, map[string]any{"name": "ci", "tenant": p.tenant.String(), "role": auth.RoleAdmin}, nil)
	if issued.code != http.StatusCreated {
		h.t.Fatalf("issue an API token = %d %s, want 201", issued.code, issued.raw)
	}
	p.apiToken, _ = issued.body["token"].(string)
	for _, it := range h.do(http.MethodGet, "/v1/workspaces", p.owner, nil, tenantHdr(p.tenant)).body["items"].([]any) {
		if ws := it.(map[string]any); ws["slug"] == model.DefaultWorkspaceSlug {
			p.workspace = model.ID(ws["id"].(string))
		}
	}
	if p.workspace.IsZero() {
		h.t.Fatal("the organization has no default workspace")
	}
	return p
}

// group puts the person in a group that gives role.
func (p placedPerson) group(role string) {
	p.h.t.Helper()
	g := authtest.Group(p.h.t, p.h.st, p.tenant, "Directors", "ext-directors", p.person).Group
	authtest.Edit(p.h.t, p.h.st, g.ID, func(g *model.UserGroup) { g.MappedRole = role })
}

// membership is the person's own, as stored, after change when it is not nil.
func (p placedPerson) membership(change func(*model.Membership)) model.Membership {
	p.h.t.Helper()
	ctx := context.Background()
	var out model.Membership
	if err := p.h.st.AuthMutate(ctx, func(as store.AuthScope) error {
		ms, _, err := as.Memberships().List(ctx, model.Query{Filters: []model.Filter{
			{Column: "user_id", Op: model.OpEq, Value: p.person.String()},
			{Column: "target_tenant_id", Op: model.OpEq, Value: p.tenant.String()},
		}, Limit: 1})
		if err != nil {
			return err
		}
		if out = ms[0]; change == nil {
			return nil
		}
		change(&out)
		out, err = as.Memberships().Update(ctx, out)
		return err
	}); err != nil {
		p.h.t.Fatal(err)
	}
	return out
}

// events are the ledger's, of the person's membership.
func (p placedPerson) events() []string {
	p.h.t.Helper()
	id := p.membership(nil).ID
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

// regrant is a request that writes again the membership the person has.
type regrant struct {
	name            string
	confined        bool // the person is confined to the workspace before it
	path            string
	role            string // asked for
	confines        bool   // asks for the workspace too
	refused, action string // what the refusal says it could not change, and the ledger's name for the act
}

func (p placedPerson) regrants() []regrant {
	const grant, onboard = "/v1/memberships", "/v1/onboard"
	const role, workspace = "auth: cannot change the role of a person whose role is above your own", "auth: cannot change the workspace of a person whose role is above your own"
	return []regrant{
		{"confine them to a workspace", false, grant, auth.RoleViewer, true, workspace, "membership.update"},
		{"lift their confinement", true, grant, auth.RoleViewer, false, workspace, "membership.update"},
		{"change their own role", false, grant, auth.RoleEditor, false, role, "membership.role_change"},
		{"invite them again, which lifts their confinement", true, onboard, auth.RoleViewer, false, workspace, "membership.update"},
		{"invite them again with another role", false, onboard, auth.RoleEditor, false, role, "membership.role_change"},
	}
}

// ask sends g with credential, after storing the membership g starts from.
func (p placedPerson) ask(g regrant, credential string) (before model.Membership, r resp) {
	p.h.t.Helper()
	before = p.membership(func(m *model.Membership) {
		if m.Role, m.WorkspaceID = auth.RoleViewer, ""; g.confined {
			m.WorkspaceID = p.workspace
		}
	})
	body := map[string]any{"role": g.role}
	if g.path == "/v1/onboard" {
		body["email"], body["mode"], body["delivery"] = p.email, "invite", "link"
	} else {
		body["user_id"], body["tenant"] = p.person.String(), p.tenant.String()
	}
	if g.confines {
		body["workspace_id"] = p.workspace.String()
	}
	return before, p.h.do(http.MethodPost, g.path, credential, body, tenantHdr(p.tenant))
}

// refused asks for every regrant as an administrator, and their API token where the route takes
// one: each is 403 and names what it could not change, and the membership and the ledger stay.
func (p placedPerson) refused(t *testing.T) {
	t.Helper()
	for _, g := range p.regrants() {
		askers := map[string]string{"an administrator": p.admin}
		if g.path != "/v1/onboard" { // which takes no API token
			askers["an administrator's API token"] = p.apiToken
		}
		for who, credential := range askers {
			recorded := len(p.events())
			before, r := p.ask(g, credential)
			code, message, remedy, key := refusalOf(r)
			if r.code != http.StatusForbidden || code != "role_ceiling" {
				t.Errorf("%s asks to %s = %d %s, want 403 role_ceiling", who, g.name, r.code, r.raw)
			} else if message != g.refused || key != "role_ceiling_person_above" ||
				remedy != "Ask someone whose role is at least that person's to make this change." {
				t.Errorf("%s asks to %s: message %q, remedy %q, key %q", who, g.name, message, remedy, key)
			}
			if after := p.membership(nil); after.Role != before.Role || after.WorkspaceID != before.WorkspaceID {
				t.Errorf("%s asks to %s: the person is now %q in workspace %q, want %q in %q still",
					who, g.name, after.Role, after.WorkspaceID, before.Role, before.WorkspaceID)
			}
			if events := p.events(); len(events) != recorded {
				t.Errorf("%s asks to %s: the ledger adds %v, want nothing", who, g.name, events[recorded:])
			}
		}
	}
}

// done asks for every regrant with credential: each is 201, stored as asked, and in the ledger.
func (p placedPerson) done(t *testing.T, who, credential string) {
	t.Helper()
	for _, g := range p.regrants() {
		recorded := len(p.events())
		_, r := p.ask(g, credential)
		if r.code != http.StatusCreated {
			t.Errorf("%s asks to %s = %d %s, want 201", who, g.name, r.code, r.raw)
			continue
		}
		workspace := model.ID("")
		if g.confines {
			workspace = p.workspace
		}
		if after := p.membership(nil); after.Role != g.role || after.WorkspaceID != workspace {
			t.Errorf("%s asks to %s: the person is now %q in workspace %q, want %q in %q", who, g.name, after.Role, after.WorkspaceID, g.role, workspace)
		}
		if events := p.events()[recorded:]; len(events) != 1 || events[0] != g.action {
			t.Errorf("%s asks to %s: the ledger adds %v, want one %s", who, g.name, events, g.action)
		}
	}
}

// A person whose group makes them an owner is one, so an administrator does not rewrite their
// membership: not the workspace it confines them to, which decides whether they are an owner of
// the whole organization, nor their own role, on either route that writes it. An owner does each.
func TestAnAdministratorDoesNotRegrantAPersonAGroupMakesAnOwner(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		p := newPlacedPerson(h, "regrant-owner")
		p.group(auth.RoleOwner)
		p.refused(t)
		p.done(t, "an owner", p.owner)
	})
}

// A superadmin who is a member counts as an owner of it, whatever their membership says.
func TestAnAdministratorDoesNotRegrantASuperadmin(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		p := newPlacedPerson(h, "regrant-superadmin")
		h.mutateUser(p.person, func(u *model.User) { u.IsSuperadmin = true })
		p.refused(t)
		p.done(t, "an owner", p.owner)
	})
}

// Up to their own role an administrator does each as before, whichever way the person has it.
func TestAnAdministratorRegrantsAPersonUpToTheirOwnRole(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		p := newPlacedPerson(h, "regrant-below")
		p.done(t, "an administrator, of a viewer,", p.admin)
		p.group(auth.RoleAdmin)
		p.done(t, "an administrator, of a person whose group makes them one,", p.admin)
	})
}

// The membership a person already has, sent again, changes nothing about them: a script that
// sends every membership on each run is answered as before, also for a person above it.
func TestTheSameMembershipSentAgainIsNotRefused(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		p := newPlacedPerson(h, "regrant-same")
		p.group(auth.RoleOwner)
		for _, g := range []regrant{
			{name: "a member of the whole organization", path: "/v1/memberships", role: auth.RoleViewer},
			{name: "a member confined to a workspace", confined: true, path: "/v1/memberships", role: auth.RoleViewer, confines: true},
			{name: "a member invited again", path: "/v1/onboard", role: auth.RoleViewer},
		} {
			before, r := p.ask(g, p.admin)
			if r.code != http.StatusCreated {
				t.Errorf("%s = %d %s, want 201", g.name, r.code, r.raw)
			}
			if after := p.membership(nil); after.ID != before.ID || after.Role != before.Role || after.WorkspaceID != before.WorkspaceID {
				t.Errorf("%s: the membership is now %q in workspace %q, want %q in %q still", g.name, after.Role, after.WorkspaceID, before.Role, before.WorkspaceID)
			}
		}
	})
}
