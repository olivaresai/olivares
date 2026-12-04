// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const folderServerDataPassword = "folder-fixture-1234"

// folderServerDataEngine boots the product's engine on dataDir with its SQLite database at
// dsn, and returns a harness holding a step-up superadmin token and one organization. The
// superadmin is created on the first boot of a data directory and signs in on a later one.
// stop closes the engine; it is also closed when the test ends.
func folderServerDataEngine(t *testing.T, dataDir, dsn string, first bool) (h *harness, stop func()) {
	t.Helper()
	return folderServerDataEngineOn(t, bootConfig{Engine: "sqlite", DSN: dsn, DataDir: dataDir}, first)
}

// folderServerDataEngineOn is folderServerDataEngine on the store cfg names.
func folderServerDataEngineOn(t *testing.T, cfg bootConfig, first bool) (h *harness, stop func()) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	cfg.Version, cfg.Logger, cfg.NoIngest = "folder-test", discardLog(), true
	eng, err := boot(ctx, cfg)
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	var once sync.Once
	stop = func() { once.Do(func() { _ = eng.Close() }) }
	t.Cleanup(stop)
	if first {
		if _, err := eng.authr.BootstrapSuperadmin(ctx, "folders@example.invalid", folderServerDataPassword); err != nil {
			t.Fatal(err)
		}
	}
	token, _, err := eng.authr.Login(ctx, "folders@example.invalid", folderServerDataPassword, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	h = &harness{t: t, h: eng.api.Handler(), st: eng.store, authr: eng.authr, adminToken: token}
	h.stepUp(token)
	return h, stop
}

func (h *harness) registerFolder(root string) (int, map[string]any) {
	h.t.Helper()
	var out map[string]any
	code := h.reqInto("POST", "/v1/m/sessions/workspaces", h.adminToken, h.tenantA, map[string]any{"root_path": root}, &out)
	return code, out
}

// Owner of 0.10 (2026-11-12): the configured database is protected wherever it
// lives. A SQLite database the engine was pointed at outside its data directory (--dsn) may
// not be in a registered folder: its folder and a folder above it answer 400. A folder beside
// it still registers.
func TestFolderHoldingTheConfiguredDatabaseIsRefused(t *testing.T) {
	other := t.TempDir()
	dbDir := filepath.Join(other, "store", "db")
	beside := filepath.Join(other, "projects")
	for _, dir := range []string{dbDir, beside} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	h, _ := folderServerDataEngine(t, t.TempDir(), filepath.Join(dbDir, "olivares.db"), true)
	h.tenantA = createOrganizationFixture(t, h.st, "Folders", "folders").TenantID.String()
	for what, root := range map[string]string{"the database's folder": dbDir, "a folder holding the database": filepath.Dir(dbDir)} {
		code, out := h.registerFolder(root)
		if raw, _ := json.Marshal(out); code != http.StatusBadRequest || !strings.Contains(string(raw), "where this server keeps its own data") {
			t.Errorf("registering %s = %d %s, want 400 naming the server's own data", what, code, raw)
		}
	}
	if code, out := h.registerFolder(beside); code != http.StatusCreated {
		t.Errorf("registering a folder beside the database = %d %v, want 201", code, out)
	}
}
