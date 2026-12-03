// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/license"
)

// signVectorWithAddon signs the frozen cross-language vector (a base line and one add-on line)
// with its add-on's product replaced by product, with the dev key the holder verifies against.
func signVectorWithAddon(t *testing.T, product string) string {
	t.Helper()
	priv := license.DevPrivateKey()
	if len(priv) != ed25519.PrivateKeySize {
		t.Skip("this build embeds no dev key")
	}
	parts := bytes.Split([]byte(signTestCredentialV3(t)), []byte("."))
	payload, err := base64.RawURLEncoding.DecodeString(string(parts[0]))
	if err != nil {
		t.Fatal(err)
	}
	const was = "self_hosted.business.addons.regulated"
	if bytes.Count(payload, []byte(was)) != 1 {
		t.Fatalf("the vector no longer carries exactly one %s; update signVectorWithAddon with it", was)
	}
	payload = bytes.Replace(payload, []byte(was), []byte(product), 1)
	enc := base64.RawURLEncoding
	return enc.EncodeToString(payload) + "." + enc.EncodeToString(ed25519.Sign(priv, payload))
}

// signVectorPlusAddonLine signs the frozen cross-language vector with one more add-on line for
// product, copied from its base line (in its `term` phase, running to the base's paid_through), so
// a test holds two add-on lines whose terms differ: the vector's own «regulated» line ends on
// 2026-08-10 (a 72 h lease) and the copy runs to 2026-08-31.
func signVectorPlusAddonLine(t *testing.T, product string) string {
	t.Helper()
	priv := license.DevPrivateKey()
	if len(priv) != ed25519.PrivateKeySize {
		t.Skip("this build embeds no dev key")
	}
	parts := bytes.Split([]byte(signTestCredentialV3(t)), []byte("."))
	payload, err := base64.RawURLEncoding.DecodeString(string(parts[0]))
	if err != nil {
		t.Fatal(err)
	}
	var credential map[string]any
	if err := json.Unmarshal(payload, &credential); err != nil {
		t.Fatal(err)
	}
	grants := credential["grants"].([]any)
	base := grants[0].(map[string]any)
	if base["product_id"] != "self_hosted.business" {
		t.Fatalf("the vector's first line is %v, not its base line; update signVectorPlusAddonLine with it", base["product_id"])
	}
	line := map[string]any{}
	for k, v := range base {
		line[k] = v
	}
	line["product_id"], line["kind"] = product, "addon"
	line["grant_id"], line["order_line_id"] = "gr_extra_"+product, "ol_extra_"+product
	credential["grants"] = append(grants, line)
	if payload, err = json.Marshal(credential); err != nil {
		t.Fatal(err)
	}
	enc := base64.RawURLEncoding
	return enc.EncodeToString(payload) + "." + enc.EncodeToString(ed25519.Sign(priv, payload))
}

// The instants the cases below read the vector at. Fixed, never the wall clock. The vector's base
// line runs to 2026-08-31 (insideTheBaseTerm is inside it); its «regulated» add-on line ends on
// 2026-08-10, so it is running on addonLineRuns and over on insideTheBaseTerm.
var addonLineRuns = time.Date(2026, 8, 9, 12, 0, 0, 0, time.UTC)

// C21a row 11 «Lo que activa la licencia: four families with state»: a Community build lists the
// four business families and says which the license holds. What a license grants is its grant
// list (a v3 credential's Features() is nil), so LicenseStatus names the families of its add-on
// grants: only while the license is valid, and only the lines still running at the service clock
// (a line that ended is not an activation, and neither is any line of an expired license).
func TestLicenseStatusNamesTheAddonFamiliesOfItsGrants(t *testing.T) {
	pub := license.DefaultPublicKey()
	if len(pub) == 0 {
		t.Skip("this build embeds no verification key")
	}
	status := func(t *testing.T, blob string, at time.Time, wantStatus string) (addons []string, wire map[string]json.RawMessage) {
		t.Helper()
		svc, _, _ := newTestLicenseService(t)
		svc.holder = newLicenseHolder(pub, licenseSource{Blob: blob, Kind: licenseSourceDataDir},
			func() time.Time { return at }, discardLogger())
		got, err := svc.LicenseStatus(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if wantStatus != "" && got.Status != wantStatus {
			t.Fatalf("premise: status = %q at %s, want %q", got.Status, at.Format(time.RFC3339), wantStatus)
		}
		raw, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &wire); err != nil {
			t.Fatal(err)
		}
		return got.Addons, wire
	}
	t.Run("a v3 credential with a running add-on line names its family", func(t *testing.T) {
		addons, wire := status(t, signTestCredentialV3(t), addonLineRuns, "valid")
		if !reflect.DeepEqual(addons, []string{"regulated"}) || string(wire["addons"]) != `["regulated"]` {
			t.Fatalf("addons = %v, wire %s; want [regulated]", addons, wire["addons"])
		}
	})
	t.Run("the family is read from the product id, not fixed", func(t *testing.T) {
		addons, _ := status(t, signVectorWithAddon(t, "self_hosted.business.addons.identity-scale"), addonLineRuns, "valid")
		if !reflect.DeepEqual(addons, []string{"identity-scale"}) {
			t.Fatalf("addons = %v; want [identity-scale]", addons)
		}
	})
	t.Run("an expired license names no family", func(t *testing.T) {
		addons, wire := status(t, signTestCredentialV3(t), pastEverything, "expired")
		if len(addons) != 0 || wire["addons"] != nil {
			t.Fatalf("addons = %v, wire %s; want absent for an expired license", addons, wire["addons"])
		}
	})
	t.Run("a valid license whose add-on line ended names only the lines still running", func(t *testing.T) {
		blob := signVectorPlusAddonLine(t, "self_hosted.business.addons.identity-scale")
		// Before the 72 h lease of «regulated» ends: both lines run, in the canon's order.
		both, _ := status(t, blob, addonLineRuns, "valid")
		if !reflect.DeepEqual(both, []string{"regulated", "identity-scale"}) {
			t.Fatalf("addons while both lines run = %v; want [regulated identity-scale]", both)
		}
		// After it: the base term still runs, the «regulated» line is over, the other runs.
		addons, wire := status(t, blob, insideTheBaseTerm, "valid")
		if !reflect.DeepEqual(addons, []string{"identity-scale"}) || string(wire["addons"]) != `["identity-scale"]` {
			t.Fatalf("addons after the regulated line ended = %v, wire %s; want [identity-scale]", addons, wire["addons"])
		}
	})
	t.Run("a valid license whose only add-on line ended: the field is absent", func(t *testing.T) {
		addons, wire := status(t, signTestCredentialV3(t), insideTheBaseTerm, "valid")
		if len(addons) != 0 || wire["addons"] != nil {
			t.Fatalf("addons = %v, wire %s; want absent once the only add-on line ended", addons, wire["addons"])
		}
	})
	t.Run("a base line alone names no family and the field is absent", func(t *testing.T) {
		at := time.Date(2026, 10, 13, 12, 0, 0, 0, time.UTC)
		addons, wire := status(t, signRefundWindowCredentialV3(t), at, "valid")
		if len(addons) != 0 || wire["addons"] != nil {
			t.Fatalf("addons = %v, wire %s; want absent", addons, wire["addons"])
		}
	})
	t.Run("a flat license's feature tags are not grants", func(t *testing.T) {
		at := time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC)
		blob := signTestLicense(t, license.Claims{Licensee: "Flat fixture", IssuedAt: at.Add(-time.Hour), ExpiresAt: at.Add(24 * time.Hour), Features: []string{"regulated"}})
		addons, wire := status(t, blob, at, "valid")
		if len(addons) != 0 || wire["addons"] != nil {
			t.Fatalf("addons = %v; want absent: tags are informational and never a grant", addons)
		}
	})
	t.Run("no license, or one that does not verify: absent", func(t *testing.T) {
		for _, tc := range []struct{ blob, status string }{{"", ""}, {"not-a-license", ""}} {
			if addons, wire := status(t, tc.blob, insideTheBaseTerm, tc.status); len(addons) != 0 || wire["addons"] != nil {
				t.Fatalf("blob %q: addons = %v; want absent", tc.blob, addons)
			}
		}
	})
}
