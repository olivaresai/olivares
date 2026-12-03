// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import "testing"

// entitled installs the license a paying deployment holds, so that a test of a capability the
// Business build places behind a license runs there as that deployment does. Call it after boot:
// boot installs the engine's own license sources, and entitled replaces them. Community has no
// license to install; the Business build defines its own.
func entitled(t *testing.T) { t.Helper() }
