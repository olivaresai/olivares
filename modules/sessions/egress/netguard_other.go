// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !linux

package egress

// containerBridges finds no container bridge where the kernel describes none (sessions run on Linux).
func containerBridges([]string) (map[string]bool, error) { return map[string]bool{}, nil }
