// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package api_test

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/secure/securetest"
)

// A backup the console or the schedule reports done is on the disk, its bytes and its name.
func TestAnEngineBackupSurvivesAPowerCut(t *testing.T) {
	dir := t.TempDir()
	h := newHarnessOptsFromStoreSource(t, harnessStoreSource{borrowed: openDRStore(t, dir)}, func(o *api.Options) {
		o.Version = "1.9.0"
		o.DR = &api.DRConfig{DataDir: dir, EngineKind: "sqlite", TreeSources: drValuesRead(0)}
	})
	admin := h.adminLogin()
	disk := securetest.Watch(t)
	r := h.do("POST", "/v1/console/dr/backup", admin, map[string]any{"passphrase": drLedgerPassphrase}, nil)
	if r.code != http.StatusAccepted {
		t.Fatalf("trigger backup = %d %s", r.code, r.raw)
	}
	waitForDRJob(t, h, admin, r)
	survive := func() {
		t.Helper()
		bundles, err := filepath.Glob(filepath.Join(dir, "backups", "*.drbundle"))
		if err != nil || len(bundles) == 0 {
			t.Fatalf("the backup directory holds %v, %v", bundles, err)
		}
		for _, b := range bundles {
			disk.MustSurvive(t, b)
		}
	}
	survive()
	if ran, err := h.srv.RunDueScheduledBackup(context.Background(), time.Date(2026, 10, 28, 2, 1, 0, 0, time.UTC)); err != nil || !ran {
		t.Fatalf("scheduled backup: %v %v", ran, err)
	}
	survive()
}
