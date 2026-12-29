// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"os"
	"testing"
)

// Only root is asked whether what it acts on is its own: an account that is not root can do no more than its own
// permissions let it, whoever owns the file.
func TestAnotherAccountsIsWhatRootDoesNotOwn(t *testing.T) {
	prev := treeRestoreAsRoot
	t.Cleanup(func() { treeRestoreAsRoot = prev })
	mine, err := os.Stat(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	roots, err := os.Stat("/")
	if err != nil {
		t.Fatal(err)
	}
	rootUID, _, _ := treeOwnerOf(roots)
	for _, asRoot := range []bool{true, false} {
		treeRestoreAsRoot = func() bool { return asRoot }
		if uid, is := AnotherAccounts(mine); uid != os.Geteuid() || is != (asRoot && os.Geteuid() != 0) {
			t.Errorf("as root %t, a folder of uid %d: %d %t", asRoot, os.Geteuid(), uid, is)
		}
		if uid, is := AnotherAccounts(roots); rootUID == 0 && (uid != 0 || is) {
			t.Errorf("as root %t, a folder of root's: %d %t", asRoot, uid, is)
		}
	}
}
