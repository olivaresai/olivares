// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package license

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestIssuedCredentialsHoldForAClockFiveMinutesBehind holds the issuer's clock tolerance from
// the verifier's side, on the vectors the issuer writes: a server whose clock runs up to five
// minutes behind the issuer accepts what it is sent, and one more than five minutes behind still
// refuses it. Status is the check every server makes before it installs a credential.
func TestIssuedCredentialsHoldForAClockFiveMinutesBehind(t *testing.T) {
	for _, name := range []string{
		"credential_v3_ts_vector.json",
		"credential_v3_ts_grace_pending_vector.json",
		"credential_v3_ts_grace_failure_vector.json",
		"credential_v3_route_vector.json",
	} {
		t.Run(name, func(t *testing.T) {
			payload, err := os.ReadFile(filepath.Join("testdata", name))
			if err != nil {
				t.Fatal(err)
			}
			c, err := ParseCredentialV3(payload)
			if err != nil {
				t.Fatalf("the verifier refuses the issuer's vector: %v", err)
			}
			if got := c.IssuedAt.Sub(c.NotBefore); got != 5*time.Minute {
				t.Fatalf("not_before is %s before issued_at, want 5m0s", got)
			}
			if s := c.Status(c.IssuedAt.Add(-299 * time.Second)); s == StatusExpired {
				t.Fatalf("a clock 4 min 59 s behind the issuer reads %q; the credential must hold for it", s)
			}
			if s := c.Status(c.IssuedAt); s == StatusExpired {
				t.Fatalf("at issued_at the credential reads %q", s)
			}
			if s := c.Status(c.IssuedAt.Add(-301 * time.Second)); s != StatusExpired {
				t.Fatalf("a clock 5 min 1 s behind the issuer reads %q, want %q: the tolerance is bounded", s, StatusExpired)
			}
		})
	}
}
