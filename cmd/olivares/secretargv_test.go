// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const secretArgvMark = "puts a secret in this host's process list"

// TestSecretOnArgvWarns runs the real command: a secret value on argv prints one
// stderr line naming the safe form, and the file form prints none.
func TestSecretOnArgvWarns(t *testing.T) {
	file := filepath.Join(t.TempDir(), "value")
	if err := os.WriteFile(file, []byte("s3cr3t"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		args []string
		want int
	}{
		{"value on argv", []string{"secrets", "put", "--name", "x", "--value", "s3cr3t"}, 1},
		{"value from a file", []string{"secrets", "put", "--name", "x", "--value-file", file}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			prepareCompositionTestBoot(t)
			// No --actor: the command refuses after the flags are read, and nothing is stored.
			_, stderr, _ := execRoot(t, append(c.args, "--data-dir", t.TempDir())...)
			if got := strings.Count(stderr, secretArgvMark); got != c.want {
				t.Fatalf("notices = %d, want %d; stderr:\n%s", got, c.want, stderr)
			}
			if c.want == 1 && !strings.Contains(stderr, "--value-file") {
				t.Errorf("the notice must name --value-file; stderr:\n%s", stderr)
			}
		})
	}
}

// TestSecretOnArgvFlags sets each secret-bearing flag of the real command tree as the
// parser does, and reads the notice and the value the command will see.
func TestSecretOnArgvFlags(t *testing.T) {
	t.Setenv("OLIVARES_TEST_HOOK_TOKEN", "tok-from-env")
	tokenFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenFile, []byte("tok-from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name      string
		path      []string
		flag, val string
		notice    bool
		value     string // what the command reads; empty means val itself
	}{
		{"raw postgres DSN", []string{"migrate", "apply"}, "dsn", "postgres://app:pw@db:5432/olivares", true, ""},
		{"keyword DSN", []string{"migrate", "apply"}, "owner-dsn", "host=db user=owner password=pw", true, ""},
		{"admin DSN", []string{"serve"}, "admin-dsn", "postgres://adm:pw@db/olivares?sslmode=require", true, ""},
		{"DSN by env reference", []string{"migrate", "apply"}, "dsn", "env:DATABASE_URL", false, ""},
		{"DSN by file reference", []string{"serve"}, "dsn", "file:/etc/olivares/secrets/db.dsn", false, ""},
		{"DSN without a password", []string{"serve"}, "dsn", "postgres://app@db/olivares", false, ""},
		{"SQLite path", []string{"serve"}, "dsn", "/var/lib/olivares/olivares.db", false, ""},
		{"secret rotate value", []string{"secrets", "rotate"}, "value", "s3cr3t", true, ""},
		{"claude hook token", []string{"claude-hook"}, "token", "tok-s3cr3t", true, ""},
		{"codex hook token", []string{"codex-hook"}, "token", "tok-s3cr3t", true, ""},
		{"grok hook token", []string{"grok-hook"}, "token", "tok-s3cr3t", true, ""},
		{"upgrade token", []string{"upgrade"}, "token", "tok-s3cr3t", true, ""},
		{"hook token by env reference", []string{"claude-hook"}, "token", "env:OLIVARES_TEST_HOOK_TOKEN", false, "tok-from-env"},
		{"hook token by file reference", []string{"grok-hook"}, "token", "file:" + tokenFile, false, "tok-from-file"},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := newRootCmd()
			var errb bytes.Buffer
			root.SetErr(&errb)
			cmd, _, err := root.Find(c.path)
			if err != nil {
				t.Fatalf("find %v: %v", c.path, err)
			}
			f := cmd.Flags().Lookup(c.flag)
			if f == nil {
				f = cmd.PersistentFlags().Lookup(c.flag)
			}
			if f == nil {
				t.Fatalf("%v has no --%s", c.path, c.flag)
			}
			if err := f.Value.Set(c.val); err != nil {
				t.Fatalf("set --%s: %v", c.flag, err)
			}
			if got := strings.Count(errb.String(), secretArgvMark); got != map[bool]int{true: 1, false: 0}[c.notice] {
				t.Errorf("notices = %d, want notice=%v; stderr:\n%s", got, c.notice, errb.String())
			}
			want := c.value
			if want == "" {
				want = c.val
			}
			if got := f.Value.String(); got != want {
				t.Errorf("--%s reads %q, want %q", c.flag, got, want)
			}
			if c.notice && strings.Contains(errb.String(), c.val) {
				t.Errorf("the notice repeats the secret; stderr:\n%s", errb.String())
			}
		})
	}
}
