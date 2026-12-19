// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package serverhandover

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestEffectivePortVerdictP18(t *testing.T) {
	t.Parallel()

	const opID = "0123456789abcdef0123456789abcdef"
	encodedReason := base64.RawStdEncoding.EncodeToString([]byte("port 8443 already bound"))

	cases := []struct {
		name      string
		status    string
		target    int
		previous  int
		wantFinal bool
		wantErr   string
	}{
		{
			name:      "committed on target port succeeds",
			status:    opID + " 8443 committed",
			target:    8443,
			previous:  8080,
			wantFinal: true,
			wantErr:   "",
		},
		{
			name:      "committed on previous port reports kept port error",
			status:    opID + " 8080 committed",
			target:    8443,
			previous:  8080,
			wantFinal: true,
			wantErr:   "kept port 8080 after restart",
		},
		{
			name:      "committed on unrelated port is non-final",
			status:    opID + " 9000 committed",
			target:    8443,
			previous:  8080,
			wantFinal: false,
		},
		{
			name:      "committed with extra trailing field is non-final",
			status:    opID + " 8443 committed extra",
			target:    8443,
			previous:  8080,
			wantFinal: false,
		},
		{
			name:      "refused on previous port with valid base64 reason",
			status:    opID + " 8080 refused " + encodedReason,
			target:    8443,
			previous:  8080,
			wantFinal: true,
			wantErr:   "port 8443 already bound",
		},
		{
			name:      "refused on previous port with invalid base64 falls back to generic error",
			status:    opID + " 8080 refused !!!not-base64!!!",
			target:    8443,
			previous:  8080,
			wantFinal: true,
			wantErr:   "the image refused the console port change",
		},
		{
			name:      "refused on wrong port is non-final",
			status:    opID + " 8443 refused " + encodedReason,
			target:    8443,
			previous:  8080,
			wantFinal: false,
		},
		{
			name:      "refused without reason field is non-final",
			status:    opID + " 8080 refused",
			target:    8443,
			previous:  8080,
			wantFinal: false,
		},
		{
			name:      "too few fields is non-final",
			status:    opID + " 8443",
			target:    8443,
			previous:  8080,
			wantFinal: false,
		},
		{
			name:      "empty status is non-final",
			status:    "",
			target:    8443,
			previous:  8080,
			wantFinal: false,
		},
		{
			name:      "non-numeric port is non-final",
			status:    opID + " https committed",
			target:    8443,
			previous:  8080,
			wantFinal: false,
		},
		{
			name:      "staging verb is non-final",
			status:    opID + " 8443 staging",
			target:    8443,
			previous:  8080,
			wantFinal: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			final, err := effectivePortVerdict(tc.status, tc.target, tc.previous)
			if final != tc.wantFinal {
				t.Fatalf("effectivePortVerdict(%q) final = %v, want %v (err=%v)", tc.status, final, tc.wantFinal, err)
			}
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("effectivePortVerdict(%q) unexpected error: %v", tc.status, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("effectivePortVerdict(%q) err = %v, want substring %q", tc.status, err, tc.wantErr)
			}
		})
	}
}
