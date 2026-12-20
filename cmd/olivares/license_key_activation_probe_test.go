// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// The activation's exec probe runs as root under the data directory: it must refuse an
// ota directory that is a symbolic link or writable by others, and a data directory
// writable by its group, instead of creating and executing a file there.
func TestActivationExecProbeRefusesAnUnsafeDirectory(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the probe runs on Linux only")
	}
	oldContainer, oldPod := inContainer, inPod
	t.Cleanup(func() { inContainer, inPod = oldContainer, oldPod })
	inContainer, inPod = func() bool { return false }, func() bool { return false }
	t.Run("symlinked ota directory", func(t *testing.T) {
		base := t.TempDir()
		if err := os.Symlink(t.TempDir(), filepath.Join(base, appliedDirName)); err != nil {
			t.Fatal(err)
		}
		if err := probeVolumeExec(base); err == nil {
			t.Fatal("probeVolumeExec followed a symlinked ota directory; want a refusal")
		}
	})
	t.Run("world-writable ota directory", func(t *testing.T) {
		base := t.TempDir()
		ota := filepath.Join(base, appliedDirName)
		if err := os.Mkdir(ota, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(ota, 0o777); err != nil {
			t.Fatal(err)
		}
		if err := probeVolumeExec(base); err == nil {
			t.Fatal("probeVolumeExec accepted a world-writable ota directory; want a refusal")
		}
	})
	t.Run("group-writable data directory", func(t *testing.T) {
		base := t.TempDir()
		if err := os.Chmod(base, 0o770); err != nil {
			t.Fatal(err)
		}
		if err := probeVolumeExec(base); err == nil {
			t.Fatal("probeVolumeExec accepted a group-writable data directory; want a refusal")
		}
	})
}
