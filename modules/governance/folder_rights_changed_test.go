// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Whoever ends the sessions of a person who lost a folder is told once a grant was revoked or
// reached its end date, and only after the engine answers with the change: asked in that
// call, the person's right is already gone.
func TestALostGrantIsToldOnceTheEngineAnswersWithIt(t *testing.T) {
	for name, lose := range map[string]func(t *testing.T, h *harness, admin string, tenant model.TenantID, grant model.Record){
		"revoked": func(t *testing.T, h *harness, admin string, tenant model.TenantID, grant model.Record) {
			if r := h.do("DELETE", govPath+"/rbac/grants/"+grant.String(model.ColID), admin, nil, tenantHdr(tenant)); r.code != http.StatusNoContent {
				t.Fatalf("revoke = %d %s", r.code, r.raw)
			}
		},
		"expired": func(t *testing.T, h *harness, admin string, tenant model.TenantID, grant model.Record) {
			ctx := t.Context()
			if err := h.st.Mutate(ctx, tenant, func(sc store.Scope) error {
				repo, err := sc.Ext("governance.scoped_grant")
				if err != nil {
					return err
				}
				grant["expires_at"] = baseTime.Add(-time.Minute).Format(time.RFC3339Nano)
				_, err = repo.Update(ctx, grant)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if r := h.do("POST", govPath+"/approvals/sweep", admin, nil, tenantHdr(tenant)); r.code != http.StatusOK {
				t.Fatalf("expiry sweep = %d %s", r.code, r.raw)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			admin := h.adminLogin()
			tenant := h.createOrg(admin, "folder-rights")
			uid, viewer := h.roleUser(admin, tenant, "ana@folder-rights.test", auth.RoleViewer)
			createGrant(t, h, admin, tenant, map[string]any{
				"subject_kind": "user", "subject_ref": uid, "role": auth.RoleEditor, "scope_tree": "tenant",
			})
			agent := func(name string) int {
				return h.do("POST", "/v1/agents", viewer, map[string]any{"name": name, "kind": "claude-code"}, tenantHdr(tenant)).code
			}
			if got := agent("while-granted"); got != http.StatusCreated {
				t.Fatalf("fixture: with the grant = %d, want 201", got)
			}
			var grant model.Record
			if err := h.st.View(t.Context(), tenant, func(sc store.Scope) error {
				repo, err := sc.Ext("governance.scoped_grant")
				if err != nil {
					return err
				}
				rows, _, err := repo.List(t.Context(), model.Query{Limit: 2})
				if err == nil && len(rows) != 1 {
					t.Errorf("fixture: %d stored grants, want one", len(rows))
				}
				if len(rows) > 0 {
					grant = rows[0]
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}

			var told []model.TenantID
			var asked []int
			h.gov.UseFolderRightsChanged(func(_ context.Context, tenant model.TenantID) {
				told = append(told, tenant)
				asked = append(asked, agent("as-told"))
			})
			lose(t, h, admin, tenant, grant)

			if len(told) == 0 {
				t.Fatal("nobody was told that who reaches a folder may have changed")
			}
			for i := range told {
				if told[i] != tenant || asked[i] != http.StatusForbidden {
					t.Errorf("told of %s with the person's act answered %d; want %s and 403", told[i], asked[i], tenant)
				}
			}
		})
	}
}
