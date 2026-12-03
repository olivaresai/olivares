// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// The cross-language half of the renewal grace: this verifier must
// accept what the TypeScript issuer signs on a derived connect credential under each reason, and
// answer about it as agreed. The two vectors are written by the issuer
// (commercial/license-worker/test/renewal-grace.test.ts, OLIVARES_WRITE_V3_VECTOR=1) from the
// committed issuer vector, one hour after its paid term T: renewal_pending runs to T + 48 h and
// reads valid (the bridge, nothing for the operator to do); renewal_failure runs to T + 168 h and
// reads grace. Both keep paid_through at T.

package license

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestV3GraceVectorsFromTheTypeScriptIssuerAreAccepted(t *testing.T) {
	cases := []struct {
		file   string
		reason string
		hours  time.Duration
		status Status
	}{
		{"testdata/credential_v3_ts_grace_pending_vector.json", "renewal_pending", 48, StatusValid},
		{"testdata/credential_v3_ts_grace_failure_vector.json", "renewal_failure", 168, StatusGrace},
	}
	for _, tc := range cases {
		t.Run(tc.reason, func(t *testing.T) {
			payload, err := os.ReadFile(filepath.Clean(tc.file))
			if err != nil {
				t.Fatalf("the grace vector is missing (%v); regenerate it from the issuer:\n"+
					"  cd commercial/license-worker && OLIVARES_WRITE_V3_VECTOR=1 node --test test/renewal-grace.test.ts", err)
			}
			c, err := ParseCredentialV3(payload)
			if err != nil {
				t.Fatalf("the verifier REFUSES the issuer's %s credential: %v", tc.reason, err)
			}
			if len(c.Grants) != 2 {
				t.Fatalf("grants = %d, want the base and its renewed add-on", len(c.Grants))
			}
			base, ok := c.BaseGrant()
			if !ok {
				t.Fatal("no base grant")
			}
			paidThrough := base.PaidThrough
			end := paidThrough.Add(tc.hours * time.Hour)
			for _, g := range c.Grants {
				if g.Phase != PhaseRenewalGrace || g.GraceReason != tc.reason {
					t.Fatalf("%s: phase %q reason %q, want renewal_grace/%s", g.GrantID, g.Phase, g.GraceReason, tc.reason)
				}
				if !g.PaidThrough.Equal(paidThrough) || !g.GraceEndsAt.Equal(end) || !g.ExpiresAt.Equal(end) || !g.LeaseUntil.IsZero() {
					t.Fatalf("%s: paid_through %s grace_ends_at %s expires_at %s lease %s; want T, T+%dh, T+%dh, none",
						g.GrantID, g.PaidThrough, g.GraceEndsAt, g.ExpiresAt, g.LeaseUntil, tc.hours, tc.hours)
				}
				if !g.EffectiveBoundary().Equal(end) {
					t.Fatalf("%s: effective boundary %s, want %s", g.GrantID, g.EffectiveBoundary(), end)
				}
			}
			if got := c.Status(paidThrough.Add(time.Hour)); got != tc.status {
				t.Fatalf("status one hour past the paid term = %q, want %q", got, tc.status)
			}
			if got := len(c.ActiveGrants(end.Add(-time.Second))); got != 2 {
				t.Fatalf("active grants just before the grace ends = %d, want 2", got)
			}
			if got := c.Status(end); got != StatusExpired {
				t.Fatalf("status at the grace's end = %q, want %q (half-open)", got, StatusExpired)
			}
		})
	}
}
