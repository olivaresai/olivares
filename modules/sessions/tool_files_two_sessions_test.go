// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"

	_ "modernc.org/sqlite"
)

// THE MASK AT A SESSION'S END TAKES NOTHING FROM ANOTHER SESSION OF THE SAME PERSON, AND ASKS
// NOBODY TO DELETE A PERSON'S HISTORY.
//
// The walk's failed row (BUSINESS-FULL V4): Ana runs two OpenCode sessions on one profile, so in
// one home; the second holds OpenCode's database open. The first ends. Before, its mask either
// took from the second a value it was still handed, or failed on the database the second holds,
// listed it, and the backup told the administrator to move or delete it, losing Ana's history.
// Now the first's mask is handed to the second: nothing of the home changes while the second
// runs, the files are listed with the session to wait for, and the backup's remedy deletes
// nothing; when the second ends, the value is masked out of the file and the database, and the
// listing ends.
func TestASessionsEndTakesNothingFromAnotherSessionOfThePersonInTheSameHome(t *testing.T) {
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(data, "profile-homes", "ppf_ana")
	auth := filepath.Join(home, ".local", "share", "opencode", "auth.json")
	dbPath := filepath.Join(home, ".local", "share", "opencode", "opencode.db")
	if err := os.MkdirAll(filepath.Dir(auth), 0o700); err != nil {
		t.Fatal(err)
	}
	since := time.Now().Add(-time.Minute)
	if err := os.WriteFile(auth, []byte(`{"key":"`+maskFixture+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{"CREATE TABLE message (id INTEGER PRIMARY KEY, body TEXT)",
		"INSERT INTO message (body) VALUES ('Ana asked for the report'), ('printed " + maskFixture + "')"} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	// The second session's OpenCode holds its database: a read it keeps open.
	held, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := held.QueryRow("SELECT count(*) FROM message").Scan(&n); err != nil {
		t.Fatal(err)
	}

	m := New(WithCredentialDataDir(data))
	tenant := model.TenantID("tenant-acme")
	session := func(run string) *liveRun {
		lr := &liveRun{tenant: tenant, runRef: run,
			redact:    newSecretRedactor([]SecretEnvRef{{Env: "OPENAI_API_KEY", Secret: "providers/ana"}}, []EnvVar{{Name: "OPENAI_API_KEY", Value: maskFixture}}),
			toolFiles: toolFilesOf(providerDriverOpenCode, LaunchSpec{Dir: filepath.Join(data, "work"), Env: []EnvVar{{Name: envUserHome, Value: home}}}, since)}
		m.rt.mu.Lock()
		if m.rt.live == nil {
			m.rt.live = map[string]*liveRun{}
		}
		m.rt.live[liveKey(tenant, run)] = lr
		m.rt.mu.Unlock()
		return lr
	}
	first, second := session("run_first"), session("run_second")
	end := func(lr *liveRun) {
		lr.mu.Lock()
		lr.finalized = true
		lr.mu.Unlock()
		m.maskLaunchToolFiles(lr)
		m.rt.mu.Lock()
		delete(m.rt.live, liveKey(tenant, lr.runRef))
		m.rt.mu.Unlock()
	}

	end(first)
	if raw, _ := os.ReadFile(auth); !strings.Contains(string(raw), maskFixture) {
		t.Errorf("the first session's end took from the second the value it is still handed: %s", raw)
	}
	listed, err := UnprovenToolFiles(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) == 0 {
		t.Fatal("while the second session runs, the first's files are not listed: a backup would carry the value")
	}
	for _, f := range listed {
		if f.Run != "run_first" || !strings.Contains(f.Reason, "run_second") || !strings.Contains(f.Reason, "wait for it, or stop it") || strings.Contains(f.Reason, "delete") {
			t.Errorf("listed %+v, want the first run's file, the session to wait for, and nothing deleted", f)
		}
	}

	if err := held.Rollback(); err != nil { // the second session's OpenCode lets its database go
		t.Fatal(err)
	}
	end(second)
	if raw, _ := os.ReadFile(auth); strings.Contains(string(raw), maskFixture) {
		t.Errorf("the last session's end left the value in %s", auth)
	}
	// The mask writes the database whole (a masked copy in its place): read it as it is now.
	_ = db.Close()
	if db, err = sql.Open("sqlite", dbPath); err != nil {
		t.Fatal(err)
	}
	var body string
	if err := db.QueryRow("SELECT group_concat(body, '|') FROM message").Scan(&body); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(body, maskFixture) || !strings.Contains(body, "Ana asked for the report") {
		t.Errorf("Ana's history after the last session's end: %q; want the value masked and the rest kept", body)
	}
	if listed, err := UnprovenToolFiles(data); err != nil || len(listed) != 0 {
		t.Errorf("after the mask, still listed: %+v, %v", listed, err)
	}
}

// A file that is not text and holds a handed value is not rewritten in place (its format may
// check its bytes): it is listed, with why, and kept byte for byte.
func TestTheMaskDoesNotRewriteAFileThatIsNotText(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "000003.log")
	body := append([]byte{0x00, 0x01, 0x02, 0x00}, []byte("value "+maskFixture)...)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := maskToolFiles(context.Background(), toolFiles{roots: []string{dir}, homes: []string{dir}, since: time.Now().Add(-time.Minute)}, [][]byte{[]byte(maskFixture)})
	unproven := unprovenMasks(err)
	if len(unproven) != 1 || unproven[0].path != path || !strings.Contains(unproven[0].Error(), "not a text file") {
		t.Fatalf("unproven %v (err %v), want the file listed as not rewritten", unproven, err)
	}
	if raw, _ := os.ReadFile(path); string(raw) != string(body) {
		t.Error("a file that is not text was rewritten")
	}
}
