// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
)

// departments is an organization with two departments and the targets of each, of the
// organization itself, and one id no target has.
type departments struct {
	*server
	root                       string
	a, b                       model.ID
	inA, inB, inOrg, spare, no model.ID
	sessions                   *fakeSessions
	work                       *fakeWork
	n                          int
}

func newDepartments(t *testing.T) *departments {
	t.Helper()
	d := &departments{server: newServerUnder(t, governance.New()), no: model.NewID()}
	requirePasskeyStepUp(t, d.st)
	if code, _, raw := d.do("POST", "/v1/setup", "", map[string]any{"token": d.setup, "email": "root@x.io", "password": "supersecret1"}, ""); code != http.StatusCreated {
		t.Fatalf("setup = %d %s", code, raw)
	}
	d.root = d.login("root@x.io", "supersecret1")
	d.stepUp(d.root)
	d.tenant = d.seedOrg("acme")
	ctx := context.Background()
	if err := d.st.Mutate(ctx, d.tenant, func(sc store.Scope) error {
		for slug, id := range map[string]*model.ID{"field": &d.a, "legal": &d.b} {
			ws, err := sc.Workspaces().Create(ctx, model.Workspace{Name: slug, Slug: slug, Status: model.StatusActive})
			if err != nil {
				return err
			}
			*id = ws.ID
		}
		org, err := sc.DefaultWorkspace(ctx)
		if err != nil {
			return err
		}
		repo, err := sc.Ext(kindTarget)
		if err != nil {
			return err
		}
		for i, target := range []struct {
			id        *model.ID
			workspace model.ID
		}{{&d.inA, d.a}, {&d.spare, d.a}, {&d.inB, d.b}, {&d.inOrg, org.ID}} {
			// One credential and one repository make one target of the organization.
			repository := fmt.Sprintf("rb%d", i+1)
			d.m.opts.Custody.(*fakeCustody).approved[repository] = true
			rec, err := repo.Create(ctx, model.Record{"workspace_id": target.workspace.String(), "credential_binding": "cb1", "repository_binding": repository, "push_prefix": "olivares/", "merge_bases": "main", "created_by": "user:seed"})
			if err != nil {
				return err
			}
			*target.id = model.ID(rec.String(model.ColID))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// One session of department A, whose folder has a change to ship.
	d.sessions = &fakeSessions{workspace: d.a, run: runOne, dir: "/srv/work/run-1"}
	d.work = &fakeWork{head: gp.LocalHead{Branch: "olivares/run-1", Commit: shaSession, Tree: shaTree, Committed: true}}
	d.git.sessionTrees = map[string]string{shaSession: shaTree}
	d.git.changed = []string{"internal/feature.go"}
	d.m.UseSessions(d.sessions)
	d.m.UseSessionWork(d.work)
	return d
}

// person is somebody with role in the whole organization, or placed in a department.
func (d *departments) person(name, role string, department model.ID) string {
	d.t.Helper()
	body := map[string]any{"email": name + "@acme.io", "password": "memberpass1", "tenant": d.tenant.String(), "role": role}
	if !department.IsZero() {
		body["workspace_id"] = department.String()
	}
	if code, _, raw := d.do("POST", "/v1/users", d.root, body, ""); code != http.StatusCreated {
		d.t.Fatalf("create %s = %d %s", name, code, raw)
	}
	return d.login(name+"@acme.io", "memberpass1")
}

// effect asks for one publication from target, everything it needs being ready on the host.
func (d *departments) effect(credential string, target model.ID, effect string) (int, map[string]any, string) {
	d.t.Helper()
	d.n++
	op, branch := fmt.Sprintf("op-%d", d.n), fmt.Sprintf("olivares/b%d", d.n)
	var body map[string]any
	switch effect {
	case "pushes":
		body = map[string]any{"operation_id": op, "ref": "refs/heads/" + branch, "commit": shaCommit, "tree": shaTree}
	case "ships":
		body = map[string]any{"operation_id": op, "session_run": runOne, "message": "Add the feature", "title": "Add the feature", "base": "main"}
	case "pull-requests":
		d.host.mu.Lock()
		d.host.refs[branch] = shaCommit
		d.host.mu.Unlock()
		body = map[string]any{"operation_id": op, "head_ref": branch, "base": "main", "commit": shaCommit, "title": "Ready"}
	case "issue-comments":
		body = map[string]any{"operation_id": op, "number": 17, "state": "completed"}
	case "merges":
		d.host.mu.Lock()
		d.host.changes = append(d.host.changes, gp.Change{Number: 100 + d.n, Open: true, HeadRef: branch, HeadSHA: shaCommit, BaseRef: "main", CreatedAt: time.Now()})
		d.host.mu.Unlock()
		body = map[string]any{"operation_id": op, "number": 100 + d.n, "expected_head": shaCommit, "method": "merge"}
	}
	return d.do("POST", "/v1/m/gitpublish/targets/"+target.String()+"/"+effect, credential, body, d.tenant)
}

// reached is how often anything went past the admission: to the session's folder or the host.
func (d *departments) reached() int {
	d.host.mu.Lock()
	defer d.host.mu.Unlock()
	return d.host.mints + d.work.calls
}

func errorCode(out map[string]any) string {
	e, _ := out["error"].(map[string]any)
	code, _ := e["code"].(string)
	return code
}

// A person placed in a department publishes from the department's own targets: the session's
// work, a push, a pull request and a comment. A target of another department and one of the
// organization answer as one that does not exist, and nothing of the request is carried out.
// Whoever has their role in the whole organization gets the answers they always got.
func TestAPersonPlacedInADepartmentPublishesFromTheDepartmentsTargets(t *testing.T) {
	d := newDepartments(t)
	dev := d.person("dev", auth.RoleEditor, d.a)
	d.sessions.launcher = d.userOf(dev)
	reader := d.person("reader", auth.RoleViewer, d.a)
	ana, eve := d.person("ana", auth.RoleEditor, ""), d.person("eve", auth.RoleViewer, "")

	code, out, raw := d.do("GET", "/v1/m/gitpublish/targets", dev, nil, d.tenant)
	if items, _ := out["items"].([]any); code != http.StatusOK || len(items) != 2 {
		t.Fatalf("the targets of the department = %d %s, want its two", code, raw)
	}
	for _, effect := range []string{"ships", "pushes", "pull-requests", "issue-comments"} {
		t.Run(effect, func(t *testing.T) {
			before := d.reached()
			for name, target := range map[string]model.ID{"another department's": d.inB, "the organization's": d.inOrg, "no": d.no} {
				if code, out, raw := d.effect(dev, target, effect); code != http.StatusNotFound || errorCode(out) != "not_found" {
					t.Errorf("on %s target = %d %s, want 404 not_found", name, code, raw)
				}
			}
			for name, credential := range map[string]string{"a viewer of the department": reader, "a viewer of the organization": eve} {
				for _, target := range []model.ID{d.inA, d.inB, d.no} {
					if code, _, raw := d.effect(credential, target, effect); code != http.StatusForbidden {
						t.Errorf("%s = %d %s, want 403", name, code, raw)
					}
				}
			}
			if got := d.reached(); got != before {
				t.Errorf("refused requests reached the folder or the host %d times", got-before)
			}
			applied := StateApplied
			if effect == "ships" {
				applied = ShipShipped
			}
			if code, out, raw := d.effect(dev, d.inA, effect); code != http.StatusOK || out["state"] != applied {
				t.Errorf("on the department's target = %d %s, want it %s", code, raw, applied)
			}
			if code, _, raw := d.effect(ana, d.no, effect); code != http.StatusNotFound {
				t.Errorf("an editor of the organization on no target = %d %s, want 404", code, raw)
			}
			if effect == "ships" {
				return // the one session is of department A and was started by dev
			}
			for _, target := range []model.ID{d.inA, d.inB, d.inOrg} {
				if code, out, raw := d.effect(ana, target, effect); code != http.StatusOK || out["state"] != StateApplied {
					t.Errorf("an editor of the organization = %d %s, want it applied", code, raw)
				}
			}
		})
	}
}

// An uncertain publication is settled by who may publish it: a person of the department
// reconciles the department's, and another department's does not exist for them.
func TestAPersonPlacedInADepartmentReconcilesTheDepartmentsPublications(t *testing.T) {
	d := newDepartments(t)
	dev, boss := d.person("dev", auth.RoleEditor, d.a), d.person("boss", auth.RoleAdmin, d.a)
	ana := d.person("ana", auth.RoleEditor, "")
	d.git.pushRes = &gp.Result{Class: gp.Ambiguous, Reason: "transport"}
	uncertain := func(target model.ID) string {
		t.Helper()
		code, out, raw := d.effect(ana, target, "pushes")
		if code != http.StatusAccepted || out["state"] != StateUncertain {
			t.Fatalf("an uncertain push = %d %s", code, raw)
		}
		return "/v1/m/gitpublish/intents/" + out["id"].(string)
	}
	inA, inB := uncertain(d.inA), uncertain(d.inB)
	if code, out, raw := d.do("POST", inA+"/reconcile", dev, nil, d.tenant); code != http.StatusAccepted || out["state"] != StateUncertain {
		t.Errorf("reconcile the department's = %d %s, want it still uncertain", code, raw)
	}
	if code, _, raw := d.do("POST", inB+"/reconcile", dev, nil, d.tenant); code != http.StatusNotFound {
		t.Errorf("reconcile another department's = %d %s, want 404", code, raw)
	}
	reason := map[string]any{"reason": "host outage"}
	if code, out, raw := d.do("POST", inA+"/abandon", boss, reason, d.tenant); code != http.StatusForbidden || errorCode(out) != "step_up_required" {
		t.Errorf("abandon without the step-up = %d %s, want 403 step_up_required", code, raw)
	}
	d.stepUp(boss)
	if code, _, raw := d.do("POST", inB+"/abandon", boss, reason, d.tenant); code != http.StatusNotFound {
		t.Errorf("abandon another department's = %d %s, want 404", code, raw)
	}
	if code, _, raw := d.do("POST", inA+"/abandon", dev, reason, d.tenant); code != http.StatusForbidden {
		t.Errorf("an editor abandons = %d %s, want 403", code, raw)
	}
	if code, out, raw := d.do("POST", inA+"/abandon", boss, reason, d.tenant); code != http.StatusOK || out["state"] != StateAbandoned {
		t.Errorf("abandon the department's = %d %s, want it abandoned", code, raw)
	}
}

// What an administrator does with the step-up keeps asking for it, for the department's target
// as for any other; with it, a department's administrator merges into, changes and removes the
// department's targets and no other.
func TestADepartmentsAdministratorKeepsTheStepUp(t *testing.T) {
	d := newDepartments(t)
	boss, chief := d.person("boss", auth.RoleAdmin, d.a), d.person("chief", auth.RoleAdmin, "")
	path := func(target model.ID) string { return "/v1/m/gitpublish/targets/" + target.String() }
	change := map[string]any{"expected_version": 1, "push_prefix": "olivares/", "merge_bases": []string{"main", "next"}}
	each := func(credential string, target model.ID) map[string]string {
		t.Helper()
		got := map[string]string{}
		record := func(what string, code int, out map[string]any) {
			got[what] = fmt.Sprint(code, " ", errorCode(out))
		}
		code, out, _ := d.effect(credential, target, "merges")
		record("merge", code, out)
		code, out, _ = d.do("PUT", path(target), credential, change, d.tenant)
		record("change", code, out)
		code, out, _ = d.do("DELETE", path(target), credential, nil, d.tenant)
		record("remove", code, out)
		return got
	}
	want := func(name string, got map[string]string, merge, change, remove string) {
		t.Helper()
		if got["merge"] != merge || got["change"] != change || got["remove"] != remove {
			t.Errorf("%s: %v, want merge %q, change %q, remove %q", name, got, merge, change, remove)
		}
	}
	const stepUp, absent = "403 step_up_required", "404 not_found"
	for name, target := range map[string]model.ID{"the department's": d.inA, "another department's": d.inB, "no target": d.no} {
		want("without the step-up, "+name, each(boss, target), stepUp, stepUp, stepUp)
		want("an administrator of the organization without the step-up, "+name, each(chief, target), stepUp, stepUp, stepUp)
	}
	d.stepUp(boss)
	d.stepUp(chief)
	for name, target := range map[string]model.ID{"another department's": d.inB, "the organization's": d.inOrg, "no target": d.no} {
		want(name, each(boss, target), absent, absent, absent)
	}
	// A target a publication used is kept, so the removal is asked of one nothing used.
	if code, out, raw := d.effect(boss, d.inA, "merges"); code != http.StatusOK || out["state"] != StateApplied {
		t.Errorf("merge into the department's = %d %s, want it applied", code, raw)
	}
	want("an administrator of the organization, no target", each(chief, d.no), absent, absent, absent)
	if code, _, raw := d.do("PUT", path(d.spare), boss, change, d.tenant); code != http.StatusOK {
		t.Errorf("change the department's = %d %s, want 200", code, raw)
	}
	if code, _, raw := d.do("DELETE", path(d.spare), boss, nil, d.tenant); code != http.StatusNoContent {
		t.Errorf("remove the department's = %d %s, want 204", code, raw)
	}
	if code, _, raw := d.do("GET", path(d.inB), chief, nil, d.tenant); code != http.StatusOK {
		t.Errorf("another department's target afterwards = %d %s, want it unchanged", code, raw)
	}
}

func (s *server) userOf(credential string) model.ID {
	s.t.Helper()
	p, err := s.authr.Authenticate(context.Background(), credential)
	if err != nil {
		s.t.Fatal(err)
	}
	return p.UserID
}
