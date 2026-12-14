// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// An activation whose exec probe refused tells the person the probe's own reason, under that
// reason's code, with that reason's remedy: a noexec mount, a symbolic link, a directory
// writable by its group or others, a directory of another account, and a volume the probe
// could not look at are five answers, not one.
func TestActivationAnswersEachProbeRefusalWithItsOwnRemedy(t *testing.T) {
	outcome := func(t *testing.T, err error, wantCode string, wantText ...string) {
		t.Helper()
		if err == nil {
			t.Fatal("the probe accepted the directory; want a refusal")
		}
		code, message := activationProbeOutcome(err)
		if code != wantCode {
			t.Errorf("code = %q (%v), want %q", code, err, wantCode)
		}
		for _, want := range wantText {
			if !strings.Contains(message, want) {
				t.Errorf("message %q does not say %q", message, want)
			}
		}
		if wantCode != errOTAVolumeNoexec.Error() && strings.Contains(message, "noexec") {
			t.Errorf("a %s refusal is answered with the noexec remedy: %q", wantCode, message)
		}
	}

	t.Run("noexec mount", func(t *testing.T) {
		outcome(t, noexecRefusal(unix.Statfs_t{Flags: stNoexec}, "/data/ota"), "ota_volume_noexec", "noexec", "Remount without noexec")
	})
	t.Run("symbolic link", func(t *testing.T) {
		base := t.TempDir()
		if err := os.Symlink(t.TempDir(), filepath.Join(base, appliedDirName)); err != nil {
			t.Fatal(err)
		}
		outcome(t, probeVolumeExec(base), "ota_volume_unsafe", "symbolic link is refused", "remove it")
	})
	t.Run("group-writable data directory", func(t *testing.T) {
		base := t.TempDir()
		if err := os.Chmod(base, 0o770); err != nil {
			t.Fatal(err)
		}
		outcome(t, probeVolumeExec(base), "ota_volume_unsafe", "writable by its group or by others", "chmod go-w "+base)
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
		outcome(t, probeVolumeExec(base), "ota_volume_unsafe", "chmod go-w "+ota)
	})
	t.Run("another account's directory", func(t *testing.T) {
		// Judged from its mode and owner: a test cannot give a directory away without root.
		server := func() (uint32, bool) { return 998, true }
		err := probeDirectoryRefusal(0o40750, 4242, 1000, server, "/var/lib/olivares")
		outcome(t, err, "ota_volume_unsafe", "user id 4242", "chown olivares /var/lib/olivares")
		for _, owner := range []uint32{0, 1000, 998} {
			if err := probeDirectoryRefusal(0o40750, owner, 1000, server, "/var/lib/olivares"); err != nil {
				t.Errorf("a directory of user id %d (root, this account or the server's) was refused: %v", owner, err)
			}
		}
	})
	t.Run("a volume it could not look at", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "not-a-directory")
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		err := probeVolumeExec(file)
		if errors.Is(err, errOTAVolumeNoexec) || errors.Is(err, errOTAVolumeUnsafe) {
			t.Fatalf("a data directory that is a file was refused as %v", err)
		}
		outcome(t, err, "ota_volume_unchecked", "could not be checked", file)
	})
}
