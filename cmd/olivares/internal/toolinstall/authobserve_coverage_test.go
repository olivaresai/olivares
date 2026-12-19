// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package toolinstall

import (
	"os"
	"path/filepath"
	"testing"
)

func TestObserveLoginFileCoverage(t *testing.T) {
	dir := t.TempDir()

	presentFile := filepath.Join(dir, "auth.json")
	if err := os.WriteFile(presentFile, []byte("secret-not-read"), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}

	notADir := filepath.Join(dir, "regular-file")
	if err := os.WriteFile(notADir, []byte("x"), 0o600); err != nil {
		t.Fatalf("write regular file: %v", err)
	}

	danglingLink := filepath.Join(dir, "dangling-link")
	if err := os.Symlink(filepath.Join(dir, "missing-target"), danglingLink); err != nil {
		t.Fatalf("create symlink: %v", err)
	}

	tests := []struct {
		name      string
		path      string
		wantState string
	}{
		{
			name:      "empty path is not examined",
			path:      "",
			wantState: AuthStateNotExamined,
		},
		{
			name:      "relative path is not examined",
			path:      filepath.Join(".codex", "auth.json"),
			wantState: AuthStateNotExamined,
		},
		{
			name:      "missing absolute path is absent",
			path:      filepath.Join(dir, "does-not-exist.json"),
			wantState: AuthStateAbsent,
		},
		{
			name:      "existing file is present",
			path:      presentFile,
			wantState: AuthStatePresent,
		},
		{
			name:      "symlink detected by Lstat is present",
			path:      danglingLink,
			wantState: AuthStatePresent,
		},
		{
			name:      "path beneath regular file is unreadable",
			path:      filepath.Join(notADir, "auth.json"),
			wantState: AuthStateUnreadable,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := observeLoginFile(tc.path)
			if got.State != tc.wantState {
				t.Fatalf("observeLoginFile(%q).State = %q, want %q", tc.path, got.State, tc.wantState)
			}
			if got.Kind != AuthKindLoginFilePresence {
				t.Fatalf("Kind = %q, want %q", got.Kind, AuthKindLoginFilePresence)
			}
			if got.Note != authNote() {
				t.Fatalf("Note = %q, want %q", got.Note, authNote())
			}
		})
	}
}

func TestVendorAuthPathsCoverage(t *testing.T) {
	absHome := filepath.Join("/home", "operator")

	tests := []struct {
		name string
		fn   func(string) string
		home string
		want string
	}{
		{name: "grok empty home", fn: grokAuthPath, home: "", want: ""},
		{name: "grok relative home", fn: grokAuthPath, home: "relative/home", want: ""},
		{name: "grok absolute home", fn: grokAuthPath, home: absHome, want: filepath.Join(absHome, ".grok", "config.toml")},
		{name: "codex empty home", fn: codexAuthPath, home: "", want: ""},
		{name: "codex relative home", fn: codexAuthPath, home: "relative/home", want: ""},
		{name: "codex absolute home", fn: codexAuthPath, home: absHome, want: filepath.Join(absHome, ".codex", "auth.json")},
		{name: "claude empty home", fn: claudeAuthPath, home: "", want: ""},
		{name: "claude relative home", fn: claudeAuthPath, home: "relative/home", want: ""},
		{name: "claude absolute home", fn: claudeAuthPath, home: absHome, want: filepath.Join(absHome, ".claude.json")},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.fn(tc.home); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
