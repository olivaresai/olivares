// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/dataowner"
)

// writerCLI runs the CLI and returns its exit code and everything it said, the error it
// returned included (a refusal is that error).
func writerCLI(t *testing.T, args ...string) (int, string) {
	t.Helper()
	code, stdout, stderr, err := runCLIExit(t, args...)
	out := stdout + stderr
	if err != nil {
		out += "\n" + err.Error()
	}
	return code, out
}

// engineAccountHost makes this process act as root over dir, which the engine's
// account 64042:64043 owns, and records every entry given away.
func engineAccountHost(t *testing.T, dir string) map[string][2]int {
	t.Helper()
	given := map[string][2]int{}
	t.Cleanup(dataowner.SetTestHost(dataowner.Host{
		AsRoot: func() bool { return true },
		DirOwner: func(d string) (int, int, error) {
			if _, err := os.Stat(d); err != nil {
				return 0, 0, err
			}
			if d != dir {
				t.Errorf("the account was read from %s, not the data directory %s", d, dir)
			}
			return 64042, 64043, nil
		},
		Give: func(root *os.Root, name string, uid, gid int) error {
			if _, err := root.Lstat(name); err != nil {
				return err
			}
			given[filepath.Join(root.Name(), name)] = [2]int{uid, gid}
			return nil
		},
		// What a command gives while it writes is given by descriptor, still under its staging
		// name ".<name>.tmp-*": it is recorded under the name it takes.
		GiveFile: func(f *os.File, uid, gid int) error {
			d, base := filepath.Split(f.Name())
			if staged := stagedName.FindStringSubmatch(base); staged != nil {
				base = staged[1]
			}
			given[filepath.Join(d, base)] = [2]int{uid, gid}
			return nil
		},
	}))
	return given
}

// assertGivenExactlyTheNew fails unless every entry of dir that is not in before was
// given to 64042:64043, and no entry of before was given.
func assertGivenExactlyTheNew(t *testing.T, what, dir string, before map[[2]uint64]string, given map[string][2]int) {
	t.Helper()
	created := 0
	for id, path := range estateFiles(t, dir) {
		_, existed := before[id]
		owner, gave := given[path]
		switch {
		case existed && gave:
			t.Errorf("%s: %s was there before and was given away", what, path)
		case !existed && !gave:
			t.Errorf("%s: %s was written by root and left to root: the engine cannot open it", what, path)
		case gave && owner != [2]int{64042, 64043}:
			t.Errorf("%s: %s was given to %v, want the data directory's account 64042:64043", what, path, owner)
		}
		if !existed {
			created++
		}
	}
	if created == 0 {
		t.Fatalf("%s wrote nothing new in the data directory", what)
	}
}

// TestLicenseWritersAsRootGiveTheEngineItsFiles: the 1.0 release notes run
// «Activate the license» as root. `license trust set` and `license install` run by root
// wrote license-trust.json, license.key and public/license.changed as root:root 0600,
// and the engine (User=olivares) could read none of them: it kept Community. Each file
// they write now belongs to the account that owns the data directory, with the mode the
// command gives it; what was there before keeps its owner.
func TestLicenseWritersAsRootGiveTheEngineItsFiles(t *testing.T) {
	t.Setenv("OLIVARES_LICENSE", "")
	t.Setenv("OLIVARES_LICENSE_PATH", "")
	dir := t.TempDir()
	// The package's install record: root's, beside the engine's files, on purpose.
	if err := os.WriteFile(filepath.Join(dir, "install-manifest.json"), []byte("{}\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	given := engineAccountHost(t, dir)
	pub, priv := trustTestKey(0xC3)

	before := estateFiles(t, dir)
	code, _, out := trustCLI(t, "license", "trust", "set", "--data-dir", dir, "--public-key", base64.StdEncoding.EncodeToString(pub), "--state", "current", "--epoch", "1")
	if code != exitcode.OK {
		t.Fatalf("trust set as root: %d %s", code, out)
	}
	assertGivenExactlyTheNew(t, "license trust set", dir, before, given)

	src := filepath.Join(t.TempDir(), "customer.license")
	if err := os.WriteFile(src, []byte(trustTestCredential(t, priv, "dep_root", 1, time.Now())), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, round := range []string{"install", "install over the installed one"} {
		before = estateFiles(t, dir)
		clear(given)
		code, _, out = trustCLI(t, "license", "install", src, "--data-dir", dir)
		if code != exitcode.OK {
			t.Fatalf("%s as root: %d %s", round, code, out)
		}
		assertGivenExactlyTheNew(t, "license "+round, dir, before, given)
		if !strings.Contains(out, "now belong to uid 64042, gid 64043") {
			t.Errorf("%s does not say whose its files now are:\n%s", round, out)
		}
		info, err := os.Stat(licenseDataDirPath(dir))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("%s: license.key mode %v, want 0600", round, info.Mode().Perm())
		}
	}
	if _, gave := given[filepath.Join(dir, "install-manifest.json")]; gave {
		t.Error("root's install record was given to the engine's account")
	}
}

// TestLicenseWritersAsAnotherAccountAreRefused: an account other than root and the
// data directory's own cannot give files away, and the engine could not read what it
// would write. Each writer refuses before anything changes, with the two commands
// that work.
func TestLicenseWritersAsAnotherAccountAreRefused(t *testing.T) {
	t.Setenv("OLIVARES_LICENSE", "")
	t.Setenv("OLIVARES_LICENSE_PATH", "")
	dir := t.TempDir()
	t.Cleanup(dataowner.SetTestHost(dataowner.Host{
		AsRoot:   func() bool { return false },
		DirOwner: func(string) (int, int, error) { return 64042, 64043, nil },
	}))
	pub, priv := trustTestKey(0xC4)
	src := filepath.Join(t.TempDir(), "customer.license")
	if err := os.WriteFile(src, []byte(trustTestCredential(t, priv, "dep_other", 1, time.Now())), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		command string
		args    []string
	}{
		{"olivares license trust set", []string{"license", "trust", "set", "--data-dir", dir, "--public-key", base64.StdEncoding.EncodeToString(pub), "--state", "current", "--epoch", "1"}},
		{"olivares license trust fence", []string{"license", "trust", "fence", "--data-dir", dir, "--min-key-epoch", "1"}},
		{"olivares license install", []string{"license", "install", src, "--pubkey", base64.StdEncoding.EncodeToString(pub), "--data-dir", dir}},
	} {
		before := estateFiles(t, dir)
		code, out := writerCLI(t, c.args...)
		if code != exitcode.Usage {
			t.Errorf("%s by another account: exit %d, want %d\n%s", c.command, code, exitcode.Usage, out)
		}
		for _, want := range []string{"belongs to uid 64042", "sudo -u '#64042' " + c.command, "sudo " + c.command, "nothing was changed"} {
			if !strings.Contains(out, want) {
				t.Errorf("%s: the refusal does not say %q:\n%s", c.command, want, out)
			}
		}
		if after := estateFiles(t, dir); len(after) != len(before) {
			t.Errorf("%s: the refused run changed the data directory: %d entries before, %d after", c.command, len(before), len(after))
		}
	}
}

// On a package install the data directory is the engine's (0750), and the license commands read
// it before they write: the trust document, the installed license. Run by another account, they
// stopped on a permission error reading it and named no command that works. They are refused
// before they read anything, with the commands that work; a corrupt trust document, which a read
// would report, shows the order.
func TestLicenseWritersByAnotherAccountAreRefusedBeforeTheyRead(t *testing.T) {
	t.Setenv("OLIVARES_LICENSE", "")
	t.Setenv("OLIVARES_LICENSE_PATH", "")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, licenseTrustFileName), []byte("not a trust document\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "customer.license")
	if err := os.WriteFile(src, []byte("a license\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	asAnotherAccount(t)
	pub, _ := trustTestKey(0xC4)
	for _, c := range [][]string{
		{"license", "install", src, "--data-dir", dir},
		{"license", "uninstall", "--data-dir", dir, "--yes"},
		{"license", "trust", "set", "--data-dir", dir, "--public-key", base64.StdEncoding.EncodeToString(pub), "--state", "current", "--epoch", "1"},
		{"license", "trust", "fence", "--data-dir", dir, "--min-key-epoch", "1"},
	} {
		what := strings.Join(c[:3], " ")
		before := estateFiles(t, dir)
		_, _, _, err := runCLIExit(t, c...)
		assertRefusedUnchanged(t, what, dir, before, err)
		if err != nil && strings.Contains(err.Error(), "read license trust") {
			t.Errorf("%s read the data directory before refusing: %v", what, err)
		}
	}
}
