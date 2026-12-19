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

	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/modules/sessions"
)

// guardedTools gives dataDir's installed tools a tool and the Git guard as the engine installs
// it (modules/sessions/git_guard.go): a copy of its binary, the dashed helpers as hard links to
// it, and the empty placeholder. It returns the guard's folder and the tool's bytes.
func guardedTools(t *testing.T, dataDir string) (string, []byte) {
	t.Helper()
	tools := filepath.Join(dataDir, "tools")
	guard := filepath.Join(tools, sessions.GitGuardDir)
	bin := filepath.Join(guard, "0123456789abcdef01234567", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	engine := bytes.Repeat([]byte("the engine's own binary "), 1<<14)
	if err := os.WriteFile(filepath.Join(bin, "git"), engine, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"git-upload-pack", "git-receive-pack", "git-upload-archive"} {
		if err := os.Link(filepath.Join(bin, "git"), filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(bin), "real-git"), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	tool := []byte("#!/bin/sh\necho an installed tool\n")
	if err := os.MkdirAll(filepath.Join(tools, "claude", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tools, "claude", "bin", "claude"), tool, 0o755); err != nil {
		t.Fatal(err)
	}
	return guard, tool
}

// bundleManifest is the manifest of the bundle at path.
func bundleManifest(t *testing.T, path string) *dr.Manifest {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	m, _, err := dr.ExtractBundle(f, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func toolsTree(t *testing.T, m *dr.Manifest) dr.Tree {
	t.Helper()
	for _, tr := range m.Trees {
		if tr.Kind == dr.TreeKindData && tr.Name == "tools" {
			return tr
		}
	}
	t.Fatalf("the bundle carries no installed tools: %+v", m.Trees)
	return dr.Tree{}
}

// A backup carries the installed tools but not the Git guard, a copy of the engine's own
// binary that measured 476 MB, stored once per hard link: it says so in its "not included"
// report, by the guard's path and why, as it says every other omission, and the bundle holds
// none of the guard's files. The bundle verifies and restores the tools without the guard.
func TestDRBackupLeavesTheGitGuardOutAndSaysSo(t *testing.T) {
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })
	clearSealerKeyEnv(t)
	src := t.TempDir()
	seedDataDir(t, src)
	guard, tool := guardedTools(t, src)
	pass := l3Passphrase(t)
	bundle := filepath.Join(t.TempDir(), "estate.drbundle")

	out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pass)
	if err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	if !strings.Contains(out, "not included") || !strings.Contains(out, guard+" ("+drGitGuardReason+")") {
		t.Fatalf("dr backup must name the Git guard among what it leaves out:\n%s", out)
	}
	m := bundleManifest(t, bundle)
	tree := toolsTree(t, m)
	carried := false
	for _, f := range tree.Files {
		if strings.HasPrefix(f.Path, sessions.GitGuardDir+"/") || f.Path == sessions.GitGuardDir {
			t.Errorf("the bundle carries the guard's file %s", f.Path)
		}
		carried = carried || f.Path == "claude/bin/claude"
	}
	if !carried {
		t.Fatalf("the bundle does not carry the installed tool: %+v", tree.Files)
	}
	named := false
	for _, n := range m.NotIncluded {
		named = named || (n.Path == guard && n.Reason == drGitGuardReason && n.Kind == dr.TreeKindData && n.Name == "tools")
	}
	if !named {
		t.Fatalf("the manifest's not_included does not name %s: %+v", guard, m.NotIncluded)
	}

	if out, err := runDR(t, "verify", "--in", bundle, "--passphrase-file", pass); err != nil || !strings.Contains(out, "DR drill PASSED") {
		t.Fatalf("verify: %v\n%s", err, out)
	}
	dst := t.TempDir()
	if out, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pass, "--force"); err != nil {
		t.Fatalf("restore: %v\n%s", err, out)
	}
	if got, err := os.ReadFile(filepath.Join(dst, "tools", "claude", "bin", "claude")); err != nil || !bytes.Equal(got, tool) {
		t.Fatalf("the restore did not bring the installed tool back (%v)", err)
	}
	if _, err := os.Lstat(filepath.Join(dst, "tools", sessions.GitGuardDir)); !os.IsNotExist(err) {
		t.Fatalf("the restore wrote a Git guard the bundle does not carry (%v)", err)
	}
}

// A bundle written by 1.0.0 to 1.0.3 carries the Git guard, one full copy per hard link. It
// still verifies, and it still restores as it did: the guard's files come back under the
// tools, where the engine does not use them unless they are byte for byte its own binary
// (modules/sessions TestGitGuardRestoredFromAnOlderBackupIsNotUsed).
func TestDRBundleThatCarriesTheGitGuardStillVerifiesAndRestores(t *testing.T) {
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })
	clearSealerKeyEnv(t)
	src := t.TempDir()
	seedDataDir(t, src)
	guard, _ := guardedTools(t, src)
	pass := l3Passphrase(t)
	bundle := filepath.Join(t.TempDir(), "older.drbundle")

	prevSkip := drToolsSkip
	drToolsSkip = nil // a backup as 1.0.0 to 1.0.3 took it
	out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pass)
	drToolsSkip = prevSkip
	if err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	rel, err := filepath.Rel(filepath.Join(src, "tools"), guard)
	if err != nil {
		t.Fatal(err)
	}
	copies := 0
	for _, f := range toolsTree(t, bundleManifest(t, bundle)).Files {
		if strings.HasPrefix(f.Path, rel+"/") && strings.Contains(f.Path, "/bin/git") {
			copies++
		}
	}
	if copies != 4 {
		t.Fatalf("the older bundle carries %d copies of the guard, want the binary and its three hard links", copies)
	}

	if out, err := runDR(t, "verify", "--in", bundle, "--passphrase-file", pass); err != nil || !strings.Contains(out, "DR drill PASSED") {
		t.Fatalf("verify of a bundle with the guard: %v\n%s", err, out)
	}
	dst := t.TempDir()
	if out, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pass, "--force"); err != nil {
		t.Fatalf("restore of a bundle with the guard: %v\n%s", err, out)
	}
	want, err := os.ReadFile(filepath.Join(guard, "0123456789abcdef01234567", "bin", "git"))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(dst, "tools", rel, "0123456789abcdef01234567", "bin", "git")); err != nil || !bytes.Equal(got, want) {
		t.Fatalf("the restore of an older bundle did not write its guard back as it was (%v)", err)
	}
}
