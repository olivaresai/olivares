// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package activationtest

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/license"
)

func p30NewService(t *testing.T, keys map[string]string) *Service {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate signing key: %v", err)
	}
	svc := New(keys)
	svc.Signer = priv
	svc.Now = func() time.Time { return time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC) }
	return svc
}

func p30PostJSON(t *testing.T, h http.Handler, path string, payload map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestKeyShapeAndChannelSetP30(t *testing.T) {
	if !keyShape("OLV-VALID-1234") {
		t.Error("expected valid key to pass keyShape")
	}
	if !keyShape("  OLV-TRIM-1234  ") {
		t.Error("expected trimmed valid key to pass keyShape")
	}
	if keyShape("short") {
		t.Error("expected <8 char key to fail keyShape")
	}
	if keyShape(strings.Repeat("a", 257)) {
		t.Error("expected >256 char key to fail keyShape")
	}
	if keyShape("OLV-HAS SPACE-123") {
		t.Error("expected interior whitespace key to fail keyShape")
	}
	if keyShape("OLV-CTRL-\x01-123") {
		t.Error("expected control character key to fail keyShape")
	}

	cases := map[string]string{
		license.EditionEngineer:   "eng",
		"  ENGINEER  ":            "eng",
		license.EditionEnterprise: "ent",
		"ENTERPRISE":              "ent",
		license.EditionBusiness:   "biz",
		"unknown":                 "biz",
	}
	for edition, want := range cases {
		if got := channelSet(edition); got != want {
			t.Errorf("channelSet(%q) = %q, want %q", edition, got, want)
		}
	}
}

func TestTokenTagDeterministicAndEmptyP30(t *testing.T) {
	if got := TokenTag(""); got != "" {
		t.Fatalf("TokenTag(\"\") = %q, want empty", got)
	}
	t1 := TokenTag("ort_token_alpha")
	t2 := TokenTag("ort_token_alpha")
	t3 := TokenTag("ort_token_beta")
	if len(t1) != 12 {
		t.Fatalf("len(TokenTag) = %d, want 12", len(t1))
	}
	if t1 != t2 {
		t.Fatalf("TokenTag not deterministic: %q vs %q", t1, t2)
	}
	if t1 == t3 {
		t.Fatalf("distinct tokens collided on TokenTag: %q", t1)
	}
}

func TestServiceDownAnswersAndNotFoundRoutesP30(t *testing.T) {
	svc := p30NewService(t, map[string]string{"TEST-LIC-0001": license.EditionBusiness})
	if got := svc.String(); got != "license service stand-in (1 keys)" {
		t.Fatalf("String() = %q", got)
	}

	// Unknown route returns 404 JSON.
	rec404 := httptest.NewRecorder()
	svc.ServeHTTP(rec404, httptest.NewRequest(http.MethodGet, "/connect/v2/unknown", nil))
	if rec404.Code != http.StatusNotFound {
		t.Fatalf("unknown route status = %d, want 404", rec404.Code)
	}

	// Canned answer overrides route.
	svc.Answers = map[string]Answer{
		"/connect/v2/activate": {Status: http.StatusTooManyRequests, ContentType: "text/plain", Body: "rate limited"},
	}
	recAns := p30PostJSON(t, svc, "/connect/v2/activate", map[string]any{})
	if recAns.Code != http.StatusTooManyRequests || recAns.Body.String() != "rate limited" || recAns.Header().Get("Content-Type") != "text/plain" {
		t.Fatalf("canned answer = (%d, %q, %q)", recAns.Code, recAns.Header().Get("Content-Type"), recAns.Body.String())
	}
	svc.Answers = nil

	// Down overrides all routes with 503 HTML.
	svc.Down = true
	recDown := httptest.NewRecorder()
	svc.ServeHTTP(recDown, httptest.NewRequest(http.MethodGet, "/connect/v2/unknown", nil))
	if recDown.Code != http.StatusServiceUnavailable || recDown.Header().Get("Content-Type") != "text/html" {
		t.Fatalf("Down response = (%d, %q)", recDown.Code, recDown.Header().Get("Content-Type"))
	}
}

func TestServiceActivateRefreshDeactivateAndHoldKeyP30(t *testing.T) {
	const key = "TEST-LIC-9999"
	const fp = "fp-server-01"
	svc := p30NewService(t, map[string]string{key: license.EditionBusiness})
	svc.PaidThrough = time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	svc.RefreshAfter = 30 * time.Minute

	// Non-JSON content type is rejected with 400.
	badCT := httptest.NewRecorder()
	svc.ServeHTTP(badCT, httptest.NewRequest(http.MethodPost, "/connect/v2/activate", strings.NewReader("{}")))
	if badCT.Code != http.StatusBadRequest {
		t.Fatalf("missing Content-Type status = %d, want 400", badCT.Code)
	}

	// Short key shape -> 400; unknown key -> 403.
	if rec := p30PostJSON(t, svc, "/connect/v2/activate", map[string]any{"key": "short", "fingerprint": fp}); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad key shape status = %d, want 400", rec.Code)
	}
	if rec := p30PostJSON(t, svc, "/connect/v2/activate", map[string]any{"key": "OLV-UNKNOWN-99", "fingerprint": fp}); rec.Code != http.StatusForbidden {
		t.Fatalf("unknown key status = %d, want 403", rec.Code)
	}

	// Valid activation returns license, instance_id, refresh_token and paid_through.
	actRec := p30PostJSON(t, svc, "/connect/v2/activate", map[string]any{"key": key, "fingerprint": fp})
	if actRec.Code != http.StatusOK {
		t.Fatalf("activate status = %d body = %s", actRec.Code, actRec.Body.String())
	}
	var actBody map[string]any
	if err := json.Unmarshal(actRec.Body.Bytes(), &actBody); err != nil {
		t.Fatalf("decode activate response: %v", err)
	}
	instID := str(actBody, "instance_id")
	rt := str(actBody, "refresh_token")
	if !strings.HasPrefix(instID, "inst_") || !strings.HasPrefix(rt, "ort_") || str(actBody, "paid_through") == "" {
		t.Fatalf("unexpected activate payload: %v", actBody)
	}
	if svc.RetiredUses(instID) != 0 || svc.RetiredUses("inst_missing") != 0 {
		t.Fatal("expected zero RetiredUses")
	}

	// HoldKey moves the key elsewhere, so refreshing the old instance returns instance_deactivated.
	svc.HoldKey(key)
	refRec := p30PostJSON(t, svc, "/connect/v2/refresh", map[string]any{
		"instance_id": instID, "refresh_token": rt, "fingerprint": fp,
	})
	if refRec.Code != http.StatusForbidden || !strings.Contains(refRec.Body.String(), "instance_deactivated") {
		t.Fatalf("refresh after HoldKey = (%d, %s)", refRec.Code, refRec.Body.String())
	}

	// Deactivate rejects refresh tokens and invalid instance IDs, and accepts already-ended idempotently.
	if rec := p30PostJSON(t, svc, "/connect/v2/deactivate", map[string]any{"key": rt, "instance_id": instID}); rec.Code != http.StatusForbidden {
		t.Fatalf("deactivate with refresh token status = %d, want 403", rec.Code)
	}
	if rec := p30PostJSON(t, svc, "/connect/v2/deactivate", map[string]any{"key": key, "instance_id": "bad_id"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("deactivate with bad instance_id status = %d, want 400", rec.Code)
	}
	if rec := p30PostJSON(t, svc, "/connect/v2/deactivate", map[string]any{"key": key, "instance_id": instID}); rec.Code != http.StatusOK {
		t.Fatalf("deactivate ended instance status = %d, want 200", rec.Code)
	}
}

func TestServiceDoorUnauthorizedAndDownloadPathValidationP30(t *testing.T) {
	const key = "OLV-ENG-4321"
	svc := p30NewService(t, map[string]string{key: license.EditionEngineer})

	// Missing Basic auth -> 401 with WWW-Authenticate.
	unauth := httptest.NewRecorder()
	svc.ServeHTTP(unauth, httptest.NewRequest(http.MethodGet, "/connect/v2/apt/dists/entitled-stable/Release", nil))
	if unauth.Code != http.StatusUnauthorized || unauth.Header().Get("WWW-Authenticate") == "" {
		t.Fatalf("unauthenticated door = (%d, %q)", unauth.Code, unauth.Header().Get("WWW-Authenticate"))
	}

	// Activate to obtain a valid channel credential.
	actRec := p30PostJSON(t, svc, "/connect/v2/activate", map[string]any{"key": key, "fingerprint": "fp-door-1"})
	if actRec.Code != http.StatusOK {
		t.Fatalf("activate status = %d", actRec.Code)
	}
	var actBody map[string]any
	if err := json.Unmarshal(actRec.Body.Bytes(), &actBody); err != nil {
		t.Fatal(err)
	}
	pc, _ := actBody["package_credential"].(map[string]any)
	pass := str(pc, "password")

	// Valid credential with unset RepoDir -> 404 not_found.
	reqRepo := httptest.NewRequest(http.MethodGet, "/connect/v2/apt/dists/entitled-stable/Release", nil)
	reqRepo.SetBasicAuth("license", pass)
	recRepo := httptest.NewRecorder()
	svc.ServeHTTP(recRepo, reqRepo)
	if recRepo.Code != http.StatusNotFound {
		t.Fatalf("door without RepoDir status = %d, want 404", recRepo.Code)
	}

	// Valid credential with malformed download path -> 404 object_unknown.
	reqDL := httptest.NewRequest(http.MethodGet, "/connect/v2/download/not-a-segment/biz/file.tgz", nil)
	reqDL.SetBasicAuth("license", pass)
	recDL := httptest.NewRecorder()
	svc.ServeHTTP(recDL, reqDL)
	if recDL.Code != http.StatusNotFound || !strings.Contains(recDL.Body.String(), "object_unknown") {
		t.Fatalf("invalid download path = (%d, %s)", recDL.Code, recDL.Body.String())
	}

	// Refuse closes the door even for a valid credential.
	svc.Refuse = "license_inactive"
	reqRef := httptest.NewRequest(http.MethodGet, "/connect/v2/apt/dists/entitled-stable/Release", nil)
	reqRef.SetBasicAuth("license", pass)
	recRef := httptest.NewRecorder()
	svc.ServeHTTP(recRef, reqRef)
	if recRef.Code != http.StatusUnauthorized {
		t.Fatalf("door while Refuse set status = %d, want 401", recRef.Code)
	}
}
