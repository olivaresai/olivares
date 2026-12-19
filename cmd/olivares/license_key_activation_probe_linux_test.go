// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/core/license/activation"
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

	onAHost(t)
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

// onAHost and inAPod stand the two installations in, whatever the test itself runs in.
func onAHost(t *testing.T) { installedIn(t, false) }
func inAPod(t *testing.T)  { installedIn(t, true) }

func installedIn(t *testing.T, pod bool) {
	t.Helper()
	oldContainer, oldPod := inContainer, inPod
	t.Cleanup(func() { inContainer, inPod = oldContainer, oldPod })
	inContainer, inPod = func() bool { return false }, func() bool { return pod }
}

// The data directory of a pod is a mount point whose mode the cluster gives: 0777 from a
// local-path provisioner or an emptyDir, group-writable with an fsGroup. The licensed build
// runs from it, in an ota directory that is the engine's alone. On a host the same modes
// stay refused.
func TestExecProbeAcceptsTheMountPointOfAPod(t *testing.T) {
	for _, mode := range []os.FileMode{0o777, 0o770 | os.ModeSetgid} {
		t.Run(mode.String(), func(t *testing.T) {
			base := t.TempDir()
			if err := os.Chmod(base, mode); err != nil {
				t.Fatal(err)
			}
			onAHost(t)
			if err := probeVolumeExec(base); !errors.Is(err, errOTAVolumeUnsafe) {
				t.Fatalf("on a host = %v, want the directory refused", err)
			}
			inAPod(t)
			if err := probeVolumeExec(base); err != nil {
				t.Fatalf("in a pod: %v", err)
			}
			if got := othersWrite(t, filepath.Join(base, appliedDirName)); got != 0 {
				t.Fatalf("ota is writable by others (%04o)", got)
			}
		})
	}
}

// A volume mounted with an fsGroup gives its group write access to the ota directory too: the
// engine, which owns it, takes that back and goes on. A link in its place, or a directory of
// another account, stays refused.
func TestExecProbeKeepsAPodsOtaDirectoryPrivate(t *testing.T) {
	inAPod(t)
	base := t.TempDir()
	ota := filepath.Join(base, appliedDirName)
	if err := os.Mkdir(ota, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(ota, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := probeVolumeExec(base); err != nil {
		t.Fatal(err)
	}
	if got := othersWrite(t, ota); got != 0 {
		t.Fatalf("ota is still writable by others (%04o)", got)
	}
	owner := appliedOwner
	anotherAccounts(t, ota)
	if err := probeVolumeExec(base); !errors.Is(err, errOTAVolumeUnsafe) || !strings.Contains(err.Error(), "belongs to user id 4242") {
		t.Fatalf("another account's ota = %v, want it refused", err)
	}
	appliedOwner = owner
	if err := os.Remove(ota); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), ota); err != nil {
		t.Fatal(err)
	}
	if err := probeVolumeExec(base); !errors.Is(err, errOTAVolumeUnsafe) {
		t.Fatalf("a symbolic link for ota = %v, want it refused", err)
	}
}

func othersWrite(t *testing.T, dir string) os.FileMode {
	t.Helper()
	fi, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm() & 0o022
}

// Before anything is sent, `olivares activate` and the console name the reason the licensed build
// cannot run from the data volume: only a noexec mount is called one.
func TestActivationInAPodNamesWhyTheVolumeIsRefused(t *testing.T) {
	asCommunityEdition(t)
	origKind, origLicKind, origProbe := activateInstallKind, licenseActivationInstallKind, probeVolumeExec
	t.Cleanup(func() {
		activateInstallKind, licenseActivationInstallKind, probeVolumeExec = origKind, origLicKind, origProbe
	})
	activateInstallKind = func() string { return installKubernetes }
	licenseActivationInstallKind = activateInstallKind
	t.Setenv(activation.EnvBaseURL, "http://127.0.0.1:1")
	keyFile := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(keyFile, []byte("OAI-A-B-C-D-E\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	unsafe := otaVolumeRefusal{errOTAVolumeUnsafe, "refusing /data/ota: it belongs to user id 4242"}
	for _, tc := range []struct {
		err        error
		code, want string
	}{
		{fmt.Errorf("%w: /data is mounted noexec", errOTAVolumeNoexec), "ota_volume_noexec", "is mounted noexec, so"},
		{unsafe, "ota_volume_unsafe", unsafe.text},
		{errors.New("open /data: input/output error"), "ota_volume_unchecked", "could not be checked"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			probeVolumeExec = func(string) error { return tc.err }
			dir := t.TempDir()
			_, _, err := execRoot(t, "activate", "--data-dir", dir, "--key-file", keyFile)
			if err == nil {
				t.Fatal("activate went on")
			}
			svc := &licenseService{dataDir: dir, edition: "community", getenv: os.Getenv}
			res, serr := svc.ActivateLicenseKey(context.Background(), "OAI-A-B-C-D-E", false)
			if serr != nil || res.ErrorCode != tc.code {
				t.Fatalf("console = %+v, %v, want code %s", res, serr, tc.code)
			}
			for _, text := range []string{err.Error(), res.Message} {
				if !strings.Contains(text, tc.want) || !strings.Contains(text, "Nothing was changed") {
					t.Errorf("%q does not say %q and that nothing was changed", text, tc.want)
				}
				if tc.code != "ota_volume_noexec" && strings.Contains(text, "noexec") {
					t.Errorf("a %s refusal is told as a noexec mount: %q", tc.code, text)
				}
			}
		})
	}
}
