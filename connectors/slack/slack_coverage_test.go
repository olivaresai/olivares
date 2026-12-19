// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package slack

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type slackCoverageDoer struct {
	fn func(req *http.Request) (*http.Response, error)
}

func (d slackCoverageDoer) Do(req *http.Request) (*http.Response, error) {
	return d.fn(req)
}

func TestSlackCoverageColorFor(t *testing.T) {
	cases := []struct {
		sev  model.Severity
		want string
	}{
		{model.SeverityCritical, colorCritical},
		{model.SeverityHigh, colorCritical},
		{model.SeverityMedium, colorMedium},
		{model.SeverityLow, colorLow},
		{model.SeverityInfo, colorLow},
		{"", colorLow},
	}
	for _, tc := range cases {
		if got := colorFor(tc.sev); got != tc.want {
			t.Errorf("colorFor(%q) = %q, want %q", tc.sev, got, tc.want)
		}
	}
}

func TestSlackCoverageEscapeMrkdwnAndClampRunes(t *testing.T) {
	if got := escapeMrkdwn("a & b <c> d"); got != "a &amp; b &lt;c&gt; d" {
		t.Fatalf("escapeMrkdwn = %q", got)
	}
	if got := clampRunes("short", 10); got != "short" {
		t.Fatalf("clampRunes short = %q", got)
	}
	// Multi-byte UTF-8 runes must not be split mid-rune.
	got := clampRunes("αβγδε", 3)
	if got != "αβγ" {
		t.Fatalf("clampRunes multibyte = %q, want αβγ", got)
	}
}

func TestSlackCoverageSortStringsAndFieldsFor(t *testing.T) {
	if got := fieldsFor(nil); got != nil {
		t.Fatalf("fieldsFor(nil) = %v, want nil", got)
	}
	fields := fieldsFor(map[string]string{
		"zeta":  "3",
		"alpha": "1",
		"mid":   "2",
	})
	if len(fields) != 3 || fields[0].Title != "alpha" || fields[1].Title != "mid" || fields[2].Title != "zeta" {
		t.Fatalf("unexpected sorted fields: %+v", fields)
	}
	for _, f := range fields {
		if !f.Short {
			t.Errorf("expected Short=true for %+v", f)
		}
	}
}

func TestSlackCoverageBlockFieldsCapAndMessageBlocks(t *testing.T) {
	if got := blockFields(nil); got != nil {
		t.Fatalf("blockFields(nil) = %v, want nil", got)
	}

	// Over maxSectionFields (10): 9 real entries + "+3 more" marker.
	many := map[string]string{
		"f01": "v", "f02": "v", "f03": "v", "f04": "v",
		"f05": "v", "f06": "v", "f07": "v", "f08": "v",
		"f09": "v", "f10": "v", "f11": "v", "f12": "v",
	}
	bfs := blockFields(many)
	if len(bfs) != maxSectionFields {
		t.Fatalf("len(blockFields) = %d, want %d", len(bfs), maxSectionFields)
	}
	if last := bfs[len(bfs)-1].Text; last != "_+3 more_" {
		t.Fatalf("last blockField = %q, want _+3 more_", last)
	}

	// messageBlocks with title only (no body, no fields, no valid actions).
	bs := messageBlocks(sdk.Notification{
		Title: "Alert <urgent> & ready",
		Actions: []sdk.NotificationAction{
			{Label: "", ID: "missing-label"},
		},
	})
	if len(bs) != 1 || bs[0].Text == nil || bs[0].Text.Text != "*Alert &lt;urgent&gt; &amp; ready*" {
		t.Fatalf("unexpected title-only blocks: %+v", bs)
	}
}

func TestSlackCoverageButtonElementsFilteringAndCap(t *testing.T) {
	if got := buttonElements(nil); got != nil {
		t.Fatalf("buttonElements(nil) = %v, want nil", got)
	}

	actions := []sdk.NotificationAction{
		{Label: "", ID: "skip-no-label"},
		{Label: "Skip no ID", ID: ""},
		{Label: strings.Repeat("x", maxButtonLabel+10), ID: "a1", Value: "v1", Style: "primary"},
		{Label: "Deny", ID: "a2", Value: "v2", Style: "danger"},
		{Label: "Neutral", ID: "a3", Value: "v3", Style: "unsupported"},
	}
	for i := 0; i < 30; i++ {
		actions = append(actions, sdk.NotificationAction{Label: "Extra", ID: "extra"})
	}
	els := buttonElements(actions)
	if len(els) != maxButtons {
		t.Fatalf("len(buttonElements) = %d, want %d", len(els), maxButtons)
	}
	if len([]rune(els[0].Text.Text)) != maxButtonLabel {
		t.Fatalf("button 0 label len = %d, want %d", len([]rune(els[0].Text.Text)), maxButtonLabel)
	}
	if els[0].Style != "primary" || els[1].Style != "danger" || els[2].Style != "" {
		t.Fatalf("unexpected button styles: %q, %q, %q", els[0].Style, els[1].Style, els[2].Style)
	}
}

func TestSlackCoverageVerifyRequestEdgeCases(t *testing.T) {
	secret := "slack_" + "signing_secret"
	body := []byte("payload=abc")
	now := time.Unix(1700001000, 0)
	ts := "1700001000"
	sig := SignRequest(secret, ts, body)

	if !VerifyRequest(secret, ts, "  "+sig+"  ", body, now, DefaultReplayWindow) {
		t.Fatal("expected valid request with padded signature to verify")
	}
	if VerifyRequest("", ts, sig, body, now, DefaultReplayWindow) {
		t.Fatal("empty secret must fail")
	}
	if VerifyRequest(secret, ts, "v1=deadbeef", body, now, DefaultReplayWindow) {
		t.Fatal("wrong version prefix must fail")
	}
	if VerifyRequest(secret, ts, "v0=not-hex!", body, now, DefaultReplayWindow) {
		t.Fatal("invalid hex must fail")
	}
	// Non-positive tolerance skips freshness check.
	if !VerifyRequest(secret, "not-a-number", SignRequest(secret, "not-a-number", body), body, now, 0) {
		t.Fatal("tolerance <= 0 should skip timestamp parsing when MAC is valid")
	}
	// Positive tolerance fails closed on malformed timestamp.
	if VerifyRequest(secret, "not-a-number", SignRequest(secret, "not-a-number", body), body, now, time.Minute) {
		t.Fatal("positive tolerance must reject non-integer timestamp")
	}
	// Future timestamp beyond tolerance rejected; at boundary accepted.
	futureOK := "1700001300"
	if !VerifyRequest(secret, futureOK, SignRequest(secret, futureOK, body), body, now, DefaultReplayWindow) {
		t.Fatal("future timestamp at boundary should pass")
	}
	futureBad := "1700001301"
	if VerifyRequest(secret, futureBad, SignRequest(secret, futureBad, body), body, now, DefaultReplayWindow) {
		t.Fatal("future timestamp beyond boundary must fail")
	}
}

func TestSlackCoverageAPILogicalErrorsAndLifecycle(t *testing.T) {
	o := New()
	if err := o.Notify(context.Background(), sdk.Notification{Title: "t"}); err == nil {
		t.Fatal("Notify before Open must fail")
	}
	if err := o.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"mode": "bogus",
	}}); err == nil || !strings.Contains(err.Error(), "unknown mode") {
		t.Fatalf("expected unknown mode error, got %v", err)
	}

	// API mode logical failures: unparseable JSON and ok:false with empty error.
	responses := []string{
		"not-json",
		`{"ok":false,"error":""}`,
		`{"ok":false,"error":"channel_not_found"}`,
	}
	idx := 0
	doer := slackCoverageDoer{fn: func(_ *http.Request) (*http.Response, error) {
		body := responses[idx]
		idx++
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
			Header:     make(http.Header),
		}, nil
	}}

	apiOut := New().WithHTTPClient(doer)
	if err := apiOut.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"mode":         modeAPI,
		"bot_token":    "xoxb-test",
		"channel":      "#alerts",
		"max_attempts": "1",
	}}); err != nil {
		t.Fatalf("Open api mode: %v", err)
	}

	if err := apiOut.Notify(context.Background(), sdk.Notification{Title: "t"}); err == nil || !strings.Contains(err.Error(), "unparseable body") {
		t.Fatalf("expected unparseable body error, got %v", err)
	}
	if err := apiOut.Notify(context.Background(), sdk.Notification{Title: "t"}); err == nil || !strings.Contains(err.Error(), "unknown_error") {
		t.Fatalf("expected unknown_error fallback, got %v", err)
	}
	if err := apiOut.Notify(context.Background(), sdk.Notification{Title: "t"}); err == nil || !strings.Contains(err.Error(), "channel_not_found") {
		t.Fatalf("expected channel_not_found error, got %v", err)
	}
	if err := apiOut.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
