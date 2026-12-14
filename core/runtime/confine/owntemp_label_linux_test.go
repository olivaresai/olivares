// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import "testing"

// TestOwnTempLabelOptionQuotesAContextAndRefusesWhatItCannotPass: a launch's own tmpfs takes the
// label of its person's TMPDIR at its root through rootcontext=, quoted because a context's
// categories hold commas; no label, or one a mount's options cannot carry, gives no option.
func TestOwnTempLabelOptionQuotesAContextAndRefusesWhatItCannotPass(t *testing.T) {
	for label, want := range map[string]string{
		"system_u:object_r:olivares_tmp_t:s0":       `rootcontext="system_u:object_r:olivares_tmp_t:s0"`,
		"system_u:object_r:olivares_tmp_t:s0\x00":   `rootcontext="system_u:object_r:olivares_tmp_t:s0"`,
		"system_u:object_r:olivares_tmp_t:s0:c1,c2": `rootcontext="system_u:object_r:olivares_tmp_t:s0:c1,c2"`,
		"":                                    "",
		"unconfined":                          "",
		`system_u:object_r:x_t:s0",size=1`:    "",
		"system_u:object_r:x_t:s0\nmode=0777": "",
		`system_u:object_r:x_t:s0\`:           "",
	} {
		if got := ownTempLabelOption(label); got != want {
			t.Errorf("ownTempLabelOption(%q) = %q, want %q", label, got, want)
		}
	}
}
