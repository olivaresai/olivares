// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"database/sql"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/engine/enginetest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// writeStoredFolder seeds the folder registry and its resource anchor at the resolved root.
func writeStoredFolder(t *testing.T, st store.Store, tenant model.TenantID, root string) string {
	t.Helper()
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "contract.txt"), []byte("the contract"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	ref := string(model.NewID())
	err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext("sessions.workspace")
		if err != nil {
			return err
		}
		resource, err := sc.Resources().Create(ctx, model.Resource{Name: ref, Kind: "folder", URI: "workspace:" + ref})
		if err != nil {
			return err
		}
		_, err = repo.CreateWithID(ctx, resource.ID, model.Record{
			"workspace_ref": ref, "root_path": root, "mount_mode": "rw", "container_target": "/workspace",
			"data_class": "", "dlp_mode": "off", "state": "active", "read_only_folders": "[]",
		})
		return err
	})
	if err != nil {
		t.Fatalf("could not create stored folder %s", ref)
	}
	return ref
}

// On a composed node, projects under the folder home remain usable while private data stays protected.
func TestAFolderAlreadyRegisteredInTheDataDirectoryKeepsWorkingOnTheUpgradedEngine(t *testing.T) {
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h, _ := folderServerDataEngine(t, data, filepath.Join(data, "olivares.db"), true)
	aFolderAlreadyRegisteredInTheDataDirectoryKeepsWorking(t, h, data)
}

// The same boundary holds on PostgreSQL with separate owner and application roles.
func TestAFolderAlreadyRegisteredInTheDataDirectoryKeepsWorkingOnTheUpgradedEngineOnPostgreSQL(t *testing.T) {
	pg := enginetest.IsolatedPostgresSplitOwner(t)
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h, _ := folderServerDataEngineOn(t, bootConfig{Engine: "postgres", DSN: pg.App, OwnerDSN: pg.Owner, AdminDSN: pg.Admin, DataDir: data}, true)
	aFolderAlreadyRegisteredInTheDataDirectoryKeepsWorking(t, h, data)
}

func aFolderAlreadyRegisteredInTheDataDirectoryKeepsWorking(t *testing.T, h *harness, data string) {
	t.Helper()
	org := createOrganizationFixture(t, h.st, "Arnela", "arnela")
	h.tenantA = org.TenantID.String()
	legal := writeStoredFolder(t, h.st, org.TenantID, filepath.Join(data, "workspaces", "arnela-u", "legal"))
	kept := filepath.Join(data, "run", "kept")
	keptRef := writeStoredFolder(t, h.st, org.TenantID, kept)

	files := "/v1/m/sessions/workspaces/" + legal + "/files"
	if code, raw := h.req("GET", files, h.adminToken, h.tenantA, nil); code != http.StatusOK || !strings.Contains(string(raw), "contract.txt") {
		t.Fatalf("folder %s listing returned %d without the expected file", legal, code)
	}
	if code, raw := h.req("GET", files+"/raw?path=contract.txt", h.adminToken, h.tenantA, nil); code != http.StatusOK || !strings.Contains(string(raw), "the contract") {
		t.Fatalf("folder %s read returned %d without the expected file contents", legal, code)
	}
	if code, _ := h.req("PUT", files+"/raw?path=note.txt", h.adminToken, h.tenantA, "a note"); code != http.StatusOK {
		t.Fatalf("folder %s write returned %d, want 200", legal, code)
	}
	code, _ := h.req("POST", "/v1/m/sessions/workspaces/"+legal+"/terminals", h.adminToken, h.tenantA, map[string]any{"rows": 24, "cols": 80})
	switch {
	case code == http.StatusCreated:
	case confine.Probe().Mode != confine.ModeLandlock && code != http.StatusConflict:
		t.Logf("folder %s terminal returned %d on a host without terminal confinement", legal, code)
	default:
		t.Fatalf("folder %s terminal returned %d, want 201", legal, code)
	}

	code, raw := h.req("GET", "/v1/m/sessions/workspaces/"+keptRef+"/files", h.adminToken, h.tenantA, nil)
	if body := string(raw); code != http.StatusConflict || !strings.Contains(body, kept) || !strings.Contains(body, filepath.Join(data, "run")) || !strings.Contains(body, "register the new path") {
		t.Fatalf("folder %s returned %d without the expected engine-directory refusal and guidance", keptRef, code)
	}

	privateRoot := filepath.Join(data, "arnela-u", "legal")
	privateRef := writeStoredFolder(t, h.st, org.TenantID, privateRoot)
	code, raw = h.req("GET", "/v1/m/sessions/workspaces/"+privateRef+"/files", h.adminToken, h.tenantA, nil)
	if code != http.StatusConflict || !strings.Contains(string(raw), privateRoot) {
		t.Fatalf("using a registered folder in the private data directory = %d, want 409 naming the folder", code)
	}
	if code, _ := h.registerFolder(filepath.Join(data, "arnela-u")); code != http.StatusBadRequest {
		t.Fatalf("registering a folder in the private data directory = %d, want 400", code)
	}

	beside := filepath.Join(data, "workspaces", "arnela-u", "other")
	if err := os.Mkdir(beside, 0o700); err != nil {
		t.Fatal(err)
	}
	if code, _ := h.registerFolder(beside); code != http.StatusCreated {
		t.Fatalf("folder home registration returned %d, want 201", code)
	}
}

// The same on the engine as composed: a folder already registered in one organization that
// contains a folder another organization registered is refused at every use, without naming
// the other folder, though both organizations' folders are read by the engine itself.
func TestAFolderAlreadyRegisteredContainingAnotherOrganizationsFolderIsRefusedOnTheUpgradedEngine(t *testing.T) {
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h, _ := folderServerDataEngine(t, data, filepath.Join(data, "olivares.db"), true)
	mine := createOrganizationFixture(t, h.st, "Arnela", "arnela")
	theirs := createOrganizationFixture(t, h.st, "Other", "other-org")
	shared := filepath.Join(data, "workspaces", "arnela-u")
	theirFolder := filepath.Join(shared, "their-project")
	if err := os.MkdirAll(theirFolder, 0o700); err != nil {
		t.Fatal(err)
	}
	h.tenantA = theirs.TenantID.String()
	if code, _ := h.registerFolder(theirFolder); code != http.StatusCreated {
		t.Fatalf("registration for the second organization returned %d, want 201", code)
	}
	h.tenantA = mine.TenantID.String()
	ref := writeStoredFolder(t, h.st, mine.TenantID, shared)
	code, raw := h.req("GET", "/v1/m/sessions/workspaces/"+ref+"/files", h.adminToken, h.tenantA, nil)
	if body := string(raw); code != http.StatusConflict || !strings.Contains(body, shared) || strings.Contains(body, theirFolder) || !strings.Contains(body, "another organization or person") {
		t.Fatalf("folder %s returned %d with an incorrect or disclosing cross-organization refusal", ref, code)
	}
}

// The Business overlay registers the names it keeps in the data directory
// (editionPorts.serverDataEntries): on the engine as composed, a folder inside one is refused
// at registration, and a folder already registered there at every use. The name is added to the
// edition's own: a licensed build declares a store kept in one of them, which boot verifies.
func TestANameTheEditionKeepsInTheDataDirectoryRefusesAFolder(t *testing.T) {
	saved := thisEdition.serverDataEntries
	thisEdition.serverDataEntries = append(slices.Clone(saved), "overlay-state")
	t.Cleanup(func() { thisEdition.serverDataEntries = saved })
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h, _ := folderServerDataEngine(t, data, filepath.Join(data, "olivares.db"), true)
	org := createOrganizationFixture(t, h.st, "Arnela", "arnela")
	h.tenantA = org.TenantID.String()
	inside := filepath.Join(data, "overlay-state", "new")
	if err := os.MkdirAll(inside, 0o700); err != nil {
		t.Fatal(err)
	}
	if code, _ := h.registerFolder(inside); code != http.StatusBadRequest {
		t.Fatalf("private registration returned %d, want 400", code)
	}
	ref := writeStoredFolder(t, h.st, org.TenantID, filepath.Join(data, "overlay-state", "old"))
	code, raw := h.req("GET", "/v1/m/sessions/workspaces/"+ref+"/files", h.adminToken, h.tenantA, nil)
	if code != http.StatusConflict || !strings.Contains(string(raw), filepath.Join(data, "overlay-state")) {
		t.Fatalf("folder %s returned %d without the expected engine-directory refusal", ref, code)
	}
}

// `olivares upgrade` names, before anything changes and before it contacts the update source,
// every registered folder this release's folder rule refuses, with the step to take, and no
// folder that is used. --check shows them too.
func TestUpgradeNamesEveryRefusedFolderBeforeAnythingChanges(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not available to build stub binaries")
	}
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h, stop := folderServerDataEngine(t, data, filepath.Join(data, "olivares.db"), true)
	org := createOrganizationFixture(t, h.st, "Arnela", "arnela")
	kept := filepath.Join(data, "run", "kept")
	writeStoredFolder(t, h.st, org.TenantID, kept)
	legal := filepath.Join(data, "workspaces", "arnela-u", "legal")
	writeStoredFolder(t, h.st, org.TenantID, legal)
	stop()

	target := writeTarget(t, buildStub(t, "1.7.0"))
	f := newUpdFixture(t, "1.8.0", "1.6.0", buildStub(t, "1.8.0"))
	out, err := runUpgradeCmd(t, "--endpoint", f.server.URL, "--pubkey", f.pubB64, "--data-dir", data,
		"--target", target, "--os", "linux", "--arch", "amd64", "--check")
	if err != nil {
		t.Fatalf("upgrade --check: %v", err)
	}
	named, source := strings.Index(out, kept), strings.Index(out, "source:")
	switch {
	case named < 0 || !strings.Contains(out, filepath.Join(data, "run")+",") || !strings.Contains(out, "register the new path"):
		t.Fatal("upgrade check omitted the refused folder, the engine directory, or registration guidance")
	case source >= 0 && named > source:
		t.Fatal("upgrade check reported the folder after contacting the update source")
	case strings.Contains(out, legal):
		t.Fatal("upgrade check reported a usable folder")
	}
	if got := runsVersion(t, target); !strings.Contains(got, "1.7.0") {
		t.Fatalf("--check swapped the target: %q", got)
	}
}

func TestDoctorReportsPersonalFolderIntegrityByIdentifier(t *testing.T) {
	data := t.TempDir()
	if check := doctorFolderIntegrity(t.Context(), data); check.Status != "not_applicable" {
		t.Fatalf("fresh folder registry status %s, want not_applicable", check.Status)
	}
	h, stop := folderServerDataEngine(t, data, filepath.Join(data, "olivares.db"), true)
	ref := seedUnmarkedPersonalFolder(t, h, data)
	assertDoctorPersonalFolderFinding(t, data, ref)
	stop()

	// A development registry may lack the nullable allocation column entirely.
	// Diagnosis reads its metadata without creating or backfilling that column.
	db, err := sql.Open("sqlite", filepath.Join(data, "olivares.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(t.Context(), "ALTER TABLE sessions_workspace DROP COLUMN personal_allocation_root"); err != nil {
		t.Fatal(err)
	}
	assertDoctorPersonalFolderFinding(t, data, ref)
	var count int
	if err := db.QueryRowContext(t.Context(), "SELECT count(*) FROM pragma_table_info('sessions_workspace') WHERE name='personal_allocation_root'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("diagnosis changed the registry schema: %d %v", count, err)
	}
}

func TestDoctorReportsPersonalFolderIntegrityOnPostgreSQL(t *testing.T) {
	pg := enginetest.IsolatedPostgresSplitOwner(t)
	data := t.TempDir()
	h, _ := folderServerDataEngineOn(t, bootConfig{Engine: "postgres", DSN: pg.App, OwnerDSN: pg.Owner, AdminDSN: pg.Admin, DataDir: data}, true)
	dir := filepath.Join(data, "postgres")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for role, dsn := range map[string]string{"app": pg.App, "owner": pg.Owner, "admin": pg.Admin} {
		if err := os.WriteFile(filepath.Join(dir, role+".dsn"), []byte(dsn), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ref := seedUnmarkedPersonalFolder(t, h, data)
	assertDoctorPersonalFolderFinding(t, data, ref)
	if err := os.WriteFile(filepath.Join(dir, "admin.dsn"), []byte(pg.App), 0o600); err != nil {
		t.Fatal(err)
	}
	check := doctorFolderIntegrity(t.Context(), data)
	if check.Status != "unknown" || check.Detail != "the folder registry could not be checked" {
		t.Errorf("doctor accepted a misconfigured inventory role or exposed its configuration")
	}
	// The next step names the account and the reader's file, never the connection itself.
	if check.Remediation != folderRegistryUnreadRemedy || strings.Contains(check.Remediation, pg.App) {
		t.Errorf("unknown folder registry remediation %q, want %q", check.Remediation, folderRegistryUnreadRemedy)
	}
}

func seedUnmarkedPersonalFolder(t *testing.T, h *harness, data string) string {
	t.Helper()
	org := createOrganizationFixture(t, h.st, "Folder diagnostics", "folder-diagnostics")
	root := filepath.Join(data, personalFilesDirName, "tenant-"+org.TenantID.String(), "private-label")
	return writeStoredFolder(t, h.st, org.TenantID, root)
}

func assertDoctorPersonalFolderFinding(t *testing.T, data, ref string) {
	t.Helper()
	check := defaultDoctorDeps().folderIntegrity(t.Context(), data)
	if !check.Required || check.Status != "fail" || !strings.Contains(check.Detail, ref) ||
		!strings.Contains(check.Detail, "A database carried over from development is unsupported.") ||
		strings.Contains(check.Detail, "private-label") || strings.Contains(check.Detail, "the contract") {
		t.Fatalf("folder %s doctor status %s, expected a required failure naming only the folder reference and the unsupported development state", ref, check.Status)
	}
	// The next step adopts nothing and names no path: the folder stays refused, its files
	// untouched, and the server is served from a store this release created.
	if !strings.HasPrefix(check.Remediation, folderIntegrityRemedy) || strings.Contains(check.Remediation, "private-label") {
		t.Fatalf("folder %s doctor remediation %q, want %q", ref, check.Remediation, folderIntegrityRemedy)
	}
}
