// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !unix

package main

import "os"

// drTreeFilesNamed: an open file cannot be named here, so the tree child is never
// started and every tree is packed and restored in this process; there is no SELinux
// domain to enter.
const drTreeFilesNamed = false

func drTreeFileOf(os.FileInfo) (drTreeFile, bool) { return drTreeFile{}, false }
