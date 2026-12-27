// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
)

// writeStoredSharedProfile seeds a provider profile nobody owns, on a key, with the HOME an
// administrator named, as an earlier release stored it.
func writeStoredSharedProfile(t *testing.T, st store.Store, tenant model.TenantID, ref, name, home, state string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	err := st.Mutate(t.Context(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext("sessions.provider_profile")
		if err != nil {
			return err
		}
		_, err = repo.Create(t.Context(), model.Record{
			"profile_ref": ref, "driver": "codex", "environment_ref": "node-doctor", "config_home": filepath.Join(home, ".codex"),
			"user_home": home, "display_name": name, "state": state, "home_slot": "doctor-test/" + ref,
			"auth_source": sessions.AuthSourceManagedInjection, "provider_record_ref": "prv_doctor",
		})
		return err
	})
	if err != nil {
		t.Fatalf("could not store the provider profile %s: %v", ref, err)
	}
}

// olivares doctor names, reading the store offline, every stored shared provider profile whose
// HOME lies inside a registered folder: its name, reference, organization, HOME and the folder,
// and what an administrator does. A retired one is not named; a store with none passes.
func TestDoctorNamesASharedProfileWhoseHomeLiesInAFolder(t *testing.T) {
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if check := doctorSharedHomesInFolders(t.Context(), data); check.Status != "not_applicable" {
		t.Fatalf("a data directory with no store: status %s, want not_applicable", check.Status)
	}
	h, stop := folderServerDataEngine(t, data, filepath.Join(data, "olivares.db"), true)
	org := createOrganizationFixture(t, h.st, "Shared homes", "shared-homes")
	work, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(work, "eng")
	writeStoredFolder(t, h.st, org.TenantID, folder)
	outside := filepath.Join(work, "team-home")
	writeStoredSharedProfile(t, h.st, org.TenantID, "ppf_outside", "Outside", outside, "active")
	stop()
	if check := doctorSharedHomesInFolders(t.Context(), data); check.Status != "pass" {
		t.Fatalf("a shared HOME outside every folder: status %s (%s), want pass", check.Status, check.Detail)
	}

	h, stop = folderServerDataEngine(t, data, filepath.Join(data, "olivares.db"), false)
	inside := filepath.Join(folder, "team-home")
	writeStoredSharedProfile(t, h.st, org.TenantID, "ppf_inside", "Team OpenCode", inside, "active")
	writeStoredSharedProfile(t, h.st, org.TenantID, "ppf_retired", "Retired", filepath.Join(folder, "retired-home"), "retired")
	stop()
	check := doctorSharedHomesInFolders(t.Context(), data)
	if check.Status != "warn" {
		t.Fatalf("a shared HOME inside a folder: status %s (%s), want warn", check.Status, check.Detail)
	}
	for _, want := range []string{`"Team OpenCode"`, "ppf_inside", org.TenantID.String(), inside, folder} {
		if !strings.Contains(check.Detail, want) {
			t.Errorf("the finding %q does not name %q", check.Detail, want)
		}
	}
	for _, not := range []string{"ppf_retired", "ppf_outside"} {
		if strings.Contains(check.Detail, not) {
			t.Errorf("the finding %q names %s", check.Detail, not)
		}
	}
	if check.Remediation != sharedHomesRemedy {
		t.Errorf("remediation %q, want %q", check.Remediation, sharedHomesRemedy)
	}
}

func TestDoctorNamesASharedProfileWhoseHomeLiesInReadOnlyFolders(t *testing.T) {
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	work, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h, stop := folderServerDataEngine(t, data, filepath.Join(data, "olivares.db"), true)
	org := createOrganizationFixture(t, h.st, "Shared homes ro", "shared-homes-ro")
	wsRoot := filepath.Join(work, "project")
	sharedHome := filepath.Join(work, "team-shared-home")
	if err := os.MkdirAll(wsRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	roJSON, err := json.Marshal([]string{sharedHome})
	if err != nil {
		t.Fatal(err)
	}
	ref := string(model.NewID())
	err = h.st.Mutate(context.Background(), org.TenantID, func(sc store.Scope) error {
		repo, err := sc.Ext("sessions.workspace")
		if err != nil {
			return err
		}
		resource, err := sc.Resources().Create(context.Background(), model.Resource{Name: ref, Kind: "folder", URI: "workspace:" + ref})
		if err != nil {
			return err
		}
		_, err = repo.CreateWithID(context.Background(), resource.ID, model.Record{
			"workspace_ref": ref, "root_path": wsRoot, "mount_mode": "rw", "container_target": "/workspace",
			"data_class": "", "dlp_mode": "off", "state": "active", "read_only_folders": string(roJSON),
		})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	writeStoredSharedProfile(t, h.st, org.TenantID, "ppf_ro_shared", "Team Shared RO", sharedHome, "active")
	writeStoredSharedProfile(t, h.st, org.TenantID, "ppf_ro_retired", "Retired RO", sharedHome, "retired")
	stop()

	check := doctorSharedHomesInFolders(t.Context(), data)
	if check.Status != "warn" {
		t.Fatalf("shared HOME in workspace read_only_folders: status %s (%s), want warn", check.Status, check.Detail)
	}
	for _, want := range []string{`"Team Shared RO"`, "ppf_ro_shared", org.TenantID.String(), sharedHome} {
		if !strings.Contains(check.Detail, want) {
			t.Errorf("finding %q does not name %q", check.Detail, want)
		}
	}
	if strings.Contains(check.Detail, "ppf_ro_retired") {
		t.Errorf("finding %q names retired profile ppf_ro_retired", check.Detail)
	}
	if check.Remediation != sharedHomesRemedy {
		t.Errorf("remediation %q, want %q", check.Remediation, sharedHomesRemedy)
	}
}

// olivares doctor names every stored provider profile whose homes someone named by path, so an
// administrator can review what an earlier release accepted from anyone who could add a profile.
// One on the homes the server makes and a retired one are not named.
func TestDoctorNamesTheProfilesWithNamedHomes(t *testing.T) {
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if check := doctorNamedProfileHomes(t.Context(), data); check.Status != "not_applicable" {
		t.Fatalf("a data directory with no store: status %s, want not_applicable", check.Status)
	}
	h, stop := folderServerDataEngine(t, data, filepath.Join(data, "olivares.db"), true)
	org := createOrganizationFixture(t, h.st, "Named homes", "named-homes")
	writeStoredSharedProfile(t, h.st, org.TenantID, "ppf_made", "Made here", filepath.Join(data, sessions.ProfileHomesDirName, "ppf_made"), "active")
	stop()
	if check := doctorNamedProfileHomes(t.Context(), data); check.Status != "pass" {
		t.Fatalf("a profile on the server's own homes: status %s (%s), want pass", check.Status, check.Detail)
	}
	h, stop = folderServerDataEngine(t, data, filepath.Join(data, "olivares.db"), false)
	named := filepath.Join(t.TempDir(), "team-home")
	writeStoredSharedProfile(t, h.st, org.TenantID, "ppf_named", "Team Codex", named, "active")
	writeStoredSharedProfile(t, h.st, org.TenantID, "ppf_retired", "Retired", filepath.Join(t.TempDir(), "retired-home"), "retired")
	stop()
	check := doctorNamedProfileHomes(t.Context(), data)
	if check.Status != "warn" || check.Required || check.Remediation != namedHomesRemedy {
		t.Fatalf("named homes: %+v, want an optional warning with its remedy", check)
	}
	for _, want := range []string{`"Team Codex"`, "ppf_named", org.TenantID.String(), named} {
		if !strings.Contains(check.Detail, want) {
			t.Errorf("the finding %q does not name %q", check.Detail, want)
		}
	}
	for _, not := range []string{"ppf_made", "ppf_retired"} {
		if strings.Contains(check.Detail, not) {
			t.Errorf("the finding %q names %s", check.Detail, not)
		}
	}
}
