// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/olivaresai/olivares/core/driverfacts"
)

// An account's login is told by its tool's own file, for every row of the People page: the file
// is looked for, no tool runs, and what the files do not tell is said to be unknown.
func TestAccountLoginIsToldByTheToolsOwnFile(t *testing.T) {
	previous := toolCommand
	toolCommand = func(_ context.Context, program string, _ ...string) *exec.Cmd {
		t.Errorf("reading an account's login ran %s", program)
		return exec.Command("false")
	}
	t.Cleanup(func() { toolCommand = previous })
	write := func(t *testing.T, file, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	homes := func(t *testing.T, driver string) (home, configDir string) {
		t.Helper()
		facts, ok := driverfacts.Lookup(driver)
		if !ok {
			t.Fatalf("no tool %q", driver)
		}
		home = t.TempDir()
		configDir = filepath.Join(t.TempDir(), filepath.FromSlash(facts.ConfigDir))
		if err := os.MkdirAll(configDir, 0o700); err != nil {
			t.Fatal(err)
		}
		return home, configDir
	}
	want := func(t *testing.T, driver, home, configDir string, present, known bool) {
		t.Helper()
		if p, k := AccountLogin(driver, home, configDir); p != present || k != known {
			t.Errorf("%s: login present %v, known %v; want %v, %v", driver, p, k, present, known)
		}
	}
	logins := map[string]func(t *testing.T, home, configDir string){
		"claude": func(t *testing.T, _, dir string) { write(t, filepath.Join(dir, ".credentials.json"), "{}") },
		"codex":  func(t *testing.T, _, dir string) { write(t, filepath.Join(dir, "auth.json"), "{}") },
		"grok":   func(t *testing.T, _, dir string) { write(t, filepath.Join(dir, "auth.json"), "{}") },
		"kimi-code": func(t *testing.T, _, dir string) {
			write(t, filepath.Join(dir, "credentials", "kimi.json"), "{}")
		},
		"muse-code": func(t *testing.T, home, _ string) {
			write(t, filepath.Join(home, ".config", "muse", "auth.json"), "{}")
		},
		"opencode": func(t *testing.T, home, _ string) {
			write(t, filepath.Join(home, ".local", "share", "opencode", "auth.json"), "{}")
		},
		"antigravity": func(t *testing.T, _, dir string) {
			write(t, filepath.Join(dir, "antigravity-acp", "acp_token.json"), `{"token":"x"}`)
		},
		"gemini-cli": func(t *testing.T, _, dir string) {
			write(t, filepath.Join(dir, "settings.json"), `{"security":{"auth":{"selectedType":"oauth-personal"}}}`)
			write(t, filepath.Join(dir, "oauth_creds.json"), "{}")
		},
	}
	for driver, signIn := range logins {
		t.Run(driver, func(t *testing.T) {
			home, configDir := homes(t, driver)
			want(t, driver, home, configDir, false, true)
			// A home the tool has already used, still signed out.
			write(t, filepath.Join(configDir, "history.jsonl"), "{}\n")
			want(t, driver, home, configDir, false, driver != "claude" || runtime.GOOS != "darwin")
			signIn(t, home, configDir)
			want(t, driver, home, configDir, true, true)
		})
	}
	t.Run("Kimi Code's directory with no token in it", func(t *testing.T) {
		home, configDir := homes(t, "kimi-code")
		write(t, filepath.Join(configDir, "credentials", "kimi.json"), "")
		write(t, filepath.Join(configDir, "credentials", "notes.txt"), "x")
		want(t, "kimi-code", home, configDir, false, true)
	})
	t.Run("a tool whose login file is not known", func(t *testing.T) {
		home, configDir := homes(t, "qwen-code")
		want(t, "qwen-code", home, configDir, false, true) // Empty: signed out, whatever the tool.
		write(t, filepath.Join(configDir, "config.toml"), "x")
		want(t, "qwen-code", home, configDir, false, false)
		want(t, "no-such-tool", home, configDir, false, false)
	})
	t.Run("Antigravity on a cloud project", func(t *testing.T) {
		home, configDir := homes(t, "antigravity")
		write(t, filepath.Join(configDir, "antigravity-acp", "settings.json"),
			`{"auth":{"type":"agent-platform"},"gcp":{"project":"olive-press-1","location":"us-central1"}}`)
		want(t, "antigravity", home, configDir, false, true) // The project has no credentials.
		// The credentials are looked for and never opened: what is in the file changes nothing,
		// and neither does a file the server could not read.
		for _, file := range []string{
			filepath.Join(home, gcloudCredentialsFile),
			filepath.Join(configDir, filepath.FromSlash(driverfacts.AntigravityGoogleCredentialsFile)),
		} {
			writeGoogleCredentials(t, file, "no credentials here")
			if err := os.Chmod(file, 0); err != nil {
				t.Fatal(err)
			}
			want(t, "antigravity", home, configDir, true, true)
			if err := os.Remove(file); err != nil {
				t.Fatal(err)
			}
			want(t, "antigravity", home, configDir, false, true)
		}
	})
	t.Run("a home that was never made", func(t *testing.T) {
		want(t, "codex", filepath.Join(t.TempDir(), "none"), filepath.Join(t.TempDir(), "none"), false, true)
	})
	t.Run("a link out of the home tells nothing about where it leads", func(t *testing.T) {
		home, configDir := homes(t, "codex")
		outside := filepath.Join(t.TempDir(), "outside")
		write(t, outside, "{}")
		if err := os.Symlink(outside, filepath.Join(configDir, "auth.json")); err != nil {
			t.Fatal(err)
		}
		want(t, "codex", home, configDir, false, true)
	})
}
