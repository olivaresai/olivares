// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !linux

package sessions

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// dirIs reports whether the open directory dir is the one at resolved now (errRootChanged
// otherwise): resolved still leads, with no link, to it.
func dirIs(dir *os.File, resolved string) error {
	held, err := dir.Stat()
	if err != nil {
		return err
	}
	now, err := filepath.EvalSymlinks(resolved)
	if err != nil || now != resolved {
		return errRootChanged
	}
	info, err := os.Stat(resolved)
	if err != nil || !os.SameFile(held, info) {
		return errRootChanged
	}
	return nil
}

// Off Linux a folder is told by its directory and those above it alone (dirPlace.above): a
// mount of only a part of a kept folder somewhere else is not seen. macOS has no such mount.
type mountTable struct{}

func readMounts() (mountTable, error) { return mountTable{}, nil }

func (mountTable) place(*os.File, string) (fsPlace, error) { return fsPlace{}, nil }

func (mountTable) showsBelow(string, fsPlace) bool { return false }

func (mountTable) shows(string, fsPlace) bool { return false }

func sameMount(a, b *os.File) (bool, error) {
	var at, bt unix.Stat_t
	if err := unix.Fstat(int(a.Fd()), &at); err != nil {
		return false, err
	}
	err := unix.Fstat(int(b.Fd()), &bt)
	return at.Dev == bt.Dev, err
}
