// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !unix

package cpufloor

import "errors"

// Exec is the container image's: there is no image of another system.
func Exec([]string) error { return errors.New("a process replaces itself only on a Unix system") }
