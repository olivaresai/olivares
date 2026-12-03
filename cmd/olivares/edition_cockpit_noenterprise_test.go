// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
)

// signTestCredentialV3For signs the frozen cross-language vector (signTestCredentialV3) with
// its base product replaced by product: the repository's test license, for the edition that
// product entitles. Only the base line changes; its add-on line stays as the issuer wrote it.
func signTestCredentialV3For(t *testing.T, product string) string {
	t.Helper()
	payload, err := os.ReadFile(filepath.Clean("../../core/license/testdata/credential_v3_ts_vector.json"))
	if err != nil {
		t.Fatalf("the cross-language vector is missing: %v", err)
	}
	priv := license.DevPrivateKey()
	if len(priv) != ed25519.PrivateKeySize {
		t.Fatal("this build embeds no dev key: the licensed answers below cannot be measured")
	}
	payload = withDevKeyID(t, payload)
	const base = `"product_id":"self_hosted.business"`
	if bytes.Count(payload, []byte(base)) != 1 {
		t.Fatalf("the vector no longer carries exactly one %s; update signTestCredentialV3For with it", base)
	}
	payload = bytes.Replace(payload, []byte(base), []byte(`"product_id":"`+product+`"`), 1)
	enc := base64.RawURLEncoding
	return enc.EncodeToString(payload) + "." + enc.EncodeToString(ed25519.Sign(priv, payload))
}

// licensedRouteGate is the route gate of the licensed build over a live license holder that
// holds blob at clock: a route placed above Community answers 403 edition_required unless
// the live licence's edition holds it, as the Business overlay's licensedRoute asks it
// (cmd-overlay/olivares/licensed_writes_enterprise.go, its edition half).
func licensedRouteGate(t *testing.T, blob string, clock time.Time) func(method, pattern string) error {
	t.Helper()
	holder := newLicenseHolder(license.DefaultPublicKey(), licenseSource{Kind: licenseSourceNone},
		func() time.Time { return clock }, discardLogger())
	holder.set(licenseSource{Blob: blob, Kind: licenseSourceDataDir})
	return func(method, pattern string) error {
		if api.EditionRouteRefusal(license.EditionCommunity, method, pattern) == nil {
			return nil
		}
		return api.EditionRouteRefusal(holder.display().edition(), method, pattern)
	}
}

// The multi-session cockpit belongs to Olivares AI Engineer (EDITIONS.md K1).
// Behind the Community build's route gate its read answers 403 edition_required naming
// Engineer, capability session-cockpit, and never a session. The Sessions list it is built
// from stays open.
func TestCommunityRefusesTheCockpit(t *testing.T) {
	h, arm := communityGateHarness(t)
	arm()
	code, raw := h.req("GET", "/v1/m/sessions/cockpit", h.adminToken, h.tenantA, nil)
	var refusal routeRefusal
	_ = json.Unmarshal(raw, &refusal)
	if code != http.StatusForbidden || refusal.Error.Code != "edition_required" || refusal.Error.Edition != "engineer" ||
		refusal.Error.Capability != "session-cockpit" || refusal.Error.Message != "The session cockpit is part of Olivares AI Engineer." {
		t.Fatalf("GET /v1/m/sessions/cockpit in Community = %d %s; want 403 edition_required, edition engineer, capability session-cockpit", code, raw)
	}
	if code, raw := h.req("GET", "/v1/m/sessions/runs", h.adminToken, h.tenantA, nil); code != http.StatusOK {
		t.Fatalf("GET /v1/m/sessions/runs in Community = %d %s; want 200, the Sessions list stays Community", code, raw)
	}
}

// A live Engineer license opens the cockpit, and so does a live Business license (Business
// includes Engineer); the same Engineer license past its term entitles Community, which is
// refused. The license is the repository's signed test credential (signTestCredentialV3).
func TestAnEngineerLicenceOpensTheCockpit(t *testing.T) {
	for _, c := range []struct {
		name    string
		product string
		at      time.Time
		want    int
	}{
		{"a live Engineer license", "self_hosted.engineer", insideTheBaseTerm, http.StatusOK},
		{"a live Business license", "self_hosted.business", insideTheBaseTerm, http.StatusOK},
		{"an Engineer license past its term", "self_hosted.engineer", pastEverything, http.StatusForbidden},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := gatedHarness(t, licensedRouteGate(t, signTestCredentialV3For(t, c.product), c.at))
			code, raw := h.req("GET", "/v1/m/sessions/cockpit", h.adminToken, h.tenantA, nil)
			if code != c.want {
				t.Fatalf("GET /v1/m/sessions/cockpit with %s = %d %s; want %d", c.name, code, raw, c.want)
			}
			if c.want != http.StatusOK {
				var refusal routeRefusal
				_ = json.Unmarshal(raw, &refusal)
				if refusal.Error.Code != "edition_required" || refusal.Error.Edition != "engineer" {
					t.Fatalf("%s: %s; want edition_required naming engineer", c.name, raw)
				}
				return
			}
			var read struct {
				Items  []map[string]any `json:"items"`
				Counts map[string]int   `json:"counts"`
			}
			if err := json.Unmarshal(raw, &read); err != nil || read.Items == nil || read.Counts == nil {
				t.Fatalf("%s: the cockpit answered %s; want items and counts (%v)", c.name, raw, err)
			}
		})
	}
}

// EDITIONS.md K1 (5.1): below Engineer the cockpit's own namespace answers the edition
// refusal too, not 404 by absence. This build has no handler under
// /v1/m/session-cockpit, so at Engineer and above the same paths answer 404; the Business
// build serves them.
func TestCommunityRefusesTheCockpitNamespace(t *testing.T) {
	paths := []struct{ method, path string }{
		{"GET", "/v1/m/session-cockpit/sessions"},
		{"POST", "/v1/m/session-cockpit/launches"},
		{"GET", "/v1/m/session-cockpit/nodes"},
	}
	h, arm := communityGateHarness(t)
	arm()
	for _, p := range paths {
		code, raw := h.req(p.method, p.path, h.adminToken, h.tenantA, nil)
		var refusal routeRefusal
		_ = json.Unmarshal(raw, &refusal)
		if code != http.StatusForbidden || refusal.Error.Code != "edition_required" || refusal.Error.Edition != "engineer" ||
			refusal.Error.Capability != "session-cockpit" || refusal.Error.Message != "The session cockpit is part of Olivares AI Engineer." {
			t.Errorf("%s %s in Community = %d %s; want 403 edition_required naming Engineer, capability session-cockpit", p.method, p.path, code, raw)
		}
	}
	licensed := gatedHarness(t, licensedRouteGate(t, signTestCredentialV3For(t, "self_hosted.engineer"), insideTheBaseTerm))
	for _, p := range paths {
		if code, raw := licensed.req(p.method, p.path, licensed.adminToken, licensed.tenantA, nil); code != http.StatusNotFound {
			t.Errorf("%s %s with an Engineer license on a build without the cockpit module = %d %s; want 404", p.method, p.path, code, raw)
		}
	}
}
