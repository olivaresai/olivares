// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !linux && !darwin

package sessions

import "io/fs"

// fileChangeStamp: this system gives the engine no change stamp. A snapshot then reads
// every file again (folderSnapshot.file), since size and write time alone do not tell a
// replaced file from the one that was read.
func fileChangeStamp(fs.FileInfo) string { return "" }
