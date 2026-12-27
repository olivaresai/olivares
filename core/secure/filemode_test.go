// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secure

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestARefusedPrivateFileNamesItsRepair(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit signing.key")
	if err := os.WriteFile(path, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		mode  os.FileMode
		read  func(string) ([]byte, error)
		wants string
	}{
		{0o666, readSecret, "chmod 0600 '" + path + "'"},
		{0o640, readSecret, "chmod 0600 '" + path + "'"},
		{0, readSecret, "chmod 0600 '" + path + "'"},
		{0, readSharedSecret, "chmod 0440 '" + path + "'"},
	} {
		if tc.mode == 0 && os.Geteuid() == 0 {
			continue // root reads it
		}
		if err := os.Chmod(path, tc.mode); err != nil {
			t.Fatal(err)
		}
		if _, err := tc.read(path); err == nil || !strings.Contains(err.Error(), tc.wants) {
			t.Errorf("mode %04o: %v, want a refusal with %q", tc.mode, err, tc.wants)
		}
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != tc.mode {
			t.Errorf("reading changed the mode %04o to %v (%v)", tc.mode, info.Mode().Perm(), err)
		}
	}
}

func TestTheRepairOfAnotherAccountsFileGivesItBack(t *testing.T) {
	info, err := os.Stat("/etc/passwd")
	if err != nil || !ForeignOwner(info) {
		t.Skip("needs a file of another account, and not to be root")
	}
	if got := RepairCommand("/etc/passwd", 0o600); !strings.HasPrefix(got, "chown ") || !strings.HasSuffix(got, ": /etc/passwd && chmod 0600 /etc/passwd") {
		t.Fatalf("RepairCommand = %q", got)
	}
}
