// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"database/sql"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite" // the engine's own SQLite driver

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The masking alone, apart from the backup's record: a value the store holds, printed by an
// agent into a tool's home (a plain transcript and the tool's SQLite store), is in no byte of
// what a backup carries, and the bundle carries the masked copies of both files in their place.
func TestABackupCarriesTheToolHomesMaskedOfAStoredValue(t *testing.T) {
	const canary = "ghpCANARYstoredVALUEinTHEbackup0123456789"
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })
	ctx := context.Background()
	src := t.TempDir()
	prepareCompositionTestBoot(t)
	eng, err := boot(ctx, bootConfig{DataDir: src, Engine: "sqlite", Version: "test"})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	var tenant model.TenantID
	if err := eng.store.System(ctx, func(sys store.SystemScope) error {
		o, e := sys.CreateOrg(ctx, model.Org{Name: "acme", Slug: "acme", Status: model.StatusActive})
		tenant = o.TenantID
		return e
	}); err != nil {
		t.Fatal(err)
	}
	admin := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID(), Superadmin: true}
	if _, err := eng.secretStore.Put(ctx, admin, tenant, "env/canary", canary, ""); err != nil {
		t.Fatal(err)
	}
	if err := eng.signer.CheckpointAll(ctx, eng.store); err != nil {
		t.Fatal(err)
	}
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}

	home := filepath.Join(src, "profile-homes", "p1", "opencode", ".local", "share", "opencode")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	transcript := filepath.Join(home, "log.jsonl")
	if err := os.WriteFile(transcript, []byte(`{"tool_result":"CANARY=`+canary+`"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tool, err := sql.Open("sqlite", "file:"+filepath.Join(home, "opencode.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{"CREATE TABLE part (id INTEGER PRIMARY KEY, body TEXT NOT NULL)",
		"INSERT INTO part (body) VALUES ('the agent printed " + canary + "')", "INSERT INTO part (body) VALUES ('another row')"} {
		if _, err := tool.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	if err := tool.Close(); err != nil {
		t.Fatal(err)
	}

	pf := passphraseFile(t)
	bundle := filepath.Join(t.TempDir(), "estate.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	dst := filepath.Join(t.TempDir(), "restored")
	if out, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf); err != nil {
		t.Fatalf("restore: %v\n%s", err, out)
	}

	// Every byte the bundle carries of the tools' homes, as restored.
	var holding []string
	restored := map[string][]byte{}
	if err := filepath.WalkDir(filepath.Join(dst, "profile-homes"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dst, path)
		restored[rel] = raw
		if bytes.Contains(raw, []byte(canary)) {
			holding = append(holding, rel)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	t.Logf("restored files of the tools' homes: %d; holding the stored value: %v", len(restored), holding)
	if len(holding) > 0 {
		t.Fatalf("the bundle carries the stored value in plain text in %s", strings.Join(holding, ", "))
	}
	rel := func(path string) string { r, _ := filepath.Rel(src, path); return r }
	if raw, ok := restored[rel(transcript)]; !ok || !bytes.Contains(raw, []byte(strings.Repeat("*", len(canary)))) {
		t.Fatalf("the bundle carries no masked copy of the transcript (%q)", raw)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dst, rel(filepath.Join(home, "opencode.db")))+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var rows, masked int
	if err := db.QueryRow("SELECT count(*), coalesce(sum(instr(body, ?) > 0), 0) FROM part", strings.Repeat("*", len(canary)/2)).Scan(&rows, &masked); err != nil || rows != 2 || masked != 1 {
		t.Fatalf("the bundle's copy of the tool's store holds %d rows, %d masked (%v); want both rows, the value's masked", rows, masked, err)
	}
}
