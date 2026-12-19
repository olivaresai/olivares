// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package aptrefresh

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/license/connectv1"
)

type coverageRefusal struct {
	status int
	code   connectv1.ErrorCode
	reason string
}

func (r *coverageRefusal) Error() string                    { return fmt.Sprintf("refused %d", r.status) }
func (r *coverageRefusal) RefusalStatus() int               { return r.status }
func (r *coverageRefusal) RefusalCode() connectv1.ErrorCode { return r.code }
func (r *coverageRefusal) RefusalReason() string            { return r.reason }

type coverageTimeoutErr struct{ timeout bool }

func (e coverageTimeoutErr) Error() string   { return "net err" }
func (e coverageTimeoutErr) Timeout() bool   { return e.timeout }
func (e coverageTimeoutErr) Temporary() bool { return false }

func TestBase64URLAlphabetAndValidCredential(t *testing.T) {
	t.Parallel()

	if !base64URLAlphabet("AZaz09_-") {
		t.Error("base64URLAlphabet rejected valid URL-safe characters")
	}
	for _, bad := range []string{"abc+def", "abc/def", "abc=def", "abc def", "abc.def"} {
		if base64URLAlphabet(bad) {
			t.Errorf("base64URLAlphabet(%q) = true, want false", bad)
		}
	}

	payload16 := strings.Repeat("a", 16)
	payload1024 := strings.Repeat("B", 1024)
	mac43 := strings.Repeat("Z", 43)

	for _, good := range []string{
		CredentialPrefix + payload16 + "." + mac43,
		CredentialPrefix + payload1024 + "." + mac43,
	} {
		if !validCredential(good) {
			t.Errorf("validCredential(len=%d) = false, want true", len(good))
		}
	}

	for _, bad := range []string{
		"",
		"oad2." + payload16 + "." + mac43,
		CredentialPrefix + strings.Repeat("a", 15) + "." + mac43,
		CredentialPrefix + strings.Repeat("a", 1025) + "." + mac43,
		CredentialPrefix + payload16 + "." + strings.Repeat("Z", 42),
		CredentialPrefix + payload16 + "." + strings.Repeat("Z", 44),
		CredentialPrefix + payload16 + "." + mac43 + ".extra",
		CredentialPrefix + "bad+payload12345." + mac43,
	} {
		if validCredential(bad) {
			t.Errorf("validCredential(%q) = true, want false", bad)
		}
	}
}

func TestValidSuitesAndStamp(t *testing.T) {
	t.Parallel()

	for _, good := range [][]string{
		{"entitled-security", "entitled-stable"},
		{"entitled-security"},
	} {
		if !validSuites(good) {
			t.Errorf("validSuites(%v) = false, want true", good)
		}
	}
	for _, bad := range [][]string{
		nil,
		{},
		{"entitled-stable", "entitled-security"},
		{"entitled-stable"},
		{"other-suite"},
	} {
		if validSuites(bad) {
			t.Errorf("validSuites(%v) = true, want false", bad)
		}
	}

	loc := time.FixedZone("UTC+2", 2*3600)
	ts := time.Date(2026, 6, 15, 14, 30, 45, 999999999, loc)
	if got, want := stamp(ts), "2026-06-15T12:30:45Z"; got != want {
		t.Errorf("stamp() = %q, want %q", got, want)
	}
}

func TestNotReachedAndOutcomeOfUnexpectedStatus(t *testing.T) {
	t.Parallel()

	if !notReached(context.DeadlineExceeded) {
		t.Error("notReached(DeadlineExceeded) = false, want true")
	}
	if !notReached(&net.DNSError{Name: "example.test", Err: "no such host"}) {
		t.Error("notReached(DNSError) = false, want true")
	}
	if !notReached(&net.OpError{Op: "dial", Net: "tcp", Err: errors.New("refused")}) {
		t.Error("notReached(OpError dial) = false, want true")
	}
	if notReached(&net.OpError{Op: "read", Net: "tcp", Err: errors.New("reset")}) {
		t.Error("notReached(OpError read without timeout) = true, want false")
	}
	if !notReached(coverageTimeoutErr{timeout: true}) {
		t.Error("notReached(timeout net.Error) = false, want true")
	}
	if notReached(coverageTimeoutErr{timeout: false}) {
		t.Error("notReached(non-timeout net.Error) = true, want false")
	}
	if notReached(errors.New("plain error")) {
		t.Error("notReached(plain error) = true, want false")
	}

	// Non-4xx/5xx refusal status falls back to OutcomeUnknown with the displayed code.
	o, code := OutcomeOf(&coverageRefusal{status: 302, code: "binding_denied"})
	if o != OutcomeUnknown || code != "binding_denied" {
		t.Errorf("OutcomeOf(302) = (%q, %q), want (%q, %q)", o, code, OutcomeUnknown, "binding_denied")
	}
}

func TestDocumentCheck_RejectsInvalidFields(t *testing.T) {
	t.Parallel()

	cycle := "0123456789abcdef0123456789abcdef"
	inv := "fedcba9876543210fedcba9876543210"
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	cred := CredentialPrefix + strings.Repeat("a", 16) + "." + strings.Repeat("b", 43)

	baseIssued := Issued(cycle, &inv, Answer{
		Class:      "current",
		Set:        "biz+ids",
		Suites:     []string{"entitled-security", "entitled-stable"},
		Context:    inv,
		Credential: cred,
		Exp:        now.Add(time.Hour).Unix(),
	}, now)
	if err := baseIssued.check(); err != nil {
		t.Fatalf("baseIssued.check() = %v, want nil", err)
	}

	badInv := "not-hex"
	badCode := "BAD CODE!"
	badClass := "enterprise-only"
	badSet := "Invalid_Set"
	badCtx := "short"
	zeroExp := int64(0)
	badCred := "not-a-credential"
	codeStr := "binding_denied"

	cases := []struct {
		name   string
		mutate func(d *Document)
	}{
		{"wrong schema", func(d *Document) { d.Schema = "other/v1" }},
		{"invalid cycle", func(d *Document) { d.Cycle = "short" }},
		{"invalid invocation", func(d *Document) { d.Invocation = &badInv }},
		{"unknown outcome", func(d *Document) { d.Outcome = Outcome("bogus") }},
		{"invalid code", func(d *Document) { d.Code = &badCode }},
		{"invalid timestamp", func(d *Document) { d.At = "not-a-time" }},
		{"issued with code", func(d *Document) { d.Code = &codeStr }},
		{"issued missing class", func(d *Document) { d.Class = nil }},
		{"issued unknown class", func(d *Document) { d.Class = &badClass }},
		{"issued invalid set", func(d *Document) { d.Set = &badSet }},
		{"issued invalid suites", func(d *Document) { d.Suites = []string{"wrong"} }},
		{"issued invalid context", func(d *Document) { d.Context = &badCtx }},
		{"issued non-positive exp", func(d *Document) { d.Exp = &zeroExp }},
		{"issued invalid credential", func(d *Document) { d.Credential = &badCred }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := baseIssued
			tc.mutate(&doc)
			if err := doc.check(); err == nil {
				t.Errorf("check() succeeded for %s, want error", tc.name)
			}
		})
	}

	// Non-issued document carrying an issued field must fail.
	notIssued := NotIssued(cycle, &inv, OutcomeRefused, "binding_denied", now)
	if err := notIssued.check(); err != nil {
		t.Fatalf("notIssued.check() = %v, want nil", err)
	}
	notIssued.Suites = []string{"entitled-security"}
	if err := notIssued.check(); err == nil {
		t.Error("non-issued document with Suites must fail check()")
	}
}
