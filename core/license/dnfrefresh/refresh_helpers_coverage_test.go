// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dnfrefresh

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/license/connectv1"
)

type stubDnfRefusal struct {
	status int
	code   connectv1.ErrorCode
	reason string
}

func (r stubDnfRefusal) Error() string                    { return "refused" }
func (r stubDnfRefusal) RefusalStatus() int               { return r.status }
func (r stubDnfRefusal) RefusalCode() connectv1.ErrorCode { return r.code }
func (r stubDnfRefusal) RefusalReason() string            { return r.reason }

type stubTimeoutNetErr struct{ timeout bool }

func (e stubTimeoutNetErr) Error() string   { return "net err" }
func (e stubTimeoutNetErr) Timeout() bool   { return e.timeout }
func (e stubTimeoutNetErr) Temporary() bool { return false }

func TestCheckCycleAndInvocation(t *testing.T) {
	t.Parallel()

	if err := CheckCycle(validCycle); err != nil {
		t.Fatalf("CheckCycle(valid) error = %v", err)
	}
	for _, bad := range []string{
		"",
		strings.ToUpper(validCycle),
		validCycle[:31],
		validCycle + "0",
		"0123456789abcdef0123456789abcdeg",
	} {
		if err := CheckCycle(bad); !errors.Is(err, ErrCycleInvalid) {
			t.Errorf("CheckCycle(%q) = %v, want ErrCycleInvalid", bad, err)
		}
	}

	got := Invocation(func(k string) string {
		if k == "INVOCATION_ID" {
			return validCycle
		}
		return ""
	})
	if got == nil || *got != validCycle {
		t.Fatalf("Invocation(valid) = %v, want %q", got, validCycle)
	}
	for _, bad := range []string{"", "not-hex", strings.ToUpper(validCycle)} {
		if ptr := Invocation(func(string) string { return bad }); ptr != nil {
			t.Errorf("Invocation(%q) = %q, want nil", bad, *ptr)
		}
	}
}

func TestOutcomeOfAndNotReached(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		err      error
		wantOut  Outcome
		wantCode string
	}{
		{
			name:     "401 proof refusal is unknown",
			err:      stubDnfRefusal{status: http.StatusUnauthorized, code: connectv1.ErrProofInvalid},
			wantOut:  OutcomeUnknown,
			wantCode: string(connectv1.ErrProofInvalid),
		},
		{
			name:     "403 authority_denied with revoked is refused",
			err:      stubDnfRefusal{status: http.StatusForbidden, code: connectv1.ErrAuthorityDenied, reason: "revoked"},
			wantOut:  OutcomeRefused,
			wantCode: string(connectv1.ErrAuthorityDenied),
		},
		{
			name:     "403 authority_denied with refunded is refused",
			err:      stubDnfRefusal{status: http.StatusForbidden, code: connectv1.ErrAuthorityDenied, reason: "refunded"},
			wantOut:  OutcomeRefused,
			wantCode: string(connectv1.ErrAuthorityDenied),
		},
		{
			name:     "403 authority_denied with absent is refused",
			err:      stubDnfRefusal{status: http.StatusForbidden, code: connectv1.ErrAuthorityDenied, reason: "absent"},
			wantOut:  OutcomeRefused,
			wantCode: string(connectv1.ErrAuthorityDenied),
		},
		{
			name:     "403 authority_denied with unknown reason stays unknown without code",
			err:      stubDnfRefusal{status: http.StatusForbidden, code: connectv1.ErrAuthorityDenied, reason: "paused"},
			wantOut:  OutcomeUnknown,
			wantCode: "",
		},
		{
			name:     "403 binding_denied is refused",
			err:      stubDnfRefusal{status: http.StatusForbidden, code: connectv1.ErrBindingDenied},
			wantOut:  OutcomeRefused,
			wantCode: string(connectv1.ErrBindingDenied),
		},
		{
			name:     "503 is unavailable",
			err:      stubDnfRefusal{status: http.StatusServiceUnavailable, code: connectv1.ErrAuthorityUnavailable},
			wantOut:  OutcomeUnavailable,
			wantCode: string(connectv1.ErrAuthorityUnavailable),
		},
		{
			name:     "unexpected 3xx refusal is unknown",
			err:      stubDnfRefusal{status: http.StatusFound, code: connectv1.ErrProtocolInvalid},
			wantOut:  OutcomeUnknown,
			wantCode: string(connectv1.ErrProtocolInvalid),
		},
		{
			name:     "deadline exceeded is unavailable",
			err:      context.DeadlineExceeded,
			wantOut:  OutcomeUnavailable,
			wantCode: "",
		},
		{
			name:     "DNS error is unavailable",
			err:      &net.DNSError{Err: "no such host", Name: "licenses.olivares.ai"},
			wantOut:  OutcomeUnavailable,
			wantCode: "",
		},
		{
			name:     "dial op error is unavailable",
			err:      &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("refused")},
			wantOut:  OutcomeUnavailable,
			wantCode: "",
		},
		{
			name:     "read op error without timeout is unknown",
			err:      &net.OpError{Op: "read", Net: "tcp", Err: errors.New("reset")},
			wantOut:  OutcomeUnknown,
			wantCode: "",
		},
		{
			name:     "timeout net.Error is unavailable",
			err:      stubTimeoutNetErr{timeout: true},
			wantOut:  OutcomeUnavailable,
			wantCode: "",
		},
		{
			name:     "non-timeout net.Error is unknown",
			err:      stubTimeoutNetErr{timeout: false},
			wantOut:  OutcomeUnknown,
			wantCode: "",
		},
		{
			name:     "plain error is unknown",
			err:      errors.New("boom"),
			wantOut:  OutcomeUnknown,
			wantCode: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, code := OutcomeOf(tc.err)
			if out != tc.wantOut || code != tc.wantCode {
				t.Fatalf("OutcomeOf() = (%q, %q), want (%q, %q)", out, code, tc.wantOut, tc.wantCode)
			}
		})
	}
}

func TestSupersedesAndCredentialGrammarHelpers(t *testing.T) {
	t.Parallel()

	if !Supersedes(connectv1.OpAptRefresh, connectv1.OpDnfRefresh) {
		t.Fatal("apt-refresh should be superseded by dnf-refresh")
	}
	if !Supersedes(connectv1.OpDnfRefresh, connectv1.OpBind) {
		t.Fatal("dnf-refresh should be superseded by bind")
	}
	if Supersedes(connectv1.OpDnfRefresh, connectv1.OpDnfRefresh) {
		t.Fatal("same operation must not supersede itself")
	}
	if Supersedes("", connectv1.OpDnfRefresh) {
		t.Fatal("empty pending op must not be superseded")
	}
	if Supersedes(connectv1.OpBind, connectv1.OpDnfRefresh) {
		t.Fatal("pending bind must not be superseded by dnf-refresh")
	}

	goodPayload := strings.Repeat("A", 16)
	goodMAC := strings.Repeat("b", 43)
	if !validCredential(CredentialPrefix + goodPayload + "." + goodMAC) {
		t.Fatal("validCredential rejected minimal valid token")
	}
	for _, bad := range []string{
		"bad1." + goodPayload + "." + goodMAC,
		CredentialPrefix + strings.Repeat("A", 15) + "." + goodMAC,
		CredentialPrefix + strings.Repeat("A", 1025) + "." + goodMAC,
		CredentialPrefix + goodPayload + "." + strings.Repeat("b", 42),
		CredentialPrefix + goodPayload + "." + goodMAC + ".extra",
		CredentialPrefix + "invalid+char1234." + goodMAC,
	} {
		if validCredential(bad) {
			t.Errorf("validCredential(%q) = true, want false", bad)
		}
	}

	if !base64URLAlphabet("AZaz09_-") {
		t.Fatal("base64URLAlphabet rejected valid characters")
	}
	if base64URLAlphabet("abc+def") || base64URLAlphabet("abc=") {
		t.Fatal("base64URLAlphabet accepted non-base64url characters")
	}

	gotList, err := stringList([]any{"a", "b"})
	if err != nil || len(gotList) != 2 || gotList[0] != "a" || gotList[1] != "b" {
		t.Fatalf("stringList(valid) = (%v, %v), want [a b]", gotList, err)
	}
	for _, bad := range []any{"not-slice", []any{123}, []any{""}} {
		if _, err := stringList(bad); err == nil {
			t.Errorf("stringList(%#v) succeeded, want error", bad)
		}
	}

	if !validSuites([]string{"entitled-security", "entitled-stable"}) || !validSuites([]string{"entitled-security"}) {
		t.Fatal("validSuites rejected known suite combinations")
	}
	if validSuites([]string{"entitled-stable"}) || validSuites(nil) {
		t.Fatal("validSuites accepted unknown suite combination")
	}
}

func TestDocumentMarshalAndCheckValidation(t *testing.T) {
	t.Parallel()

	inv := validCycle
	ans := Answer{
		Class:      "current",
		Set:        "biz+reg",
		Suites:     []string{"entitled-security", "entitled-stable"},
		Context:    testContext,
		Credential: CredentialPrefix + strings.Repeat("A", 20) + "." + strings.Repeat("B", 43),
		Exp:        testNow.Unix() + 3600,
	}

	issued := Issued(validCycle, &inv, ans, testNow)
	rawIssued, err := issued.Marshal()
	if err != nil {
		t.Fatalf("Issued.Marshal() error = %v", err)
	}
	if !strings.HasSuffix(string(rawIssued), "\n") {
		t.Fatal("Issued.Marshal() did not end with newline")
	}

	notIssued := NotIssued(validCycle, nil, OutcomeRefused, "binding_denied", testNow.Add(500*time.Millisecond))
	if _, err := notIssued.Marshal(); err != nil {
		t.Fatalf("NotIssued.Marshal() error = %v", err)
	}

	badStr := "INVALID"
	zeroExp := int64(0)
	badCode := "Bad-Code"
	okCode := "binding_denied"
	mutators := []struct {
		name string
		edit func(*Document)
	}{
		{"wrong schema", func(d *Document) { d.Schema = "wrong" }},
		{"invalid cycle", func(d *Document) { d.Cycle = "short" }},
		{"invalid invocation", func(d *Document) { d.Invocation = &badStr }},
		{"unknown outcome", func(d *Document) { d.Outcome = Outcome("bogus") }},
		{"invalid code", func(d *Document) {
			d.Outcome = OutcomeRefused
			d.Class = nil
			d.Set = nil
			d.Suites = nil
			d.Context = nil
			d.Exp = nil
			d.Credential = nil
			d.Code = &badCode
		}},
		{"invalid timestamp", func(d *Document) { d.At = "not-rfc3339" }},
		{"not issued with issued field", func(d *Document) { d.Outcome = OutcomeUnavailable }},
		{"issued missing field", func(d *Document) { d.Credential = nil }},
		{"issued with code", func(d *Document) { d.Code = &okCode }},
		{"unknown class", func(d *Document) { d.Class = &badStr }},
		{"invalid set", func(d *Document) { d.Set = &badStr }},
		{"invalid suites", func(d *Document) { d.Suites = []string{"other"} }},
		{"invalid context", func(d *Document) { d.Context = &badStr }},
		{"non-positive exp", func(d *Document) { d.Exp = &zeroExp }},
		{"invalid credential", func(d *Document) { d.Credential = &badStr }},
	}

	for _, tc := range mutators {
		t.Run(tc.name, func(t *testing.T) {
			d := Issued(validCycle, &inv, ans, testNow)
			tc.edit(&d)
			if _, err := d.Marshal(); err == nil {
				t.Fatalf("Marshal() succeeded for %s, want error", tc.name)
			}
		})
	}
}
