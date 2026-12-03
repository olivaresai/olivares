// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// AppArmor attaches a profile by path, so a profile that grants `userns` to a path an ordinary
// account can write grants it to whatever that account puts there, which is what the host's
// restriction keeps from it. The installer and doctor offer the root command only for a
// binary root alone can change: never for one in a directory its user owns (the no-root
// install's ~/.local/bin), and for one in a directory only root can write.
func TestAppArmorStepIsOfferedOnlyForAPathRootAloneCanChange(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	restricted := func(string) ([]byte, error) { return []byte("1\n"), nil }

	// A directory the test's account owns (or, run as root, under the world-writable /tmp).
	owned := filepath.Join(t.TempDir(), "bin")
	if err := os.Mkdir(owned, 0o755); err != nil {
		t.Fatal(err)
	}
	userBinary := filepath.Join(owned, "olivares")
	if err := os.WriteFile(userBinary, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{userBinary, filepath.Join(owned, "not-there-yet")} {
		if err := rootAlonePath(path); err == nil {
			t.Fatalf("%s: a path its user can change is taken for root's alone", path)
		}
		var stderr bytes.Buffer
		cmd := exec.Command(sh, "../../scripts/install.sh", "--apparmor-step", path)
		cmd.Stderr = &stderr
		if out, err := cmd.Output(); err == nil || len(out) != 0 || !strings.Contains(stderr.String(), "no AppArmor profile is offered for") {
			t.Errorf("%s: install.sh --apparmor-step: err %v, printed %q, said %q", path, err, out, stderr.String())
		}
		remedy := apparmorUsernsRemedy(restricted, path, rootAlonePath)
		if strings.Contains(remedy, "apparmor_parser") || strings.Contains(remedy, "sudo tee") ||
			!strings.Contains(remedy, ".deb") || !strings.Contains(remedy, "/usr/local/bin") || !strings.Contains(remedy, "No AppArmor profile is offered for "+path) {
			t.Errorf("%s: doctor's remediation for a binary its user can change:\n%s", path, remedy)
		}
	}
	// A link from such a directory to root's own one: the directory it resolves to decides,
	// and the profile names the resolved path.
	if err := rootAlonePath("/usr/local/bin/olivares"); err != nil {
		t.Skipf("this host's /usr/local/bin is not root's alone: %v", err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink("/usr/local/bin", link); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(sh, "../../scripts/install.sh", "--apparmor-step", filepath.Join(link, "olivares")).Output(); err != nil ||
		!strings.Contains(string(out), `"/usr/local/bin/olivares"`) {
		t.Errorf("a link to /usr/local/bin: install.sh --apparmor-step: err %v, printed %q", err, out)
	}

	// The directory only root can write: the command, as the installer prints it.
	const rooted = "/usr/local/bin/olivares"
	step, err := apparmorUsernsStep(rooted)
	if err != nil {
		t.Fatal(err)
	}
	if remedy := apparmorUsernsRemedy(restricted, rooted, rootAlonePath); !strings.Contains(remedy, step) {
		t.Errorf("a binary only root can change: doctor does not name its root command:\n%s", remedy)
	}
	if out, err := exec.Command(sh, "../../scripts/install.sh", "--apparmor-step", rooted).Output(); err != nil || strings.TrimSuffix(string(out), "\n") != step {
		t.Errorf("a binary only root can change: install.sh --apparmor-step: err %v, printed %q", err, out)
	}
	// A world-writable directory is no one's alone, root's included.
	if err := rootAlonePath("/tmp/olivares"); err == nil {
		t.Error("/tmp/olivares is taken for root's alone")
	}
}

// An access control list that cannot be read is not taken for none: the directory is named and no
// root command is offered. No such attribute, or a filesystem without them, is none.
func TestAnAccessControlListThatCannotBeReadOffersNoStep(t *testing.T) {
	if err := rootAlonePath("/usr/local/bin/olivares"); err != nil {
		t.Skipf("this host's /usr/local/bin is not root's alone: %v", err)
	}
	read := aclAccess
	t.Cleanup(func() { aclAccess = read })
	restricted := func(string) ([]byte, error) { return []byte("1\n"), nil }
	for _, c := range []struct {
		name  string
		err   error
		offer bool
	}{
		{"no attribute", unix.ENODATA, true},
		{"a filesystem without access control lists", unix.ENOTSUP, true},
		{"a read that fails", unix.EIO, false},
		{"a read refused", unix.EACCES, false},
	} {
		aclAccess = func(path string) (int, error) {
			if path == "/usr/local/bin" {
				return 0, c.err
			}
			return read(path)
		}
		err := rootAlonePath("/usr/local/bin/olivares")
		remedy := apparmorUsernsRemedy(restricted, "/usr/local/bin/olivares", rootAlonePath)
		offered := strings.Contains(remedy, "apparmor_parser")
		if c.offer {
			if err != nil || !offered {
				t.Errorf("%s: %v, remediation:\n%s", c.name, err, remedy)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), "/usr/local/bin: its access control list cannot be read") {
			t.Errorf("%s: rootAlonePath says %v, want /usr/local/bin named as unreadable", c.name, err)
		}
		if offered || !strings.Contains(remedy, "/usr/local/bin: its access control list cannot be read") {
			t.Errorf("%s: the remediation offers the command or does not name the directory:\n%s", c.name, remedy)
		}
	}
	aclAccess = func(path string) (int, error) {
		if path == "/usr/local/bin" {
			return 44, nil
		}
		return read(path)
	}
	if err := rootAlonePath("/usr/local/bin/olivares"); err == nil || !strings.Contains(err.Error(), "/usr/local/bin carries an access control list") {
		t.Errorf("a directory with an access control list: %v", err)
	}
}
