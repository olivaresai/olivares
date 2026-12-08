// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// Measured on Community 1.0.0 (Debian 13 package): as an account that cannot read the
// package installation, `olivares audit verify --data-dir /var/lib/olivares` failed with
// exit 1 and a raw
// «read PostgreSQL configuration: stat /var/lib/olivares/postgres: permission denied».
// A data directory named by --data-dir or OLIVARES_DATA_DIR gets the refusal the
// discovered one already had: who can read it (the service account, or sudo), exit 3.
func TestAuditVerifyUnreadableNamedDataDirSaysWhoCanReadIt(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires a non-root POSIX account to meet permission denied on a mode 0000 directory")
	}
	host := t.TempDir()
	dir := filepath.Join(host, "var-lib-olivares")
	if err := os.MkdirAll(filepath.Join(dir, "postgres"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	stubPackageHostPaths(t, filepath.Join(host, "absent.env"), filepath.Join(host, "absent-var-lib"), nil)
	isolateAuditVerifyTenant(t)
	const tenant = "01a24bbd-10ca-72c2-8332-989e69715d6a"

	for _, tc := range []struct {
		name string
		args []string
		env  string
	}{
		{name: "data-dir-flag", args: []string{"--tenant", tenant, "--data-dir", dir}},
		{name: "data-dir-env", args: []string{"--tenant", tenant}, env: dir},
		// With no tenant named, audit verify looks for the only organization in the
		// installation: the same refusal, not «tenant required».
		{name: "no-tenant", args: []string{"--data-dir", dir}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("OLIVARES_DATA_DIR", tc.env)
			_, _, err := runAuditVerifyCLIStderr(t, tc.args...)
			if err == nil {
				t.Fatal("audit verify read a directory this account cannot read")
			}
			if code := exitcode.From(err); code != exitcode.Auth {
				t.Errorf("exit = %d, want %d: %v", code, exitcode.Auth, err)
			}
			msg := err.Error()
			for _, want := range []string{dir, "permission denied", "sudo -u olivares olivares", "or with sudo"} {
				if !strings.Contains(msg, want) {
					t.Errorf("refusal %q does not say %q", msg, want)
				}
			}
			if strings.Contains(msg, "PostgreSQL") {
				t.Errorf("refusal %q is the raw error of the first file read", msg)
			}
		})
	}

	// A directory another account owns is named by that account's name: the root
	// directory here, which root owns.
	t.Run("owned by another account", func(t *testing.T) {
		info, err := os.Stat("/")
		if err != nil {
			t.Fatal(err)
		}
		uid, known := infoOwner(info)
		if !known || uid == os.Geteuid() {
			t.Skip("the root directory is not owned by another account here")
		}
		owner, err := user.LookupId(strconv.Itoa(uid))
		if err != nil || owner.Username == "" {
			t.Skipf("the root directory's owner %d has no name here: %v", uid, err)
		}
		if got := dataDirOwnerName("/"); got != owner.Username {
			t.Fatalf("dataDirOwnerName(/) = %q, want %q", got, owner.Username)
		}
		if msg := errDataDirPermission("/").Error(); !strings.Contains(msg, "sudo -u "+owner.Username+" olivares") {
			t.Fatalf("refusal %q does not name %s", msg, owner.Username)
		}
	})
}
