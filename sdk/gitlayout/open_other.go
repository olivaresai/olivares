// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package gitlayout

import "os"

// openRegularNoBlockNoFollow opens path read-only after confirming the final
// path component is a regular file (not a symbolic link).
func openRegularNoBlockNoFollow(path string) (*os.File, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, os.ErrInvalid
	}
	return os.Open(path)
}
