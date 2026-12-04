// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/dr"
)

// The restore says of each folder it made what it gave it: an owner only when it set one, and a default mode as a
// tree restored elsewhere or as a bundle with no record of the folder, never the one for the other.
func TestDRParentMadeSaysWhatTheRestoreGave(t *testing.T) {
	for _, c := range []struct {
		made       dr.TreeParentMade
		want, deny string
	}{
		{dr.TreeParentMade{Mode: 0o751, AsRecorded: true, OwnerGiven: true}, "mode 0751 and owner as the backup found it", ""},
		{dr.TreeParentMade{Mode: 0o751, AsRecorded: true}, "its owner is the account the restore ran as", "and owner as"},
		{dr.TreeParentMade{Mode: 0o755, Elsewhere: true}, "the folder goes elsewhere", "no record"},
		{dr.TreeParentMade{Mode: 0o755}, "the bundle has no record of it", "elsewhere"},
	} {
		got := drParentMadeHow(c.made)
		if !strings.Contains(got, c.want) || (c.deny != "" && strings.Contains(got, c.deny)) {
			t.Errorf("%+v: %q, want %q and not %q", c.made, got, c.want, c.deny)
		}
	}
}
