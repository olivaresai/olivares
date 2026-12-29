// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite" // the engine's own SQLite driver

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// «No secret that Olivares AI holds appears in plain text in ... a backup». An
// engine died with a session's files in its tool's home: the value the store holds, which the
// agent printed into the transcript, committed into its SQLite store and wrote in base64, and
// the repository token the launch wrote for the session. Then `olivares dr backup` runs from the
// CLI, beside a tool that still holds its store open. The bundle holds no form of either value
// (every backup carries a masked copy of every tool's home, deny closed), its restored store is whole with every commit, and every file of the tool's home is
// byte-identical after the backup.
func TestACLIBackupAfterADeadEngineCarriesNoValueAndWritesNoToolFile(t *testing.T) {
	everyHomeBackup(t, false)
}

// The same backup beside an engine that is serving: the tool's home is byte-identical after it,
// the tool writes on, and the bundle holds no form of either value.
func TestACLIBackupBesideALiveEngineLeavesTheLiveFilesAndCarriesNoValue(t *testing.T) {
	everyHomeBackup(t, true)
}

func everyHomeBackup(t *testing.T, engineLive bool) {
	t.Helper()
	// A restore takes the bundle's version as an orderable release (TestDRBackupVerifyRestoreCLI).
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })
	const value = "ghpSTOREDsecretVALUEforTHEbackup0123456789"
	const token = "ghs_" + "RUNtokenFORtheSESSIONbackup987654321"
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
	if _, err := eng.secretStore.Put(ctx, admin, tenant, "env/github", value, ""); err != nil {
		t.Fatal(err)
	}
	if err := eng.signer.CheckpointAll(ctx, eng.store); err != nil {
		t.Fatal(err)
	}
	if engineLive {
		t.Cleanup(func() { _ = eng.Close() })
		serveDataDir(t, eng, src)
	} else if err := eng.Close(); err != nil {
		t.Fatal(err)
	}

	// What the dead engine's session left: its run's token file and its tool's home.
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(src, "run", string(model.NewID()), "git-credential-1"), "username=x-access-token\npassword="+token+"\n")
	home := filepath.Join(src, "profile-homes", "p1", "claude", ".claude")
	transcript := filepath.Join(home, "projects", "-work", "s.jsonl")
	write(transcript, `{"type":"user","message":{"content":[{"type":"tool_result","content":"GITHUB_TOKEN=`+value+` git `+token+`"}]}}`+"\n"+
		`{"type":"user","message":{"content":[{"type":"tool_result","content":"b64 `+base64.StdEncoding.EncodeToString([]byte(value))+`"}]}}`+"\n")
	storePath := filepath.Join(home, "opencode.db")
	tool, err := sql.Open("sqlite", "file:"+storePath)
	if err != nil {
		t.Fatal(err)
	}
	defer tool.Close()
	tool.SetMaxOpenConns(1)
	for _, stmt := range []string{
		"PRAGMA journal_mode = WAL",
		"CREATE TABLE part (id INTEGER PRIMARY KEY, body TEXT NOT NULL)",
	} {
		if _, err := tool.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	for _, body := range []string{strings.Repeat(value+"_", 900), "the later commit"} {
		if _, err := tool.Exec("INSERT INTO part (body) VALUES (?)", body); err != nil {
			t.Fatal(err)
		}
	}
	before := map[string][]byte{}
	if err := filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		raw, err := os.ReadFile(path)
		before[path] = raw
		return err
	}); err != nil {
		t.Fatal(err)
	}

	pf := passphraseFile(t)
	bundle := filepath.Join(t.TempDir(), "estate.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	for path, raw := range before {
		after, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(after, raw) {
			t.Fatalf("the backup changed %s of the tool's home (%v)", filepath.Base(path), err)
		}
	}
	if _, err := tool.Exec("INSERT INTO part (body) VALUES ('written after the backup')"); err != nil {
		t.Fatalf("the tool cannot write on after the backup: %v", err)
	}
	// A backup is one audited act: exactly one entry, naming the
	// bundle and the one stored value read to mask it, written by the serving engine when there
	// is one, and the ledger still verifies.
	entries := drBackupCreatedEntries(t, src)
	if len(entries) != 1 || entries[0]["bundle"] != filepath.Base(bundle) || entries[0]["secret_values_read"] != float64(1) || entries[0]["via"] != "cli" {
		t.Fatalf("the backup left %d dr.backup.created entries (%v), want exactly one naming %s and 1 value read", len(entries), entries, filepath.Base(bundle))
	}
	if _, local := entries[0]["actor_via"]; local == engineLive {
		t.Fatalf("the entry %v: the serving engine records it (as the caller), a stopped one leaves it to the CLI (as the local operator)", entries[0])
	}
	if out, err := runCLI(t, "audit", "verify", "--data-dir", src, "--tenant", model.SystemTenantID.String()); err != nil {
		t.Fatalf("audit verify after the backup: %v\n%s", err, out)
	}

	dst := filepath.Join(t.TempDir(), "restored")
	if out, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf); err != nil {
		t.Fatalf("restore: %v\n%s", err, out)
	}
	forms := []string{value, token, base64.StdEncoding.EncodeToString([]byte(value))}
	restoredStore := ""
	if err := filepath.WalkDir(filepath.Join(dst, "profile-homes"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		if d.Name() == "opencode.db" {
			restoredStore = path
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, form := range forms {
			if bytes.Contains(raw, []byte(form)) {
				t.Errorf("the bundle carries a value in %s", strings.TrimPrefix(path, dst))
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if restoredStore == "" {
		t.Fatal("the bundle carries no copy of the tool's store")
	}
	restored, err := sql.Open("sqlite", "file:"+restoredStore+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	var integrity string
	var rows, holding int
	if err := restored.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("the restored store: integrity_check = %q, %v", integrity, err)
	}
	if err := restored.QueryRow("SELECT count(*), sum(instr(body, ?) > 0) FROM part", value).Scan(&rows, &holding); err != nil || rows != 2 || holding != 0 {
		t.Fatalf("the restored store holds %d rows, %d with the value (%v); want both commits, masked", rows, holding, err)
	}
}

// drBackupCreatedEntries is the metadata of every dr.backup.created entry of dataDir's system
// ledger.
func drBackupCreatedEntries(t *testing.T, dataDir string) []map[string]any {
	t.Helper()
	return systemLedgerEntries(t, dataDir, "dr.backup.created")
}

// systemLedgerEntries is the metadata of every entry of action in the system ledger of dataDir.
func systemLedgerEntries(t *testing.T, dataDir, action string) []map[string]any {
	t.Helper()
	prepareCompositionTestBoot(t)
	defer prepareCompositionTestBoot(t)
	eng, err := boot(context.Background(), bootConfig{DataDir: dataDir, Engine: "sqlite", Version: "test", ReadOnly: true})
	if err != nil {
		t.Fatalf("boot read-only: %v", err)
	}
	defer func() { _ = eng.Close() }()
	var out []map[string]any
	if err := eng.store.View(context.Background(), model.SystemTenantID, func(sc store.Scope) error {
		walker, ok := sc.Audit().(store.CanonicalWalker)
		if !ok {
			t.Fatal("the store lacks the canonical audit walker")
		}
		return walker.WalkCanonical(context.Background(), 1, func(event model.AuditEvent, metaJSON string, _ []byte) error {
			if event.Action != action {
				return nil
			}
			meta := map[string]any{}
			if metaJSON != "" {
				if err := json.Unmarshal([]byte(metaJSON), &meta); err != nil {
					return err
				}
			}
			out = append(out, meta)
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// serveDataDir makes eng the engine that serves dataDir, as `serve` leaves it: its origin and
// certificate in the data directory, and the local operator's credential.
func serveDataDir(t *testing.T, eng *engine, dataDir string) {
	t.Helper()
	if err := os.Chmod(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewTLSServer(eng.api.Handler())
	t.Cleanup(srv.Close)
	crt := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if err := os.WriteFile(filepath.Join(dataDir, "tls.crt"), crt, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeConsoleState(dataDir, consoleState{Version: consoleStateVersion, Listen: strings.TrimPrefix(srv.URL, "https://")}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OLIVARES_DATA_DIR", dataDir)
	for _, name := range []string{"OLIVARES_SERVER_URL", "OLIVARES_TOKEN", "OLIVARES_TENANT"} {
		t.Setenv(name, "")
	}
	// A serving engine past its first-boot setup.
	tok, _, err := eng.setupTok.Ensure()
	if err != nil {
		t.Fatalf("ensure setup token: %v", err)
	}
	setup := map[string]any{"token": tok, "email": "root@x.io", "password": "supersecret1"}
	code, _, raw := doDemoViewJSON(t, eng.api.Handler(), http.MethodPost, "/v1/setup", "", "", setup)
	if code == http.StatusBadRequest && strings.Contains(raw, "backup_key_saved") {
		setup["backup_key_saved"] = true
		code, _, raw = doDemoViewJSON(t, eng.api.Handler(), http.MethodPost, "/v1/setup", "", "", setup)
	}
	if code != http.StatusCreated {
		t.Fatalf("setup = %d: %s", code, raw)
	}
	if err := ensureLocalOperatorToken(context.Background(), eng.authr, eng.store, dataDir); err != nil {
		t.Fatalf("the engine could not leave the local operator's credential: %v", err)
	}
}
