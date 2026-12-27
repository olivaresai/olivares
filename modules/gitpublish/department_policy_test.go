// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"context"
	"net/http"
	"testing"
	"time"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/auth/authtest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
	"github.com/olivaresai/olivares/modules/governance/testsupport"
)

// A department that may not publish publishes nothing: no push, no pull request and no merge
// by somebody in it, whether they sign in or use an API token of theirs. A colleague outside
// the department publishes as before.
func TestADepartmentForbiddenToPublishPublishesNothing(t *testing.T) {
	policies := governance.New()
	s := newServerUnder(t, policies)
	if code, _, raw := s.do("POST", "/v1/setup", "", map[string]any{"token": s.setup, "email": "root@x.io", "password": "supersecret1"}, ""); code != http.StatusCreated {
		t.Fatalf("setup = %d %s", code, raw)
	}
	root := s.login("root@x.io", "supersecret1")
	s.tenant = s.seedOrg("acme")
	ctx := context.Background()
	var department, target model.ID
	if err := s.st.Mutate(ctx, s.tenant, func(sc store.Scope) error {
		ws, err := sc.Workspaces().Create(ctx, model.Workspace{Name: "Field", Slug: "field", Status: model.StatusActive})
		if err != nil {
			return err
		}
		department = ws.ID
		repo, err := sc.Ext(kindTarget)
		if err != nil {
			return err
		}
		rec, err := repo.Create(ctx, model.Record{"workspace_id": model.NewID().String(), "credential_binding": "cb1", "repository_binding": "rb1", "push_prefix": "olivares/", "merge_bases": "main", "created_by": "user:seed"})
		target = model.ID(rec.String(model.ColID))
		return err
	}); err != nil {
		t.Fatal(err)
	}

	// Two administrators, each with their session, stepped up as a merge asks, and an API
	// token. Mia is in the department: her group is filed in it.
	administrator := func(name string) (id model.ID, session, token string) {
		t.Helper()
		code, out, raw := s.do("POST", "/v1/users", root, map[string]any{"email": name + "@acme.io", "password": "memberpass1", "tenant": s.tenant.String(), "role": auth.RoleAdmin}, "")
		if code != http.StatusCreated {
			t.Fatalf("create %s = %d %s", name, code, raw)
		}
		id = model.ID(out["id"].(string))
		session = s.login(name+"@acme.io", "memberpass1")
		s.stepUp(session)
		code, out, raw = s.do("POST", "/v1/tokens", session, map[string]any{"name": name, "tenant": s.tenant.String(), "role": auth.RoleEditor}, "")
		if code != http.StatusCreated {
			t.Fatalf("a token of %s = %d %s", name, code, raw)
		}
		return id, session, out["token"].(string)
	}
	mia, miaSession, miaToken := administrator("mia")
	_, anaSession, anaToken := administrator("ana")
	crew := authtest.Group(t, s.st, s.tenant, "Field crew", "", mia)
	authtest.Edit(t, s.st, crew.Group.ID, func(g *model.UserGroup) { g.WorkspaceID = department })

	testsupport.SeedCedar(t, s.st, s.tenant, `forbid(principal in Group::"`+department.String()+`", action in [Action::"publication:push", Action::"publication:open_pull_request", Action::"publication:merge"], resource);`, policies)

	for i, c := range []struct {
		who, credential string
		merges          bool // a merge asks for the step-up only a session has
		publishes       bool
	}{
		{"ana", anaSession, true, true},
		{"ana-token", anaToken, false, true},
		{"mia", miaSession, true, false},
		{"mia-token", miaToken, false, false},
	} {
		// What each one publishes is there and ready before they ask.
		number := 40 + i
		s.host.mu.Lock()
		s.host.refs["olivares/"+c.who+"-ready"] = shaCommit
		s.host.changes = append(s.host.changes, gp.Change{Number: number, Open: true, HeadRef: "olivares/" + c.who + "-reviewed", HeadSHA: shaCommit, BaseRef: "main", CreatedAt: time.Now()})
		opened := s.host.mints
		s.host.mu.Unlock()

		effects := map[string]map[string]any{
			"pushes":        {"operation_id": c.who + "-push", "ref": "refs/heads/olivares/" + c.who, "commit": shaCommit, "tree": shaTree},
			"pull-requests": {"operation_id": c.who + "-pr", "head_ref": "olivares/" + c.who + "-ready", "base": "main", "commit": shaCommit, "title": "Ready"},
		}
		if c.merges {
			effects["merges"] = map[string]any{"operation_id": c.who + "-merge", "number": number, "expected_head": shaCommit, "method": "merge"}
		}
		for effect, body := range effects {
			code, out, raw := s.do("POST", "/v1/m/gitpublish/targets/"+target.String()+"/"+effect, c.credential, body, s.tenant)
			switch {
			case c.publishes && (code != http.StatusOK || out["state"] != StateApplied):
				t.Errorf("%s: POST %s = %d %s, want it applied", c.who, effect, code, raw)
			case !c.publishes && code != http.StatusForbidden:
				t.Errorf("%s, in the department: POST %s = %d %s, want 403", c.who, effect, code, raw)
			}
		}
		if !c.publishes && s.host.mints != opened {
			t.Errorf("%s, in the department, reached the Git host %d times, want never", c.who, s.host.mints-opened)
		}
	}
}
