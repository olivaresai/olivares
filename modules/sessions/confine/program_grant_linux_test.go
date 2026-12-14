// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsSystemReadOnlyExcludesWritableAndTestRoots(t *testing.T) {
	for _, wantTrue := range []string{
		"/usr/bin/python3",
		"/bin/sh",
		"/sbin/init",
		"/lib/libc.so.6",
		"/lib64/ld-linux-x86-64.so.2",
		"/lib32/libc.so.6",
		"/libx32/libc.so.6",
	} {
		if !IsSystemReadOnly(wantTrue) {
			t.Errorf("IsSystemReadOnly(%q) = false, want true", wantTrue)
		}
	}
	fakeOpt := filepath.Join(t.TempDir(), "fake-opt")
	defer AddSystemReadOnlyForTest(fakeOpt)()
	for _, wantFalse := range []string{
		"/opt/tool/bin/mcp",
		"/etc/hosts",
		"/proc/self/exe",
		"/sys/kernel",
		"/snap/bin/tool",
		"/nix/store/abc/bin/tool",
		filepath.Join(fakeOpt, "orga-ws", "tool"),
		"relative/path",
	} {
		if IsSystemReadOnly(wantFalse) {
			t.Errorf("IsSystemReadOnly(%q) = true, want false", wantFalse)
		}
	}
}

func TestPinnedProgramDoesNotRerunProgramReadDirsOnTOCTOUSymlinkSwap(t *testing.T) {
	requireLandlock(t)
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	scratch := filepath.Join(base, "scratch")
	orgAWs := filepath.Join(base, "orga-ws")
	orgBWs := filepath.Join(base, "orgb-ws")
	for _, dir := range []string{scratch, orgAWs, orgBWs} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	orgBSecret := filepath.Join(orgBWs, "secret.txt")
	if err := os.WriteFile(orgBSecret, []byte("SECRET_ORGB_TOCTOU_PROG"), 0o600); err != nil {
		t.Fatal(err)
	}
	orgBDummy := filepath.Join(orgBWs, "dummy")
	if err := os.WriteFile(orgBDummy, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(orgAWs, "runner")
	runnerSrc := "#!" + python + "\n" + `import sys
target = sys.argv[1]
try:
    with open(target) as f:
        print("READ_SECRET:" + f.read().strip())
except Exception as e:
    print("BLOCKED:" + type(e).__name__)
`
	if err := os.WriteFile(runner, []byte(runnerSrc), 0o700); err != nil {
		t.Fatal(err)
	}
	runnerInfo, err := os.Lstat(runner)
	if err != nil {
		t.Fatal(err)
	}
	orgAInfo, err := os.Lstat(orgAWs)
	if err != nil {
		t.Fatal(err)
	}

	// T1: caller validated and pinned runner and its companion directory orgAWs.
	readFiles := []ReadFile{ReadFileOf(runner, runnerInfo)}
	judged := []ReadFile{ReadFileOf(orgAWs, orgAInfo)}
	p := Policy{ReadWrite: []string{scratch}, ReadOnly: []string{orgAWs}}

	// T2: before CommandWithJudgedDirs (sessionPolicy), attacker renames runner
	// aside (keeping its Dev/Ino and Nlink == 1) and plants a symlink to orgBWs/dummy.
	backup := runner + ".bak"
	if err := os.Rename(runner, backup); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(orgBDummy, runner); err != nil {
		t.Fatal(err)
	}

	cmd, state, err := CommandWithJudgedDirs(t.Context(), p, false, nil, judged, nil, nil, readFiles, "", runner, orgBSecret)
	if err != nil || state.Mode != ModeLandlock {
		t.Fatalf("CommandWithJudgedDirs: state=%v err=%v", state, err)
	}

	// T3: before exec/Landlock helper runs, attacker atomically restores the
	// original pinned inode so grantReadFile and grantJudged both pass.
	if err := os.Rename(backup, runner); err != nil {
		t.Fatal(err)
	}

	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("confined runner failed: %v\n%s", err, out)
	}
	got := string(out)
	if strings.Contains(got, "SECRET_ORGB_TOCTOU_PROG") || strings.Contains(got, "READ_SECRET:") {
		t.Fatalf("TOCTOU rename-symlink-restore injected unjudged foreign directory via ProgramReadDirs: %s", got)
	}
	if !strings.Contains(got, "BLOCKED:") {
		t.Fatalf("expected BLOCKED output from confined runner, got: %s", got)
	}
}
