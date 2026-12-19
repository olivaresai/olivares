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

func TestHelpersP16(t *testing.T) {
	t.Parallel()

	// rfc3339
	if got := rfc3339(time.Time{}); got != "" {
		t.Fatalf("rfc3339(zero) = %q, want empty", got)
	}
	loc := time.FixedZone("UTC+2", 2*3600)
	ts := time.Date(2026, 12, 15, 10, 30, 0, 500_000_000, loc)
	if got := rfc3339(ts); got != "2026-12-15T08:30:00.5Z" {
		t.Fatalf("rfc3339(ts) = %q, want 2026-12-15T08:30:00.5Z", got)
	}

	// isLowerHexLoose
	hexCases := []struct {
		in   string
		want bool
	}{
		{in: "", want: false},
		{in: "0123456789abcdef", want: true},
		{in: "deadBEEF", want: false},
		{in: "abcdg", want: false},
	}
	for _, tc := range hexCases {
		if got := isLowerHexLoose(tc.in); got != tc.want {
			t.Fatalf("isLowerHexLoose(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}

	// clampStr
	clampCases := []struct {
		in   string
		n    int
		want string
	}{
		{in: "abc", n: 5, want: "abc"},
		{in: "abc", n: 3, want: "abc"},
		{in: "abcdef", n: 4, want: "abc…"},
		{in: "abcdef", n: 1, want: "…"},
		{in: "abcdef", n: 0, want: ""},
		{in: "\u00e1\u00e9\u00ed\u00f3\u00fa", n: 3, want: "\u00e1\u00e9…"},
	}
	for _, tc := range clampCases {
		if got := clampStr(tc.in, tc.n); got != tc.want {
			t.Fatalf("clampStr(%q, %d) = %q, want %q", tc.in, tc.n, got, tc.want)
		}
	}
}

func TestDescribeSuffixAndCommitHelpersP16(t *testing.T) {
	t.Parallel()

	distCases := []struct {
		in   string
		want bool
	}{
		{in: "", want: false},
		{in: "0", want: true},
		{in: "12", want: true},
		{in: "07", want: false},
		{in: "1a", want: false},
	}
	for _, tc := range distCases {
		if got := isCommitDistance(tc.in); got != tc.want {
			t.Fatalf("isCommitDistance(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}

	objCases := []struct {
		in   string
		want bool
	}{
		{in: "g1234", want: true},
		{in: "gabcdef012", want: true},
		{in: "g123", want: false},
		{in: "x1234", want: false},
		{in: "gABCD", want: false},
	}
	for _, tc := range objCases {
		if got := isAbbrevObject(tc.in); got != tc.want {
			t.Fatalf("isAbbrevObject(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}

	if got := describeSuffix("not-a-version"); got != "" {
		t.Fatalf("describeSuffix(invalid) = %q, want empty", got)
	}
	if got := describeSuffix("v1.0.3"); got != "" {
		t.Fatalf("describeSuffix(clean tag) = %q, want empty", got)
	}
	if got := describeSuffix("v1.0.3-dirty+meta"); got != "" {
		t.Fatalf("describeSuffix(non-release v-dirty) = %q, want empty", got)
	}
	if got := describeSuffix("1.0.3-4-g1a2b3c4"); got != "" {
		t.Fatalf("describeSuffix(non-release git-describe) = %q, want empty", got)
	}
	if got := describeSuffix("v1.0.3-rc.1"); got != "" {
		t.Fatalf("describeSuffix(rc.1) = %q, want empty", got)
	}
}

func TestMeasuredReleaseAndIdentityBranchesP16(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name          string
		version       string
		keyOrigin     string
		wantPublished bool
		wantStatus    string
		wantSubstr    string
	}{
		{
			name:          "unstamped dev",
			version:       "dev",
			keyOrigin:     "none",
			wantPublished: false,
			wantStatus:    releaseStatusNotPublished,
			wantSubstr:    "beta: no tag",
		},
		{
			name:          "release candidate",
			version:       "1.0.3-rc.1",
			keyOrigin:     "release",
			wantPublished: false,
			wantStatus:    releaseStatusNotPublished,
			wantSubstr:    "release candidate of 1.0.3",
		},
		{
			name:          "non-semver commit hash",
			version:       "abc1234",
			keyOrigin:     "release",
			wantPublished: false,
			wantStatus:    releaseStatusNotPublished,
			wantSubstr:    "not a semantic version",
		},
		{
			name:          "local git describe build",
			version:       "1.0.3-2-gdeadbeef",
			keyOrigin:     "release",
			wantPublished: false,
			wantStatus:    releaseStatusNotPublished,
			wantSubstr:    "not a semantic version",
		},
		{
			name:          "clean version without release key",
			version:       "1.0.3",
			keyOrigin:     "none",
			wantPublished: false,
			wantStatus:    releaseStatusNotPublished,
			wantSubstr:    "ota-key=none",
		},
		{
			name:          "release shaped with anchor",
			version:       "1.0.3",
			keyOrigin:     "release",
			wantPublished: true,
			wantStatus:    releaseStatusPublished,
			wantSubstr:    "release-stamped 1.0.3",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rel := measuredRelease(tc.version, tc.keyOrigin)
			if rel.Published != tc.wantPublished || rel.Status != tc.wantStatus {
				t.Fatalf("got (Published=%v, Status=%q), want (%v, %q)", rel.Published, rel.Status, tc.wantPublished, tc.wantStatus)
			}
			if !strings.Contains(rel.Reason, tc.wantSubstr) {
				t.Fatalf("Reason = %q, want substring %q", rel.Reason, tc.wantSubstr)
			}
			if rel.Provenance.Kind != releaseProvenanceSelfDeclared || rel.Provenance.Attested {
				t.Fatalf("unexpected Provenance: %+v", rel.Provenance)
			}
			if rel.SignatureStatus != "not_verified" || !rel.VerifierAvailable || rel.TransparencyLog.Verified {
				t.Fatalf("unexpected invariant fields: %+v", rel)
			}
			if tc.wantPublished && rel.SignatureReason != releasePublishedSigReason {
				t.Fatalf("published SignatureReason = %q, want %q", rel.SignatureReason, releasePublishedSigReason)
			}
			if !tc.wantPublished && rel.SignatureReason != releaseSigReason {
				t.Fatalf("unpublished SignatureReason = %q, want %q", rel.SignatureReason, releaseSigReason)
			}
		})
	}
}

func TestCandidateOfAndReadHandlerP16(t *testing.T) {
	t.Parallel()

	if !isCandidate("1.0-rc.2") || candidateOf("1.0-rc.2") != "1.0.0" {
		t.Fatalf("1.0-rc.2 candidateOf = %q, want 1.0.0", candidateOf("1.0-rc.2"))
	}
	if !isCandidate("1.2.3-rc.4") || candidateOf("1.2.3-rc.4") != "1.2.3" {
		t.Fatalf("1.2.3-rc.4 candidateOf = %q, want 1.2.3", candidateOf("1.2.3-rc.4"))
	}
	if isCandidate("1.2.3") {
		t.Fatalf("1.2.3 should not be a candidate")
	}

	fixed := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	m := New(
		WithClock(nil),
		WithClock(func() time.Time { return fixed }),
		WithBuildInfo(BuildInfo{Version: "1.0.3", Commit: "cafebabe"}),
	)
	if m.build.Date != "unknown" {
		t.Fatalf("empty BuildInfo.Date should preserve default unknown, got %q", m.build.Date)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/m/observability/attestation", nil)
	m.Read(rec, req, api.ModuleContext{})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var dto attestationDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &dto); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if dto.CapturedAt != "2026-12-15T09:00:00Z" || dto.Binary.Version != "1.0.3" || dto.Binary.Commit != "cafebabe" || dto.Binary.Status != "measured" {
		t.Fatalf("unexpected response DTO: %+v", dto)
	}
	if dto.Pipeline.Status != "declared" || len(dto.Pipeline.Workflows) != len(releasePipelineWorkflows) {
		t.Fatalf("unexpected pipeline DTO: %+v", dto.Pipeline)
	}
}
