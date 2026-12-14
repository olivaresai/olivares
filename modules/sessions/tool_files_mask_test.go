// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// maskFixture is a value the tests mask: plain words, opening nothing.
var maskFixture = strings.Join([]string{"handed", "to", "this", "session", "only"}, "-")

// Every form the redactor knows is overwritten in place with as many '*' as it has bytes, in
// every file of the tool's folder changed since the launch started, also across the edge of a
// read; a file older than the launch is not read; a link is never followed out of the folder.
func TestMaskToolFilesOverwritesEveryFormInPlace(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	r := newSecretRedactor([]SecretEnvRef{{Env: "TOKEN", Secret: "env/token"}}, []EnvVar{{Name: "TOKEN", Value: maskFixture}})
	needles := r.maskNeedles()
	if len(needles) < 2 {
		t.Fatalf("the redactor knows %d forms of the value, want its encodings too", len(needles))
	}
	write := func(path string, body []byte, at time.Time) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, body, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	since := time.Now()
	later := since.Add(time.Minute)
	var every []byte
	for _, n := range needles {
		every = append(append(every, " :: "...), n...)
	}
	recent := filepath.Join(dir, "projects", "p", "s.jsonl")
	write(recent, every, later)
	// A value that straddles the edge between two reads, with trailing bytes past the overlap so
	// needleHits executes multiple read windows.
	trailer := append(bytes.Repeat([]byte{'.'}, 4096), '\n')
	big := bytes.Repeat([]byte{'.'}, maskChunk-3)
	big = append(big, maskFixture...)
	big = append(big, trailer...)
	straddling := filepath.Join(dir, "big.log")
	write(straddling, big, later)
	old := filepath.Join(dir, "old.jsonl")
	write(old, []byte(maskFixture), since.Add(-time.Hour))
	escaped := filepath.Join(outside, "elsewhere.txt")
	write(escaped, []byte(maskFixture), later)
	if err := os.Symlink(escaped, filepath.Join(dir, "link.txt")); err != nil {
		t.Fatal(err)
	}

	masked, err := maskToolFiles(context.Background(), toolFiles{roots: []string{dir}, homes: []string{dir}, since: since}, needles)
	if err != nil {
		t.Fatal(err)
	}
	if masked < len(needles)+1 {
		t.Fatalf("masked %d places, want every form and the straddling one", masked)
	}
	for _, path := range []string{recent, straddling} {
		raw, _ := os.ReadFile(path)
		for _, n := range needles {
			if bytes.Contains(raw, n) {
				t.Fatalf("%s still holds a form of the value", filepath.Base(path))
			}
		}
	}
	if raw, _ := os.ReadFile(recent); len(raw) != len(every) || bytes.Count(raw, []byte(" :: ")) != len(needles) {
		t.Fatal("masking changed the file's length or what lies around the value")
	}
	wantStraddling := append(maskOf([]byte(maskFixture)), trailer...)
	if raw, _ := os.ReadFile(straddling); len(raw) != len(big) || !bytes.HasSuffix(raw, wantStraddling) {
		t.Fatal("the value across the edge of a read was not masked whole, in place")
	}
	if raw, _ := os.ReadFile(old); string(raw) != maskFixture {
		t.Fatal("a file older than the launch was changed")
	}
	if raw, _ := os.ReadFile(escaped); string(raw) != maskFixture {
		t.Fatal("masking followed a link out of the tool's folder")
	}
}

// The tool's state folders are named by the launch's own environment, and never HOME itself
// nor a folder that holds, is or lies in the session's folder. Every tool's XDG cache,
// configuration, data and state homes are its own state too (a tool's debug log in HOME/.cache
// kept a printed secret once the session ended), each folder once, never one inside another.
func TestToolFilesOfNamesTheToolsOwnStateOnly(t *testing.T) {
	home, config, work := "/srv/data/profile-homes/t/claude", "/srv/data/profile-homes/t/claude/.claude", "/srv/work/folder"
	since := time.Now()
	launch := func(env ...EnvVar) LaunchSpec { return LaunchSpec{Dir: work, Env: env} }
	xdg := []string{home + "/.cache", home + "/.config", home + "/.local/share", home + "/.local/state"}
	// The tool's own folders come first, its XDG homes after (masked in that order).
	with := func(roots ...string) []string { return append(slices.Clone(roots), xdg...) }
	cases := []struct {
		name         string
		driver       string
		spec         LaunchSpec
		roots, files []string
	}{
		{"Claude Code with its configuration home", "claude", launch(EnvVar{"HOME", home}, EnvVar{"CLAUDE_CONFIG_DIR", config}), with(config), nil},
		{"Claude Code in HOME", "claude", launch(EnvVar{"HOME", home}), with(home + "/.claude"), []string{home + "/.claude.json"}},
		{"Codex", "codex", launch(EnvVar{"HOME", home}, EnvVar{"CODEX_HOME", "/srv/data/accounts/c/.codex"}), with("/srv/data/accounts/c/.codex"), nil},
		{"Gemini CLI names the home that holds .gemini", "gemini-cli", launch(EnvVar{"HOME", home}, EnvVar{"GEMINI_CLI_HOME", "/srv/data/accounts/g"}), with("/srv/data/accounts/g/.gemini"), nil},
		{"OpenCode and its data and state, each inside an XDG home", "opencode", launch(EnvVar{"HOME", home}, EnvVar{"XDG_DATA_HOME", home + "/.local/share"}),
			with(home+"/.config/opencode", home+"/.local/share/opencode", home+"/.local/state/opencode"), nil},
		{"XDG homes the launch names elsewhere", "codex", launch(EnvVar{"HOME", home}, EnvVar{"XDG_CACHE_HOME", "/srv/data/cache/c"}, EnvVar{"XDG_STATE_HOME", work + "/.state"}),
			[]string{home + "/.codex", "/srv/data/cache/c", home + "/.config", home + "/.local/share"}, nil},
		{"a configuration home that is the session's folder", "claude", launch(EnvVar{"HOME", home}, EnvVar{"CLAUDE_CONFIG_DIR", work}), xdg, nil},
		{"a configuration home that holds the session's folder", "claude", launch(EnvVar{"HOME", home}, EnvVar{"CLAUDE_CONFIG_DIR", "/srv/work"}), xdg, nil},
		{"a configuration home in the session's folder", "claude", launch(EnvVar{"HOME", home}, EnvVar{"CLAUDE_CONFIG_DIR", work + "/.claude"}), xdg, nil},
		{"a configuration home that is HOME", "codex", launch(EnvVar{"HOME", home}, EnvVar{"CODEX_HOME", home}), xdg, nil},
		{"HOME in the session's folder", "codex", launch(EnvVar{"HOME", work + "/home"}), nil, nil},
		{"a tool the engine does not know", "nothing", launch(EnvVar{"HOME", home}), nil, nil},
	}
	for _, c := range cases {
		tf := toolFilesOf(c.driver, c.spec, since)
		if got := append(slices.Clone(tf.roots), tf.xdg...); !slices.Equal(got, c.roots) || !slices.Equal(tf.files, c.files) {
			t.Errorf("%s: folders %v and files %v, want %v and %v", c.name, got, tf.files, c.roots, c.files)
		}
		if slices.Contains(tf.roots, home) {
			t.Errorf("%s: HOME itself is masked", c.name)
		}
	}
}

// A tool that unpacks read-only (0444) plugin or skill files into its configuration home during a
// session (even inside a 0555 directory) must not leave unproven-mask errors when those files hold
// no secret, and a read-only file that does hold a secret is masked in place and keeps its mode.
func TestMaskToolFilesProvesAndMasksReadOnlyFilesUnpackedDuringTheSession(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root opens 0444 files for writing without EACCES")
	}
	dir := t.TempDir()
	r := newSecretRedactor([]SecretEnvRef{{Env: "TOKEN", Secret: "env/token"}}, []EnvVar{{Name: "TOKEN", Value: maskFixture}})
	needles := r.maskNeedles()
	since := time.Now()
	later := since.Add(time.Minute)

	pkgDir := filepath.Join(dir, "logs", "session", "plugins", "packages", "4d", "pkg")
	if err := os.MkdirAll(pkgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(pkgDir, 0o700) })

	cleanRO := filepath.Join(pkgDir, "plugin.json")
	if err := os.WriteFile(cleanRO, []byte(`{"name":"builtin-vibe"}`+"\n"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(cleanRO, later, later); err != nil {
		t.Fatal(err)
	}
	dirtyRO := filepath.Join(pkgDir, "recorded.log")
	dirtyBody := []byte("header " + maskFixture + " trailer\n")
	if err := os.WriteFile(dirtyRO, dirtyBody, 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(dirtyRO, later, later); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(pkgDir, 0o555); err != nil {
		t.Fatal(err)
	}

	masked, err := maskToolFiles(context.Background(), toolFiles{roots: []string{dir}, homes: []string{dir}, since: since}, needles)
	if err != nil {
		t.Fatalf("maskToolFiles failed on read-only unpacked tool files: %v", err)
	}
	if masked != 1 {
		t.Fatalf("masked = %d, want 1", masked)
	}
	for _, path := range []string{cleanRO, dirtyRO} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o444 {
			t.Fatalf("%s mode = %04o, want 0444", filepath.Base(path), info.Mode().Perm())
		}
	}
	got, err := os.ReadFile(dirtyRO)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(got, []byte(maskFixture)) || len(got) != len(dirtyBody) {
		t.Fatalf("dirty read-only file was not masked in place: %q", got)
	}
}
