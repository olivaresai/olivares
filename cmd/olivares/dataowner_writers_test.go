// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/dataowner"
)

// These are the root-run writers besides restore and the license: every
// command that writes the engine's data directory directly. Run by root, what each
// writes belongs to the account that owns the directory; run by another account, each
// is refused before it writes.

func asAnotherAccount(t *testing.T) {
	t.Helper()
	t.Cleanup(dataowner.SetTestHost(dataowner.Host{
		AsRoot:   func() bool { return false },
		DirOwner: func(string) (int, int, error) { return 64042, 64043, nil },
	}))
}

func assertRefusedUnchanged(t *testing.T, what, dir string, before map[[2]uint64]string, err error) {
	t.Helper()
	if exitcode.From(err) != exitcode.Usage {
		t.Errorf("%s by another account: %v, want a usage refusal", what, err)
	}
	if err != nil && !strings.Contains(err.Error(), "sudo -u '#64042' ") {
		t.Errorf("%s: the refusal does not name the command as the directory's account: %v", what, err)
	}
	if after := estateFiles(t, dir); len(after) != len(before) {
		t.Errorf("%s: the refused run changed the data directory: %d entries before, %d after", what, len(before), len(after))
	}
}

// A command's boot (audit, secrets, sources, eventing, superadmin, admin, keys
// rotate-store, dr, upgrade's folder check, ...) mints keys, restore locks, tmp/ and
// the store in the data directory.
func TestACommandsBootGivesTheEngineWhatItWrote(t *testing.T) {
	dir := t.TempDir()
	given := engineAccountHost(t, dir)
	before := estateFiles(t, dir)
	eng, err := boot(t.Context(), bootConfig{DataDir: dir, Engine: "sqlite", Version: version, Logger: discardLogger(), NoIngest: true})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	if err := eng.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	assertGivenExactlyTheNew(t, "a command's boot", dir, before, given)
}

func TestACommandsBootByAnotherAccountIsRefused(t *testing.T) {
	dir := t.TempDir()
	asAnotherAccount(t)
	before := estateFiles(t, dir)
	eng, err := boot(t.Context(), bootConfig{DataDir: dir, Engine: "sqlite", Version: version, Logger: discardLogger(), NoIngest: true})
	if eng != nil {
		_ = eng.Close()
	}
	assertRefusedUnchanged(t, "a command's boot", dir, before, err)
}

func TestLicenseUninstallAsRootGivesTheNotice(t *testing.T) {
	t.Setenv("OLIVARES_LICENSE", "")
	t.Setenv("OLIVARES_LICENSE_PATH", "")
	dir := t.TempDir()
	if err := os.WriteFile(licenseDataDirPath(dir), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	given := engineAccountHost(t, dir)
	before := estateFiles(t, dir)
	if code, _, out := trustCLI(t, "license", "uninstall", "--data-dir", dir, "--yes"); code != exitcode.OK {
		t.Fatalf("uninstall as root: %d %s", code, out)
	}
	assertGivenExactlyTheNew(t, "license uninstall", dir, before, given)

	asAnotherAccount(t)
	if err := os.WriteFile(licenseDataDirPath(dir), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	before = estateFiles(t, dir)
	code, out := writerCLI(t, "license", "uninstall", "--data-dir", dir, "--yes")
	if code != exitcode.Usage || !strings.Contains(out, "sudo -u '#64042' olivares license uninstall") {
		t.Errorf("uninstall by another account: %d\n%s", code, out)
	}
	if _, err := os.Stat(licenseDataDirPath(dir)); err != nil {
		t.Errorf("the refused uninstall removed the license: %v", err)
	}
	if after := estateFiles(t, dir); len(after) != len(before) {
		t.Errorf("the refused uninstall changed the data directory")
	}
}

// Every `license connect` command opens the connect directory and its lock first.
func TestLicenseConnectAsRootGivesTheEngineItsDirectory(t *testing.T) {
	dir := t.TempDir()
	given := engineAccountHost(t, dir)
	before := estateFiles(t, dir)
	_, _, out := trustCLI(t, "license", "connect", "status", "--data-dir", dir)
	assertGivenExactlyTheNew(t, "license connect status", dir, before, given)
	if _, ok := given[filepath.Join(dir, "connect")]; !ok {
		t.Errorf("connect/ was not given:\n%s", out)
	}
}

func TestLicenseConnectByAnotherAccountIsRefused(t *testing.T) {
	dir := t.TempDir()
	asAnotherAccount(t)
	before := estateFiles(t, dir)
	code, out := writerCLI(t, "license", "connect", "status", "--data-dir", dir)
	if code != exitcode.Usage || !strings.Contains(out, "sudo -u '#64042' olivares license connect") {
		t.Errorf("connect status by another account: %d\n%s", code, out)
	}
	if after := estateFiles(t, dir); len(after) != len(before) {
		t.Errorf("the refused connect changed the data directory")
	}
}

// upgrade writes install-id, the CRL observation and its lock; db init the DSN files.
// Each is refused before it writes anything.
func TestUpgradeAndDBInitByAnotherAccountAreRefused(t *testing.T) {
	dir := t.TempDir()
	asAnotherAccount(t)
	for _, c := range []struct {
		what string
		args []string
	}{
		{"olivares upgrade", []string{"upgrade", "--check", "--data-dir", dir}},
		{"olivares db init", []string{"db", "init", "--data-dir", dir, "--superuser-dsn", "postgres://postgres@127.0.0.1:1/postgres"}},
	} {
		before := estateFiles(t, dir)
		code, out := writerCLI(t, c.args...)
		if code != exitcode.Usage || !strings.Contains(out, "sudo -u '#64042' "+c.what) {
			t.Errorf("%s by another account: exit %d\n%s", c.what, code, out)
		}
		if after := estateFiles(t, dir); len(after) != len(before) {
			t.Errorf("%s: the refused run changed the data directory", c.what)
		}
	}
}
