// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"net/http"
	"strings"
	"testing"
)

// CS-08, COURSE.md journey 9: a secret is of one of two kinds, one that people
// read, kept in a vault, and one that their agents use and nobody reads. This pins the
// second: every route that hands a value to a person refuses a secret that agents use, for
// the administrator who entered it and for the platform superadmin too, in the tenant's
// store and in the deployment's, and no answer carries the value.
func TestAgentSecretIsNeverRevealed(t *testing.T) {
	f := newVaultFixture(t)
	const name, value = "env/facturas", "agent-secret-fixture-value-0123456789"
	if got := f.put(f.alice, name, value); got.code != http.StatusOK {
		t.Fatalf("an administrator enters the secret = %d %s", got.code, got.raw)
	} else if strings.Contains(got.raw, value) {
		t.Fatalf("the answer to entering a secret carries its value: %s", got.raw)
	}

	routes := []string{
		"/v1/console/secrets/reveal?scope=tenant",
		"/v1/console/secrets/totp?scope=tenant",
		"/v1/console/secrets/reveal",
		"/v1/console/secrets/totp",
	}
	for who, token := range map[string]string{"the administrator who entered it": f.alice, "another administrator": f.bob, "the superadmin": f.root} {
		for _, route := range routes {
			got := f.h.do("POST", route, token, map[string]any{"name": name}, tenantHdr(f.tenant))
			if got.code != http.StatusForbidden {
				t.Errorf("%s asks %s for a secret that agents use = %d %s, want 403", who, route, got.code, got.raw)
			}
			if strings.Contains(got.raw, value) {
				t.Errorf("%s: the answer of %s carries the value", who, route)
			}
		}
		// The list names it for an administrator and never carries the value.
		list := f.h.do("GET", vaultScopePath, token, nil, tenantHdr(f.tenant))
		if strings.Contains(list.raw, value) {
			t.Errorf("%s: the list carries the value", who)
		}
	}
}
