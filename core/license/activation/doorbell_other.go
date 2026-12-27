// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !unix

package activation

import "os"

// RingInPlace has no path unit to ring outside Unix; the caller replaces the file.
func RingInPlace(string, []byte, os.FileMode) bool { return false }
