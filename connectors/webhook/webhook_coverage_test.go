// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package webhook

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
)

func TestWebhookCoverageExtractV1AndSignatureTimestamp(t *testing.T) {
	v1Cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"   ", ""},
		{"abcdef1234", "abcdef1234"},
		{"  abcdef1234  ", "abcdef1234"},
		{"t=1700000000,v1=deadbeef", "deadbeef"},
		{"t=1700000000, v2=other, v1= cafe01 ", "cafe01"},
		{"t=1700000000,v2=onlyv2", ""},
	}
	for _, tc := range v1Cases {
		if got := extractV1(tc.in); got != tc.want {
			t.Errorf("extractV1(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	tsCases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"deadbeef", ""},
		{"t=1700000000,v1=deadbeef", "1700000000"},
		{" v1=deadbeef , t= 1700000001 ", "1700000001"},
		{"v1=deadbeef", ""},
	}
	for _, tc := range tsCases {
		if got := SignatureTimestamp(tc.in); got != tc.want {
			t.Errorf("SignatureTimestamp(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestWebhookCoverageParseUnixTimestamp(t *testing.T) {
	ts, ok := parseUnixTimestamp(" 1700000000 ")
	if !ok || ts.Unix() != 1700000000 {
		t.Fatalf("got (%v, %v), want unix 1700000000", ts, ok)
	}
	ts0, ok0 := parseUnixTimestamp("0")
	if !ok0 || ts0.Unix() != 0 {
		t.Fatalf("got (%v, %v), want unix 0", ts0, ok0)
	}
	for _, bad := range []string{"", "   ", "abc", "12.34"} {
		if _, ok := parseUnixTimestamp(bad); ok {
			t.Errorf("parseUnixTimestamp(%q) unexpectedly succeeded", bad)
		}
	}
}

func TestWebhookCoverageVerifyWithinZeroToleranceAndSkew(t *testing.T) {
	secret := "whsec_" + "test_key"
	body := []byte(`{"type":"alert"}`)
	now := time.Unix(1700001000, 0)

	// Non-positive tolerance disables freshness check even for an old or non-numeric timestamp.
	oldTS := "100"
	oldSig := formatSignatureHeader(oldTS, Sign(secret, oldTS, body))
	if !VerifyWithin(secret, oldTS, oldSig, body, now, 0) {
		t.Fatal("expected VerifyWithin with tolerance=0 to accept valid old signature")
	}
	if !VerifyWithin(secret, oldTS, oldSig, body, now, -time.Second) {
		t.Fatal("expected VerifyWithin with negative tolerance to accept valid old signature")
	}

	// Symmetric boundary: exactly at +tolerance and -tolerance passes; 1s beyond fails.
	tol := 5 * time.Minute
	atFuture := "1700001300"
	if !VerifyWithin(secret, atFuture, Sign(secret, atFuture, body), body, now, tol) {
		t.Fatal("expected timestamp at +tolerance boundary to pass")
	}
	pastFuture := "1700001301"
	if VerifyWithin(secret, pastFuture, Sign(secret, pastFuture, body), body, now, tol) {
		t.Fatal("expected timestamp beyond +tolerance to fail")
	}
	atPast := "1700000700"
	if !VerifyWithin(secret, atPast, Sign(secret, atPast, body), body, now, tol) {
		t.Fatal("expected timestamp at -tolerance boundary to pass")
	}
	beforePast := "1700000699"
	if VerifyWithin(secret, beforePast, Sign(secret, beforePast, body), body, now, tol) {
		t.Fatal("expected timestamp beyond -tolerance to fail")
	}
}

func TestWebhookCoverageOpenDefaultsAndOverrides(t *testing.T) {
	o := New().WithHTTPClient(&captureDoer{})
	if o.doer == nil {
		t.Fatal("WithHTTPClient did not set doer")
	}
	err := o.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"url":                "https://hooks.example.test/receive",
		"content_type":       "application/vnd.example+json",
		"max_attempts":       "2",
		"format":             "unknown-format",
		"cloudevents_mode":   "BINARY",
		"cloudevents_source": "/custom/source",
	}})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if o.contentType != "application/vnd.example+json" {
		t.Fatalf("contentType = %q", o.contentType)
	}
	if o.maxAttempts != 2 {
		t.Fatalf("maxAttempts = %d, want 2", o.maxAttempts)
	}
	if o.format != formatOlivares {
		t.Fatalf("unknown format should fall back to %q, got %q", formatOlivares, o.format)
	}
	if o.ceMode != ceModeBinary {
		t.Fatalf("ceMode = %q, want %q", o.ceMode, ceModeBinary)
	}
	if o.ceSource != "/custom/source" {
		t.Fatalf("ceSource = %q, want /custom/source", o.ceSource)
	}
	if err := o.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestWebhookCoverageRenderBodyAndEventID(t *testing.T) {
	id, err := newEventID()
	if err != nil || len(id) != 32 {
		t.Fatalf("newEventID() = (%q, %v), want 32-char hex string", id, err)
	}

	o := New()
	if o.clock().IsZero() {
		t.Fatal("default clock returned zero time")
	}

	// CloudEvents ID error propagates from renderBody.
	o.format = formatCloudEvents
	o.ceSource = defaultCESource
	o.ceMode = ceModeStructured
	sentinel := errors.New("rand unavailable")
	o.newID = func() (string, error) { return "", sentinel }
	if _, _, err := o.renderBody(sampleNotification()); !errors.Is(err, sentinel) {
		t.Fatalf("expected eventID error to propagate, got %v", err)
	}

	// Default eventID path when newID is nil.
	o.newID = nil
	body, hdr, err := o.renderBody(sampleNotification())
	if err != nil {
		t.Fatalf("renderBody structured: %v", err)
	}
	if len(body) == 0 || !strings.Contains(hdr["Content-Type"], "cloudevents") {
		t.Fatalf("unexpected structured CloudEvents output: ct=%q len=%d", hdr["Content-Type"], len(body))
	}

	// Binary CloudEvents mode.
	o.ceMode = ceModeBinary
	bodyBin, hdrBin, err := o.renderBody(sampleNotification())
	if err != nil {
		t.Fatalf("renderBody binary: %v", err)
	}
	if len(bodyBin) == 0 || hdrBin["ce-specversion"] != "1.0" {
		t.Fatalf("unexpected binary CloudEvents output: hdr=%+v len=%d", hdrBin, len(bodyBin))
	}
}
