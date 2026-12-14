// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/dataowner"
)

// These are the root-run writers besides restore and the license: every
// command that writes the engine's data directory directly. Run by root, what each
// writes belongs to the account that owns the directory; run by another account, each
// is refused before it writes.

const (
	testDataOwnerUID = 64042
	testDataOwnerGID = 64043
)

func asAnotherAccount(t *testing.T) {
	t.Helper()
	t.Cleanup(dataowner.SetTestHost(dataowner.Host{
		AsRoot:   func() bool { return false },
		DirOwner: func(string) (int, int, error) { return testDataOwnerUID, testDataOwnerGID, nil },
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

// Every writing `license connect` command opens the connect directory and its lock first.
func TestLicenseConnectAsRootGivesTheEngineItsDirectory(t *testing.T) {
	dir := t.TempDir()
	given := engineAccountHost(t, dir)
	before := estateFiles(t, dir)
	_, _, out := trustCLI(t, "license", "connect", "refresh", "--data-dir", dir)
	assertGivenExactlyTheNew(t, "license connect refresh", dir, before, given)
	if _, ok := given[filepath.Join(dir, "connect")]; !ok {
		t.Errorf("connect/ was not given:\n%s", out)
	}
}

func TestLicenseConnectByAnotherAccountIsRefused(t *testing.T) {
	dir := t.TempDir()
	asAnotherAccount(t)
	before := estateFiles(t, dir)
	code, out := writerCLI(t, "license", "connect", "refresh", "--data-dir", dir)
	if code != exitcode.Usage || !strings.Contains(out, "sudo -u '#64042' olivares license connect") {
		t.Errorf("connect refresh by another account: %d\n%s", code, out)
	}
	if after := estateFiles(t, dir); len(after) != len(before) {
		t.Errorf("the refused connect changed the data directory")
	}
}

// `olivares license connect status` is strictly read-only: it never creates <data-dir>/connect,
// .gitignore, or .lock, and never runs ownership handover, whether unconnected or connected.
func TestLicenseConnectStatusReadOnlyWritesAndChownsNothing(t *testing.T) {
	t.Run("unconnected directory stays untouched", func(t *testing.T) {
		dir := t.TempDir()
		given := engineAccountHost(t, dir)
		before := estateFiles(t, dir)
		code, stdout, stderr, err := runCLIExit(t, "license", "connect", "status", "--data-dir", dir)
		if code == exitcode.OK || err == nil || !strings.Contains(err.Error(), "no connected-client state") {
			t.Fatalf("unconnected connect status = %d err=%v stdout=%s stderr=%s", code, err, stdout, stderr)
		}
		if after := estateFiles(t, dir); len(after) != len(before) {
			t.Fatalf("unconnected connect status wrote files: before=%v after=%v", before, after)
		}
		if len(given) != 0 {
			t.Fatalf("unconnected connect status chowned paths: %v", given)
		}
	})

	t.Run("connected directory without lock reads state without creating lock or chowning", func(t *testing.T) {
		dir := t.TempDir()
		writeConnectedState(t, dir, connectState{
			Endpoint: "https://licenses.example.invalid",
			Binding:  &connectBinding{DeploymentID: "dep_ro", BindingEpoch: 1, Status: "active"},
		})
		given := engineAccountHost(t, dir)
		before := estateFiles(t, dir)
		code, rep, out := trustCLI(t, "license", "connect", "status", "--data-dir", dir)
		if code != exitcode.OK || rep["status"] != "active" || rep["deployment_id"] != "dep_ro" {
			t.Fatalf("connected connect status = %d rep=%v\n%s", code, rep, out)
		}
		if after := estateFiles(t, dir); len(after) != len(before) {
			t.Fatalf("connected connect status wrote files: before=%v after=%v", before, after)
		}
		if len(given) != 0 {
			t.Fatalf("connected connect status chowned paths: %v", given)
		}
		if _, err := os.Stat(filepath.Join(connectDir(dir), connectLockFileName)); !os.IsNotExist(err) {
			t.Fatalf("connect status created %s: %v", connectLockFileName, err)
		}
	})

	t.Run("existing held lock still refuses with Conflict", func(t *testing.T) {
		dir := t.TempDir()
		writeConnectedState(t, dir, connectState{
			Endpoint: "https://licenses.example.invalid",
			Binding:  &connectBinding{DeploymentID: "dep_ro", BindingEpoch: 1, Status: "active"},
		})
		lease, err := acquireConnectLease(connectDir(dir))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = lease.Close() }()
		given := engineAccountHost(t, dir)
		code, _, _, _ := runCLIExit(t, "license", "connect", "status", "--data-dir", dir)
		if code != exitcode.Conflict {
			t.Fatalf("connect status while lock held = %d; want Conflict (%d)", code, exitcode.Conflict)
		}
		if len(given) != 0 {
			t.Fatalf("connect status while lock held chowned paths: %v", given)
		}
	})

	t.Run("two concurrent read-only status calls both succeed while writer still refuses", func(t *testing.T) {
		dir := t.TempDir()
		writeConnectedState(t, dir, connectState{
			Endpoint: "https://licenses.example.invalid",
			Binding:  &connectBinding{DeploymentID: "dep_ro_shared", BindingEpoch: 1, Status: "active"},
		})
		// Create .lock once via writer, then release it.
		wlease, err := acquireConnectLease(connectDir(dir))
		if err != nil {
			t.Fatal(err)
		}
		if err := wlease.Close(); err != nil {
			t.Fatal(err)
		}
		// Hold a shared reader lock open; a second concurrent `connect status` must succeed.
		ro, err := openConnectStoreReadOnly(dir, time.Now)
		if err != nil {
			t.Fatalf("first read-only open: %v", err)
		}
		code, rep, out := trustCLI(t, "license", "connect", "status", "--data-dir", dir)
		if err := ro.Close(); err != nil {
			t.Fatal(err)
		}
		if code != exitcode.OK || rep["status"] != "active" || rep["deployment_id"] != "dep_ro_shared" {
			t.Fatalf("concurrent read-only connect status = %d rep=%v\n%s", code, rep, out)
		}
		// While a writer holds the exclusive lock, a reader still refuses with Conflict.
		wlease, err = acquireConnectLease(connectDir(dir))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = wlease.Close() }()
		if code, _, _, _ := runCLIExit(t, "license", "connect", "status", "--data-dir", dir); code != exitcode.Conflict {
			t.Fatalf("reader while writer holds lock = %d; want Conflict (%d)", code, exitcode.Conflict)
		}
	})

	t.Run("unreadable explicit data-dir keeps exit 2 with sudo guidance and writes nothing", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("needs a non-root account to hit permission denied on an unreadable directory")
		}
		dir := filepath.Join(t.TempDir(), "unreadable")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		code, _, stderr, err := runCLIExit(t, "license", "connect", "status", "--data-dir", dir)
		msg := stderr
		if err != nil {
			msg += "\n" + err.Error()
		}
		if code != exitcode.Usage {
			t.Fatalf("unreadable --data-dir exit = %d, want Usage (%d)\n%s", code, exitcode.Usage, msg)
		}
		if !strings.Contains(msg, "sudo") || !strings.Contains(msg, dir) {
			t.Fatalf("unreadable --data-dir missing sudo guidance or dir %q:\n%s", dir, msg)
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("unreadable --data-dir created entries: %v", entries)
		}

		// Also verify a directory owned by another account (matching /root or /var/lib/olivares).
		if err := os.Chmod(dir, 0o000); err != nil {
			t.Fatal(err)
		}
		asAnotherAccount(t)
		code2, _, stderr2, err2 := runCLIExit(t, "license", "connect", "status", "--data-dir", dir)
		msg2 := stderr2
		if err2 != nil {
			msg2 += "\n" + err2.Error()
		}
		if code2 != exitcode.Usage {
			t.Fatalf("other-owner unreadable --data-dir exit = %d, want Usage (%d)\n%s", code2, exitcode.Usage, msg2)
		}
		wantAccountSudo := fmt.Sprintf("sudo -u '#%d'", testDataOwnerUID)
		if !strings.Contains(msg2, wantAccountSudo) || !strings.Contains(msg2, "sudo olivares license connect status") {
			t.Fatalf("other-owner unreadable --data-dir missing sudo guidance:\n%s", msg2)
		}
	})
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
