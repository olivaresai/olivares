// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
)

// A backup masks out of what it carries of the tools' homes every value the store holds
// (COURSE.md: «No secret that Olivares AI holds appears in plain text in ... a backup»), so it
// opens every one: the whole deployment's and every organization's, a person's own vault item
// included. A backup is one audited act: the openings are not
// recorded one by one, since no value leaves; the backup records itself once with their count,
// which this returns.
func TestABackupOpensEveryStoredValueAndCountsThemWithoutAnEntryEach(t *testing.T) {
	st, s, p := useFixture(t)
	acme := provisionTenant(t, st, "backup-mask-acme")
	beta := provisionTenant(t, st, "backup-mask-beta")
	stored := map[string]bool{useCanary: true}
	for _, put := range []struct {
		scope       string
		name, value string
	}{
		{"acme", "env/deploy", "acme-deploy-value-0123456789"},
		{"acme", auth.PersonalVaultPrefix + p.UserID.String() + "/bank", "acme-person-vault-value-42"},
		{"beta", "mcp/tickets", "beta-mcp-credential-value-77"},
	} {
		scope := acme
		if put.scope == "beta" {
			scope = beta
		}
		if _, err := s.Put(t.Context(), p, scope, put.name, put.value, ""); err != nil {
			t.Fatalf("put %s: %v", put.name, err)
		}
		stored[put.value] = true
	}
	before := len(useEntries(t, st, "secret.use")) + len(tenantUseEntries(t, st, acme, "secret.use")) + len(tenantUseEntries(t, st, beta, "secret.use"))

	var opened []string
	n, err := s.OpenEveryForMasking(t.Context(), func(value []byte) {
		opened = append(opened, string(value))
	})
	if err != nil {
		t.Fatal(err)
	}
	if n != len(stored) {
		t.Fatalf("the openings counted %d values, want the %d the store holds", n, len(stored))
	}
	for value := range stored {
		if !slices.Contains(opened, value) {
			t.Errorf("the backup did not open a stored value (%d bytes)", len(value))
		}
	}
	if len(opened) != len(stored) {
		t.Fatalf("the backup opened %d values, want the %d the store holds", len(opened), len(stored))
	}
	after := len(useEntries(t, st, "secret.use")) + len(tenantUseEntries(t, st, acme, "secret.use")) + len(tenantUseEntries(t, st, beta, "secret.use"))
	if after != before {
		t.Fatalf("the openings wrote %d entries in the record, want none: the backup records itself once", after-before)
	}
}

// A backup the CLI takes reads the store and may run beside a live engine: it opens every
// stored value read-only (OpenEveryStoredValue), the same values, and writes nothing here; its
// one entry is written by the backup itself.
func TestABackupBesideTheEngineOpensEveryStoredValueAndWritesNothing(t *testing.T) {
	st, s, p := useFixture(t)
	acme := provisionTenant(t, st, "backup-read-acme")
	if _, err := s.Put(t.Context(), p, acme, "env/deploy", "acme-deploy-value-0123456789", ""); err != nil {
		t.Fatal(err)
	}
	before := len(useEntries(t, st, "secret.use")) + len(tenantUseEntries(t, st, acme, "secret.use"))
	var opened []string
	n, err := auth.OpenEveryStoredValue(t.Context(), st, secretTestSealer{}, func(value []byte) {
		opened = append(opened, string(value))
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(opened, useCanary) || !slices.Contains(opened, "acme-deploy-value-0123456789") || len(opened) != 2 || n != 2 {
		t.Fatalf("the read-only opening gave %d values, want the 2 the store holds", len(opened))
	}
	if after := len(useEntries(t, st, "secret.use")) + len(tenantUseEntries(t, st, acme, "secret.use")); after != before {
		t.Fatalf("the read-only opening wrote %d entries", after-before)
	}
}
