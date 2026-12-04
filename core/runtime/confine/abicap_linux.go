// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux && !olivares_testabi

package confine

// capABI is the kernel's Landlock ABI as it is. Only a test build, with the olivares_testabi tag
// that no release build sets, may cap it (abicap_testabi_linux.go).
func capABI(abi int) int { return abi }
