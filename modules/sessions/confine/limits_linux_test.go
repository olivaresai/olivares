// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/runtime/plugjail"

	"golang.org/x/sys/unix"
)

// A session reads the system's files by default; a server plugin reads only the files it is granted.
// The same program asks for the same file as each of them, started on the host as they are. The first
// run, with no policy, shows that nothing else keeps it from the file.
func TestSessionAndSDKChildrenHaveDifferentDefaultReadPolicy(t *testing.T) {
	requireLandlock(t)
	if os.Geteuid() == 0 {
		t.Skip("fixture requires an unprivileged engine")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	image, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	scratch := t.TempDir()
	program := filepath.Join(scratch, "probe")
	if err := os.WriteFile(program, image, 0o755); err != nil {
		t.Fatal(err)
	}
	// Every host has it, every account may read it, and neither policy below names it.
	const marker = "/etc/passwd"
	answer := func(cmd *exec.Cmd) string {
		t.Helper()
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("child: %v: %s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if got := answer(exec.CommandContext(t.Context(), program, "__owned_policy_probe", marker)); got != "read-ok" {
		t.Fatalf("unrestricted same-child DAC control = %q", got)
	}
	session, state, err := Command(t.Context(), Policy{ReadWrite: []string{scratch}}, program, "__owned_policy_probe", marker)
	if err != nil {
		t.Fatal(err)
	}
	if state.Mode != ModeLandlock {
		t.Fatalf("SESSION state = %v, want it confined", state)
	}
	if got := answer(session); got != "read-ok" {
		t.Fatalf("SESSION marker = %q, want read-ok", got)
	}
	sdk := exec.CommandContext(t.Context(), program, "__owned_policy_probe", marker)
	c := plugjail.Default("policy-difference")
	c.WritableScratch = scratch
	_, cleanup, err := plugjail.Apply(sdk, c)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	defer plugjail.CloseSpawnFD(sdk)
	if got := answer(sdk); got != "read-denied" {
		t.Fatalf("SDK marker = %q, want read-denied", got)
	}
}

// Ordinary confinement starts a session with the host's root and user-manager isolation.
func TestSessionStartsWithTheHostRoot(t *testing.T) {
	requireLandlock(t)
	cmd, state, err := Command(t.Context(), Policy{ReadWrite: []string{t.TempDir()}},
		"/bin/sh", "-c", "printf session-started")
	if err != nil {
		t.Fatal(err)
	}
	if state.Mode != ModeLandlock {
		t.Fatalf("state = %v", state)
	}
	if UserBusExposed(cmd) {
		t.Fatal("host user manager is not isolated")
	}
	out, err := cmd.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "session-started" {
		t.Fatalf("confined session: %v: %s", err, out)
	}
}

// limitOf reads one "Max ..." row of /proc/self/limits output: the soft value.
func limitOf(t *testing.T, out, name string) string {
	t.Helper()
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		if line := sc.Text(); strings.HasPrefix(line, name) {
			return strings.Fields(strings.TrimPrefix(line, name))[0]
		}
	}
	t.Fatalf("no %q row in:\n%s", name, out)
	return ""
}

// A session process runs lower than the engine, cannot write a core dump and may
// not write a file larger than 64 GiB. Everything it starts inherits that. Its
// memory is not limited: race and sanitizer builds reserve terabytes.
func TestConfinedChildRunsWithTheSessionLimits(t *testing.T) {
	requireLandlock(t)
	f := newFixture(t)
	out := run(t, Policy{ReadWrite: []string{f.folder}, Protect: []string{f.data}}, f.folder,
		`cat /proc/self/limits; echo "nice=$(awk '{print $19}' /proc/self/stat)"`)

	if got := limitOf(t, out, "Max core file size"); got != "0" {
		t.Errorf("core file size = %s, want 0", got)
	}
	if got := limitOf(t, out, "Max file size"); got != "68719476736" {
		t.Errorf("file size = %s, want 68719476736 (64 GiB)", got)
	}
	if got := limitOf(t, out, "Max data size"); got != "unlimited" {
		t.Errorf("data size = %s, want unlimited (a race or sanitizer build reserves terabytes)", got)
	}
	prio, err := unix.Getpriority(unix.PRIO_PROCESS, 0)
	if err != nil {
		t.Fatal(err)
	}
	wantNice := min(20-prio+10, 19)
	if !strings.Contains(out, "nice="+strconv.Itoa(wantNice)+"\n") {
		t.Errorf("session nice: want %d in\n%s", wantNice, out)
	}
}
