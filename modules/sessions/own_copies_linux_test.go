// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// The copies a launch asks for are made in the child's temporary directory. On a host that gives no
// mounts the child starts without them and its run names no limit for it, since nothing is mounted
// read-only there either; any other failure starts nothing.
func TestALaunchsOwnCopiesAreMadeInItsTemporaryDirectory(t *testing.T) {
	confine.RequireLandlock(t, 0)
	folder, kept := t.TempDir(), t.TempDir()
	program := filepath.Join(kept, "program")
	if err := os.WriteFile(program, []byte("#!/bin/sh\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(program)
	if err != nil {
		t.Fatal(err)
	}
	file := confine.ReadFileOf(program, info)
	command := func(t *testing.T, own ...confine.OwnCopy) (*exec.Cmd, string, string, error) {
		t.Helper()
		spec := LaunchSpec{Program: "/bin/true", Dir: folder, Confinement: &confine.Policy{ReadWrite: []string{folder}, ReadOnly: []string{kept}}}
		spec.ConfinementMounts.Own = own
		cmd, env, state, release, err := (&procRunner{}).command(t.Context(), &spec)
		if err != nil {
			return nil, "", "", err
		}
		t.Cleanup(release)
		at := slices.IndexFunc(env, func(v EnvVar) bool { return v.Name == "TMPDIR" })
		if at < 0 {
			t.Fatal("the child has no TMPDIR")
		}
		return cmd, env[at].Value, state.Reason, nil
	}
	answer := func(t *testing.T, own error) {
		t.Helper()
		saved := wrapMounts
		wrapMounts = func(cmd *exec.Cmd, m confine.Mounts) error {
			if len(m.Own) > 0 {
				return own
			}
			return saved(cmd, m)
		}
		t.Cleanup(func() { wrapMounts = saved })
	}

	t.Run("made", func(t *testing.T) {
		requireSessionMounts(t)
		cmd, tmp, _, err := command(t, confine.OwnCopy{File: file})
		if err != nil {
			t.Fatal(err)
		}
		if layer, _ := coreconfine.CommandMounts(cmd); !slices.Equal(layer.Own, []confine.OwnCopy{{File: file, In: tmp}}) {
			t.Fatalf("the child's own copies are %+v, want %s made in %s", layer.Own, program, tmp)
		}
	})
	t.Run("a host without mounts", func(t *testing.T) {
		_, _, without, err := command(t)
		if err != nil {
			t.Fatal(err)
		}
		answer(t, fmt.Errorf("%w: simulated", confine.ErrMountsUnavailable))
		if _, _, reason, err := command(t, confine.OwnCopy{File: file}); err != nil || reason != without {
			t.Fatalf("reason %q (%v), want the child started and %q, as without copies", reason, err, without)
		}
	})
	t.Run("another failure", func(t *testing.T) {
		answer(t, errors.New("simulated"))
		if _, _, _, err := command(t, confine.OwnCopy{File: file}); err == nil || !strings.Contains(err.Error(), "copies of its own: simulated") {
			t.Fatalf("command = %v, want the launch refused", err)
		}
	})
}
