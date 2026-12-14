// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !linux

package sessions

import "os"

// rootIdentity is whether a root's path led to a directory when it was looked at. Off Linux no
// child is covered (mount namespaces are Linux's) and none is confined by Landlock, so only
// whether the directory exists is kept.
type rootIdentity struct {
	isDir, valid bool
}

// rootCtime is unused off Linux.
type rootCtime struct{}

// exists reports a directory.
func (i rootIdentity) exists() bool { return i.valid && i.isDir }

// identityOf is whether path leads to a directory.
func identityOf(path string) rootIdentity {
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return rootIdentity{}
	}
	return rootIdentity{isDir: true, valid: true}
}

// identityAndCtimeOf returns the directory identity and an empty ctime off Linux.
func identityAndCtimeOf(path string) (rootIdentity, rootCtime) {
	return identityOf(path), rootCtime{}
}
