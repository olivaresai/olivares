// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secadvisory

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/sigbundle"
)

const p19Module = "github.com/olivaresai/olivares/cmd/olivares"

func p19Keypair(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}
	return pub, priv
}

func p19Advisory(id string, events []Event) Advisory {
	return Advisory{
		SchemaVersion: "1.6.0",
		ID:            id,
		Modified:      "2026-08-01T00:00:00Z",
		Summary:       "summary " + id,
		Severity:      []Severity{{Type: SeverityCVSS3, Score: "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:N/A:N"}},
		Affected: []Affected{{
			Package: Package{Ecosystem: EcosystemGo, Name: p19Module},
			Ranges:  []Range{{Type: RangeSemver, Events: events}},
		}},
		References: []Ref{{Type: "ADVISORY", URL: "https://advisories.example.test/" + id}},
	}
}

func TestFeedSignVerifyAndParseErrorsP19(t *testing.T) {
	t.Parallel()

	pub, priv := p19Keypair(t)
	otherPub, _ := p19Keypair(t)
	ts := time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)

	f := NewFeed("security-team", ts, []Advisory{
		p19Advisory("GHSA-1111-2222-3333", []Event{{Introduced: "0"}, {Fixed: "1.2.0"}}),
	})
	raw, sig, err := f.Sign(priv)
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	verified, err := VerifyFeed(raw, sig, pub)
	if err != nil {
		t.Fatalf("VerifyFeed: %v", err)
	}
	if verified.Author != "security-team" || verified.Modified != "2026-08-10T12:00:00Z" || len(verified.Advisories) != 1 {
		t.Fatalf("unexpected verified feed: %+v", verified)
	}

	if _, err := VerifyFeed(raw, sig, otherPub); !errors.Is(err, sigbundle.ErrBadSignature) {
		t.Fatalf("VerifyFeed wrong key err = %v, want ErrBadSignature", err)
	}
	wrongDomainSig := sigbundle.Sign(sigbundle.TagReporting, raw, priv)
	if _, err := VerifyFeed(raw, wrongDomainSig, pub); !errors.Is(err, sigbundle.ErrBadSignature) {
		t.Fatalf("VerifyFeed wrong domain err = %v, want ErrBadSignature", err)
	}

	badFeeds := []struct {
		name string
		raw  string
	}{
		{"invalid json", `{`},
		{"unsupported schema_version", `{"schema_version":9,"author":"a","modified":"2026-08-10T00:00:00Z","advisories":[]}`},
		{"blank advisory id", `{"schema_version":1,"author":"a","modified":"2026-08-10T00:00:00Z","advisories":[{"id":" ","affected":[{"package":{"ecosystem":"Go","name":"x"}}]}]}`},
		{"empty affected", `{"schema_version":1,"author":"a","modified":"2026-08-10T00:00:00Z","advisories":[{"id":"GHSA-1","affected":[]}]}`},
	}
	for _, tc := range badFeeds {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := ParseFeed([]byte(tc.raw)); err == nil {
				t.Fatalf("ParseFeed(%s) expected error", tc.name)
			}
		})
	}
}

func TestCheckUncheckableVersionsP19(t *testing.T) {
	t.Parallel()

	f := NewFeed("sec", time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC), nil)
	for _, ver := range []string{"", "   ", "dev", "not-a-semver", "abc1234"} {
		t.Run("ver_"+ver, func(t *testing.T) {
			t.Parallel()
			if _, err := f.Check(p19Module, ver); !errors.Is(err, ErrVersionNotCheckable) {
				t.Fatalf("Check(%q) err = %v, want ErrVersionNotCheckable", ver, err)
			}
		})
	}
}

func TestCheckRangeAndVersionMatchingP19(t *testing.T) {
	t.Parallel()

	advReopened := p19Advisory("GHSA-reopen", []Event{
		{Introduced: "1.0.0"},
		{Fixed: "1.2.0"},
		{Introduced: "1.3.0"},
		{Fixed: "1.5.0"},
	})
	advOpenUpper := p19Advisory("GHSA-open", []Event{
		{Introduced: "2.0.0"},
	})
	advExplicit := Advisory{
		ID:       "GHSA-explicit",
		Modified: "2026-08-01T00:00:00Z",
		Affected: []Affected{{
			Package:  Package{Ecosystem: EcosystemGo, Name: p19Module},
			Versions: []string{"1.2.5"},
		}},
	}
	advOtherPkg := Advisory{
		ID:       "GHSA-other",
		Modified: "2026-08-01T00:00:00Z",
		Affected: []Affected{{
			Package: Package{Ecosystem: "PyPI", Name: p19Module},
			Ranges:  []Range{{Type: RangeSemver, Events: []Event{{Introduced: "0"}}}},
		}},
	}

	f := NewFeed("sec", time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC), []Advisory{
		advReopened, advOpenUpper, advExplicit, advOtherPkg,
	})

	cases := []struct {
		version string
		wantIDs []string
	}{
		{"0.9", nil},
		{"1.0.0", []string{"GHSA-reopen"}},
		{"1.2.0", nil},
		{"1.2.5", []string{"GHSA-explicit"}},
		{"1.3.5", []string{"GHSA-reopen"}},
		{"1.5.0", nil},
		{"2.1.0", []string{"GHSA-open"}},
	}

	for _, tc := range cases {
		t.Run(tc.version, func(t *testing.T) {
			t.Parallel()
			rep, err := f.Check(p19Module, tc.version)
			if err != nil {
				t.Fatalf("Check(%s): %v", tc.version, err)
			}
			if !rep.Determined() {
				t.Fatalf("expected Determined report, got unevaluable: %+v", rep.Unevaluable)
			}
			if len(rep.Findings) != len(tc.wantIDs) {
				t.Fatalf("Check(%s) findings = %+v, want IDs %v", tc.version, rep.Findings, tc.wantIDs)
			}
			for i, id := range tc.wantIDs {
				if rep.Findings[i].ID != id {
					t.Fatalf("finding[%d].ID = %q, want %q", i, rep.Findings[i].ID, id)
				}
			}
		})
	}
}

func TestCheckUnevaluableAndPrecedenceP19(t *testing.T) {
	t.Parallel()

	advNonSemver := Advisory{
		ID:       "GHSA-git",
		Modified: "2026-08-01T00:00:00Z",
		Affected: []Affected{{
			Package: Package{Ecosystem: EcosystemGo, Name: p19Module},
			Ranges:  []Range{{Type: "GIT", Events: []Event{{Introduced: "0"}}}},
		}},
	}
	advBadIntro := p19Advisory("GHSA-bad-intro", []Event{{Introduced: "not-semver"}})
	advBadFixed := p19Advisory("GHSA-bad-fixed", []Event{{Introduced: "0"}, {Fixed: "not-semver"}})
	advHitBeatsUneval := Advisory{
		ID:       "GHSA-hit-wins",
		Modified: "2026-08-01T00:00:00Z",
		Affected: []Affected{{
			Package: Package{Ecosystem: EcosystemGo, Name: p19Module},
			Ranges: []Range{
				{Type: "ECOSYSTEM", Events: []Event{{Introduced: "0"}}},
				{Type: RangeSemver, Events: []Event{{Introduced: "0"}, {Fixed: "2.0.0"}}},
			},
		}},
	}

	f := NewFeed("sec", time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC), []Advisory{
		advNonSemver, advBadIntro, advBadFixed, advHitBeatsUneval,
	})
	rep, err := f.Check(p19Module, "1.0.0")
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if rep.Determined() {
		t.Fatal("expected report to be undetermined")
	}
	if len(rep.Findings) != 1 || rep.Findings[0].ID != "GHSA-hit-wins" {
		t.Fatalf("unexpected findings: %+v", rep.Findings)
	}
	if len(rep.Unevaluable) != 3 {
		t.Fatalf("expected 3 unevaluable advisories, got %+v", rep.Unevaluable)
	}
}

func TestHelperSelectionP19(t *testing.T) {
	t.Parallel()

	adv := Advisory{
		Affected: []Affected{
			{
				Package: Package{Ecosystem: EcosystemGo, Name: "other/module"},
				Ranges:  []Range{{Type: RangeSemver, Events: []Event{{Fixed: "0.1.0"}}}},
			},
			{
				Package: Package{Ecosystem: EcosystemGo, Name: p19Module},
				Ranges: []Range{
					{Type: RangeSemver, Events: []Event{{Fixed: "2.0.0"}, {Fixed: "bad"}}},
					{Type: RangeSemver, Events: []Event{{Fixed: "1.4.2"}}},
				},
			},
		},
	}
	if got := lowestFixed(adv, p19Module); got != "1.4.2" {
		t.Fatalf("lowestFixed = %q, want 1.4.2", got)
	}

	if got := highestSeverity([]Severity{{Type: "OTHER", Score: "low"}, {Type: SeverityCVSS4, Score: "CVSS:4.0/high"}}); got != "CVSS:4.0/high" {
		t.Fatalf("highestSeverity = %q, want CVSS:4.0/high", got)
	}
	if got := highestSeverity([]Severity{{Type: "OTHER", Score: "medium"}}); got != "medium" {
		t.Fatalf("highestSeverity fallback = %q, want medium", got)
	}
	if got := highestSeverity(nil); got != "" {
		t.Fatalf("highestSeverity(nil) = %q, want empty", got)
	}

	if got := firstRef([]Ref{{URL: ""}, {URL: "https://first.test"}, {URL: "https://second.test"}}); got != "https://first.test" {
		t.Fatalf("firstRef = %q, want https://first.test", got)
	}
	if got := firstRef(nil); got != "" {
		t.Fatalf("firstRef(nil) = %q, want empty", got)
	}
}
