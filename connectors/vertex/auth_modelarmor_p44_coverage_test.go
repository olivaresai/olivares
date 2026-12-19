// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package vertex

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

type roundTripFuncP44 func(*http.Request) (*http.Response, error)

func (f roundTripFuncP44) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestParseRSAPrivateKeyAndHelpersP44(t *testing.T) {
	t.Parallel()

	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	pkcs8DER, err := x509.MarshalPKCS8PrivateKey(rsaKey)
	if err != nil {
		t.Fatalf("marshal pkcs8: %v", err)
	}
	pkcs8PEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8DER}))
	if parsed, err := parseRSAPrivateKey(pkcs8PEM); err != nil || parsed.N.Cmp(rsaKey.N) != 0 {
		t.Fatalf("parseRSAPrivateKey PKCS8 failed: err=%v", err)
	}

	pkcs1PEM := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(rsaKey)}))
	if parsed, err := parseRSAPrivateKey(pkcs1PEM); err != nil || parsed.N.Cmp(rsaKey.N) != 0 {
		t.Fatalf("parseRSAPrivateKey PKCS1 failed: err=%v", err)
	}

	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate ec key: %v", err)
	}
	ecDER, err := x509.MarshalPKCS8PrivateKey(ecKey)
	if err != nil {
		t.Fatalf("marshal ec pkcs8: %v", err)
	}
	ecPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: ecDER}))
	if _, err := parseRSAPrivateKey(ecPEM); err == nil || !strings.Contains(err.Error(), "not an RSA key") {
		t.Fatalf("expected non-RSA error, got %v", err)
	}

	if _, err := parseRSAPrivateKey("not-a-pem"); err == nil || !strings.Contains(err.Error(), "not valid PEM") {
		t.Fatalf("expected invalid PEM error, got %v", err)
	}
	corruptPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("corrupt")}))
	if _, err := parseRSAPrivateKey(corruptPEM); err == nil {
		t.Fatal("expected error for corrupt DER bytes")
	}

	if got := b64url([]byte("hello")); got != base64.RawURLEncoding.EncodeToString([]byte("hello")) {
		t.Fatalf("b64url = %q", got)
	}
	if got := firstNonEmpty("", "", "chosen", "later"); got != "chosen" {
		t.Fatalf("firstNonEmpty = %q, want chosen", got)
	}
	if got := firstNonEmpty("", ""); got != "" {
		t.Fatalf("firstNonEmpty all empty = %q", got)
	}
}

func TestSATokenSourceMintAndCachingP44(t *testing.T) {
	t.Parallel()

	if _, err := newSATokenSource([]byte(`{bad-secret-json`), nil, ""); err == nil || strings.Contains(err.Error(), "bad-secret") {
		t.Fatalf("expected static invalid JSON error, got %v", err)
	}
	if _, err := newSATokenSource([]byte(`{"client_email":"sa@example.iam.gserviceaccount.com"}`), nil, ""); err == nil {
		t.Fatal("expected error when private_key is missing")
	}

	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	pkcs8DER, err := x509.MarshalPKCS8PrivateKey(rsaKey)
	if err != nil {
		t.Fatalf("marshal pkcs8: %v", err)
	}
	saJSON, err := json.Marshal(serviceAccount{
		ClientEmail:  "reader@proj.iam.gserviceaccount.com",
		PrivateKey:   string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8DER})),
		PrivateKeyID: "kid-44",
		TokenURI:     "https://oauth2.googleapis.com/token",
	})
	if err != nil {
		t.Fatalf("marshal sa: %v", err)
	}

	calls := 0
	status := http.StatusOK
	respBody := `{"access_token":"tok-1","expires_in":30}`
	client := &http.Client{
		Transport: roundTripFuncP44(func(r *http.Request) (*http.Response, error) {
			calls++
			return &http.Response{
				StatusCode: status,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(respBody)),
			}, nil
		}),
	}

	ts, err := newSATokenSource(saJSON, client, "https://token.local/exchange")
	if err != nil {
		t.Fatalf("newSATokenSource: %v", err)
	}
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	ts.now = func() time.Time { return now }

	// Verify assertion JWT signature.
	assertion, err := ts.assertion()
	if err != nil {
		t.Fatalf("assertion: %v", err)
	}
	parts := strings.Split(assertion, ".")
	if len(parts) != 3 {
		t.Fatalf("expected 3 JWT segments, got %d", len(parts))
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		t.Fatalf("decode signature: %v", err)
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(&rsaKey.PublicKey, crypto.SHA256, digest[:], sig); err != nil {
		t.Fatalf("RS256 signature verification failed: %v", err)
	}

	// First token mints and caches for half of short 30s TTL (15s).
	tok, err := ts.token(context.Background())
	if err != nil || tok != "tok-1" || calls != 1 {
		t.Fatalf("first token: tok=%q calls=%d err=%v", tok, calls, err)
	}
	now = now.Add(10 * time.Second)
	tok, err = ts.token(context.Background())
	if err != nil || tok != "tok-1" || calls != 1 {
		t.Fatalf("cached token: tok=%q calls=%d err=%v", tok, calls, err)
	}

	// Advance past expiry; non-2xx fails without leaking body.
	now = now.Add(10 * time.Second)
	status = http.StatusForbidden
	respBody = `{"error":"secret-body-detail"}`
	if _, err := ts.token(context.Background()); err == nil || !strings.Contains(err.Error(), "status 403") || strings.Contains(err.Error(), "secret-body-detail") {
		t.Fatalf("expected redacted 403 error, got %v", err)
	}

	// Missing access_token fails.
	status = http.StatusOK
	respBody = `{}`
	if _, err := ts.token(context.Background()); err == nil || !strings.Contains(err.Error(), "no access_token") {
		t.Fatalf("expected no access_token error, got %v", err)
	}
}

func TestModelArmorHelpersAndInversionP44(t *testing.T) {
	t.Parallel()

	var fc armorFilters
	fc.RaiSettings.RaiFilters = []struct {
		FilterType      string `json:"filterType"`
		ConfidenceLevel string `json:"confidenceLevel"`
	}{
		{FilterType: "HATE_SPEECH", ConfidenceLevel: "high"},
		{FilterType: "   ", ConfidenceLevel: "LOW_AND_ABOVE"},
		{FilterType: "DANGEROUS", ConfidenceLevel: "LOW_AND_ABOVE"},
	}
	cats, perm := raiSummary(fc)
	if !reflect.DeepEqual(cats, []string{"DANGEROUS", "HATE_SPEECH"}) {
		t.Fatalf("raiSummary categories = %v", cats)
	}
	if !reflect.DeepEqual(perm, []string{"HATE_SPEECH"}) {
		t.Fatalf("raiSummary permissiveHigh = %v, want [HATE_SPEECH]", perm)
	}

	if !enforced(" enabled ") || enforced("DISABLED") || enforced("") {
		t.Fatal("enforced check failed")
	}
	if got := templateEnforcementType(""); got != templateInspectAndBlock {
		t.Fatalf("empty enforcement = %q", got)
	}
	if got := templateEnforcementType("ENFORCEMENT_TYPE_UNSPECIFIED"); got != templateInspectAndBlock {
		t.Fatalf("unspecified enforcement = %q", got)
	}
	if got := templateEnforcementType(templateInspectOnly); got != templateInspectOnly {
		t.Fatalf("inspect-only enforcement = %q", got)
	}

	var md armorTemplateMetadata
	if got := templateFilterVersion(md); got != "stable-default" {
		t.Fatalf("default filter version = %q", got)
	}
	md.FilterVersionSelector.Version = "v3"
	if got := templateFilterVersion(md); got != "v3" {
		t.Fatalf("version fallback = %q", got)
	}
	md.FilterVersionSelector.Alias = filterAliasLegacy
	if got := templateFilterVersion(md); got != filterAliasLegacy {
		t.Fatalf("alias precedence = %q", got)
	}
	if !legacyOrRetiredFilterAlias(filterAliasLegacy) || !legacyOrRetiredFilterAlias(filterAliasRetired) || legacyOrRetiredFilterAlias("LATEST") {
		t.Fatal("legacyOrRetiredFilterAlias check failed")
	}
	if !containsFold([]string{" ai_platform "}, serviceAIPlatform) || containsFold([]string{"other"}, serviceAIPlatform) {
		t.Fatal("containsFold check failed")
	}
	if got := templateLeaf("projects/p/locations/us-central1/templates/prod-guard"); got != "prod-guard" {
		t.Fatalf("templateLeaf = %q", got)
	}
}

func TestModelArmorFindingsAndFloorDriftP44(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)

	// Template with no RAI and no PI -> Medium.
	weakTpl := armorTemplate{Name: "projects/p/locations/us-central1/templates/empty"}
	fWeak := armorTemplateFinding("us-central1", weakTpl, at)
	if fWeak.Severity != model.SeverityMedium || !strings.Contains(fWeak.Title, "no RAI harm filters") {
		t.Fatalf("unexpected weak template finding: %+v", fWeak)
	}

	// Template with RAI + PI + inspect-only + legacy alias -> Low.
	inspectTpl := armorTemplate{
		Name: "projects/p/locations/us-central1/templates/inspect",
		TemplateMetadata: armorTemplateMetadata{
			EnforcementType: templateInspectOnly,
		},
	}
	inspectTpl.TemplateMetadata.FilterVersionSelector.Alias = filterAliasRetired
	inspectTpl.FilterConfig.PiAndJailbreakFilterSettings.FilterEnforcement = "ENABLED"
	inspectTpl.FilterConfig.RaiSettings.RaiFilters = []struct {
		FilterType      string `json:"filterType"`
		ConfidenceLevel string `json:"confidenceLevel"`
	}{{FilterType: "DANGEROUS", ConfidenceLevel: "LOW_AND_ABOVE"}}
	fInspect := armorTemplateFinding("us-central1", inspectTpl, at)
	if fInspect.Severity != model.SeverityLow || !strings.Contains(fInspect.Title, "inspect-only") || !strings.Contains(fInspect.Title, "legacy/retired") {
		t.Fatalf("unexpected inspect template finding: %+v", fInspect)
	}

	// Project floor: enforcing + bound to AI_PLATFORM + MCP inspect-only -> Low.
	fs := floorSetting{
		EnableFloorSettingEnforcement: true,
		IntegratedServices:            []string{serviceAIPlatform, serviceGoogleMCPServer},
		AIPlatformFloorSetting:        floorServiceSetting{InspectAndBlock: true, EnableCloudLogging: true},
		GoogleMcpServerFloorSetting:   floorServiceSetting{InspectOnly: true},
	}
	fFloor := projectArmorFloorFinding("proj-1", fs, at)
	if fFloor.Severity != model.SeverityLow || !strings.Contains(fFloor.Title, "MCP leg inspect-only") {
		t.Fatalf("unexpected project floor finding: %+v", fFloor)
	}

	// Conformance floor disabled -> Medium.
	fConf := conformanceArmorFloorFinding("organization", "123", "organizations/123", floorSetting{}, at)
	if fConf.Severity != model.SeverityMedium || !strings.Contains(fConf.Title, "enforcement disabled") {
		t.Fatalf("unexpected conformance floor finding: %+v", fConf)
	}

	// Floor drift: expectations disabled -> ok=false.
	srcNoExp := &Source{cfg: config{project: "proj-1"}}
	if _, ok := srcNoExp.armorFloorDrift(fs, false, at); ok {
		t.Fatal("expected no drift when expectations disabled")
	}

	// Floor drift: absent floor -> drift.
	srcExp := &Source{cfg: config{
		project:            "proj-1",
		expectFloorEnforce: true,
		expectFloorBlock:   true,
		expectFloorLogging: true,
	}}
	if fDrift, ok := srcExp.armorFloorDrift(floorSetting{}, false, at); !ok || !strings.Contains(fDrift.Title, "floor absent") {
		t.Fatalf("expected floor absent drift, got (%+v, %v)", fDrift, ok)
	}

	// Floor drift: compliant -> ok=false.
	if _, ok := srcExp.armorFloorDrift(fs, true, at); ok {
		t.Fatal("expected compliant floor to have no drift")
	}

	// Floor drift: multiple violations -> drift.
	if fDrift, ok := srcExp.armorFloorDrift(floorSetting{}, true, at); !ok ||
		!strings.Contains(fDrift.Title, "enforcement disabled") ||
		!strings.Contains(fDrift.Title, "not bound to AI_PLATFORM") ||
		!strings.Contains(fDrift.Title, "inspect-only, block expected") ||
		!strings.Contains(fDrift.Title, "cloud logging disabled, logging expected") {
		t.Fatalf("unexpected multi-violation drift: (%+v, %v)", fDrift, ok)
	}
}
