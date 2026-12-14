// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !unix

package gitguard

// Invoked is false off Unix: no person's process there is given the guard for git.
func Invoked([]string) bool { return false }

// Main is never reached off Unix.
func Main([]string) int { return 128 }
