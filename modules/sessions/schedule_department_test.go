// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A person placed in a department makes, changes, runs, pauses, resumes and deletes schedules of
// their own, also one linked to a template of the organization, and reads what each start did.
// The schedules are theirs alone: a colleague of the department, the department's administrator
// and a person of another department find none of them. A schedule they made before they were
// placed is still theirs.
func TestAPersonOfADepartmentKeepsTheirOwnSchedules(t *testing.T) {
	for _, be := range acctConfinedBackends(t) {
		t.Run(be.name, func(t *testing.T) {
			auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
			f := newStreamConfinementFixture(t, be.config(t))
			ctrl := newFakeScheduleRunController()
			f.m.ScheduleRunController = ctrl
			f.m.ScheduleOwnerResolver = func(_ context.Context, _ model.TenantID, uid model.ID) (auth.Principal, bool, error) {
				return auth.Principal{Kind: auth.KindUser, UserID: uid}, true, nil
			}
			ctx := t.Context()
			admin := f.adminLogin()
			tenant := f.createOrg(admin, "own-schedules")
			hdr := tenantHdr(tenant)
			departments := map[string]model.ID{}
			if err := f.st.Mutate(ctx, tenant, func(sc store.Scope) error {
				for _, slug := range []string{"finance", "legal"} {
					ws, err := sc.Workspaces().Create(ctx, model.Workspace{Name: slug, Slug: slug, Status: model.StatusActive})
					if err != nil {
						return err
					}
					departments[slug] = ws.ID
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			owen := f.memberAs(t, admin, tenant, "owen@schedules.test", departments["finance"], auth.RoleEditor)
			others := map[string]string{
				"a colleague of the department":      f.memberAs(t, admin, tenant, "nora@schedules.test", departments["finance"], auth.RoleEditor),
				"the department's administrator":     f.memberAs(t, admin, tenant, "priya@schedules.test", departments["finance"], auth.RoleAdmin),
				"a person of another department":     f.memberAs(t, admin, tenant, "leo@schedules.test", departments["legal"], auth.RoleEditor),
				"another department's administrator": f.memberAs(t, admin, tenant, "lara@schedules.test", departments["legal"], auth.RoleAdmin),
			}
			template := seedMissionTemplateForTest(t, f.st, tenant, "Nightly audit", "", tplBody{
				Mission: &tplMission{DefaultPrompt: "Audit the folder.", SuggestedCron: "0 2 * * *", MaxFiresPerDay: 5},
			})

			const base = "/v1/m/sessions/schedules"
			body := func(name string) map[string]any {
				return map[string]any{
					"name": name, "workspace_ref": "ws-1", "driver": "claude", "prompt": "Summarize the day.",
					"schedule_kind": "interval", "interval_seconds": 600,
				}
			}
			made := f.doJSON("POST", base, owen, body("daily"), hdr)
			id, _ := made.body["id"].(string)
			if made.code != http.StatusCreated || id == "" {
				t.Fatalf("a person of a department makes a schedule = %d %s, want 201", made.code, made.raw)
			}
			linked := body("audit")
			linked["template_ref"], linked["max_fires_per_day"] = template.ID, 2
			ofTemplate := f.doJSON("POST", base, owen, linked, hdr)
			linkedID, _ := ofTemplate.body["id"].(string)
			if ofTemplate.code != http.StatusCreated {
				t.Fatalf("they make one linked to the organization's template = %d %s, want 201", ofTemplate.code, ofTemplate.raw)
			}
			linked["name"], linked["max_fires_per_day"] = "audit-more", 6
			if over := f.doJSON("POST", base, owen, linked, hdr); over.code != http.StatusUnprocessableEntity {
				t.Errorf("one above the template's limit = %d %s, want 422", over.code, over.raw)
			}

			for who, tok := range others {
				if list := f.do("GET", base, tok, hdr); list.code != http.StatusOK || strings.Contains(list.raw, id) {
					t.Errorf("%s lists schedules = %d %s, want 200 without Owen's", who, list.code, list.raw)
				}
				// An administrator of a department may ask for everyone's and still finds none of Owen's.
				if all := f.do("GET", base+"?owner=all", tok, hdr); all.code != http.StatusForbidden && all.code != http.StatusOK || strings.Contains(all.raw, id) {
					t.Errorf("%s lists every schedule = %d %s, want none of Owen's", who, all.code, all.raw)
				}
				for _, req := range [][2]string{
					{"GET", ""}, {"GET", "/runs"}, {"PATCH", ""}, {"POST", "/pause"}, {"POST", "/resume"}, {"POST", "/run-now"}, {"DELETE", ""},
				} {
					if r := f.doJSON(req[0], base+"/"+id+req[1], tok, map[string]any{"prompt": "Something else."}, hdr); r.code != http.StatusNotFound {
						t.Errorf("%s: %s %s of Owen's schedule = %d %s, want 404", who, req[0], req[1], r.code, r.raw)
					}
				}
			}

			for _, target := range []string{id, linkedID} {
				step := func(method, path string, in map[string]any, field, want string) {
					t.Helper()
					r := f.doJSON(method, base+"/"+target+path, owen, in, hdr)
					if r.code != http.StatusOK || field != "" && r.body[field] != want {
						t.Fatalf("their own schedule: %s %s = %d %s, want 200 with %s %q", method, path, r.code, r.raw, field, want)
					}
				}
				step("PATCH", "", map[string]any{"prompt": "Summarize the week."}, "prompt", "Summarize the week.")
				step("POST", "/run-now", map[string]any{}, "outcome", ScheduleOutcomeLaunched)
				step("POST", "/pause", map[string]any{}, "state", ScheduleStatePaused)
				step("POST", "/resume", map[string]any{}, "state", ScheduleStateActive)
				step("GET", "", nil, "last_outcome", ScheduleOutcomeLaunched)
				for _, path := range []string{"", "/runs"} {
					r := f.do("GET", base+"/"+target+path, owen, hdr)
					if key := map[string]string{"": "runs", "/runs": "items"}[path]; len(asList(r.body[key])) != 1 {
						t.Errorf("GET %s says %s, want the one start of the schedule", path, r.raw)
					}
				}
				step("DELETE", "", nil, "", "")
			}

			// Made tenant-wide, then placed in a department: the schedule goes with its owner.
			mia := f.memberAs(t, admin, tenant, "mia@schedules.test", "", auth.RoleEditor)
			before := f.doJSON("POST", base, mia, body("from before"), hdr)
			beforeID, _ := before.body["id"].(string)
			if before.code != http.StatusCreated {
				t.Fatalf("a person of no department makes a schedule = %d %s", before.code, before.raw)
			}
			placeInDepartment(t, f, mia, tenant, departments["finance"])
			if list := f.do("GET", base, mia, hdr); list.code != http.StatusOK || !strings.Contains(list.raw, beforeID) {
				t.Errorf("after they are placed, their list = %d %s, want their schedule", list.code, list.raw)
			}
			if pause := f.doJSON("POST", base+"/"+beforeID+"/pause", mia, map[string]any{}, hdr); pause.code != http.StatusOK {
				t.Errorf("after they are placed, they pause it = %d %s, want 200", pause.code, pause.raw)
			}
			// The organization's administrator still stops anybody's.
			if del := f.do("DELETE", base+"/"+beforeID, admin, hdr); del.code != http.StatusOK {
				t.Errorf("the organization's administrator deletes it = %d %s, want 200", del.code, del.raw)
			}
		})
	}
}

func asList(v any) []any { l, _ := v.([]any); return l }

// placeInDepartment puts the person of token in the department, as a directory sync does.
func placeInDepartment(t *testing.T, f *streamConfinementFixture, token string, tenant model.TenantID, department model.ID) {
	t.Helper()
	ctx := t.Context()
	p, err := f.authr.Authenticate(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.st.AuthMutate(ctx, func(as store.AuthScope) error {
		ms, _, err := as.Memberships().List(ctx, model.Query{Filters: []model.Filter{
			{Column: "user_id", Op: model.OpEq, Value: p.UserID.String()},
			{Column: "target_tenant_id", Op: model.OpEq, Value: tenant.String()},
		}, Limit: 1})
		if err != nil {
			return err
		}
		if len(ms) != 1 {
			return store.ErrNotFound
		}
		ms[0].WorkspaceID = department
		_, err = as.Memberships().Update(ctx, ms[0])
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
