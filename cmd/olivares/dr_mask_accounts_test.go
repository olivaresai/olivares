// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	_ "modernc.org/sqlite" // the engine's own SQLite driver

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// COURSE.md: «No secret that Olivares AI holds appears in plain text in ... a backup». A
// provider account's tool is signed in, and a session it ran was handed a value the store
// holds: the agent printed it into the transcript in the account's home, in the clear and in
// base64, and its tool kept it in its SQLite store. The account's home lives in the accounts
// tree, which a backup packs in the backup trees' child. The restored tree holds no form of
// the value, and the tool's own sign-in, the account's credential and no value Olivares AI
// holds, travels sealed and comes back as it was.
func TestABackupRestoresNoValueHandedToASessionFromTheAccountsTree(t *testing.T) {
	if found := accountsBackupRestores(t, false); len(found) > 0 {
		t.Fatalf("the restored accounts tree holds the value handed to a session:\n  %s", strings.Join(found, "\n  "))
	}
}

// The twin: the same backup whose child is handed no values to mask carries the value in the
// clear. The accounts tree is masked in the child, where it is packed, and nowhere before it.
func TestTheAccountsTreeIsMaskedInTheChild(t *testing.T) {
	if found := accountsBackupRestores(t, true); len(found) == 0 {
		t.Fatal("the accounts tree came back masked though its child was handed no values: something before the child masks it")
	}
}

// accountsBackupRestores backs up and restores a data directory whose accounts tree holds a
// signed-in account's home with a value the store holds, and returns where the restored tree
// holds a form of it. With childUnmasked the tree child is handed its request without the
// values to mask.
func accountsBackupRestores(t *testing.T, childUnmasked bool) []string {
	t.Helper()
	// A restore takes the bundle's version as an orderable release (TestDRBackupVerifyRestoreCLI).
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })
	children := recordTreeChildren(t)
	if childUnmasked {
		recorded := drTreeChild
		drTreeChild = func() (string, []string, error) {
			exe, env, err := recorded()
			return exe, append(env, treeChildNoMaskEnv+"=1"), err
		}
		t.Cleanup(func() { drTreeChild = recorded })
	}
	const value = "ghpHANDEDtoTHEsessionVALUE0123456789abcd"
	const signIn = `{"claudeAiOauth":{"accessToken":"sk-ant-oat01-THEaccountsOWNsignIN0123456789",` +
		`"refreshToken":"sk-ant-ort01-THEaccountsOWNrefresh0123456789"}}` + "\n"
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
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}

	// The provider account's home: its tool's sign-in, the session's transcript and its tool's store.
	home := filepath.Join(src, "accounts", "claude-team")
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(home, ".claude", ".credentials.json"), signIn)
	write(filepath.Join(home, ".claude", "projects", "-work", "s.jsonl"),
		`{"type":"user","message":{"content":[{"type":"tool_result","content":"GITHUB_TOKEN=`+value+`"}]}}`+"\n"+
			`{"type":"user","message":{"content":[{"type":"tool_result","content":"b64 `+
			base64.StdEncoding.EncodeToString([]byte(value))+`"}]}}`+"\n")
	toolStore := filepath.Join(home, ".local", "share", "opencode", "opencode.db")
	if err := os.MkdirAll(filepath.Dir(toolStore), 0o700); err != nil {
		t.Fatal(err)
	}
	tool, err := sql.Open("sqlite", "file:"+toolStore)
	if err != nil {
		t.Fatal(err)
	}
	tool.SetMaxOpenConns(1)
	for _, stmt := range []string{
		"PRAGMA journal_mode = WAL",
		"CREATE TABLE part (id INTEGER PRIMARY KEY, body TEXT NOT NULL)",
	} {
		if _, err := tool.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	// A body long enough that SQLite keeps it across overflow pages, and a short one.
	for _, body := range []string{strings.Repeat(value+"_", 900), "a later commit"} {
		if _, err := tool.Exec("INSERT INTO part (body) VALUES (?)", body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tool.Close(); err != nil {
		t.Fatal(err)
	}

	pf := l3Passphrase(t)
	bundle := filepath.Join(t.TempDir(), "estate.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	if got := treeChildren(t, children); !slices.Contains(got, "dr tree-pack") {
		t.Fatalf("the backup ran the tree children %q: the accounts tree did not go through the tree child", got)
	}
	dst := t.TempDir()
	if out, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf, "--force"); err != nil {
		t.Fatalf("restore: %v\n%s", err, out)
	}

	restored := filepath.Join(dst, "accounts", "claude-team")
	if got, err := os.ReadFile(filepath.Join(restored, ".claude", ".credentials.json")); err != nil || string(got) != signIn {
		t.Fatalf("the account's own sign-in did not come back as it was (%v)", err)
	}
	forms := map[string]string{
		"in the clear": value,
		"in base64":    base64.StdEncoding.EncodeToString([]byte(value)),
		"in base64url": base64.RawURLEncoding.EncodeToString([]byte(value)),
	}
	var found []string
	if err := filepath.WalkDir(filepath.Join(dst, "accounts"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dst, path)
		for name, form := range forms {
			if bytes.Contains(raw, []byte(form)) {
				found = append(found, rel+" "+name)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// SQLite keeps a long value across overflow pages, where a raw read cannot see it whole.
	if db, err := sql.Open("sqlite", "file:"+filepath.Join(restored, ".local", "share", "opencode", "opencode.db")+"?mode=ro"); err == nil {
		rows, err := db.Query("SELECT body FROM part")
		if err == nil {
			for rows.Next() {
				var body string
				if rows.Scan(&body) == nil && strings.Contains(body, value) {
					found = append(found, "accounts/claude-team/.local/share/opencode/opencode.db through SQL")
					break
				}
			}
			_ = rows.Close()
		}
		_ = db.Close()
	}
	slices.Sort(found)
	return found
}
