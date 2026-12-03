// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

// The folder check is asked on every use of a folder, every launch and every MCP probe
// row. The protected list is resolved once for the paths configured, so a check compares
// names: with a production node's list (three directories, the database and its three
// journal files, a TLS key and eighteen key files, the three login roots, the folder home
// and the personal files root) one check of an allowed folder costs far less than one
// resolution of that list. A path configured later is protected from then on.
//
// The bound is a ratio measured in the same run: a check against the list resolved once
// costs less than half of a check that resolves the list again (the view cleared before
// each round). A wall-clock bound (200µs) held twelve times over without the race detector
// and failed every run with it (203-215µs): the detector slows the comparisons and the
// resolution alike, so the ratio means the same in every build.
func TestAFolderCheckResolvesNoProtectedPathAgain(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(base, "var", "lib", "olivares")
	etc := filepath.Join(base, "etc", "olivares")
	project := filepath.Join(data, "workspaces", "project-x")
	for _, dir := range []string{project, filepath.Join(etc, "secrets"), filepath.Join(data, "accounts"), filepath.Join(data, "files")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	m := New(WithConfinement([]string{etc, data, filepath.Join(base, "home", ".config", "olivares")}, false), WithFolderHome(filepath.Join(data, "workspaces")))
	m.UseAccountsRoot(filepath.Join(data, "accounts"))
	m.UseProfileHomesRoot(filepath.Join(data, "profile-homes"))
	m.UseToolLoginsRoot(filepath.Join(data, "tool-logins"))
	if err := m.UsePersonalFilesRoot(filepath.Join(data, "files")); err != nil {
		t.Fatal(err)
	}
	files := []string{filepath.Join(data, "olivares.db"), filepath.Join(data, "olivares.db-wal"), filepath.Join(data, "olivares.db-shm"), filepath.Join(data, "olivares.db-journal"), filepath.Join(data, "tls.key")}
	for i := 0; i < 18; i++ {
		path := filepath.Join(etc, "secrets", fmt.Sprintf("key-%02d", i))
		if i%2 == 0 {
			if err := os.WriteFile(path, []byte("k"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		files = append(files, path)
	}
	m.ProtectServerFiles(files)
	tenant := model.NewTenantID()
	if m.folderHoldsServerData(tenant, project, true) {
		t.Fatal("a folder in the folder home is refused")
	}
	const rounds = 2000
	start := time.Now()
	for i := 0; i < rounds; i++ {
		if m.folderHoldsServerData(tenant, project, true) {
			t.Fatal("a folder in the folder home is refused")
		}
	}
	per := time.Since(start) / rounds
	// The same check when the list is resolved on every check: the view is cleared first.
	start = time.Now()
	for i := 0; i < rounds; i++ {
		m.rt.serverData.Store(nil)
		if m.folderHoldsServerData(tenant, project, true) {
			t.Fatal("a folder in the folder home is refused")
		}
	}
	resolving := time.Since(start) / rounds
	t.Logf("protected paths: %d; one check of a folder in the folder home: %v; one that resolves the list again: %v",
		len(m.rt.confineProtect), per, resolving)
	if per*2 > resolving {
		t.Errorf("one check of an allowed folder costs %v, not under half of one that resolves the protected list again (%v): the list is resolved again on every check",
			per, resolving)
	}
	if !m.folderHoldsServerData(tenant, data, true) || !m.folderHoldsServerData(tenant, filepath.Join(etc, "secrets"), true) {
		t.Error("the data directory or the secrets folder is no longer refused")
	}
	// A path configured after the first checks is protected from then on.
	later := filepath.Join(base, "srv", "keys")
	if err := os.MkdirAll(later, 0o700); err != nil {
		t.Fatal(err)
	}
	m.ProtectServerFiles([]string{filepath.Join(later, "late.key")})
	if !m.folderHoldsServerData(tenant, later, true) {
		t.Error("a folder holding a key file configured after the first checks is allowed")
	}
}
