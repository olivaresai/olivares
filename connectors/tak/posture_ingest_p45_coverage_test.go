// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package tak

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/olivaresai/olivares/sdk/model"
)

type doerFuncP45 func(*http.Request) (*http.Response, error)

func (f doerFuncP45) Do(req *http.Request) (*http.Response, error) { return f(req) }

func TestExtractVersionSanitizeAndBoundNameP45(t *testing.T) {
	t.Parallel()

	if got := extractVersion(nil); got != "" {
		t.Fatalf("nil body = %q", got)
	}
	if got := extractVersion([]byte("not-json")); got != "" {
		t.Fatalf("invalid json = %q", got)
	}
	if got := extractVersion([]byte(`{"version":"5.2-RELEASE-1"}`)); got != "5.2-RELEASE-1" {
		t.Fatalf("top-level version = %q", got)
	}
	if got := extractVersion([]byte(`{"data":{"version":" 5.2.1 "}}`)); got != "5.2.1" {
		t.Fatalf("nested version = %q", got)
	}
	if got := sanitizeVersion("bad\nversion"); got != "" {
		t.Fatalf("control char version should be rejected: %q", got)
	}
	if got := sanitizeVersion(strings.Repeat("a", 65)); got != "" {
		t.Fatalf("overlong version should be rejected: %q", got)
	}

	if got := boundName("  \x00\n\t  "); got != "(unnamed)" {
		t.Fatalf("control-only boundName = %q, want (unnamed)", got)
	}
	longUTF8 := strings.Repeat("\u00e9", 40) // 80 bytes
	bounded := boundName(longUTF8)
	if len(bounded) > 64 || !utf8.ValidString(bounded) {
		t.Fatalf("boundName UTF-8 safety failed: len=%d valid=%v", len(bounded), utf8.ValidString(bounded))
	}
}

func TestPostureFindingsAllRulesAndSortingP45(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)
	cfg := Configuration{
		Network: &Network{
			Inputs: []Input{
				{Name: "streamtcp", Protocol: "stcp", Port: "8088"},
				{Name: "secure", Protocol: "tls", Port: "8089", Auth: "x509"},
			},
			Announce: &Announce{Enable: "TRUE"},
		},
		Security: &Security{
			TLS: &TLSConfig{
				Context:        "TLSv1.1",
				KeystorePass:   takDefaultPassword,
				TruststorePass: takDefaultPassword,
				CRL:            nil,
			},
		},
		CertificateSigning: &CertificateSigning{
			TAKServerCAConfig: &TAKServerCAConfig{KeystorePass: takDefaultPassword},
			MicrosoftCAConfig: &MicrosoftCAConfig{
				TruststorePass: takDefaultPassword,
				Password:       "inline-secret-value",
			},
		},
	}

	findings := postureFindings(cfg, "https://tak.example.test:8443", at)
	sortFindings(findings)

	counts := make(map[string]int)
	for _, f := range findings {
		counts[f.Kind]++
		// Sensitive values must never appear in any finding title.
		if strings.Contains(f.Title, takDefaultPassword) || strings.Contains(f.Title, "inline-secret-value") {
			t.Fatalf("secret leaked into finding title: %q", f.Title)
		}
	}
	if counts[findingInputUnencrypted] != 1 || counts[findingInputAnonymous] != 1 ||
		counts[findingSAAnnounceEnabled] != 1 || counts[findingTLSLegacyVersion] != 1 ||
		counts[findingNoCRL] != 1 || counts[findingDefaultKeystorePass] != 4 ||
		counts[findingMSCAInlinePassword] != 1 {
		t.Fatalf("unexpected finding counts: %+v", counts)
	}
}

func TestGatherPostureFileErrorsAndVersionProbeP45(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	badPath := filepath.Join(dir, "bad.xml")
	if err := os.WriteFile(badPath, []byte("<NotConfiguration/>"), 0o600); err != nil {
		t.Fatalf("write bad xml: %v", err)
	}

	// Unparseable config + reachable 200 probe with version.
	cfg := config{
		coreConfigPath: badPath,
		serverURL:      "https://tak.example.test:8443",
		versionPath:    defaultVersionPath,
		posture:        true,
	}
	doerOK := doerFuncP45(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"version":"5.2"}`)),
		}, nil
	})
	findings, err := gatherPosture(context.Background(), cfg, doerOK, at)
	if err != nil || len(findings) != 2 {
		t.Fatalf("gatherPosture = (%d findings, %v), want 2", len(findings), err)
	}
	if serverRef(cfg) != cfg.serverURL {
		t.Fatalf("serverRef = %q, want %q", serverRef(cfg), cfg.serverURL)
	}

	// Non-2xx status and transport error both map to findingAPIUnreachable without leaking body.
	f503 := versionProbe(context.Background(), cfg, doerFuncP45(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusServiceUnavailable,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("internal-stacktrace-secret")),
		}, nil
	}), cfg.serverURL, at)
	if f503.Kind != findingAPIUnreachable || f503.Severity != model.SeverityMedium || strings.Contains(f503.Title, "internal-stacktrace-secret") {
		t.Fatalf("unexpected 503 finding: %+v", f503)
	}

	fNet := versionProbe(context.Background(), cfg, doerFuncP45(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("dial tcp timeout")
	}), cfg.serverURL, at)
	if fNet.Kind != findingAPIUnreachable || fNet.Title != "TAK Server API unreachable" {
		t.Fatalf("unexpected transport error finding: %+v", fNet)
	}
}

func TestObserveOriginRefAndRejectionFindingsP45(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)
	srcHash := &Source{cfg: config{feedRef: "tak-main", uidMode: uidModeHash}}
	srcRaw := &Source{cfg: config{feedRef: "tak-main", uidMode: uidModeRaw}}

	if ref := srcHash.originRef("device-42"); !strings.HasPrefix(ref, "cot-uid:") || strings.Contains(ref, "device-42") {
		t.Fatalf("hashed originRef = %q", ref)
	}
	if ref := srcRaw.originRef("device-42"); ref != "device-42" {
		t.Fatalf("raw originRef = %q, want device-42", ref)
	}
	if confidenceFor(transportTCP) != model.ConfidenceApproximate {
		t.Fatalf("expected ConfidenceApproximate")
	}

	// Drop-track (stale < start) AND unbounded CE emits 1 EdgeObservation + 2 FindingReports.
	ev := Event{
		UID:          "device-42",
		Type:         "a-f-G-U-C",
		Start:        at,
		Stale:        at.Add(-time.Second),
		Point:        Point{Lat: 37.5, Lon: -122.1, CE: UnboundedError, LE: 10},
		DetailDigest: "abc123",
	}
	obs := srcHash.observe(ev, transportUDP, at)
	if len(obs) != 3 {
		t.Fatalf("observe returned %d observations, want 3", len(obs))
	}
	edge := obs[0].(model.EdgeObservation)
	if edge.ResourceKind != resourceKindCoTFeed || edge.ResourceRef != "tak-main" || edge.Mode != model.ModeWrite || edge.ToolRef != transportUDP {
		t.Fatalf("unexpected edge: %+v", edge)
	}
	if edge.Labels["cot_type"] != "a-f-G-U-C" || edge.Labels["cot_affiliation"] == "" {
		t.Fatalf("unexpected edge labels: %+v", edge.Labels)
	}
	if obs[1].(model.FindingReport).Kind != findingCoTDropTrack || obs[2].(model.FindingReport).Kind != findingCoTUnboundedError {
		t.Fatalf("unexpected findings: %+v, %+v", obs[1], obs[2])
	}

	// Rejection findings differentiate rate_limited (Medium) from malformed (Low).
	fRate := srcHash.rejectionFinding(reasonRateLimited, transportUDP, 5, at)
	if fRate.Kind != findingCoTRateLimited || fRate.Severity != model.SeverityMedium {
		t.Fatalf("unexpected rate-limited finding: %+v", fRate)
	}
	fMal := srcHash.rejectionFinding(reasonMalformed, transportTCP, 2, at)
	if fMal.Kind != findingCoTRejected || fMal.Severity != model.SeverityLow {
		t.Fatalf("unexpected malformed finding: %+v", fMal)
	}
}
