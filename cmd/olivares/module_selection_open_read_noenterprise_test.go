// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"net/http"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// Turning a module back on must preserve the reads that every edition serves.
func TestCommunityEnablesObservabilityForAttestation(t *testing.T) {
	saved := thisEdition.routeGate
	thisEdition.routeGate = editionPortsForBuild().routeGate
	t.Cleanup(func() { thisEdition.routeGate = saved })
	dir := t.TempDir()
	selected := slices.DeleteFunc(standardModuleSelection(), func(name string) bool { return name == "observability" })
	if err := saveNodeModuleSelection(dir, selected, time.Now()); err != nil {
		t.Fatal(err)
	}
	eng, err := boot(t.Context(), bootConfig{
		Engine: "sqlite", DSN: filepath.Join(dir, "edition.db"), DataDir: dir,
		Version: "edition-test", Logger: discardLog(), ServeMode: true,
		ApplyModuleProfile: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	if _, err := eng.authr.BootstrapSuperadmin(t.Context(), "edition@example.invalid", "edition-fixture-1234"); err != nil {
		t.Fatal(err)
	}
	token, _, err := eng.authr.Login(t.Context(), "edition@example.invalid", "edition-fixture-1234", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, h: eng.api.Handler(), adminToken: token,
		tenantA: createOrganizationFixture(t, eng.store, "Edition", "edition").TenantID.String()}
	if eng.moduleOn("observability") {
		t.Fatal("premise: observability must start off")
	}
	selected = append(selected, "observability")
	if code, raw := h.req(http.MethodPut, "/v1/console/modules", token, "", map[string]any{"selected": selected}); code != http.StatusOK {
		t.Fatalf("enable observability = %d %s; want 200", code, raw)
	}
	if !eng.moduleOn("observability") {
		t.Fatal("observability must be running after the save")
	}
	recorded, found, err := loadNodeModuleSelection(dir)
	if err != nil || !found || !slices.Contains(recorded, "observability") {
		t.Fatalf("selection not saved: %v, found %v, err %v", recorded, found, err)
	}
	if code, raw := h.req(http.MethodGet, "/v1/m/observability/attestation", token, h.tenantA, nil); code != http.StatusOK {
		t.Fatalf("attestation after enable = %d %s; want 200", code, raw)
	}
	if code, raw := h.req(http.MethodGet, "/v1/m/observability/traces", token, h.tenantA, nil); code != http.StatusForbidden {
		t.Fatalf("traces after enable = %d %s; want edition refusal", code, raw)
	}
}
