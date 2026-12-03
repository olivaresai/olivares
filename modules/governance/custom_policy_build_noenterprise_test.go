//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

// buildCarriesCustomPolicies says whether this build carries custom policy authoring (EDITIONS
// R20): the Community build does not, so it refuses to disable an authored Cedar policy.
const buildCarriesCustomPolicies = false
