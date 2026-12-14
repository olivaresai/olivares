// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"log/slog"
	"net/http"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
)

const adoptionPassword = "adoption-fixture-1234"

// adoptionEngine boots the product's engine in serve mode on dataDir, as `olivares serve`
// does, at edition: the superadmin is made on the first boot and signs in on a later one.
// A failing test shows the warnings the engine logged.
func adoptionEngine(t *testing.T, dataDir, edition string, first bool) (h *harness, stop func()) {
	t.Helper()
	warnings := &lockedBuffer{}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("engine warnings at %s:\n%s", edition, warnings.String())
		}
	})
	saved := thisEdition.grantEdition
	thisEdition.grantEdition = func() string { return edition }
	t.Cleanup(func() { thisEdition.grantEdition = saved })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	eng, err := boot(ctx, bootConfig{Engine: "sqlite", DSN: filepath.Join(dataDir, "olivares.db"), DataDir: dataDir,
		Version: "adoption-test", Logger: slog.New(slog.NewTextHandler(warnings, &slog.HandlerOptions{Level: slog.LevelWarn})), ServeMode: true})
	thisEdition.grantEdition = saved
	if err != nil {
		t.Fatalf("boot at %s: %v", edition, err)
	}
	var once sync.Once
	stop = func() { once.Do(func() { _ = eng.Close() }) }
	t.Cleanup(stop)
	if first {
		if _, err := eng.authr.BootstrapSuperadmin(ctx, "adoption@example.invalid", adoptionPassword); err != nil {
			t.Fatal(err)
		}
	}
	token, _, err := eng.authr.Login(ctx, "adoption@example.invalid", adoptionPassword, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	h = &harness{t: t, h: eng.api.Handler(), st: eng.store, authr: eng.authr, adminToken: token}
	h.stepUp(token)
	return h, stop
}

// person makes an account with role in the harness's organization and signs it in.
func (h *harness) person(email, role string) (id, token string) {
	h.t.Helper()
	var made struct {
		ID string `json:"id"`
	}
	if code := h.reqInto("POST", "/v1/users", h.adminToken, "", map[string]any{
		"email": email, "password": adoptionPassword, "tenant": h.tenantA, "role": role,
	}, &made); code != http.StatusCreated || made.ID == "" {
		h.t.Fatalf("make %s = %d", email, code)
	}
	token, _, err := h.authr.Login(context.Background(), email, adoptionPassword, "fixture")
	if err != nil {
		h.t.Fatal(err)
	}
	return made.ID, token
}

// TestAccessAdoptionRunsOnceAtBoot ( step 4): a server that ran Community, where the
// registered folders are shared, starts at Engineer. Before it serves, the first boot
// gives Elena, an editor who reached «contabilidad», a grant to work in it, and from then on
// the folder is reached only through a grant: Nora, an editor made after, does not reach it.
// The next boot adds no row.
func TestAccessAdoptionRunsOnceAtBoot(t *testing.T) {
	dataDir := t.TempDir()
	h, stop := adoptionEngine(t, dataDir, license.EditionCommunity, true)
	h.tenantA = createOrganizationFixture(t, h.st, "Adoption", "adoption").TenantID.String()
	code, folder := h.registerFolder(t.TempDir())
	resource, _ := folder["resource_id"].(string)
	ref, _ := folder["workspace_ref"].(string)
	if code != http.StatusCreated || resource == "" || ref == "" {
		t.Fatalf("register contabilidad = %d %v", code, folder)
	}
	elenaID, _ := h.person("elena@adoption.test", "editor")
	files := "/v1/m/sessions/workspaces/" + ref + "/files"
	tenant := h.tenantA
	stop()

	grants := func(h *harness) []map[string]any {
		t.Helper()
		var out struct {
			Items []map[string]any `json:"items"`
		}
		if code := h.reqInto("GET", "/v1/m/governance/rbac/grants", h.adminToken, h.tenantA, nil, &out); code != http.StatusOK {
			t.Fatalf("list grants = %d", code)
		}
		return out.Items
	}
	h, stop = adoptionEngine(t, dataDir, license.EditionEngineer, false)
	h.tenantA = tenant
	listed := grants(h)
	if len(listed) != 1 || listed[0]["subject_ref"] != elenaID || listed[0]["role"] != "editor" || listed[0]["scope_ref"] != resource {
		t.Fatalf("grants after the first Engineer boot = %v; want Elena's work grant on contabilidad", listed)
	}
	elena, _, err := h.authr.Login(context.Background(), "elena@adoption.test", adoptionPassword, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if code, raw := h.req("GET", files, elena, tenant, nil); code != http.StatusOK {
		t.Errorf("Elena lists contabilidad = %d %s; want 200", code, raw)
	}
	_, nora := h.person("nora@adoption.test", "editor")
	if code, raw := h.req("GET", files, nora, tenant, nil); code != http.StatusNotFound {
		t.Errorf("Nora, made after, lists contabilidad = %d %s; want 404", code, raw)
	}
	stop()

	h, _ = adoptionEngine(t, dataDir, license.EditionEngineer, false)
	h.tenantA = tenant
	if again := grants(h); len(again) != 1 {
		t.Fatalf("grants after the next boot = %v; want Elena's alone", again)
	}
}

// A license removed, an administrator's lift and the license installed again, all between two
// passes (or on another node): the next pass under the edition adopts the tenant again, so its
// folders are not left open by role under a valid license until the next restart.
func TestAPassAdoptsAgainATenantLiftedBetweenTwoPasses(t *testing.T) {
	var edition atomic.Value
	edition.Store(license.EditionEngineer)
	saved := thisEdition.grantEdition
	thisEdition.grantEdition = func() string { return edition.Load().(string) }
	t.Cleanup(func() { thisEdition.grantEdition = saved })
	ctx := context.Background()
	dataDir := t.TempDir()
	eng, err := boot(ctx, bootConfig{Engine: "sqlite", DSN: filepath.Join(dataDir, "olivares.db"), DataDir: dataDir,
		Version: "adoption-test", Logger: slog.New(slog.DiscardHandler), ServeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	a := eng.accessAdoption
	if a == nil {
		t.Fatal("an Engineer serve runs no adoption pass")
	}
	tenant, err := model.ParseTenantID(createOrganizationFixture(t, eng.store, "Relift", "relift").TenantID.String())
	if err != nil {
		t.Fatal(err)
	}
	a.pass(ctx)
	if !a.adopted[tenant] {
		t.Fatal("the pass under Engineer did not adopt the tenant")
	}
	if _, err := eng.authr.BootstrapSuperadmin(ctx, "relift@example.invalid", adoptionPassword); err != nil {
		t.Fatal(err)
	}
	token, _, err := eng.authr.Login(ctx, "relift@example.invalid", adoptionPassword, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	admin, err := eng.authr.Authenticate(ctx, token)
	if err != nil {
		t.Fatal(err)
	}

	edition.Store(license.EditionCommunity)
	if lifted, err := a.gov.LiftFolderAccess(ctx, tenant, admin, nil); err != nil || !lifted {
		t.Fatalf("lift below the edition = %t, %v; want lifted", lifted, err)
	}
	edition.Store(license.EditionEngineer)
	a.pass(ctx)
	if lifted, err := a.gov.FolderAccessLifted(ctx, tenant); err != nil || lifted {
		t.Fatalf("after the next pass under Engineer the tenant is lifted = %t (%v); want adopted again", lifted, err)
	}
	if !a.adopted[tenant] {
		t.Fatal("the pass did not record the tenant adopted again")
	}
}
