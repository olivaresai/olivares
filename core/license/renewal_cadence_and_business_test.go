// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package license_test

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/license"
)

// TestEngineerAndBusinessMonthlyAndAnnualRenewalLifecycleAndBusinessLicensee verifies that the
// engine's v3 credential verifier accepts monthly and annual credentials for both Olivares AI
// Engineer and Olivares AI Business naming the purchasing organization («Larkspur Freight»),
// keeps StatusValid continuously across the renewal_pending bridge into the renewed term with
// zero grace alarm, and reports StatusGrace during the 168 h renewal_failure window before
// expiring cleanly at grace_ends_at.
func TestEngineerAndBusinessMonthlyAndAnnualRenewalLifecycleAndBusinessLicensee(t *testing.T) {
	pub, priv, err := license.GenerateKey()
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}
	sum := sha256.Sum256(pub)
	keyID := "sha256:" + hex.EncodeToString(sum[:])

	signDoc := func(t *testing.T, doc map[string]any) license.Verified {
		t.Helper()
		raw, err := json.Marshal(doc)
		if err != nil {
			t.Fatalf("marshal v3 doc: %v", err)
		}
		v, err := license.VerifyEnvelope(envelope(t, raw, ed25519.PrivateKey(priv)), pub)
		if err != nil {
			t.Fatalf("VerifyEnvelope failed: %v\n%s", err, raw)
		}
		return v
	}

	cases := []struct {
		name           string
		productID      string
		supportProfile string
		cadence        string
		term           time.Duration
		edition        string
	}{
		{
			name:           "Engineer_monthly",
			productID:      "self_hosted.engineer",
			supportProfile: "engineer",
			cadence:        "month",
			term:           30 * 24 * time.Hour,
			edition:        license.EditionEngineer,
		},
		{
			name:           "Engineer_annual",
			productID:      "self_hosted.engineer",
			supportProfile: "engineer",
			cadence:        "year",
			term:           365 * 24 * time.Hour,
			edition:        license.EditionEngineer,
		},
		{
			name:           "Business_monthly",
			productID:      "self_hosted.business",
			supportProfile: "business",
			cadence:        "month",
			term:           30 * 24 * time.Hour,
			edition:        license.EditionBusiness,
		},
		{
			name:           "Business_annual",
			productID:      "self_hosted.business",
			supportProfile: "business",
			cadence:        "year",
			term:           365 * 24 * time.Hour,
			edition:        license.EditionBusiness,
		},
	}

	s1 := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	ts := func(tm time.Time) string { return tm.UTC().Format("2006-01-02T15:04:05.000Z") }

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p1 := s1.Add(tc.term)
			p2 := p1.Add(tc.term)

			// 1. Cycle 1 promoted term credential naming «Larkspur Freight».
			c1 := signDoc(t, map[string]any{
				"schema":          license.CredentialSchemaV3,
				"serial":          "ser-" + tc.name + "-1",
				"issue_seq":       2,
				"key_id":          keyID,
				"key_epoch":       1,
				"issued_at":       ts(s1.Add(18 * 24 * time.Hour)),
				"not_before":      ts(s1),
				"entity_id":       "ent_larkspur_01",
				"deployment_id":   "dep_larkspur_01",
				"purpose":         "production",
				"licensee":        map[string]any{"display_name": "Larkspur Freight"},
				"support_profile": tc.supportProfile,
				"clock_policy":    license.InstanceLeasePolicy,
				"grants": []map[string]any{{
					"grant_id":                "gr_" + tc.name + "_1",
					"order_line_id":           "oli_" + tc.name + "_base",
					"product_id":              tc.productID,
					"kind":                    "base",
					"cadence":                 tc.cadence,
					"paid_through":            ts(p1),
					"expires_at":              ts(p1),
					"issuance_phase":          "term",
					"guarantee_deadline":      nil,
					"promotion_hold_deadline": nil,
					"lease_until":             nil,
				}},
			})
			if got := c1.Licensee(); got != "Larkspur Freight" {
				t.Fatalf("Cycle 1 Licensee() = %q, want Larkspur Freight", got)
			}
			if got := c1.Status(p1.Add(-time.Hour)); got != license.StatusValid {
				t.Fatalf("Cycle 1 status before P1 = %q, want valid", got)
			}

			// 2. Renewal-pending bridge across P1: stays StatusValid (not StatusGrace) past P1 while
			//    the renewal charge is in flight.
			bridgeEnd := p1.Add(48 * time.Hour)
			bridge := signDoc(t, map[string]any{
				"schema":            license.CredentialSchemaV3,
				"serial":            "ser-" + tc.name + "-2",
				"issue_seq":         3,
				"key_id":            keyID,
				"key_epoch":         1,
				"issued_at":         ts(p1.Add(-12 * time.Hour)),
				"not_before":        ts(s1),
				"entity_id":         "ent_larkspur_01",
				"deployment_id":     "dep_larkspur_01",
				"purpose":           "production",
				"licensee":          map[string]any{"display_name": "Larkspur Freight"},
				"supersedes_serial": "ser-" + tc.name + "-1",
				"support_profile":   tc.supportProfile,
				"clock_policy":      license.InstanceLeasePolicy,
				"grants": []map[string]any{{
					"grant_id":                "gr_" + tc.name + "_1",
					"order_line_id":           "oli_" + tc.name + "_base",
					"product_id":              tc.productID,
					"kind":                    "base",
					"cadence":                 tc.cadence,
					"paid_through":            ts(p1),
					"expires_at":              ts(bridgeEnd),
					"issuance_phase":          "renewal_grace",
					"guarantee_deadline":      nil,
					"promotion_hold_deadline": nil,
					"lease_until":             nil,
					"grace_reason":            license.GraceReasonRenewalPending,
					"grace_ends_at":           ts(bridgeEnd),
				}},
			})
			if got := bridge.Status(p1.Add(2 * time.Hour)); got != license.StatusValid {
				t.Fatalf("renewal_pending bridge status after P1 = %q, want valid (never alarm)", got)
			}

			// 3. Cycle 2 renewed term credential: valid through P2 on the same deployment_id and licensee.
			c2 := signDoc(t, map[string]any{
				"schema":            license.CredentialSchemaV3,
				"serial":            "ser-" + tc.name + "-3",
				"issue_seq":         4,
				"key_id":            keyID,
				"key_epoch":         1,
				"issued_at":         ts(p1.Add(time.Hour)),
				"not_before":        ts(p1),
				"entity_id":         "ent_larkspur_01",
				"deployment_id":     "dep_larkspur_01",
				"purpose":           "production",
				"licensee":          map[string]any{"display_name": "Larkspur Freight"},
				"supersedes_serial": "ser-" + tc.name + "-2",
				"support_profile":   tc.supportProfile,
				"clock_policy":      license.InstanceLeasePolicy,
				"grants": []map[string]any{{
					"grant_id":                "gr_" + tc.name + "_2",
					"order_line_id":           "oli_" + tc.name + "_base",
					"product_id":              tc.productID,
					"kind":                    "base",
					"cadence":                 tc.cadence,
					"paid_through":            ts(p2),
					"expires_at":              ts(p2),
					"issuance_phase":          "term",
					"guarantee_deadline":      nil,
					"promotion_hold_deadline": nil,
					"lease_until":             nil,
				}},
			})
			if got := c2.Licensee(); got != "Larkspur Freight" {
				t.Fatalf("Cycle 2 Licensee() = %q, want Larkspur Freight", got)
			}
			if got := c2.Status(p2.Add(-time.Minute)); got != license.StatusValid {
				t.Fatalf("Cycle 2 status before P2 = %q, want valid", got)
			}

			// 4. Failed renewal at P2 -> 168 h renewal_failure grace: StatusGrace before P2+168h, StatusExpired at P2+168h.
			graceEnd := p2.Add(168 * time.Hour)
			failGrace := signDoc(t, map[string]any{
				"schema":            license.CredentialSchemaV3,
				"serial":            "ser-" + tc.name + "-4",
				"issue_seq":         5,
				"key_id":            keyID,
				"key_epoch":         1,
				"issued_at":         ts(p2.Add(time.Hour)),
				"not_before":        ts(p1),
				"entity_id":         "ent_larkspur_01",
				"deployment_id":     "dep_larkspur_01",
				"purpose":           "production",
				"licensee":          map[string]any{"display_name": "Larkspur Freight"},
				"supersedes_serial": "ser-" + tc.name + "-3",
				"support_profile":   tc.supportProfile,
				"clock_policy":      license.InstanceLeasePolicy,
				"grants": []map[string]any{{
					"grant_id":                "gr_" + tc.name + "_2",
					"order_line_id":           "oli_" + tc.name + "_base",
					"product_id":              tc.productID,
					"kind":                    "base",
					"cadence":                 tc.cadence,
					"paid_through":            ts(p2),
					"expires_at":              ts(graceEnd),
					"issuance_phase":          "renewal_grace",
					"guarantee_deadline":      nil,
					"promotion_hold_deadline": nil,
					"lease_until":             nil,
					"grace_reason":            license.GraceReasonRenewalFailure,
					"grace_ends_at":           ts(graceEnd),
				}},
			})
			if got := failGrace.Status(p2.Add(24 * time.Hour)); got != license.StatusGrace {
				t.Fatalf("renewal_failure status inside 168 h window = %q, want grace", got)
			}
			if got := failGrace.Status(graceEnd); got != license.StatusExpired {
				t.Fatalf("renewal_failure status at grace_ends_at = %q, want expired", got)
			}

			// 5. The edition follows the bought base product through the whole lifecycle: Engineer
			// stays Engineer and Business stays Business while the credential is valid, across the
			// bridge and inside the failure grace, and both fall back to Community when it ends.
			for _, c := range []struct {
				name string
				v    license.Verified
				at   time.Time
				want string
			}{
				{"cycle 1 before P1", c1, p1.Add(-time.Hour), tc.edition},
				{"renewal_pending bridge after P1", bridge, p1.Add(2 * time.Hour), tc.edition},
				{"cycle 2 before P2", c2, p2.Add(-time.Minute), tc.edition},
				{"renewal_failure grace inside its window", failGrace, p2.Add(24 * time.Hour), tc.edition},
				{"renewal_failure grace at grace_ends_at", failGrace, graceEnd, license.EditionCommunity},
			} {
				if got := c.v.Edition(c.v.Status(c.at)); got != c.want {
					t.Errorf("%s: edition = %q, want %q", c.name, got, c.want)
				}
			}
		})
	}
}
