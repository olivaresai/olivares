// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite" // the engine's own SQLite driver
)

// The tool's folders are named by the homes the launch gave it, and a session can write in its
// home: a link there, from <home>/.local or a deeper folder to a path outside, would carry the
// mask, and SQLite's rewrite, to files that are not the session's. Every path is opened through
// the home it lies in, so no component, intermediate ones included, leaves it: what lies past
// such a link is not touched, and the folder is named in the error.
func TestMaskToolFilesNeverLeavesTheSessionsHomes(t *testing.T) {
	const value = "ghpHANDEDtoTHISsessionONLY0123456789abcd"
	r := newSecretRedactor([]SecretEnvRef{{Env: "TOKEN", Secret: "env/token"}}, []EnvVar{{Name: "TOKEN", Value: value}})
	for _, link := range []string{".local", ".local/share"} {
		t.Run(strings.ReplaceAll(link, "/", "_"), func(t *testing.T) {
			home, outside, work := t.TempDir(), t.TempDir(), t.TempDir()
			if err := os.MkdirAll(filepath.Dir(filepath.Join(home, link)), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(home, link)); err != nil {
				t.Fatal(err)
			}
			// Where <home>/.local/share/opencode resolves past the link: another tool's files.
			rest, _ := filepath.Rel(link, ".local/share/opencode")
			canaryDir := filepath.Join(outside, rest)
			if err := os.MkdirAll(canaryDir, 0o700); err != nil {
				t.Fatal(err)
			}
			canaryDB := filepath.Join(canaryDir, "opencode.db")
			db, err := sql.Open("sqlite", "file:"+canaryDB)
			if err != nil {
				t.Fatal(err)
			}
			for _, stmt := range []string{"CREATE TABLE part (id INTEGER PRIMARY KEY, body TEXT)", "INSERT INTO part (body) VALUES ('" + value + "')"} {
				if _, err := db.Exec(stmt); err != nil {
					t.Fatal(err)
				}
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			canaryLog := filepath.Join(canaryDir, "log.json")
			if err := os.WriteFile(canaryLog, []byte(`{"line":"`+value+`"}`+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			before := map[string][]byte{}
			for _, path := range []string{canaryDB, canaryLog} {
				before[path], _ = os.ReadFile(path)
			}

			tf := toolFilesOf(providerDriverOpenCode, LaunchSpec{Dir: work, Env: []EnvVar{{Name: "HOME", Value: home}}}, time.Now().Add(-time.Hour))
			_, maskErr := maskToolFiles(context.Background(), tf, r.maskNeedles())

			for path, raw := range before {
				if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, raw) {
					t.Fatalf("the mask changed %s, past a link the session made in its home (%v)", path, err)
				}
			}
			// OpenCode's data lies in the XDG data home, which is masked whole: that is the folder named.
			if maskErr == nil || !strings.Contains(maskErr.Error(), filepath.Join(home, ".local", "share")+":") {
				t.Fatalf("mask error = %v, want the folder past the link named", maskErr)
			}
		})
	}
}
