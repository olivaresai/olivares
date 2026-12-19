// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/dr"
)

// TestDRBackupLeavesOutKernelFSAndRuntimeFolders verifies that a store carrying a
// pre-upgrade folder on a kernel virtual filesystem (/proc) or a runtime/credential
// directory still backs up cleanly, verifies, includes ordinary folders, and lists
// the refused folders under not_included with their reasons.
func TestDRBackupLeavesOutKernelFSAndRuntimeFolders(t *testing.T) {
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })
	clearSealerKeyEnv(t)

	src := t.TempDir()
	seedDataDir(t, src)

	credDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(credDir, "api.token"), []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CREDENTIALS_DIRECTORY", credDir)

	team, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(team, "team.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	registerFolder(t, src, "legacy-proc", "/proc", "ro", nil)
	registerFolder(t, src, "legacy-creds", credDir, "ro", nil)
	registerFolder(t, src, "team-folder", team, "rw", nil)

	pf := passphraseFile(t)
	bundle := filepath.Join(t.TempDir(), "estate.drbundle")
	backup, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf)
	if err != nil {
		t.Fatalf("backup with refused folders failed: %v\n%s", err, backup)
	}

	if out, err := runDR(t, "verify", "--in", bundle, "--passphrase-file", pf); err != nil || !strings.Contains(out, "DR drill PASSED") {
		t.Fatalf("verify: %v\n%s", err, out)
	}

	m := bundleManifest(t, bundle)
	carriedTeam := false
	for _, tr := range m.Trees {
		if tr.Kind == dr.TreeKindFolder && (tr.Name == "legacy-proc" || tr.Name == "legacy-creds") {
			t.Fatalf("bundle carried refused folder %s: %+v", tr.Name, tr)
		}
		if tr.Kind == dr.TreeKindFolder && tr.Name == "team-folder" {
			carriedTeam = true
		}
	}
	if !carriedTeam {
		t.Fatalf("bundle did not carry ordinary folder team-folder: %+v", m.Trees)
	}

	var sawProc, sawCreds bool
	for _, n := range m.NotIncluded {
		if n.Kind != dr.TreeKindFolder {
			continue
		}
		switch n.Name {
		case "legacy-proc":
			sawProc = n.Path == "/proc" && strings.Contains(n.Reason, "kernel") && strings.Contains(n.Reason, "the backup did not pack")
		case "legacy-creds":
			sawCreds = n.Path == credDir && strings.Contains(n.Reason, "credential") && strings.Contains(n.Reason, "the backup did not pack")
		}
	}
	if !sawProc || !sawCreds {
		t.Fatalf("manifest not_included missing refused folders (proc=%v creds=%v): %+v", sawProc, sawCreds, m.NotIncluded)
	}
}

// TestDRBackupKeepsMyFilesBehindSymlinkAndFolderHoldingTMPDIR verifies that the backup
// does not drop ordinary folders or "My files" folders when (a) the data directory sits
// behind a symlink and "My files" is registered at its real path, or (b) the backup
// process's TMPDIR, CLI config directory, or passphrase file sits inside a registered folder.
func TestDRBackupKeepsMyFilesBehindSymlinkAndFolderHoldingTMPDIR(t *testing.T) {
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })
	clearSealerKeyEnv(t)

	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	realData := filepath.Join(base, "disk2", "data")
	if err := os.MkdirAll(realData, 0o700); err != nil {
		t.Fatal(err)
	}
	seedDataDir(t, realData)
	linkData := filepath.Join(base, "data-link")
	if err := os.Symlink(realData, linkData); err != nil {
		t.Fatal(err)
	}

	// Scenario (a): "My files" registered at its real canonical path under the symlinked data dir.
	myFiles := filepath.Join(realData, personalFilesDirName, "tenant-a", "user-ana")
	if err := os.MkdirAll(myFiles, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(myFiles, "diary.txt"), []byte("ana-diary\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	registerFolder(t, realData, "ana-my-files", myFiles, "rw", nil)

	// Scenario (b1): registered folder containing the backup process's TMPDIR.
	tmpParent := filepath.Join(base, "big-volume")
	tmpSub := filepath.Join(tmpParent, "scratch")
	if err := os.MkdirAll(tmpSub, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpParent, "keep.txt"), []byte("keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	registerFolder(t, realData, "tmp-parent", tmpParent, "rw", nil)
	t.Setenv("TMPDIR", tmpSub)

	// Scenario (b2): registered home folder containing the CLI account's config directory.
	homeDir := filepath.Join(base, "op-home")
	xdgDir := filepath.Join(homeDir, ".config")
	if err := os.MkdirAll(filepath.Join(xdgDir, "olivares"), 0o700); err != nil {
		t.Fatal(err)
	}
	registerFolder(t, realData, "op-home", homeDir, "rw", nil)
	t.Setenv("XDG_CONFIG_HOME", xdgDir)

	// Scenario (b3): registered folder containing a passphrase file env var set for the backup job.
	passDir := filepath.Join(base, "backup-job-dir")
	if err := os.MkdirAll(passDir, 0o700); err != nil {
		t.Fatal(err)
	}
	jobPass := filepath.Join(passDir, "pass.txt")
	if err := os.WriteFile(jobPass, []byte("backup-job-passphrase-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	registerFolder(t, realData, "pass-dir", passDir, "rw", nil)
	t.Setenv("OLIVARES_DR_PASSPHRASE_FILE", jobPass)

	pf := passphraseFile(t)
	bundle := filepath.Join(base, "estate.drbundle")
	backup, err := runDR(t, "backup", "--data-dir", linkData, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf)
	if err != nil {
		t.Fatalf("backup: %v\n%s", err, backup)
	}
	m := bundleManifest(t, bundle)
	carried := map[string]bool{}
	for _, tr := range m.Trees {
		if tr.Kind == dr.TreeKindFolder {
			carried[tr.Name] = true
		}
	}
	for _, want := range []string{"ana-my-files", "tmp-parent", "op-home", "pass-dir"} {
		if !carried[want] {
			t.Errorf("folder %q was dropped from backup! trees=%+v not_included=%+v", want, m.Trees, m.NotIncluded)
		}
	}
	if t.Failed() {
		return
	}
	if out, err := runDR(t, "verify", "--in", bundle, "--passphrase-file", pf); err != nil || !strings.Contains(out, "DR drill PASSED") {
		t.Fatalf("verify: %v\n%s", err, out)
	}
	if err := os.Remove(filepath.Join(myFiles, "diary.txt")); err != nil {
		t.Fatal(err)
	}
	if out, err := runDR(t, "restore", "--in", bundle, "--data-dir", realData, "--engine", "sqlite", "--passphrase-file", pf, "--force", "--operator", "test-op", "--reason", "verify-symlink-restore"); err != nil {
		t.Fatalf("restore: %v\n%s", err, out)
	}
	got, err := os.ReadFile(filepath.Join(myFiles, "diary.txt"))
	if err != nil || string(got) != "ana-diary\n" {
		t.Fatalf("restored diary.txt = (%q, %v), want (%q, nil)", string(got), err, "ana-diary\n")
	}
}
