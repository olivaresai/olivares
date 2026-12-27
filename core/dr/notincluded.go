// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import "strings"

// NotIncludedLine is the one-line operator statement of Manifest.NotIncluded, or ""
// for a bundle that records none. A bundle taken before the list existed records
// none too: its absence is "not recorded", not "nothing left out".
func (m *Manifest) NotIncludedLine() string {
	if m == nil || len(m.NotIncluded) == 0 {
		return ""
	}
	parts := make([]string, len(m.NotIncluded))
	for i, n := range m.NotIncluded {
		parts[i] = n.Path + " (" + n.Reason + ")"
	}
	return "not included in this bundle: " + strings.Join(parts, "; ")
}

// UnknownContent is what the backup found in the data directory that it neither carries nor
// leaves out by a rule of its own (NotIncludedUnknown): a bundle that names any does not hold
// the whole server, so a verify or a drill of it never says it passed. A bundle taken before
// the backup looked for such content names none.
func (m *Manifest) UnknownContent() []NotIncluded {
	if m == nil {
		return nil
	}
	var out []NotIncluded
	for _, n := range m.NotIncluded {
		if n.Kind == NotIncludedUnknown {
			out = append(out, n)
		}
	}
	return out
}

// UniqueNotIncluded drops from items an entry another one of the same kind, name and path
// already gives: a license file that is a link is found by the license's own listing and by the
// data directory's.
func UniqueNotIncluded(items []NotIncluded) []NotIncluded {
	seen := make(map[NotIncluded]bool, len(items))
	out := items[:0:0]
	for _, n := range items {
		key := NotIncluded{Kind: n.Kind, Name: n.Name, Path: n.Path}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, n)
	}
	return out
}
