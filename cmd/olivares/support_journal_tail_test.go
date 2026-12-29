// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"fmt"
	"strings"
	"testing"
)

// The journal of a support bundle is cut while it is read: what is kept in memory stays near the
// limit of the bundle, and the newest lines are the ones kept.
func TestTheJournalOfASupportBundleIsCutWhileItIsRead(t *testing.T) {
	const limit = 4 << 10
	tail := supportTail{keep: limit}
	most := 0
	for i := range 20_000 {
		if n, err := fmt.Fprintf(&tail, "line %06d of the journal\n", i); err != nil || n == 0 {
			t.Fatal(n, err)
		}
		most = max(most, cap(tail.last))
	}
	if most > 8*limit {
		t.Errorf("%d bytes were kept in memory for a limit of %d", most, limit)
	}
	out := string(tailSupportBytes(tail.last, limit, tail.total))
	if len(out) > limit || !strings.Contains(out, "[truncated oldest ") || !strings.HasSuffix(out, "line 019999 of the journal\n") {
		t.Errorf("%d bytes, beginning %.80q and ending %.80q", len(out), out, out[max(0, len(out)-80):])
	}

	short := supportTail{keep: limit}
	_, _ = short.Write([]byte("one line\n"))
	if got := string(tailSupportBytes(short.last, limit, short.total)); got != "one line\n" {
		t.Errorf("a short journal = %q", got)
	}
}
