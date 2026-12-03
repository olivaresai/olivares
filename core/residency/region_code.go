// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package residency

import "strings"

// Region is a data-residency region code (e.g. "eu", "us", "apac"). Per the
// Scope decision it is an operator-defined label validated against a
// configured registry, NOT a fixed enum baked into the binary: adding a region
// is configuration, not a code change and release.
type Region string

func (r Region) String() string { return string(r) }

// Normalize lower-cases and trims a raw region string. Region codes are
// case-insensitive ("EU" and "eu" are the same region).
func Normalize(s string) Region {
	return Region(strings.ToLower(strings.TrimSpace(s)))
}

func hasNonEmpty(ss []string) bool {
	for _, s := range ss {
		if strings.TrimSpace(s) != "" {
			return true
		}
	}
	return false
}
