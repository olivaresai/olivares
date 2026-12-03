// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package nativepam

import "testing"

// A line terminator inside the password ends the answer early for any module of the stack that reads it as a line
// (pam_exec expose_authtok, a helper on a pipe): the part before it is checked and the rest is left queued. No
// password set through passwd or chpasswd holds one, so a request that carries one is refused before PAM is asked.
func TestValidRequestRefusesAnAnswerEndedEarly(t *testing.T) {
	for _, password := range []string{"right\r", "right\n", "right\rjunk", "right\njunk", "right\r\njunk", "\nright"} {
		if ValidRequest("fixture", []byte(password)) {
			t.Errorf("ValidRequest admitted %q", password)
		}
	}
	if !ValidRequest("fixture", []byte("right answer")) {
		t.Fatal("ValidRequest refused a whole answer")
	}
}
