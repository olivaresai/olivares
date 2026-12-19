// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secadvisory

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/sigbundle"
)

const p36Module = "github.com/olivaresai/olivares/cmd/olivares"

func p36Key(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}
	return pub, priv
}

func TestParseFeedAndSignValidationErrorsP36(t *testing.T) {
	_, priv := p36Key(t)

	if _, err := ParseFeed([]byte(`{not-json`)); err == nil || !strings.Contains(err.Error(), "not valid JSON") {
		t.Fatalf("ParseFeed(bad json) err = %v, want JSON error", err)
	}

	badFeeds := []struct {
		name    string
		feed    Feed
		wantSub string
	}{
		{
			name:    "unsupported_schema_zero",
			feed:    Feed{SchemaVersion: 0},
			wantSub: "unsupported",
		},
		{
			name:    "unsupported_schema_future",
			feed:    Feed{SchemaVersion: FeedSchemaVersion + 1},
			wantSub: "unsupported",
		},
		{
			name: "blank_advisory_id",
			feed: Feed{
				SchemaVersion: FeedSchemaVersion,
				Advisories: []Advisory{{
					ID: "   ",
					Affected: []Affected{{
						Package: Package{Ecosystem: EcosystemGo, Name: p36Module},
					}},
				}},
			},
			wantSub: "has no id",
		},
		{
			name: "empty_affected",
			feed: Feed{
				SchemaVersion: FeedSchemaVersion,
				Advisories:    []Advisory{{ID: "GHSA-empty-affected"}},
			},
			wantSub: "lists nothing affected",
		},
	}

	for _, tc := range badFeeds {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := tc.feed.Sign(priv); err == nil || !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("Sign(%s) err = %v, want substring %q", tc.name, err, tc.wantSub)
			}
		})
	}

	// An empty advisory list with valid schema_version is accepted.
	empty := NewFeed("security@olivares.ai", time.Date(2026, 7, 10, 0, 0, 0, 0, time.UTC), nil)
	raw, _, err := empty.Sign(priv)
	if err != nil {
		t.Fatalf("Sign(empty advisories) err = %v", err)
	}
	parsed, err := ParseFeed(raw)
	if err != nil || parsed.SchemaVersion != FeedSchemaVersion || len(parsed.Advisories) != 0 {
		t.Fatalf("ParseFeed(empty) = %+v, err=%v", parsed, err)
	}
}

func TestVerifyFeedRejectsWrongDomainTagP36(t *testing.T) {
	pub, priv := p36Key(t)
	f := NewFeed("security@olivares.ai", time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC), []Advisory{{
		ID:       "GHSA-domain-check",
		Modified: "2026-07-10T12:00:00Z",
		Affected: []Affected{{
			Package: Package{Ecosystem: EcosystemGo, Name: p36Module},
			Ranges:  []Range{{Type: RangeSemver, Events: []Event{{Introduced: "0"}, {Fixed: "1.2.0"}}}},
		}},
	}})
	fb, _, err := f.Sign(priv)
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	wrongDomainSig := sigbundle.Sign(sigbundle.TagUpdateManifest, fb, priv)
	if _, err := VerifyFeed(fb, wrongDomainSig, pub); !errors.Is(err, sigbundle.ErrBadSignature) {
		t.Fatalf("VerifyFeed(wrong domain) err = %v, want ErrBadSignature", err)
	}
}

func TestCheckExplicitVersionsAndMultiEventReintroducedP36(t *testing.T) {
	explicit := Advisory{
		ID:       "GHSA-explicit",
		Modified: "2026-07-10T00:00:00Z",
		Affected: []Affected{{
			Package:  Package{Ecosystem: EcosystemGo, Name: p36Module},
			Versions: []string{"1.5.2"},
		}},
	}
	reintroduced := Advisory{
		ID:       "GHSA-reintro",
		Modified: "2026-07-10T00:00:00Z",
		Affected: []Affected{{
			Package: Package{Ecosystem: EcosystemGo, Name: p36Module},
			Ranges: []Range{{
				Type: RangeSemver,
				Events: []Event{
					{Introduced: "1.0.0"},
					{Fixed: "1.2.0"},
					{Introduced: "1.4.0"},
					{Fixed: "1.5.0"},
				},
			}},
		}},
	}
	f := NewFeed("security@olivares.ai", time.Date(2026, 7, 10, 0, 0, 0, 0, time.UTC), []Advisory{explicit, reintroduced})

	cases := []struct {
		ver     string
		wantIDs []string
	}{
		{"0.9", nil},
		{"1.1.0", []string{"GHSA-reintro"}},
		{"1.2.0", nil},
		{"1.3.0", nil},
		{"1.4.5", []string{"GHSA-reintro"}},
		{"1.5.0", nil},
		{"1.5.2", []string{"GHSA-explicit"}},
		{"1.5.3", nil},
	}
	for _, tc := range cases {
		rep, err := f.Check(p36Module, tc.ver)
		if err != nil {
			t.Fatalf("Check(%s): %v", tc.ver, err)
		}
		if !rep.Determined() {
			t.Fatalf("Check(%s) Determined() = false, unevaluable = %+v", tc.ver, rep.Unevaluable)
		}
		if len(rep.Findings) != len(tc.wantIDs) {
			t.Fatalf("Check(%s) findings = %+v, want %v", tc.ver, rep.Findings, tc.wantIDs)
		}
		for i, wantID := range tc.wantIDs {
			if rep.Findings[i].ID != wantID {
				t.Fatalf("Check(%s) finding[%d].ID = %q, want %q", tc.ver, i, rep.Findings[i].ID, wantID)
			}
		}
	}
}

func TestCheckUnevaluableRangesAndDeterminedP36(t *testing.T) {
	nonSemver := Advisory{
		ID:       "GHSA-zz-git",
		Modified: "2026-07-10T00:00:00Z",
		Affected: []Affected{{
			Package: Package{Ecosystem: EcosystemGo, Name: p36Module},
			Ranges:  []Range{{Type: "GIT", Events: []Event{{Introduced: "0"}}}},
		}},
	}
	badIntro := Advisory{
		ID:       "GHSA-aa-bad-intro",
		Modified: "2026-07-10T00:00:00Z",
		Affected: []Affected{{
			Package: Package{Ecosystem: EcosystemGo, Name: p36Module},
			Ranges:  []Range{{Type: RangeSemver, Events: []Event{{Introduced: "not-a-semver"}}}},
		}},
	}
	badFixed := Advisory{
		ID:       "GHSA-mm-bad-fixed",
		Modified: "2026-07-10T00:00:00Z",
		Affected: []Affected{{
			Package: Package{Ecosystem: EcosystemGo, Name: p36Module},
			Ranges:  []Range{{Type: RangeSemver, Events: []Event{{Introduced: "0"}, {Fixed: "bad-ver"}}}},
		}},
	}
	// A definite match outranks an unevaluable sibling range on the same advisory.
	mixedHit := Advisory{
		ID:       "GHSA-hit-wins",
		Modified: "2026-07-10T00:00:00Z",
		Affected: []Affected{{
			Package: Package{Ecosystem: EcosystemGo, Name: p36Module},
			Ranges: []Range{
				{Type: "ECOSYSTEM", Events: []Event{{Introduced: "0"}}},
				{Type: RangeSemver, Events: []Event{{Introduced: "1.0.0"}, {Fixed: "2.0.0"}}},
			},
		}},
	}

	f := NewFeed("security@olivares.ai", time.Date(2026, 7, 10, 0, 0, 0, 0, time.UTC), []Advisory{nonSemver, badIntro, badFixed, mixedHit})
	rep, err := f.Check(p36Module, "1.5.0")
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if rep.Determined() {
		t.Fatal("Determined() = true, want false when unevaluable advisories exist")
	}
	if len(rep.Findings) != 1 || rep.Findings[0].ID != "GHSA-hit-wins" {
		t.Fatalf("Findings = %+v, want only GHSA-hit-wins", rep.Findings)
	}
	if len(rep.Unevaluable) != 3 {
		t.Fatalf("Unevaluable = %+v, want 3 entries", rep.Unevaluable)
	}
	if rep.Unevaluable[0].ID != "GHSA-aa-bad-intro" || rep.Unevaluable[1].ID != "GHSA-mm-bad-fixed" || rep.Unevaluable[2].ID != "GHSA-zz-git" {
		t.Fatalf("Unevaluable not sorted by ID: %+v", rep.Unevaluable)
	}
}

func TestFindingMetadataHelpersP36(t *testing.T) {
	if got := highestSeverity(nil); got != "" {
		t.Fatalf("highestSeverity(nil) = %q, want empty", got)
	}
	if got := highestSeverity([]Severity{{Type: "CUSTOM", Score: "HIGH"}}); got != "HIGH" {
		t.Fatalf("highestSeverity(custom) = %q, want HIGH", got)
	}
	if got := highestSeverity([]Severity{
		{Type: "CUSTOM", Score: "LOW"},
		{Type: SeverityCVSS4, Score: "CVSS:4.0/AV:N"},
		{Type: SeverityCVSS3, Score: "CVSS:3.1/AV:L"},
	}); got != "CVSS:4.0/AV:N" {
		t.Fatalf("highestSeverity(prefer CVSS4) = %q, want CVSS:4.0/AV:N", got)
	}

	if got := firstRef(nil); got != "" {
		t.Fatalf("firstRef(nil) = %q, want empty", got)
	}
	if got := firstRef([]Ref{{Type: "WEB", URL: ""}, {Type: "ADVISORY", URL: "https://example.test/adv"}}); got != "https://example.test/adv" {
		t.Fatalf("firstRef = %q, want https://example.test/adv", got)
	}

	adv := Advisory{
		ID: "GHSA-fixed-pick",
		Affected: []Affected{
			{
				Package: Package{Ecosystem: EcosystemGo, Name: "github.com/other/pkg"},
				Ranges:  []Range{{Type: RangeSemver, Events: []Event{{Fixed: "0.1.0"}}}},
			},
			{
				Package: Package{Ecosystem: EcosystemGo, Name: p36Module},
				Ranges: []Range{
					{Type: RangeSemver, Events: []Event{{Fixed: "not-a-ver"}, {Fixed: "1.9.0"}}},
					{Type: RangeSemver, Events: []Event{{Fixed: "1.4.2"}}},
				},
			},
		},
	}
	if got := lowestFixed(adv, p36Module); got != "1.4.2" {
		t.Fatalf("lowestFixed = %q, want 1.4.2", got)
	}

	plus3 := time.FixedZone("UTC+3", 3*3600)
	f := NewFeed("ops@olivares.ai", time.Date(2026, 7, 10, 15, 0, 0, 0, plus3), nil)
	if f.Modified != "2026-07-10T12:00:00Z" {
		t.Fatalf("NewFeed.Modified = %q, want 2026-07-10T12:00:00Z", f.Modified)
	}
}
