// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secure

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnsureDataDirVCSExclusionAndRepoRootP11(t *testing.T) {
	// Fresh data directory gets a .gitignore with a bare `*` rule.
	freshDir := filepath.Join(t.TempDir(), "nested", "data")
	if err := EnsureDataDir(freshDir); err != nil {
		t.Fatalf("EnsureDataDir(fresh): %v", err)
	}
	content, err := os.ReadFile(filepath.Join(freshDir, ".gitignore"))
	if err != nil {
		t.Fatalf("read .gitignore: %v", err)
	}
	if !excludesEverything(content) {
		t.Fatalf("fresh .gitignore does not exclude everything: %q", string(content))
	}
	if warn := DataDirVCSWarning(freshDir); warn != "" {
		t.Fatalf("DataDirVCSWarning(non-repo) = %q, want empty", warn)
	}

	// Second call is idempotent when `*` is already present.
	if err := EnsureDataDir(freshDir); err != nil {
		t.Fatalf("EnsureDataDir(idempotent): %v", err)
	}
	after, err := os.ReadFile(filepath.Join(freshDir, ".gitignore"))
	if err != nil {
		t.Fatalf("re-read .gitignore: %v", err)
	}
	if string(after) != string(content) {
		t.Fatalf("EnsureDataDir modified already-excluding .gitignore")
	}

	// Existing permissive .gitignore without trailing newline is extended, preserving original lines.
	extDir := t.TempDir()
	marker := filepath.Join(extDir, ".gitignore")
	if err := os.WriteFile(marker, []byte("*.log"), 0o600); err != nil {
		t.Fatalf("write existing .gitignore: %v", err)
	}
	if err := EnsureDataDir(extDir); err != nil {
		t.Fatalf("EnsureDataDir(extend): %v", err)
	}
	extended, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("read extended .gitignore: %v", err)
	}
	if !strings.HasPrefix(string(extended), "*.log\n") || !excludesEverything(extended) {
		t.Fatalf("extended .gitignore unexpected: %q", string(extended))
	}

	// Repository root (both .git directory and .git worktree file) is never modified and emits warning.
	for _, kind := range []string{"dir", "file"} {
		repoDir := t.TempDir()
		gitPath := filepath.Join(repoDir, ".git")
		if kind == "dir" {
			if err := os.Mkdir(gitPath, 0o700); err != nil {
				t.Fatalf("mkdir .git: %v", err)
			}
		} else {
			if err := os.WriteFile(gitPath, []byte("gitdir: ../real\n"), 0o600); err != nil {
				t.Fatalf("write .git file: %v", err)
			}
		}
		if !IsRepositoryRoot(repoDir) {
			t.Fatalf("IsRepositoryRoot(%s) = false, want true", kind)
		}
		if warn := DataDirVCSWarning(repoDir); !strings.Contains(warn, "ROOT of a git repository") {
			t.Fatalf("DataDirVCSWarning(%s) = %q", kind, warn)
		}
		if err := EnsureDataDir(repoDir); err != nil {
			t.Fatalf("EnsureDataDir(repo %s): %v", kind, err)
		}
		if fileExists(filepath.Join(repoDir, ".gitignore")) {
			t.Fatalf("EnsureDataDir must not create .gitignore at repo root (%s)", kind)
		}
	}
}

func TestWriteAndReadSecretPermissionsP11(t *testing.T) {
	dir := t.TempDir()
	secretPath := filepath.Join(dir, "sub", "key.secret")

	if fileExists(dir) {
		t.Fatalf("fileExists(dir) = true, want false")
	}
	if fileExists(secretPath) {
		t.Fatalf("fileExists(absent) = true, want false")
	}

	payload := []byte("top-secret-bytes")
	if err := writeSecret(secretPath, payload); err != nil {
		t.Fatalf("writeSecret: %v", err)
	}
	if !fileExists(secretPath) {
		t.Fatalf("fileExists(secret) = false, want true")
	}
	if err := assertPerm(secretPath, 0o600); err != nil {
		t.Fatalf("assertPerm(0600): %v", err)
	}
	if err := assertPerm(secretPath, 0o640); err == nil {
		t.Fatalf("assertPerm(mismatch) = nil, want error")
	}
	if err := assertPerm(filepath.Join(dir, "missing"), 0o600); err == nil {
		t.Fatalf("assertPerm(missing) = nil, want error")
	}

	got, err := readSecret(secretPath)
	if err != nil || string(got) != string(payload) {
		t.Fatalf("readSecret(0600) = (%q, %v)", string(got), err)
	}

	// Group-readable (0640): readSecret refuses, readSharedSecret accepts.
	if err := os.Chmod(secretPath, 0o640); err != nil {
		t.Fatalf("chmod 0640: %v", err)
	}
	if _, err := readSecret(secretPath); err == nil {
		t.Fatalf("readSecret(0640) = nil, want refusal")
	}
	got, err = readSharedSecret(secretPath)
	if err != nil || string(got) != string(payload) {
		t.Fatalf("readSharedSecret(0640) = (%q, %v)", string(got), err)
	}

	// World-readable (0644): both refuse.
	if err := os.Chmod(secretPath, 0o644); err != nil {
		t.Fatalf("chmod 0644: %v", err)
	}
	if _, err := readSharedSecret(secretPath); err == nil {
		t.Fatalf("readSharedSecret(0644) = nil, want refusal")
	}
}

func TestSetupTokenLifecycleAndUnreadableErrorsP11(t *testing.T) {
	dir := t.TempDir()
	pubDir := filepath.Join(dir, "public")
	if err := os.Mkdir(pubDir, 0o755); err != nil {
		t.Fatalf("mkdir public: %v", err)
	}
	tokPath := filepath.Join(dir, "setup.token")
	st := NewSetupToken(tokPath)

	// Initially absent.
	if st.Exists() {
		t.Fatalf("Exists() = true before Ensure")
	}
	active, err := st.Check()
	if err != nil || active {
		t.Fatalf("Check() before Ensure = (%v, %v), want (false, nil)", active, err)
	}
	ok, err := st.Match("anything")
	if err != nil || ok {
		t.Fatalf("Match() before Ensure = (%v, %v), want (false, nil)", ok, err)
	}

	// Ensure mints a token once; second call is a no-op.
	plain, created, err := st.Ensure()
	if err != nil || !created || !strings.HasPrefix(plain, setupPrefix) {
		t.Fatalf("Ensure() = (%q, %v, %v)", plain, created, err)
	}
	plain2, created2, err := st.Ensure()
	if err != nil || created2 || plain2 != "" {
		t.Fatalf("second Ensure() = (%q, %v, %v), want (\"\", false, nil)", plain2, created2, err)
	}

	if !st.Verify(plain) {
		t.Fatalf("Verify(correct) = false, want true")
	}
	if st.Verify(plain + "x") {
		t.Fatalf("Verify(wrong) = true, want false")
	}

	// Retire removes token without publishing setup.complete.
	if err := st.Retire(); err != nil {
		t.Fatalf("Retire: %v", err)
	}
	if st.Exists() {
		t.Fatalf("Exists() = true after Retire")
	}
	if fileExists(filepath.Join(pubDir, "setup.complete")) {
		t.Fatalf("Retire must not create public/setup.complete")
	}
	// Retire is idempotent.
	if err := st.Retire(); err != nil {
		t.Fatalf("second Retire: %v", err)
	}

	// Re-mint and test unreadable error branches (corrupt hash, wrong permissions).
	if _, _, err := st.Ensure(); err != nil {
		t.Fatalf("re-Ensure: %v", err)
	}
	if err := os.WriteFile(tokPath, []byte("SHORT\n"), 0o600); err != nil {
		t.Fatalf("write short hash: %v", err)
	}
	if _, err := st.Match("x"); !errors.Is(err, ErrSetupTokenUnreadable) {
		t.Fatalf("Match(corrupt hash) err = %v, want ErrSetupTokenUnreadable", err)
	}
	if err := os.Chmod(tokPath, 0o644); err != nil {
		t.Fatalf("chmod 0644: %v", err)
	}
	if _, err := st.Match("x"); !errors.Is(err, ErrSetupTokenUnreadable) {
		t.Fatalf("Match(0644) err = %v, want ErrSetupTokenUnreadable", err)
	}

	// Consume removes token and creates public/setup.complete.
	if err := st.Consume(); err != nil {
		t.Fatalf("Consume: %v", err)
	}
	if st.Exists() {
		t.Fatalf("Exists() = true after Consume")
	}
	if !fileExists(filepath.Join(pubDir, "setup.complete")) {
		t.Fatalf("Consume did not create public/setup.complete")
	}

	// Non-setup.token basename does not publish setup.complete.
	otherDir := t.TempDir()
	otherPub := filepath.Join(otherDir, "public")
	if err := os.Mkdir(otherPub, 0o755); err != nil {
		t.Fatalf("mkdir other public: %v", err)
	}
	otherTok := NewSetupToken(filepath.Join(otherDir, "custom.token"))
	if err := otherTok.Consume(); err != nil {
		t.Fatalf("other Consume: %v", err)
	}
	if fileExists(filepath.Join(otherPub, "setup.complete")) {
		t.Fatalf("non-setup.token basename must not create setup.complete")
	}
}
