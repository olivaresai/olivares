// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !unix

package toolinstall

import "os"

// ownedByCaller has no uid to compare on this platform; installs are refused
// earlier by the platform adapter, so this only keeps the package compiling.
func ownedByCaller(os.FileInfo) error { return nil }

// writableDir answers no: this platform updates no tool in place.
func writableDir(string) bool { return false }
