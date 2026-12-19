// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
)

// The backup directory may be shared with other backups. An engine start and a console backup
// remove there only the working folders the engine names olivares-dr-<kind>-<digits> that a crash
// left; an old folder named manifest-20261217, host-trees-20261217 or dr-restore-20261217 (someone
// else's, or one an engine before 1.0.4 left) keeps what it holds.
func TestAnEngineStartAndABackupLeaveFoldersTheEngineDidNotMake(t *testing.T) {
	dir := t.TempDir()
	backups := filepath.Join(dir, "backups")
	old := time.Now().Add(-2 * time.Hour)
	ours := filepath.Join(backups, "olivares-dr-manifest-4242")
	theirs := []string{"manifest-20261217", "host-trees-20261217", "dr-restore-20261217"}
	for _, name := range append([]string{filepath.Base(ours)}, theirs...) {
		d := filepath.Join(backups, name)
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "theirs"), []byte("theirs"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(d, old, old); err != nil {
			t.Fatal(err)
		}
	}
	h := newHarnessOptsFromStoreSource(t, harnessStoreSource{borrowed: openDRStore(t, dir)}, func(o *api.Options) {
		o.Version = "1.9.0"
		o.DR = &api.DRConfig{DataDir: dir, EngineKind: "sqlite", TreeSources: drValuesRead(0)}
	})
	if _, err := os.Lstat(ours); !os.IsNotExist(err) {
		t.Fatalf("the engine's start left the working folder a crash left (%v)", err)
	}
	theirsAreThere := func(when string) {
		t.Helper()
		for _, name := range theirs {
			if _, err := os.Lstat(filepath.Join(backups, name, "theirs")); err != nil {
				t.Errorf("%s: %s was removed: %v", when, name, err)
			}
		}
	}
	theirsAreThere("after the engine's start")

	admin := h.adminLogin()
	r := h.do("POST", "/v1/console/dr/backup", admin, map[string]any{"passphrase": drLedgerPassphrase}, nil)
	if r.code != http.StatusAccepted {
		t.Fatalf("trigger backup = %d %s", r.code, r.raw)
	}
	jobID, _ := r.body["job_id"].(string)
	waitForDRJob(t, h, admin, r)
	if status, bundle := drJobStatus(t, h, admin, jobID); status != "completed" || bundle == "" {
		t.Fatalf("backup = %s %q, want completed with a bundle", status, bundle)
	}
	theirsAreThere("after a backup")
	entries, err := os.ReadDir(backups)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), "olivares-dr-") {
			t.Errorf("the backup left its working folder %s", e.Name())
		}
	}
}
