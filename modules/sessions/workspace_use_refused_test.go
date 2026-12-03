// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"testing"
	"time"
)

// The refused use of one folder is recorded once an hour: a view that polls it every
// five seconds writes one entry, not 24 a minute. Another folder has its own hour, an entry
// that could not be written lets the next refusal be recorded, and a clock set back records
// again.
func TestARefusedFolderIsRecordedOnceAnHour(t *testing.T) {
	var l useRefusedLedger
	at := time.Date(2026, 11, 14, 9, 0, 0, 0, time.UTC)
	if !l.take("t/a", at) {
		t.Fatal("the first refusal of a folder is not recorded")
	}
	for i := 1; i <= 12*59; i++ {
		if l.take("t/a", at.Add(time.Duration(i)*5*time.Second)) {
			t.Fatalf("a refusal %s after the recorded one is recorded again", time.Duration(i)*5*time.Second)
		}
	}
	if !l.take("t/b", at.Add(time.Minute)) {
		t.Error("another folder's first refusal is not recorded")
	}
	if !l.take("t/a", at.Add(time.Hour)) {
		t.Error("a refusal an hour later is not recorded")
	}
	l.forget("t/a")
	if !l.take("t/a", at.Add(time.Hour+time.Second)) {
		t.Error("the refusal after an entry that was not written is not recorded")
	}
	if !l.take("t/a", at) {
		t.Error("a refusal at a clock set back is not recorded")
	}
}
