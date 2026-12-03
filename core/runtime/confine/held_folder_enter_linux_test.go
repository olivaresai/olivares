// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// The name of a held folder leads to another directory by the time the program would enter
// it: the program is not started there, nor anywhere else.
func TestAHeldFolderWhoseNameLeadsElsewhereIsNotEntered(t *testing.T) {
	folder, err := filepath.EvalSymlinks(gitFolder(t))
	if err != nil {
		t.Fatal(err)
	}
	other, err := filepath.EvalSymlinks(gitFolder(t))
	if err != nil {
		t.Fatal(err)
	}
	fd, err := unix.Open(other, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	held := os.NewFile(uintptr(fd), folder) // a handle on another directory, named as the folder
	defer held.Close()
	if err := enterFolder(held); err == nil || !strings.Contains(err.Error(), "moved since it was checked") {
		t.Fatalf("entering a folder whose name leads to another directory = %v, want it refused as moved", err)
	}
	if wd, _ := os.Getwd(); wd == folder || wd == other {
		t.Fatalf("the refused folder was entered: the working directory is %s", wd)
	}
}
