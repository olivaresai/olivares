// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !linux

package dr

import (
	"errors"
	"io/fs"
	"os"
)

const aclRecordPrefix = "SCHILY.xattr."

// readACLs finds no ACLs off Linux.
func readACLs(*os.File) map[string]string { return nil }

// writeACL cannot set an ACL off Linux; the caller counts it as skipped.
func writeACL(*os.File, string, []byte) error {
	return errors.New("dr: POSIX ACLs are restored on Linux only")
}

// labelMadeDir does nothing off Linux.
func labelMadeDir(madeTreeDir) {}

// RelabelTree does nothing off Linux.
func RelabelTree(_, _ string, _ ...string) (LabelsLeft, error) { return LabelsLeft{}, nil }

// SELinuxTool reports that SELinux tools do not exist off Linux.
func SELinuxTool(name string) (string, error) {
	return "", &fs.PathError{Op: "find", Path: name, Err: fs.ErrNotExist}
}
