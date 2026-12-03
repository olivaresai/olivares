// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/internal/store/sqlstore"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// TestDRScheduledVerificationNamesTheCopyItChecked: the schedule says WHICH copy
// its last restore test checked (last_verify_bundle), so the list of copies can
// mark that copy «Checked»; the name survives a reload, and a later backup does
// not move it onto a copy nobody checked.
func TestDRScheduledVerificationNamesTheCopyItChecked(t *testing.T) {
	ctx := context.Background()
	bundle, _ := buildTestBundle(t)
	dir := t.TempDir()
	st, err := sqlstore.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: filepath.Join(dir, "olivares.db")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.System(ctx, func(sys store.SystemScope) error { _, err := sys.EnsureSystemTenant(ctx); return err }); err != nil {
		t.Fatal(err)
	}
	pass := filepath.Join(dir, "pass")
	if err := os.WriteFile(pass, []byte("correct horse battery staple"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &Server{st: st, log: slog.New(slog.NewTextHandler(io.Discard, nil)), drSvc: newDRService(DRConfig{DataDir: dir, BackupDir: filepath.Dir(bundle), PassphraseFile: pass})}
	checked := filepath.Base(bundle)
	if err := s.saveDRSchedule(ctx, drSchedule{drProtection: drProtection{VerifyCron: "0 3 * * 0"}, LastBundle: checked}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RunDueScheduledBackup(ctx, time.Date(2026, 10, 25, 3, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if got := s.drSvc.scheduleSnapshot(); got.LastVerifyStatus != "completed" || got.LastVerifyBundle != checked {
		t.Fatalf("after the restore test: status %q bundle %q, want completed %q", got.LastVerifyStatus, got.LastVerifyBundle, checked)
	}

	// A later backup is a new copy nobody has checked yet.
	s.drSvc.setSchedule(func(d *drSchedule) { d.LastBundle = "later.drbundle" })
	if err := s.loadDRSchedule(ctx, false); err != nil {
		t.Fatal(err)
	}
	got := s.drSvc.scheduleSnapshot()
	if got.LastVerifyBundle != checked {
		t.Fatalf("after a reload the checked copy is %q, want %q", got.LastVerifyBundle, checked)
	}
	body, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"last_verify_bundle":"`+checked+`"`) {
		t.Fatalf("the schedule read does not name the checked copy: %s", body)
	}
}

// TestDRScheduleRoundTripAcceptsTheCheckedCopy: once a restore test has run, the
// schedule a client GETs names the checked copy, and the PUT that sends that same
// object back with one change is accepted. The PUT decodes strictly, so a
// server-owned GET field it does not list as ignored would answer 400 to every
// read-modify-write client.
func TestDRScheduleRoundTripAcceptsTheCheckedCopy(t *testing.T) {
	dir := t.TempDir()
	s := &Server{
		clock: model.SystemClock{},
		log:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		drSvc: newDRService(DRConfig{DataDir: dir, BackupDir: dir}),
	}
	const checked = "olivares-20261025T030000Z.drbundle"
	s.drSvc.setSchedule(func(d *drSchedule) {
		d.Enabled, d.Cron, d.Retain = true, "0 2 * * *", 7
		d.LastVerifyStatus, d.LastVerifyBundle = "completed", checked
	})

	get := httptest.NewRecorder()
	s.handleGetDRSchedule(get, httptest.NewRequest(http.MethodGet, "/v1/console/dr/schedule", nil), ModuleContext{})
	if get.Code != http.StatusOK {
		t.Fatalf("GET schedule = %d %s", get.Code, get.Body)
	}
	body := map[string]any{}
	if err := json.Unmarshal(get.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["last_verify_bundle"] != checked {
		t.Fatalf("the GET does not name the checked copy: %s", get.Body)
	}

	body["retain_days"] = 14
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	var req drScheduleRequest
	put := httptest.NewRequest(http.MethodPut, "/v1/console/dr/schedule", bytes.NewReader(raw))
	if err := decodeJSON(httptest.NewRecorder(), put, &req); err != nil {
		t.Fatalf("the PUT refuses the schedule its own GET returned: %v", err)
	}
	if req.Retain != 14 {
		t.Fatalf("retain_days = %d, want 14", req.Retain)
	}
}
