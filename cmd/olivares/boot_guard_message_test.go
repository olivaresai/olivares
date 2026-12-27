// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	coreengine "github.com/olivaresai/olivares/core/engine"
)

func TestServeBootGuardNoEdgeNamesOperatorNextStep(t *testing.T) {
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := t.TempDir()
	dsn := filepath.Join(dir, "olivares.db")
	cfg := bootConfig{DataDir: dir, Engine: "sqlite", DSN: dsn, Version: "test", ServeMode: true, Logger: quiet}
	eng, err := boot(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}

	// Remove one bootstrap receipt row on the closed store so the next boot refuses
	// with ErrGuardManifestNoEdge.
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type='trigger' AND tbl_name='olivares_guard_receipts'`)
	if err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	var triggers []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			_ = rows.Close()
			_ = db.Close()
			t.Fatal(err)
		}
		triggers = append(triggers, name)
	}
	_ = rows.Close()
	for _, trg := range triggers {
		if _, err := db.Exec(`DROP TRIGGER "` + trg + `"`); err != nil {
			_ = db.Close()
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`DELETE FROM olivares_guard_receipts WHERE event_ordinal = 1`); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	eng, err = boot(context.Background(), cfg)
	if eng != nil {
		_ = eng.Close()
	}
	if err == nil {
		t.Fatal("boot accepted a store missing a guard bootstrap receipt")
	}
	if !errors.Is(err, coreengine.ErrGuardManifestNoEdge) {
		t.Fatalf("boot error = %v, want ErrGuardManifestNoEdge", err)
	}
	const wantStep = "another edition or version of Olivares AI wrote this store, or its guard records were changed: open it with the version that wrote it, or restore the last good backup"
	if !strings.Contains(err.Error(), wantStep) {
		t.Fatalf("boot guard refusal missing operator next step:\n got: %s\nwant: %s", err.Error(), wantStep)
	}
}
