// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package attestation

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
)

func TestReleaseIdentityAllVerdictBranchesP38(t *testing.T) {
	// (1) Unstamped build.
	if pub, reason := releaseIdentity("dev", "release"); pub || reason != releaseReason {
		t.Fatalf("unstamped dev: pub=%v reason=%q", pub, reason)
	}
	if pub, reason := releaseIdentity("", "release"); pub || reason != releaseReason {
		t.Fatalf("unstamped empty: pub=%v reason=%q", pub, reason)
	}

	// (1a) Release candidate and nightly prerelease.
	if pub, reason := releaseIdentity("1.0.0-rc.2", "release"); pub || !strings.Contains(reason, "release candidate of 1.0.0") {
		t.Fatalf("candidate 1.0.0-rc.2: pub=%v reason=%q", pub, reason)
	}
	if !isCandidate("1.0.0-nightly.20260501.1") || candidateOf("1.0.0-nightly.20260501.1") != "1.0.0" {
		t.Fatalf("expected nightly prerelease to be classified as candidate of 1.0.0")
	}
	if isCandidate("1.0.0") {
		t.Fatalf("bare 1.0.0 must not be a candidate")
	}

	// (2) Non-semver stamp.
	if pub, reason := releaseIdentity("abc1234", "release"); pub || !strings.Contains(reason, "not a semantic version") {
		t.Fatalf("non-semver abc1234: pub=%v reason=%q", pub, reason)
	}

	// (4) Clean semver without release key origin.
	if pub, reason := releaseIdentity("1.0.0", "none"); pub || !strings.Contains(reason, "ota-key=none") {
		t.Fatalf("no anchor: pub=%v reason=%q", pub, reason)
	}
	if pub, reason := releaseIdentity("1.0.0", "misconfigured"); pub || !strings.Contains(reason, "ota-key="+"misconfigured") {
		t.Fatalf("misconfigured anchor: pub=%v reason=%q", pub, reason)
	}

	// (5) Both facts present.
	if pub, reason := releaseIdentity("1.0.0", "release"); !pub || !strings.Contains(reason, "release-stamped") || !strings.Contains(reason, "self-declared") {
		t.Fatalf("release-stamped 1.0.0: pub=%v reason=%q", pub, reason)
	}
	if pub, _ := releaseIdentity("0.10", "release"); !pub {
		t.Fatalf("historical 0.10 with release key expected pub=true")
	}
}

func TestDescribeSuffixAndGitHelpersP38(t *testing.T) {
	if got := describeSuffix("1.0.0"); got != "" {
		t.Fatalf("describeSuffix(1.0.0) = %q, want empty", got)
	}
	if got := describeSuffix("not-a-version"); got != "" {
		t.Fatalf("describeSuffix(not-a-version) = %q, want empty", got)
	}

	for _, tc := range []struct {
		in   string
		want bool
	}{
		{"0", true},
		{"12", true},
		{"", false},
		{"07", false},
		{"1a", false},
	} {
		if got := isCommitDistance(tc.in); got != tc.want {
			t.Errorf("isCommitDistance(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}

	for _, tc := range []struct {
		in   string
		want bool
	}{
		{"g1234", true},
		{"gabcdef01", true},
		{"g123", false},
		{"x1234", false},
		{"gABCD", false},
		{"", false},
	} {
		if got := isAbbrevObject(tc.in); got != tc.want {
			t.Errorf("isAbbrevObject(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestMeasuredReleaseBothPolaritiesP38(t *testing.T) {
	unpub := measuredRelease("dev", "none")
	if unpub.Published || unpub.Status != releaseStatusNotPublished {
		t.Fatalf("unexpected unpublished verdict: %+v", unpub)
	}
	if unpub.SignatureStatus != "not_verified" || unpub.SignatureReason != releaseSigReason {
		t.Fatalf("unexpected unpublished signature fields: %+v", unpub)
	}
	if !unpub.VerifierAvailable || unpub.TransparencyLog.Verified {
		t.Fatalf("unexpected verifier/tlog fields: %+v", unpub)
	}
	if unpub.Provenance.Kind != releaseProvenanceSelfDeclared || unpub.Provenance.Attested {
		t.Fatalf("unexpected provenance: %+v", unpub.Provenance)
	}

	pub := measuredRelease("1.0.0", "release")
	if !pub.Published || pub.Status != releaseStatusPublished {
		t.Fatalf("unexpected published verdict: %+v", pub)
	}
	if pub.SignatureStatus != "not_verified" || pub.SignatureReason != releasePublishedSigReason {
		t.Fatalf("unexpected published signature fields: %+v", pub)
	}
	if pub.Provenance.Kind != releaseProvenanceSelfDeclared || pub.Provenance.Attested {
		t.Fatalf("published provenance must remain self_declared/unattested: %+v", pub.Provenance)
	}
}

func TestModuleReadHTTPAndOptionsP38(t *testing.T) {
	origKeyOrigin := releaseKeyOrigin
	releaseKeyOrigin = func() string { return "release" }
	defer func() { releaseKeyOrigin = origKeyOrigin }()

	fixed := time.Date(2026, 9, 10, 11, 12, 13, 0, time.UTC)
	m := New(
		WithClock(nil), // nil clock must be ignored
		WithClock(func() time.Time { return fixed }),
		WithBuildInfo(BuildInfo{Version: "1.0.0"}),
	)
	if m.build.Version != "1.0.0" || m.build.Commit != "none" || m.build.Date != "unknown" {
		t.Fatalf("WithBuildInfo did not preserve unstamped defaults: %+v", m.build)
	}

	req := httptest.NewRequest(http.MethodGet, "/v1/m/observability/attestation", nil)
	rec := httptest.NewRecorder()
	m.Read(rec, req, api.ModuleContext{})

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var got attestationDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.CapturedAt != "2026-09-10T11:12:13Z" {
		t.Fatalf("CapturedAt = %q, want 2026-09-10T11:12:13Z", got.CapturedAt)
	}
	if got.Binary.Status != "measured" || got.Binary.Version != "1.0.0" {
		t.Fatalf("unexpected binary block: %+v", got.Binary)
	}
	if !got.Release.Published || got.Release.Status != releaseStatusPublished {
		t.Fatalf("unexpected release block: %+v", got.Release)
	}
	if got.Pipeline.Status != "declared" || len(got.Pipeline.Workflows) == 0 {
		t.Fatalf("unexpected pipeline block: %+v", got.Pipeline)
	}

	// declaredPipeline must return a defensive copy.
	p1 := declaredPipeline()
	p1.Workflows[0] = "mutated.yml"
	p2 := declaredPipeline()
	if p2.Workflows[0] == "mutated.yml" {
		t.Fatalf("declaredPipeline did not defensively copy Workflows slice")
	}
}

func TestUtilityHelpersRfc3339HexAndClampP38(t *testing.T) {
	if got := rfc3339(time.Time{}); got != "" {
		t.Fatalf("rfc3339(zero) = %q, want empty", got)
	}
	plusTwo := time.FixedZone("UTC+2", 2*3600)
	ts := time.Date(2026, 4, 5, 10, 0, 0, 0, plusTwo)
	if got := rfc3339(ts); got != "2026-04-05T08:00:00Z" {
		t.Fatalf("rfc3339(ts) = %q, want 2026-04-05T08:00:00Z", got)
	}

	if !isLowerHexLoose("0123456789abcdef") {
		t.Fatalf("expected valid lowercase hex to pass")
	}
	for _, bad := range []string{"", "ABCDEF", "12g4", "12 34"} {
		if isLowerHexLoose(bad) {
			t.Errorf("isLowerHexLoose(%q) = true, want false", bad)
		}
	}

	if got := clampStr("short", 10); got != "short" {
		t.Fatalf("clampStr(short) = %q", got)
	}
	if got := clampStr("abcdef", 4); got != "abc…" {
		t.Fatalf("clampStr(abcdef, 4) = %q, want abc…", got)
	}
	if got := clampStr("αβγδε", 3); got != "αβ…" {
		t.Fatalf("clampStr(multibyte) = %q, want αβ…", got)
	}
	if got := clampStr("abc", 0); got != "" {
		t.Fatalf("clampStr(abc, 0) = %q, want empty", got)
	}
}
