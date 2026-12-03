// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import "testing"

// skillsHeld is whether this build composes the skills catalog (EDITIONS R8, Engineer). A shared
// test that expects the catalog's session tools on a default node expects them where it is held.
const skillsHeld = false

func prepareCompositionTestBoot(t *testing.T) { t.Helper() }
