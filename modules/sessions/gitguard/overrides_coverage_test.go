// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitguard

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestApplyEnvStripEnvAndLookupEnv(t *testing.T) {
	t.Parallel()

	t.Run("apply_env_replaces_and_appends", func(t *testing.T) {
		env := []string{"PATH=/usr/bin", "GIT_CONFIG_COUNT=1", "MALFORMED", "HOME=/home/a"}
		over := []string{"GIT_CONFIG_COUNT=2", "GIT_CONFIG_KEY_0=core.fsmonitor", "NOEQUALS"}
		got := ApplyEnv(env, over)
		want := []string{"PATH=/usr/bin", "MALFORMED", "HOME=/home/a", "GIT_CONFIG_COUNT=2", "GIT_CONFIG_KEY_0=core.fsmonitor", "NOEQUALS"}
		if !slices.Equal(got, want) {
			t.Fatalf("ApplyEnv = %v, want %v", got, want)
		}
	})

	t.Run("strip_env_removes_repo_vars", func(t *testing.T) {
		env := []string{"PATH=/usr/bin", "GIT_DIR=/tmp/x", "GIT_WORK_TREE=/tmp/w", "HOME=/home/a", "GIT_PREFIX=sub/"}
		got := stripEnv(env, repoEnv)
		want := []string{"PATH=/usr/bin", "HOME=/home/a"}
		if !slices.Equal(got, want) {
			t.Fatalf("stripEnv = %v, want %v", got, want)
		}
	})

	t.Run("lookup_env_returns_last_match", func(t *testing.T) {
		env := []string{"K=first", "NOEQ", "K=second", "OTHER=1"}
		if v, ok := lookupEnv(env, "K"); !ok || v != "second" {
			t.Fatalf("lookupEnv(K) = (%q, %v), want (second, true)", v, ok)
		}
		if v, ok := lookupEnv(env, "MISSING"); ok || v != "" {
			t.Fatalf("lookupEnv(MISSING) = (%q, %v), want (\"\", false)", v, ok)
		}
		if v, ok := lookupEnv(env, "NOEQ"); ok || v != "" {
			t.Fatalf("lookupEnv(NOEQ) = (%q, %v), want (\"\", false)", v, ok)
		}
	})
}

func TestUnsetValueAndShellQuote(t *testing.T) {
	t.Parallel()

	quoteCases := []struct {
		in   string
		want string
	}{
		{"", "''"},
		{"/usr/bin/ssh", "'/usr/bin/ssh'"},
		{"/opt/my ssh/bin", "'/opt/my ssh/bin'"},
		{"a'b'c", `'a'\''b'\''c'`},
	}
	for _, tc := range quoteCases {
		if got := shellQuote(tc.in); got != tc.want {
			t.Errorf("shellQuote(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	unsetCases := []struct {
		name  string
		key   string
		unset string
		env   []string
		want  string
	}{
		{"sshcommand_default", "core.sshcommand", "", nil, "ssh"},
		{"sshcommand_empty_git_ssh", "core.sshcommand", "", []string{"GIT_SSH="}, "ssh"},
		{"sshcommand_with_git_ssh", "core.sshcommand", "", []string{"GIT_SSH=/opt/my'ssh"}, `'/opt/my'\''ssh'`},
		{"askpass_default", "core.askpass", "", nil, ""},
		{"askpass_with_ssh_askpass", "core.askpass", "", []string{"SSH_ASKPASS=/usr/bin/ask"}, "/usr/bin/ask"},
		{"other_key_uses_unset_default", "core.fsmonitor", "false", nil, "false"},
		{"protocol_ext_allow_default", "protocol.ext.allow", "never", nil, "never"},
	}
	for _, tc := range unsetCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := unsetValue(tc.key, tc.unset, tc.env); got != tc.want {
				t.Fatalf("unsetValue(%q, %q) = %q, want %q", tc.key, tc.unset, got, tc.want)
			}
		})
	}
}

func TestPersonValuesLastAndAll(t *testing.T) {
	t.Parallel()

	p := personValues{
		entries: []keyValue{
			{key: "core.editor", value: "vi"},
			{key: "core.editor", value: "nano"},
			{key: "credential.helper", value: "cache"},
			{key: "credential.helper", value: "store"},
			{key: "credential.helper", value: ""},
			{key: "credential.helper", value: "osxkeychain"},
			{key: "http.extraheader", value: "X-A: 1"},
			{key: "http.extraheader", value: "X-B: 2"},
		},
	}

	if v, ok := p.last("core.editor"); !ok || v != "nano" {
		t.Fatalf("last(core.editor) = (%q, %v), want (nano, true)", v, ok)
	}
	if v, ok := p.last("core.pager"); ok || v != "" {
		t.Fatalf("last(core.pager) = (%q, %v), want (\"\", false)", v, ok)
	}
	// Empty value resets accumulated list entries.
	if got := p.all("credential.helper"); !slices.Equal(got, []string{"osxkeychain"}) {
		t.Fatalf("all(credential.helper) = %v, want [osxkeychain]", got)
	}
	if got := p.all("http.extraheader"); !slices.Equal(got, []string{"X-A: 1", "X-B: 2"}) {
		t.Fatalf("all(http.extraheader) = %v, want [X-A: 1 X-B: 2]", got)
	}
	if got := p.all("missing.key"); len(got) != 0 {
		t.Fatalf("all(missing.key) = %v, want empty", got)
	}
}

func TestHooksForAndHooksMatch(t *testing.T) {
	t.Parallel()

	if _, err := HooksFor(Report{}, true, ""); err == nil {
		t.Fatal("HooksFor with empty cache succeeded, want error")
	}

	cache := t.TempDir()

	// Unaccepted or hookless report returns an empty directory, cleaning any stale files inside it.
	emptyDir := filepath.Join(cache, "empty")
	if err := os.MkdirAll(emptyDir, 0o700); err != nil {
		t.Fatalf("mkdir empty: %v", err)
	}
	if err := os.WriteFile(filepath.Join(emptyDir, "stale"), []byte("x"), 0o600); err != nil {
		t.Fatalf("write stale: %v", err)
	}
	h, err := HooksFor(Report{Digest: "d1", Hooks: map[string]hookFile{"pre-commit": {data: []byte("#!/bin/sh\n"), mode: 0o755}}}, false, cache)
	if err != nil {
		t.Fatalf("HooksFor(unaccepted): %v", err)
	}
	if string(h) != emptyDir {
		t.Fatalf("HooksFor(unaccepted) = %q, want %q", h, emptyDir)
	}
	if entries, err := os.ReadDir(emptyDir); err != nil || len(entries) != 0 {
		t.Fatalf("emptyDir entries = %v (err=%v), want empty", entries, err)
	}
	// Second call hits the already-empty fast path.
	if h2, err := HooksFor(Report{Digest: "d1"}, true, cache); err != nil || string(h2) != emptyDir {
		t.Fatalf("HooksFor(no hooks) = (%q, %v), want %q", h2, err, emptyDir)
	}

	// Accepted report with hooks materializes them and reuses matching cache.
	rep := Report{
		Digest: "digest-abc",
		Hooks: map[string]hookFile{
			"pre-commit":     {data: []byte("#!/bin/sh\nexit 0\n"), mode: 0o755},
			"sub/helper.txt": {data: []byte("helper"), mode: 0o644},
		},
	}
	gotDir, err := HooksFor(rep, true, cache)
	if err != nil {
		t.Fatalf("HooksFor(accepted): %v", err)
	}
	wantDir := filepath.Join(cache, rep.Digest)
	if string(gotDir) != wantDir {
		t.Fatalf("HooksFor(accepted) = %q, want %q", gotDir, wantDir)
	}
	if !hooksMatch(wantDir, rep.Hooks) {
		t.Fatal("hooksMatch = false immediately after HooksFor")
	}

	// Tampering with hook content causes hooksMatch to return false and HooksFor to rebuild.
	hookPath := filepath.Join(wantDir, "pre-commit")
	if err := os.WriteFile(hookPath, []byte("tampered"), 0o700); err != nil {
		t.Fatalf("tamper hook: %v", err)
	}
	if hooksMatch(wantDir, rep.Hooks) {
		t.Fatal("hooksMatch = true after content tamper")
	}
	if _, err := HooksFor(rep, true, cache); err != nil {
		t.Fatalf("HooksFor rebuild: %v", err)
	}
	if !hooksMatch(wantDir, rep.Hooks) {
		t.Fatal("hooksMatch = false after rebuild")
	}

	// Extra unexpected file fails hooksMatch.
	extraPath := filepath.Join(wantDir, "unexpected")
	if err := os.WriteFile(extraPath, []byte("x"), 0o600); err != nil {
		t.Fatalf("write extra: %v", err)
	}
	if hooksMatch(wantDir, rep.Hooks) {
		t.Fatal("hooksMatch = true with extra file")
	}
	_ = os.Remove(extraPath)

	// Executable bit mismatch fails hooksMatch.
	if err := os.Chmod(hookPath, fs.FileMode(0o600)); err != nil {
		t.Fatalf("chmod hook: %v", err)
	}
	if hooksMatch(wantDir, rep.Hooks) {
		t.Fatal("hooksMatch = true after exec bit removed")
	}
}
