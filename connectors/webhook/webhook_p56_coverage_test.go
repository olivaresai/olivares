// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package webhook

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type doerP56 struct {
	status int
	body   string
	reqs   []*http.Request
	bodies [][]byte
}

func (d *doerP56) Do(req *http.Request) (*http.Response, error) {
	var raw []byte
	if req.Body != nil {
		raw, _ = io.ReadAll(req.Body)
	}
	clone := req.Clone(req.Context())
	clone.Header = req.Header.Clone()
	d.reqs = append(d.reqs, clone)
	d.bodies = append(d.bodies, raw)
	status := d.status
	if status == 0 {
		status = http.StatusOK
	}
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(d.body)),
		Header:     make(http.Header),
	}, nil
}

func TestOpenConfigParsingAndDefaultsP56(t *testing.T) {
	o := New()
	err := o.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"url":                "  https://hooks.example.com/events  ",
		"signing_secret":     "sec_p56_key",
		"content_type":       "  application/vnd.custom+json  ",
		"max_attempts":       "2",
		"format":             "  CloudEvents  ",
		"cloudevents_mode":   "  BINARY  ",
		"cloudevents_source": "  /tenant/acme  ",
	}})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if o.url != "https://hooks.example.com/events" {
		t.Fatalf("url = %q", o.url)
	}
	if o.contentType != "application/vnd.custom+json" {
		t.Fatalf("contentType = %q", o.contentType)
	}
	if o.maxAttempts != 2 {
		t.Fatalf("maxAttempts = %d, want 2", o.maxAttempts)
	}
	if o.format != formatCloudEvents || o.ceMode != ceModeBinary || o.ceSource != "/tenant/acme" {
		t.Fatalf("ce settings = (%q, %q, %q)", o.format, o.ceMode, o.ceSource)
	}
	if err := o.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	o2 := New()
	err = o2.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"url":              "https://hooks.example.com/default",
		"format":           "unknown-format",
		"cloudevents_mode": "unknown-mode",
	}})
	if err != nil {
		t.Fatalf("Open fallback: %v", err)
	}
	if o2.format != formatOlivares || o2.ceMode != ceModeStructured || o2.ceSource != defaultCESource {
		t.Fatalf("fallback settings = (%q, %q, %q)", o2.format, o2.ceMode, o2.ceSource)
	}
}

func TestNotifyCloudEventsBinaryAndStructuredWithSignatureP56(t *testing.T) {
	fixed := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)
	note := sdk.Notification{
		Type:     "finding.reported",
		Title:    "Policy drift",
		Body:     "Observed config differs",
		Severity: model.SeverityHigh,
		Tenant:   "acme",
		Fields:   map[string]string{"host": "web-01"},
		Time:     fixed,
	}

	for _, mode := range []string{ceModeStructured, ceModeBinary} {
		t.Run(mode, func(t *testing.T) {
			doer := &doerP56{status: http.StatusAccepted}
			o := New().WithHTTPClient(doer)
			o.now = func() time.Time { return fixed }
			o.newID = func() (string, error) { return "id-p56-" + mode, nil }
			o.sleep = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }

			err := o.Open(context.Background(), sdk.Config{Settings: map[string]string{
				"url":                "https://hooks.example.com/ce",
				"signing_secret":     "p56-" + "signing-secret",
				"format":             "cloudevents",
				"cloudevents_mode":   mode,
				"cloudevents_source": "/olivares/test",
			}})
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			if err := o.Notify(context.Background(), note); err != nil {
				t.Fatalf("Notify: %v", err)
			}
			if len(doer.reqs) != 1 {
				t.Fatalf("requests = %d, want 1", len(doer.reqs))
			}

			req := doer.reqs[0]
			body := doer.bodies[0]
			ts := req.Header.Get(headerTimestamp)
			sig := req.Header.Get(headerSignature)
			if ts != strconv.FormatInt(fixed.Unix(), 10) {
				t.Fatalf("timestamp header = %q, want %d", ts, fixed.Unix())
			}
			if !Verify("p56-"+"signing-secret", ts, sig, body) {
				t.Fatalf("Verify failed for mode %s", mode)
			}
			if !VerifyWithin("p56-"+"signing-secret", ts, sig, body, fixed.Add(time.Minute), DefaultReplayWindow) {
				t.Fatalf("VerifyWithin failed for mode %s", mode)
			}
			if mode == ceModeBinary {
				if req.Header.Get("ce-id") != "id-p56-binary" || req.Header.Get("ce-source") != "/olivares/test" {
					t.Fatalf("binary ce headers missing: id=%q source=%q", req.Header.Get("ce-id"), req.Header.Get("ce-source"))
				}
			} else if !strings.Contains(req.Header.Get("Content-Type"), "application/cloudevents+json") {
				t.Fatalf("structured Content-Type = %q", req.Header.Get("Content-Type"))
			}
		})
	}

	t.Run("eventID error aborts Notify", func(t *testing.T) {
		doer := &doerP56{}
		o := New().WithHTTPClient(doer)
		o.newID = func() (string, error) { return "", errors.New("entropy unavailable") }
		if err := o.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"url":    "https://hooks.example.com/ce",
			"format": "cloudevents",
		}}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		if err := o.Notify(context.Background(), note); err == nil || !strings.Contains(err.Error(), "cloudevents id") {
			t.Fatalf("Notify err = %v, want cloudevents id error", err)
		}
		if len(doer.reqs) != 0 {
			t.Fatalf("expected 0 HTTP requests on id error, got %d", len(doer.reqs))
		}
	})
}

func TestVerifyAndVerifyWithinBoundaryCasesP56(t *testing.T) {
	secret := "p56_" + "boundary_secret"
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	ts := strconv.FormatInt(now.Unix(), 10)
	body := []byte(`{"event":"drift"}`)
	sig := Sign(secret, ts, body)

	if !Verify(secret, ts, sig, body) {
		t.Fatal("Verify rejected valid bare hex signature")
	}
	if !Verify(secret, ts, "t="+ts+", v2=deadbeef, v1="+sig, body) {
		t.Fatal("Verify rejected multi-version header containing valid v1")
	}
	if Verify(secret, ts, "not-valid-hex!", body) {
		t.Fatal("Verify accepted invalid hex")
	}
	if Verify(secret, ts, "t="+ts+",v2="+sig, body) {
		t.Fatal("Verify accepted header without v1")
	}
	if Verify("", ts, sig, body) {
		t.Fatal("Verify accepted empty secret")
	}

	// Non-positive tolerance disables freshness check.
	if !VerifyWithin(secret, ts, sig, body, now.Add(24*time.Hour), 0) {
		t.Fatal("VerifyWithin with tolerance=0 should accept valid old signature")
	}
	if !VerifyWithin(secret, ts, sig, body, now.Add(-24*time.Hour), -time.Second) {
		t.Fatal("VerifyWithin with negative tolerance should accept valid signature")
	}

	// Exact boundary acceptance and 1ns over-boundary rejection (both past and future).
	if !VerifyWithin(secret, ts, sig, body, now.Add(DefaultReplayWindow), DefaultReplayWindow) {
		t.Fatal("VerifyWithin should accept delta == tolerance (past)")
	}
	if !VerifyWithin(secret, ts, sig, body, now.Add(-DefaultReplayWindow), DefaultReplayWindow) {
		t.Fatal("VerifyWithin should accept delta == tolerance (future)")
	}
	if VerifyWithin(secret, ts, sig, body, now.Add(DefaultReplayWindow+time.Nanosecond), DefaultReplayWindow) {
		t.Fatal("VerifyWithin should reject delta > tolerance (past)")
	}
	if VerifyWithin(secret, ts, sig, body, now.Add(-DefaultReplayWindow-time.Nanosecond), DefaultReplayWindow) {
		t.Fatal("VerifyWithin should reject delta > tolerance (future)")
	}

	// Non-integer timestamp with valid signature still fails closed when tolerance > 0.
	badTS := "not-a-unix-ts"
	badSig := Sign(secret, badTS, body)
	if VerifyWithin(secret, badTS, badSig, body, now, DefaultReplayWindow) {
		t.Fatal("VerifyWithin accepted non-integer timestamp")
	}
}

func TestSignatureTimestampAndExtractV1EdgeCasesP56(t *testing.T) {
	if got := SignatureTimestamp(""); got != "" {
		t.Fatalf("SignatureTimestamp(empty) = %q, want empty", got)
	}
	if got := SignatureTimestamp("abcdef0123456789"); got != "" {
		t.Fatalf("SignatureTimestamp(bare hex) = %q, want empty", got)
	}
	if got := SignatureTimestamp("  v1=abc , t= 1700000000 "); got != "1700000000" {
		t.Fatalf("SignatureTimestamp(padded) = %q, want 1700000000", got)
	}

	if got := extractV1("   "); got != "" {
		t.Fatalf("extractV1(spaces) = %q, want empty", got)
	}
	if got := extractV1("  deadbeef  "); got != "deadbeef" {
		t.Fatalf("extractV1(bare) = %q, want deadbeef", got)
	}
	if got := extractV1("t=123, v2=aaa, v1= bbb "); got != "bbb" {
		t.Fatalf("extractV1(multi) = %q, want bbb", got)
	}
	if got := extractV1("t=123, v2=aaa"); got != "" {
		t.Fatalf("extractV1(no v1) = %q, want empty", got)
	}
}

func TestWithHTTPClientAndNewEventIDP56(t *testing.T) {
	doer := &doerP56{}
	o := New()
	if got := o.WithHTTPClient(doer); got != o {
		t.Fatal("WithHTTPClient did not return receiver")
	}
	if o.doer != doer {
		t.Fatal("WithHTTPClient did not store doer")
	}
	if o.clock().IsZero() {
		t.Fatal("default clock returned zero time")
	}

	id1, err := newEventID()
	if err != nil {
		t.Fatalf("newEventID #1: %v", err)
	}
	id2, err := newEventID()
	if err != nil {
		t.Fatalf("newEventID #2: %v", err)
	}
	if len(id1) != 32 || len(id2) != 32 {
		t.Fatalf("id lengths = (%d, %d), want (32, 32)", len(id1), len(id2))
	}
	if _, err := hex.DecodeString(id1); err != nil {
		t.Fatalf("id1 is not valid hex: %v", err)
	}
	if id1 == id2 {
		t.Fatalf("two random event IDs collided: %q", id1)
	}
}
