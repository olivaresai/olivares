// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package aptrefresh

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/license/connectv1"
)

type p14Refusal struct {
	status int
	code   connectv1.ErrorCode
	reason string
}

func (r p14Refusal) Error() string                    { return "p14 refusal" }
func (r p14Refusal) RefusalStatus() int               { return r.status }
func (r p14Refusal) RefusalCode() connectv1.ErrorCode { return r.code }
func (r p14Refusal) RefusalReason() string            { return r.reason }

type p14NetError struct {
	timeout bool
}

func (e p14NetError) Error() string   { return "p14 net error" }
func (e p14NetError) Timeout() bool   { return e.timeout }
func (e p14NetError) Temporary() bool { return false }

func TestCheckCycleTableP14(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		cycle   string
		wantErr bool
	}{
		{name: "valid 32-char lowercase hex", cycle: "0123456789abcdef0123456789abcdef", wantErr: false},
		{name: "all zeros valid", cycle: strings.Repeat("0", 32), wantErr: false},
		{name: "empty rejected", cycle: "", wantErr: true},
		{name: "31 chars rejected", cycle: strings.Repeat("a", 31), wantErr: true},
		{name: "33 chars rejected", cycle: strings.Repeat("a", 33), wantErr: true},
		{name: "uppercase hex rejected", cycle: strings.Repeat("A", 32), wantErr: true},
		{name: "non-hex char rejected", cycle: strings.Repeat("a", 31) + "g", wantErr: true},
		{name: "path separator rejected", cycle: "../" + strings.Repeat("a", 29), wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := CheckCycle(tc.cycle)
			if tc.wantErr {
				if !errors.Is(err, ErrCycleInvalid) {
					t.Fatalf("CheckCycle(%q) = %v, want ErrCycleInvalid", tc.cycle, err)
				}
				if !strings.HasPrefix(err.Error(), CodeCycleInvalid) {
					t.Fatalf("ErrCycleInvalid text %q does not start with %q", err.Error(), CodeCycleInvalid)
				}
				return
			}
			if err != nil {
				t.Fatalf("CheckCycle(%q) unexpected error: %v", tc.cycle, err)
			}
		})
	}
}

func TestInvocationTableP14(t *testing.T) {
	t.Parallel()

	validID := "abcdef0123456789abcdef0123456789"
	cases := []struct {
		name string
		env  string
		want string
		ok   bool
	}{
		{name: "valid systemd invocation id", env: validID, want: validID, ok: true},
		{name: "empty env returns nil", env: "", ok: false},
		{name: "uppercase rejected", env: strings.ToUpper(validID), ok: false},
		{name: "too short rejected", env: "abcdef0123456789", ok: false},
		{name: "whitespace rejected", env: " " + validID, ok: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := Invocation(func(k string) string {
				if k == "INVOCATION_ID" {
					return tc.env
				}
				return ""
			})
			if !tc.ok {
				if got != nil {
					t.Fatalf("Invocation(%q) = %q, want nil", tc.env, *got)
				}
				return
			}
			if got == nil || *got != tc.want {
				t.Fatalf("Invocation(%q) = %v, want %q", tc.env, got, tc.want)
			}
		})
	}
}

func TestOutcomeOfRefusalsAndTransportErrorsP14(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		err         error
		wantOutcome Outcome
		wantCode    string
	}{
		{
			name:        "401 proof refusal maps to unknown with display code",
			err:         p14Refusal{status: http.StatusUnauthorized, code: connectv1.ErrProofInvalid},
			wantOutcome: OutcomeUnknown,
			wantCode:    string(connectv1.ErrProofInvalid),
		},
		{
			name:        "403 authority_denied with revoked reason is refused",
			err:         p14Refusal{status: http.StatusForbidden, code: connectv1.ErrAuthorityDenied, reason: "revoked"},
			wantOutcome: OutcomeRefused,
			wantCode:    string(connectv1.ErrAuthorityDenied),
		},
		{
			name:        "403 authority_denied with refunded reason is refused",
			err:         p14Refusal{status: http.StatusForbidden, code: connectv1.ErrAuthorityDenied, reason: "refunded"},
			wantOutcome: OutcomeRefused,
			wantCode:    string(connectv1.ErrAuthorityDenied),
		},
		{
			name:        "403 authority_denied with absent reason is refused",
			err:         p14Refusal{status: http.StatusForbidden, code: connectv1.ErrAuthorityDenied, reason: "absent"},
			wantOutcome: OutcomeRefused,
			wantCode:    string(connectv1.ErrAuthorityDenied),
		},
		{
			name:        "403 authority_denied with empty reason fails safe to unknown",
			err:         p14Refusal{status: http.StatusForbidden, code: connectv1.ErrAuthorityDenied, reason: ""},
			wantOutcome: OutcomeUnknown,
			wantCode:    "",
		},
		{
			name:        "403 authority_denied with unrecognized reason fails safe to unknown",
			err:         p14Refusal{status: http.StatusForbidden, code: connectv1.ErrAuthorityDenied, reason: "temporary_hold"},
			wantOutcome: OutcomeUnknown,
			wantCode:    "",
		},
		{
			name:        "403 binding_denied is refused",
			err:         p14Refusal{status: http.StatusForbidden, code: connectv1.ErrBindingDenied},
			wantOutcome: OutcomeRefused,
			wantCode:    string(connectv1.ErrBindingDenied),
		},
		{
			name:        "4xx with unknown code normalizes display code to unknown",
			err:         p14Refusal{status: http.StatusBadRequest, code: connectv1.ErrorCode("unlisted_server_code")},
			wantOutcome: OutcomeRefused,
			wantCode:    string(connectv1.ErrorCodeUnknown),
		},
		{
			name:        "503 authority_unavailable maps to unavailable",
			err:         p14Refusal{status: http.StatusServiceUnavailable, code: connectv1.ErrAuthorityUnavailable},
			wantOutcome: OutcomeUnavailable,
			wantCode:    string(connectv1.ErrAuthorityUnavailable),
		},
		{
			name:        "non-4xx non-5xx refusal maps to unknown",
			err:         p14Refusal{status: http.StatusFound, code: connectv1.ErrProtocolInvalid},
			wantOutcome: OutcomeUnknown,
			wantCode:    string(connectv1.ErrProtocolInvalid),
		},
		{
			name:        "context deadline exceeded maps to unavailable",
			err:         context.DeadlineExceeded,
			wantOutcome: OutcomeUnavailable,
			wantCode:    "",
		},
		{
			name:        "DNS error maps to unavailable",
			err:         &net.DNSError{Err: "no such host", Name: "licenses.example.invalid"},
			wantOutcome: OutcomeUnavailable,
			wantCode:    "",
		},
		{
			name:        "dial OpError maps to unavailable",
			err:         &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")},
			wantOutcome: OutcomeUnavailable,
			wantCode:    "",
		},
		{
			name:        "read non-timeout OpError maps to unknown",
			err:         &net.OpError{Op: "read", Net: "tcp", Err: errors.New("connection reset")},
			wantOutcome: OutcomeUnknown,
			wantCode:    "",
		},
		{
			name:        "timeout net.Error maps to unavailable",
			err:         p14NetError{timeout: true},
			wantOutcome: OutcomeUnavailable,
			wantCode:    "",
		},
		{
			name:        "non-timeout net.Error maps to unknown",
			err:         p14NetError{timeout: false},
			wantOutcome: OutcomeUnknown,
			wantCode:    "",
		},
		{
			name:        "plain error maps to unknown",
			err:         errors.New("unexpected response body"),
			wantOutcome: OutcomeUnknown,
			wantCode:    "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotOutcome, gotCode := OutcomeOf(tc.err)
			if gotOutcome != tc.wantOutcome || gotCode != tc.wantCode {
				t.Fatalf("OutcomeOf(%v) = (%q, %q), want (%q, %q)",
					tc.err, gotOutcome, gotCode, tc.wantOutcome, tc.wantCode)
			}
			if !outcomes[gotOutcome] {
				t.Fatalf("OutcomeOf returned unregistered outcome %q", gotOutcome)
			}
		})
	}
}
