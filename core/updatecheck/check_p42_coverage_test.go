// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package updatecheck

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/olivaresai/olivares/core/release"
)

type p42NetError struct {
	msg     string
	timeout bool
}

func (e p42NetError) Error() string   { return e.msg }
func (e p42NetError) Timeout() bool   { return e.timeout }
func (e p42NetError) Temporary() bool { return e.timeout }

func TestResolveReasonClassificationP42(t *testing.T) {
	cases := []struct {
		name     string
		endpoint string
		channel  string
		want     string
	}{
		{
			name:     "unknown channel takes precedence",
			endpoint: "https://updates.example.com",
			channel:  "canary",
			want:     reasonChannelUnknown,
		},
		{
			name:     "whitespace and slashes only endpoint",
			endpoint: "   ///  ",
			channel:  release.ChannelStable,
			want:     reasonEndpointEmpty,
		},
		{
			name:     "relative path without scheme or host",
			endpoint: "/mirror/olivares",
			channel:  release.ChannelStable,
			want:     reasonEndpointNotURL,
		},
		{
			name:     "query string rejected",
			endpoint: "https://updates.example.com/releases?foo=bar",
			channel:  release.ChannelSecurity,
			want:     reasonEndpointQueryFr,
		},
		{
			name:     "bare question mark rejected",
			endpoint: "https://updates.example.com/releases?",
			channel:  release.ChannelStable,
			want:     reasonEndpointQueryFr,
		},
		{
			name:     "fragment rejected",
			endpoint: "https://updates.example.com/releases#section",
			channel:  release.ChannelStable,
			want:     reasonEndpointQueryFr,
		},
		{
			name:     "bare hash rejected",
			endpoint: "https://updates.example.com/releases#",
			channel:  release.ChannelStable,
			want:     reasonEndpointQueryFr,
		},
		{
			name:     "valid absolute URL falls back to layout reason",
			endpoint: "https://updates.example.com/custom/path",
			channel:  release.ChannelNightly,
			want:     reasonEndpointLayout,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := resolveReason(tc.endpoint, tc.channel)
			if got != tc.want {
				t.Fatalf("resolveReason(%q, %q) = %q, want %q", tc.endpoint, tc.channel, got, tc.want)
			}
		})
	}
}

func TestVerifyAndWrongChannelReasonsP42(t *testing.T) {
	if got := verifyReason(fmt.Errorf("wrapped: %w", release.ErrNoKey)); got != reasonNoKey {
		t.Fatalf("verifyReason(ErrNoKey) = %q, want %q", got, reasonNoKey)
	}
	if got := verifyReason(fmt.Errorf("wrapped: %w", release.ErrBadSignature)); got != reasonBadSignature {
		t.Fatalf("verifyReason(ErrBadSignature) = %q, want %q", got, reasonBadSignature)
	}
	if got := verifyReason(fmt.Errorf("wrapped: %w", &release.ManifestError{})); got != reasonBadManifest {
		t.Fatalf("verifyReason(ManifestError) = %q, want %q", got, reasonBadManifest)
	}
	if got := verifyReason(errors.New("malformed base64")); got != reasonBadSigFormat {
		t.Fatalf("verifyReason(generic) = %q, want %q", got, reasonBadSigFormat)
	}

	known := wrongChannelReason(release.ChannelSecurity, release.ChannelStable)
	if !strings.Contains(known, "asked for channel security") || !strings.Contains(known, "channel stable") {
		t.Fatalf("unexpected wrongChannelReason for valid channel: %q", known)
	}

	unknown := wrongChannelReason(release.ChannelStable, "unlisted")
	if !strings.Contains(unknown, "a channel this build does not publish") {
		t.Fatalf("unexpected wrongChannelReason for unknown channel: %q", unknown)
	}
	if strings.Contains(unknown, "unlisted") {
		t.Fatalf("wrongChannelReason must not echo untrusted channel names: %q", unknown)
	}
}

func TestTransportReasonAndDisplayEndpointP42(t *testing.T) {
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	if got := transportReason(context.Background(), context.Canceled); got != reasonCanceled {
		t.Fatalf("transportReason(canceled err) = %q, want %q", got, reasonCanceled)
	}
	if got := transportReason(canceledCtx, errors.New("io interrupted")); got != reasonCanceled {
		t.Fatalf("transportReason(canceled ctx) = %q, want %q", got, reasonCanceled)
	}
	if got := transportReason(context.Background(), context.DeadlineExceeded); got != reasonTimeout {
		t.Fatalf("transportReason(deadline err) = %q, want %q", got, reasonTimeout)
	}
	if got := transportReason(context.Background(), p42NetError{msg: "i/o timeout", timeout: true}); got != reasonTimeout {
		t.Fatalf("transportReason(net timeout) = %q, want %q", got, reasonTimeout)
	}
	if got := transportReason(context.Background(), p42NetError{msg: "connection refused", timeout: false}); got != reasonNetwork {
		t.Fatalf("transportReason(net non-timeout) = %q, want %q", got, reasonNetwork)
	}

	endpointCases := []struct {
		raw  string
		want string
	}{
		{"HTTPS://Updates.Example.COM:8443/stable/manifest.json?sig=1", "https://Updates.Example.COM:8443"},
		{"http://localhost:8080/path", "http://localhost:8080"},
		{"ftp://mirror.example.com/stable", displayEndpointUnavailable},
		{"file:///etc/passwd", displayEndpointUnavailable},
		{"https:///no-host", displayEndpointUnavailable},
		{"https://" + strings.Repeat("a", displayEndpointMaxLen) + ".example.com", displayEndpointUnavailable},
		{"https://user:pass@example.com/secret", "https://example.com"},
	}
	for _, tc := range endpointCases {
		if got := displayEndpoint(tc.raw); got != tc.want {
			t.Errorf("displayEndpoint(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	if printableASCII("") {
		t.Fatal("printableASCII(\"\") = true, want false")
	}
	if printableASCII("http://example.com with space") {
		t.Fatal("printableASCII with space = true, want false")
	}
	if printableASCII("http://example.com\x7f") {
		t.Fatal("printableASCII with DEL = true, want false")
	}
	if !printableASCII("https://updates.example.com:443") {
		t.Fatal("printableASCII for valid ASCII URL = false, want true")
	}
}

func TestStatusMessageAndClampStatusErrorP42(t *testing.T) {
	inner := errors.New("low-level secret detail")
	cfWithWhere := &checkFailure{
		stage:  stageManifest,
		where:  "https://updates.example.com",
		reason: reasonNetwork,
		err:    inner,
	}
	if !errors.Is(cfWithWhere, inner) {
		t.Fatal("checkFailure.Unwrap did not expose underlying error")
	}
	wantWithWhere := "update check: fetching the channel manifest (https://updates.example.com): network error"
	if got := cfWithWhere.Error(); got != wantWithWhere {
		t.Fatalf("checkFailure.Error() = %q, want %q", got, wantWithWhere)
	}

	cfNoWhere := &checkFailure{stage: stageCompare, reason: reasonVersionUnparsable}
	wantNoWhere := "update check: comparing versions: " + reasonVersionUnparsable
	if got := cfNoWhere.Error(); got != wantNoWhere {
		t.Fatalf("checkFailure.Error() without where = %q, want %q", got, wantNoWhere)
	}

	if got := statusMessage(errors.New("untyped error")); got != "update check: failed for an unrecognized reason" {
		t.Fatalf("statusMessage(untyped) = %q", got)
	}
	if got := statusMessage(fmt.Errorf("outer: %w", cfNoWhere)); got != wantNoWhere {
		t.Fatalf("statusMessage(wrapped checkFailure) = %q, want %q", got, wantNoWhere)
	}

	exact := strings.Repeat("x", maxStatusError)
	if got := clampStatusError(exact); got != exact {
		t.Fatalf("clampStatusError(exact limit) modified string of len %d", len(got))
	}

	// Place a 3-byte UTF-8 rune ("€") so it straddles byte index maxStatusError.
	straddling := strings.Repeat("a", maxStatusError-1) + "€tail"
	clamped := clampStatusError(straddling)
	if !strings.HasSuffix(clamped, "...") {
		t.Fatalf("clamped string missing ellipsis: %q", clamped)
	}
	if !utf8.ValidString(clamped) {
		t.Fatalf("clamped string split a UTF-8 rune: %q", clamped)
	}
	if len(clamped) != maxStatusError-1+3 {
		t.Fatalf("clamped len = %d, want %d", len(clamped), maxStatusError-1+3)
	}
}

func TestCheckerConcurrencyAndLifecycleP42(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}

	defaultChecker := NewChecker(Config{CurrentVersion: "1.0.0"}, 0)
	if defaultChecker.interval != 6*time.Hour {
		t.Fatalf("default interval = %v, want 6h", defaultChecker.interval)
	}
	if defaultChecker.Latest().Enabled {
		t.Fatal("air-gap checker initial Latest().Enabled = true, want false")
	}

	enabledChecker := NewChecker(Config{
		Endpoint:       "https://updates.example.com",
		Channel:        release.ChannelStable,
		CurrentVersion: "1.0.0",
		PubKey:         pub,
	}, 20*time.Millisecond)
	if !enabledChecker.Latest().Enabled {
		t.Fatal("configured checker initial Latest().Enabled = false, want true")
	}

	// Run an air-gap checker briefly and verify concurrent Latest/Refresh calls stay race-free.
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	airGap := NewChecker(Config{CurrentVersion: "1.2.3"}, 10*time.Millisecond)
	go func() {
		defer close(done)
		airGap.Run(ctx)
	}()

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				st := airGap.Latest()
				if st.Enabled || st.CurrentVersion != "1.2.3" {
					t.Errorf("unexpected Latest() status: %+v", st)
				}
				refreshed := airGap.Refresh(ctx)
				if refreshed.Enabled || refreshed.Channel != release.ChannelStable {
					t.Errorf("unexpected Refresh() status: %+v", refreshed)
				}
			}
		}()
	}
	wg.Wait()
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Checker.Run did not exit after context cancellation")
	}
}
