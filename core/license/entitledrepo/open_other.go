// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !linux

package entitledrepo

import "os"

// openHandoff opens name in root; off Linux ownerUID reports no owner, so whatever it opens is refused.
func openHandoff(root *os.Root, name string) (*os.File, error) { return root.Open(name) }
