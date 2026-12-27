// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
)

// Every builder of a confined child passes on what the child runs without on a host that refuses the
// read-only mounts. The answer is final for a process, so the test makes it in one of its own.
func TestAChildOnAHostThatRefusesTheMountsSaysWhatItLacks(t *testing.T) {
	requireLandlock(t)
	if os.Getenv(refusedMountsEnv) == "" {
		if err := coreconfine.MountsUnavailable(); err != nil {
			t.Skip(err)
		}
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v")
		cmd.Env = append(os.Environ(), refusedMountsEnv+"=1")
		if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "--- PASS: "+t.Name()) {
			t.Fatalf("%v:\n%s", err, out)
		}
		return
	}
	if err := CheckRestReadOnly(t.TempDir()); err == nil {
		t.Fatal("the check succeeded")
	}
	dir := t.TempDir()
	folder, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer folder.Close()
	p := Policy{ReadWrite: []string{dir}}
	for name, build := range map[string]func() (*exec.Cmd, State, error){
		"CommandWithTruncateProtection": func() (*exec.Cmd, State, error) {
			return CommandWithTruncateProtection(t.Context(), p, false, "/bin/true")
		},
		"CommandWithJudgedDirs": func() (*exec.Cmd, State, error) {
			return CommandWithJudgedDirs(t.Context(), p, false, folder, nil, nil, nil, nil, "", "/bin/true")
		},
		"EngineCommandInFolder": func() (*exec.Cmd, State, error) {
			return EngineCommandInFolder(t.Context(), p, folder, "/bin/true")
		},
	} {
		if _, state, err := build(); err != nil || !strings.Contains(state.Reason, "make the mount namespace private: permission denied") {
			t.Errorf("%s = %v, its child says %q, want the refused mounts", name, err, state.Reason)
		}
	}
	// The engine's own git goes on running on such a host, held to its paths by Landlock alone.
	other := t.TempDir()
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", `echo x > in || exit 3; echo x > "$OTHER/out" && exit 4; exit 0`)
	if err := EngineCommand(cmd, p, false); err != nil {
		t.Fatalf("the engine's git on a host that refuses the mounts = %v, want it held by Landlock alone", err)
	}
	cmd.Dir, cmd.Env = dir, append(os.Environ(), "OTHER="+other)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("the engine's git on a host that refuses the mounts = %v (3: it cannot write its own directory, 4: it writes another):\n%s", err, out)
	}
}
