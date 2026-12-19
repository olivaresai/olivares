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
	"testing"
	"time"
	"unicode/utf8"

	"github.com/olivaresai/olivares/core/release"
)

type coverageNetErr struct{ timeout bool }

func (e coverageNetErr) Error() string   { return "transport" }
func (e coverageNetErr) Timeout() bool   { return e.timeout }
func (e coverageNetErr) Temporary() bool { return false }

func TestCheckFailure_ErrorUnwrapFailAndClamp(t *testing.T) {
	t.Parallel()

	cause := errors.New("boom")
	fWithWhere := &checkFailure{stage: stageManifest, where: "https://updates.example.test", reason: reasonNetwork, err: cause}
	if got, want := fWithWhere.Error(), "update check: fetching the channel manifest (https://updates.example.test): network error"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	if !errors.Is(fWithWhere, cause) {
		t.Error("checkFailure.Unwrap did not expose underlying cause")
	}

	fNoWhere := &checkFailure{stage: stageCompare, reason: reasonVersionUnparsable}
	if got, want := fNoWhere.Error(), "update check: comparing versions: "+reasonVersionUnparsable; got != want {
		t.Errorf("Error() without where = %q, want %q", got, want)
	}

	if got := statusMessage(errors.New("raw")); got != "update check: failed for an unrecognized reason" {
		t.Errorf("statusMessage(non-checkFailure) = %q", got)
	}
	if got := statusMessage(fNoWhere); got != fNoWhere.Error() {
		t.Errorf("statusMessage(checkFailure) = %q, want %q", got, fNoWhere.Error())
	}

	st := fail(Status{
		Enabled:    true,
		Available:  true,
		UpToDate:   true,
		Security:   true,
		Advisories: []string{"CVE-2026-0001"},
	}, fNoWhere)
	if st.Available || st.UpToDate || st.Security || st.Advisories != nil || st.Error == "" {
		t.Fatalf("fail() did not clear verdict fields: %+v", st)
	}

	// clampStatusError preserves valid UTF-8 when cutting in the middle of a multi-byte rune.
	short := "short message"
	if got := clampStatusError(short); got != short {
		t.Errorf("clampStatusError(short) = %q, want %q", got, short)
	}
	longUTF8 := strings.Repeat("a", maxStatusError-1) + "\u00e9tail"
	clamped := clampStatusError(longUTF8)
	if !strings.HasSuffix(clamped, "...") {
		t.Errorf("clampStatusError(long) missing ellipsis: %q", clamped)
	}
	if !utf8.ValidString(clamped) {
		t.Errorf("clampStatusError(long) produced invalid UTF-8: %q", clamped)
	}
	if len(clamped) > maxStatusError+3 {
		t.Errorf("clampStatusError(long) len = %d, want <= %d", len(clamped), maxStatusError+3)
	}
}

func TestResolveVerifyWrongChannelAndTransportReasons(t *testing.T) {
	t.Parallel()

	resolveCases := []struct {
		endpoint string
		channel  string
		want     string
	}{
		{"https://updates.example.test", "bogus", reasonChannelUnknown},
		{"   ", release.ChannelStable, reasonEndpointEmpty},
		{"/relative/path", release.ChannelStable, reasonEndpointNotURL},
		{"https://updates.example.test?a=1", release.ChannelStable, reasonEndpointQueryFr},
		{"https://updates.example.test#frag", release.ChannelStable, reasonEndpointQueryFr},
		{"https://github.com/only-owner", release.ChannelStable, reasonEndpointLayout},
	}
	for _, tc := range resolveCases {
		if got := resolveReason(tc.endpoint, tc.channel); got != tc.want {
			t.Errorf("resolveReason(%q, %q) = %q, want %q", tc.endpoint, tc.channel, got, tc.want)
		}
	}

	if got := verifyReason(fmt.Errorf("wrap: %w", release.ErrNoKey)); got != reasonNoKey {
		t.Errorf("verifyReason(ErrNoKey) = %q, want %q", got, reasonNoKey)
	}
	if got := verifyReason(fmt.Errorf("wrap: %w", release.ErrBadSignature)); got != reasonBadSignature {
		t.Errorf("verifyReason(ErrBadSignature) = %q, want %q", got, reasonBadSignature)
	}
	if got := verifyReason(&release.ManifestError{}); got != reasonBadManifest {
		t.Errorf("verifyReason(ManifestError) = %q, want %q", got, reasonBadManifest)
	}
	if got := verifyReason(errors.New("bad sig encoding")); got != reasonBadSigFormat {
		t.Errorf("verifyReason(other) = %q, want %q", got, reasonBadSigFormat)
	}

	knownMsg := wrongChannelReason(release.ChannelSecurity, release.ChannelStable)
	if !strings.Contains(knownMsg, "channel stable") {
		t.Errorf("wrongChannelReason(known) = %q, expected channel name", knownMsg)
	}
	unknownMsg := wrongChannelReason(release.ChannelStable, "untrusted-channel")
	if strings.Contains(unknownMsg, "untrusted-channel") {
		t.Errorf("wrongChannelReason(unknown) leaked untrusted channel: %q", unknownMsg)
	}

	bg := context.Background()
	canceledCtx, cancel := context.WithCancel(bg)
	cancel()
	if got := transportReason(canceledCtx, errors.New("any")); got != reasonCanceled {
		t.Errorf("transportReason(canceled ctx) = %q, want %q", got, reasonCanceled)
	}
	if got := transportReason(bg, context.Canceled); got != reasonCanceled {
		t.Errorf("transportReason(Canceled err) = %q, want %q", got, reasonCanceled)
	}
	if got := transportReason(bg, context.DeadlineExceeded); got != reasonTimeout {
		t.Errorf("transportReason(DeadlineExceeded) = %q, want %q", got, reasonTimeout)
	}
	if got := transportReason(bg, coverageNetErr{timeout: true}); got != reasonTimeout {
		t.Errorf("transportReason(net timeout) = %q, want %q", got, reasonTimeout)
	}
	if got := transportReason(bg, coverageNetErr{timeout: false}); got != reasonNetwork {
		t.Errorf("transportReason(net non-timeout) = %q, want %q", got, reasonNetwork)
	}
}

func TestDisplayEndpointPrintableASCIIAndCheckerDefaults(t *testing.T) {
	t.Parallel()

	if got := displayEndpoint("HTTPS://updates.example.test:8443/some/path?secret=1"); got != "https://updates.example.test:8443" {
		t.Errorf("displayEndpoint(valid) = %q", got)
	}
	for _, bad := range []string{
		"",
		"ftp://updates.example.test",
		"https:///no-host",
		"://bad-url",
		"https://" + strings.Repeat("a", displayEndpointMaxLen) + ".test",
	} {
		if got := displayEndpoint(bad); got != "" {
			t.Errorf("displayEndpoint(%q) = %q, want empty", bad, got)
		}
	}

	if printableASCII("") || printableASCII("a b") || printableASCII("a\tb") || printableASCII("a\x7fb") {
		t.Error("printableASCII accepted invalid input")
	}
	if !printableASCII("https://updates.example.test:443") {
		t.Error("printableASCII rejected valid ASCII URL")
	}

	// Unconfigured checker defaults interval to 6h and reports Enabled=false.
	disabled := NewChecker(Config{CurrentVersion: "1.0.3"}, 0)
	if disabled.interval != 6*time.Hour {
		t.Errorf("default interval = %v, want 6h", disabled.interval)
	}
	if st := disabled.Latest(); st.Enabled || st.CurrentVersion != "1.0.3" {
		t.Errorf("disabled.Latest() = %+v", st)
	}
	refreshed := disabled.Refresh(context.Background())
	if refreshed.Enabled || refreshed.Channel != release.ChannelStable || refreshed.Error != "" {
		t.Errorf("disabled.Refresh() = %+v", refreshed)
	}

	pub := make(ed25519.PublicKey, ed25519.PublicKeySize)
	enabled := NewChecker(Config{Endpoint: "https://updates.example.test", Channel: release.ChannelNightly, CurrentVersion: "1.0.3", PubKey: pub}, time.Minute)
	if enabled.interval != time.Minute {
		t.Errorf("custom interval = %v, want 1m", enabled.interval)
	}
	if st := enabled.Latest(); !st.Enabled || st.Channel != release.ChannelNightly {
		t.Errorf("enabled.Latest() = %+v", st)
	}
}
