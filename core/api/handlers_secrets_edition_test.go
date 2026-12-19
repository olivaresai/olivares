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
	"github.com/olivaresai/olivares/core/license"
)

func TestPutSecretEditions(t *testing.T) {
	assertEditionRefusal := func(t *testing.T, label string, r resp, wantEdition, wantCapability string) {
		t.Helper()
		if r.code != http.StatusForbidden {
			t.Fatalf("%s: status = %d %s, want 403", label, r.code, r.raw)
		}
		errObj, _ := r.body["error"].(map[string]any)
		if errObj["code"] != "edition_required" || errObj["edition"] != wantEdition || errObj["capability"] != wantCapability {
			t.Fatalf("%s: error = %v, want edition_required (%s, %s)", label, errObj, wantEdition, wantCapability)
		}
	}

	for _, edition := range []string{license.EditionCommunity, license.EditionEngineer, license.EditionBusiness} {
		t.Run(edition, func(t *testing.T) {
			var secretSvc *auth.SecretStore
			h := newHarnessOpts(t, func(o *api.Options) {
				secretSvc = auth.NewSecretStore(o.Store, fakeSealer{})
				o.SecretStore = secretSvc
				o.EditionRouteGate = func(method, pattern string) error {
					return api.EditionRouteRefusal(edition, method, pattern)
				}
				o.GrantEdition = func() string { return edition }
			})
			admin := h.adminLogin()
			h.elevate(admin)
			tenant := h.createOrg(admin, "acme")
			p, err := h.authr.Authenticate(context.Background(), admin)
			if err != nil {
				t.Fatal(err)
			}

			// Global provider secret (X2) and personal vault item (X3) stay Community.
			if r := h.do("PUT", "/v1/console/secrets", admin, map[string]any{
				"name": "provider/test", "value": "fixture-provider-key",
			}, nil); r.code != http.StatusOK {
				t.Fatalf("global PUT at %s = %d %s, want 200", edition, r.code, r.raw)
			}
			ownVault := "vault/" + p.UserID.String() + "/note"
			if r := h.do("PUT", "/v1/console/secrets?scope=tenant", admin, map[string]any{
				"name": ownVault, "value": `{"type":"note","note":"personal"}`,
			}, tenantHdr(tenant)); r.code != http.StatusOK {
				t.Fatalf("personal vault PUT at %s = %d %s, want 200", edition, r.code, r.raw)
			}

			// Tenant-scoped paid namespaces: env/ (X4 Engineer), mcp/ (R14 Engineer), credential/ (X9 Business).
			for _, tc := range []struct {
				name, secretName, minEdition, capability string
			}{
				{"tenant env/", "env/API_KEY", license.EditionEngineer, "session-secrets"},
				{"tenant mcp/", "mcp/srv-token", license.EditionEngineer, "mcp-gateway"},
				{"tenant credential/", "credential/ssh-prod", license.EditionBusiness, "ent:session-credentials"},
			} {
				r := h.do("PUT", "/v1/console/secrets?scope=tenant", admin, map[string]any{
					"name": tc.secretName, "value": "fixture-secret-value-0123",
				}, tenantHdr(tenant))
				if license.EditionCovers(edition, tc.minEdition) {
					if r.code != http.StatusOK {
						t.Fatalf("%s at %s = %d %s, want 200", tc.name, edition, r.code, r.raw)
					}
				} else {
					assertEditionRefusal(t, tc.name, r, tc.minEdition, tc.capability)
					if _, found, err := secretSvc.Get(context.Background(), tenant, tc.secretName); err != nil || found {
						t.Fatalf("%s at %s persisted secret despite refusal (found=%v, err=%v)", tc.name, edition, found, err)
					}
				}
			}

			// Leading whitespace on PersonalVaultPrefix must never bypass tenant scope or edition checks.
			paddedVault := " " + auth.PersonalVaultPrefix + "shared-folder/item"
			if r := h.do("PUT", "/v1/console/secrets?scope=tenant", admin, map[string]any{
				"name": paddedVault, "value": `{"type":"note","note":"sneaky"}`,
			}, tenantHdr(tenant)); r.code != http.StatusBadRequest && r.code != http.StatusForbidden {
				t.Fatalf("padded vault PUT at %s = %d %s, want 400 or 403", edition, r.code, r.raw)
			}
			if _, found, err := secretSvc.Get(context.Background(), tenant, auth.PersonalVaultPrefix+"shared-folder/item"); err != nil || found {
				t.Fatalf("padded vault PUT at %s persisted secret (found=%v, err=%v)", edition, found, err)
			}

			// Rule 2.5: deleting a pre-existing stored paid secret stays open in every edition.
			for _, stored := range []string{"env/STORED_KEY", "mcp/stored-srv", "credential/stored-ssh"} {
				if _, err := secretSvc.Put(context.Background(), p, tenant, stored, "stored-val-0123", "seeded"); err != nil {
					t.Fatal(err)
				}
				if r := h.do("DELETE", "/v1/console/secrets?scope=tenant", admin, map[string]any{"name": stored}, tenantHdr(tenant)); r.code != http.StatusNoContent {
					t.Fatalf("DELETE stored %s at %s = %d %s, want 204", stored, edition, r.code, r.raw)
				}
			}
		})
	}
}
