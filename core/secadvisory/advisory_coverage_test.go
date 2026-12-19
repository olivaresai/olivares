// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secadvisory

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/sigbundle"
)

func TestParseFeedAndSignValidation(t *testing.T) {
	_, priv := testKey(t)

	t.Run("invalid JSON rejected", func(t *testing.T) {
		if _, err := ParseFeed([]byte("{not-json")); err == nil || !strings.Contains(err.Error(), "not valid JSON") {
			t.Fatalf("ParseFeed invalid JSON err = %v, want invalid JSON error", err)
		}
	})

	cases := []struct {
		name    string
		f       Feed
		wantErr string
	}{
		{
			name:    "schema version 0 rejected",
			f:       Feed{SchemaVersion: 0},
			wantErr: "unsupported",
		},
		{
			name:    "future schema version rejected",
			f:       Feed{SchemaVersion: FeedSchemaVersion + 1},
			wantErr: "unsupported",
		},
		{
			name: "blank advisory id rejected",
			f: Feed{
				SchemaVersion: FeedSchemaVersion,
				Advisories: []Advisory{{
					ID:       "   ",
					Affected: []Affected{{Package: Package{Ecosystem: EcosystemGo, Name: productModule}}},
				}},
			},
			wantErr: "has no id",
		},
		{
			name: "advisory with empty affected rejected",
			f: Feed{
				SchemaVersion: FeedSchemaVersion,
				Advisories:    []Advisory{{ID: "GHSA-empty-affected"}},
			},
			wantErr: "lists nothing affected",
		},
		{
			name: "valid empty advisories list",
			f:    Feed{SchemaVersion: FeedSchemaVersion, Author: "security@olivares.ai"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.f)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			_, parseErr := ParseFeed(raw)
			_, _, signErr := tc.f.Sign(priv)
			if tc.wantErr == "" {
				if parseErr != nil {
					t.Fatalf("ParseFeed unexpected err: %v", parseErr)
				}
				if signErr != nil {
					t.Fatalf("Sign unexpected err: %v", signErr)
				}
				return
			}
			if parseErr == nil || !strings.Contains(parseErr.Error(), tc.wantErr) {
				t.Fatalf("ParseFeed err = %v, want substring %q", parseErr, tc.wantErr)
			}
			if signErr == nil || !strings.Contains(signErr.Error(), tc.wantErr) {
				t.Fatalf("Sign err = %v, want substring %q", signErr, tc.wantErr)
			}
		})
	}
}

func TestVerifyFeedDomainAndShapeErrors(t *testing.T) {
	pub, priv := testKey(t)

	t.Run("signature under wrong domain tag rejected", func(t *testing.T) {
		validBytes, err := json.Marshal(feed(t, advisory("GHSA-domain", "0", "1.8.0")))
		if err != nil {
			t.Fatal(err)
		}
		wrongDomainSig := sigbundle.Sign(sigbundle.TagUpdateManifest, validBytes, priv)
		if _, err := VerifyFeed(validBytes, wrongDomainSig, pub); !errors.Is(err, sigbundle.ErrBadSignature) {
			t.Fatalf("VerifyFeed wrong domain err = %v, want ErrBadSignature", err)
		}
	})

	t.Run("valid signature over malformed JSON fails parse", func(t *testing.T) {
		badJSON := []byte("{broken")
		sig := sigbundle.Sign(sigbundle.TagSecurityAdvisories, badJSON, priv)
		if _, err := VerifyFeed(badJSON, sig, pub); err == nil || !strings.Contains(err.Error(), "not valid JSON") {
			t.Fatalf("VerifyFeed malformed JSON err = %v, want invalid JSON error", err)
		}
	})

	t.Run("valid signature over unsupported schema version fails validation", func(t *testing.T) {
		badSchema := []byte(`{"schema_version":99,"advisories":[]}`)
		sig := sigbundle.Sign(sigbundle.TagSecurityAdvisories, badSchema, priv)
		if _, err := VerifyFeed(badSchema, sig, pub); err == nil || !strings.Contains(err.Error(), "unsupported") {
			t.Fatalf("VerifyFeed bad schema err = %v, want unsupported schema error", err)
		}
	})
}

func TestCheckExplicitVersionsAndEcosystem(t *testing.T) {
	cases := []struct {
		name           string
		adv            Advisory
		version        string
		wantAffected   bool
		wantDetermined bool
	}{
		{
			name: "explicit version matches",
			adv: Advisory{
				ID: "GHSA-explicit-hit",
				Affected: []Affected{{
					Package:  Package{Ecosystem: EcosystemGo, Name: productModule},
					Versions: []string{"1.6.9", "1.7.0"},
				}},
			},
			version:        "1.7.0",
			wantAffected:   true,
			wantDetermined: true,
		},
		{
			name: "explicit version does not match",
			adv: Advisory{
				ID: "GHSA-explicit-miss",
				Affected: []Affected{{
					Package:  Package{Ecosystem: EcosystemGo, Name: productModule},
					Versions: []string{"1.6.9"},
				}},
			},
			version:        "1.7.0",
			wantAffected:   false,
			wantDetermined: true,
		},
		{
			name: "non-Go ecosystem with same name is ignored",
			adv: Advisory{
				ID: "GHSA-npm-pkg",
				Affected: []Affected{{
					Package: Package{Ecosystem: "npm", Name: productModule},
					Ranges:  []Range{{Type: "ECOSYSTEM", Events: []Event{{Introduced: "0"}}}},
				}},
			},
			version:        "1.7.0",
			wantAffected:   false,
			wantDetermined: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep, err := feed(t, tc.adv).Check(productModule, tc.version)
			if err != nil {
				t.Fatalf("Check: %v", err)
			}
			if (len(rep.Findings) > 0) != tc.wantAffected {
				t.Fatalf("affected = %v, want %v (report=%+v)", len(rep.Findings) > 0, tc.wantAffected, rep)
			}
			if rep.Determined() != tc.wantDetermined {
				t.Fatalf("Determined() = %v, want %v", rep.Determined(), tc.wantDetermined)
			}
		})
	}
}

func TestCheckReopenedRange(t *testing.T) {
	adv := Advisory{
		ID: "GHSA-reopened",
		Affected: []Affected{{
			Package: Package{Ecosystem: EcosystemGo, Name: productModule},
			Ranges: []Range{{
				Type: RangeSemver,
				Events: []Event{
					{Introduced: "1.0.0"},
					{Fixed: "1.2.0"},
					{Introduced: "1.5.0"},
					{Fixed: "1.7.0"},
				},
			}},
		}},
	}
	f := feed(t, adv)
	cases := []struct {
		version string
		want    bool
	}{
		{"0.9", false},
		{"1.0.0", true},
		{"1.1.5", true},
		{"1.2.0", false},
		{"1.4.9", false},
		{"1.5.0", true},
		{"1.6.9", true},
		{"1.7.0", false},
		{"2.0.0", false},
	}
	for _, tc := range cases {
		t.Run(tc.version, func(t *testing.T) {
			rep, err := f.Check(productModule, tc.version)
			if err != nil {
				t.Fatalf("Check(%q): %v", tc.version, err)
			}
			if got := len(rep.Findings) > 0; got != tc.want {
				t.Fatalf("version %s affected=%v, want %v", tc.version, got, tc.want)
			}
		})
	}
}

func TestCheckFindingMetadataAndUnevaluableSorting(t *testing.T) {
	t.Run("lowestFixed picks smallest valid fix for module", func(t *testing.T) {
		adv := Advisory{
			ID: "GHSA-multi-fix",
			Affected: []Affected{
				{
					Package: Package{Ecosystem: EcosystemGo, Name: "github.com/other/mod"},
					Ranges:  []Range{{Type: RangeSemver, Events: []Event{{Introduced: "0"}, {Fixed: "0.1.0"}}}},
				},
				{
					Package: Package{Ecosystem: EcosystemGo, Name: productModule},
					Ranges: []Range{
						{Type: RangeSemver, Events: []Event{{Introduced: "0"}, {Fixed: "2.0.0"}, {Fixed: "not-a-ver"}}},
						{Type: RangeSemver, Events: []Event{{Introduced: "0"}, {Fixed: "1.4.2"}}},
					},
				},
			},
		}
		if got := lowestFixed(adv, productModule); got != "1.4.2" {
			t.Fatalf("lowestFixed = %q, want 1.4.2", got)
		}
	})

	t.Run("highestSeverity prefers CVSS4/CVSS3 and falls back to first", func(t *testing.T) {
		cases := []struct {
			name string
			in   []Severity
			want string
		}{
			{name: "empty", in: nil, want: ""},
			{name: "cvss4", in: []Severity{{Type: "OTHER", Score: "low"}, {Type: SeverityCVSS4, Score: "CVSS:4.0/test"}}, want: "CVSS:4.0/test"},
			{name: "cvss3", in: []Severity{{Type: SeverityCVSS3, Score: "CVSS:3.1/test"}}, want: "CVSS:3.1/test"},
			{name: "fallback to first", in: []Severity{{Type: "CUSTOM", Score: "HIGH"}, {Type: "CUSTOM2", Score: "LOW"}}, want: "HIGH"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if got := highestSeverity(tc.in); got != tc.want {
					t.Fatalf("highestSeverity = %q, want %q", got, tc.want)
				}
			})
		}
	})

	t.Run("firstRef skips blank URLs", func(t *testing.T) {
		cases := []struct {
			name string
			refs []Ref
			want string
		}{
			{name: "empty", refs: nil, want: ""},
			{name: "all blank", refs: []Ref{{Type: "WEB", URL: ""}}, want: ""},
			{name: "skips leading blank", refs: []Ref{{Type: "WEB", URL: ""}, {Type: "ADVISORY", URL: "https://example.test/1"}}, want: "https://example.test/1"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if got := firstRef(tc.refs); got != tc.want {
					t.Fatalf("firstRef = %q, want %q", got, tc.want)
				}
			})
		}
	})

	t.Run("NewFeed formats modified in UTC RFC3339", func(t *testing.T) {
		loc := time.FixedZone("UTC+2", 2*60*60)
		ts := time.Date(2026, 8, 1, 14, 30, 0, 0, loc)
		f := NewFeed("security@olivares.ai", ts, nil)
		if f.SchemaVersion != FeedSchemaVersion {
			t.Fatalf("SchemaVersion = %d, want %d", f.SchemaVersion, FeedSchemaVersion)
		}
		if f.Modified != "2026-08-01T12:30:00Z" {
			t.Fatalf("Modified = %q, want 2026-08-01T12:30:00Z", f.Modified)
		}
	})

	t.Run("multiple unevaluable advisories are sorted by ID", func(t *testing.T) {
		a1 := advisory("GHSA-zzzz-unread", "0", "1.8.0")
		a1.Affected[0].Ranges[0].Type = "GIT"
		a2 := advisory("GHSA-aaaa-unread", "0", "1.8.0")
		a2.Affected[0].Ranges[0].Type = "ECOSYSTEM"
		rep, err := feed(t, a1, a2).Check(productModule, "1.7.0")
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if rep.Determined() {
			t.Fatal("expected Determined() == false")
		}
		if len(rep.Unevaluable) != 2 || rep.Unevaluable[0].ID != "GHSA-aaaa-unread" || rep.Unevaluable[1].ID != "GHSA-zzzz-unread" {
			t.Fatalf("Unevaluable not sorted by ID: %+v", rep.Unevaluable)
		}
	})
}
