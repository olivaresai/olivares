// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !unix

package secure

// LockDir takes no lock where there is no flock: the caller checks the name again either way.
func LockDir(string) (unlock func()) { return func() {} }
