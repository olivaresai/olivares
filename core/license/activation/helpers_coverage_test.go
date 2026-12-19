// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package activation

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/license"
)

func TestActivationPackageCredentialValid(t *testing.T) {
	valid := []PackageCredential{
		{Username: "pkguser", Password: "och2." + "payload.sig"},
		{Username: "u", Password: "p"},
	}
	for _, c := range valid {
		if !c.Valid() {
			t.Fatalf("PackageCredential(%+v).Valid() = false, want true", c)
		}
	}

	invalid := []PackageCredential{
		{Username: "", Password: "p"},
		{Username: "u", Password: ""},
		{Username: "u name", Password: "p"},
		{Username: "u", Password: "p\nline"},
		{Username: "u#comment", Password: "p"},
		{Username: "u", Password: "p\x7f"},
		{Username: strings.Repeat("a", 8193), Password: "p"},
	}
	for _, c := range invalid {
		if c.Valid() {
			t.Fatalf("PackageCredential(%+v).Valid() = true, want false", c)
		}
	}
}

func TestActivationRefusalAndErrorFormatting(t *testing.T) {
	for _, code := range []string{"invalid_credential", "finger" + "print_mismatch", "license_inactive", "instance_deactivated"} {
		if !IsFinalRefusal(code) {
			t.Fatalf("IsFinalRefusal(%q) = false, want true", code)
		}
		if RefusalNextStep(code) == "" {
			t.Fatalf("RefusalNextStep(%q) must not be empty", code)
		}
	}
	if IsFinalRefusal("unknown_code") || RefusalNextStep("unknown_code") != "" {
		t.Fatalf("unknown_code must not be a final refusal")
	}

	rWithMsg := &Refused{Reason: "license_inactive", Message: "term ended"}
	if got := rWithMsg.Error(); !strings.Contains(got, "license_inactive") || !strings.Contains(got, "term ended") {
		t.Fatalf("Refused.Error() = %q", got)
	}
	rNoMsg := &Refused{Reason: "invalid_credential"}
	if got := rNoMsg.Error(); got != "the license service refused the renewal (invalid_credential)" {
		t.Fatalf("Refused.Error() = %q", got)
	}

	seUnexpected := &ServiceError{Kind: ErrUnexpectedAnswer, Status: 418, Code: "teapot", Message: "short"}
	if !errors.Is(seUnexpected, ErrUnexpectedAnswer) || !strings.Contains(seUnexpected.Error(), "418 teapot: short") {
		t.Fatalf("unexpected ServiceError: %q", seUnexpected.Error())
	}
	seBadReq := &ServiceError{Kind: ErrBadRequest, Status: 400, Code: "bad_request"}
	if !errors.Is(seBadReq, ErrBadRequest) || seBadReq.Error() != "the license service answered 400 bad_request" {
		t.Fatalf("bad request ServiceError: %q", seBadReq.Error())
	}
	seMsg := &ServiceError{Kind: ErrInvalidKey, Message: "key revoked"}
	if seMsg.Error() != "key revoked" {
		t.Fatalf("message ServiceError: %q", seMsg.Error())
	}
	seCause := &ServiceError{Kind: ErrUnreachable, Cause: errors.New("dial timeout")}
	if seCause.Error() != "dial timeout" {
		t.Fatalf("cause ServiceError: %q", seCause.Error())
	}
	seStatus := &ServiceError{Kind: ErrUnreachable, Status: 503, Code: "upstream_unavailable"}
	if seStatus.Error() != "the license service answered 503 upstream_unavailable" {
		t.Fatalf("status ServiceError: %q", seStatus.Error())
	}
	seKindOnly := &ServiceError{Kind: ErrTransferLimit}
	if seKindOnly.Error() != ErrTransferLimit.Error() {
		t.Fatalf("kind-only ServiceError: %q", seKindOnly.Error())
	}
}

func TestActivationKeyShapeAndPrintable(t *testing.T) {
	if !KeyShape("12345678") || !KeyShape(strings.Repeat("k", 256)) {
		t.Fatalf("boundary valid key shapes failed")
	}
	for _, bad := range []string{
		"",
		"1234567",
		strings.Repeat("k", 257),
		"key with space",
		"key\twith\ttab",
		"key\x7fdel",
		"key-non-ascii-\u00e9",
	} {
		if KeyShape(bad) {
			t.Fatalf("KeyShape(%q) = true, want false", bad)
		}
	}

	if got := printable("ok\x00\x1f\x7f\u0085text", 20); got != "oktext" {
		t.Fatalf("printable(control) = %q, want %q", got, "oktext")
	}
	if got := printable("abcdef", 3); got != "abc…" {
		t.Fatalf("printable(truncate) = %q, want %q", got, "abc…")
	}
}

func TestActivationRedactKey(t *testing.T) {
	orig := errors.New("transport failed carrying secret-k1 and tok-r1")
	gotAct := redactKey(orig, ActivateRequest{Key: "secret-k1"})
	if strings.Contains(gotAct.Error(), "secret-k1") || !strings.Contains(gotAct.Error(), "[redacted]") {
		t.Fatalf("ActivateRequest not redacted: %q", gotAct.Error())
	}

	gotRef := redactKey(orig, RefreshRequest{Key: "secret-k1", RefreshToken: "tok-r1"})
	if strings.Contains(gotRef.Error(), "secret-k1") || strings.Contains(gotRef.Error(), "tok-r1") {
		t.Fatalf("RefreshRequest not redacted: %q", gotRef.Error())
	}

	gotDeact := redactKey(orig, DeactivateRequest{Key: "secret-k1"})
	if strings.Contains(gotDeact.Error(), "secret-k1") {
		t.Fatalf("DeactivateRequest not redacted: %q", gotDeact.Error())
	}

	untouched := errors.New("dial tcp timeout")
	if got := redactKey(untouched, ActivateRequest{Key: "secret-k1"}); got != untouched {
		t.Fatalf("expected same error instance when no secret appears")
	}
	if got := redactKey(untouched, struct{}{}); got != untouched {
		t.Fatalf("expected same error instance for unrelated body")
	}
}

func TestActivationChannelTokenHelpers(t *testing.T) {
	if !isValidInstanceID("inst_" + strings.Repeat("a", 24)) {
		t.Fatalf("24-hex instance id should be valid")
	}
	if !isValidInstanceID("inst_" + strings.Repeat("0f", 16)) {
		t.Fatalf("32-hex instance id should be valid")
	}
	for _, bad := range []string{
		"",
		"other_" + strings.Repeat("a", 24),
		"inst_" + strings.Repeat("a", 23),
		"inst_" + strings.Repeat("a", 33),
		"inst_" + strings.Repeat("A", 24),
		"inst_" + strings.Repeat("g", 24),
	} {
		if isValidInstanceID(bad) {
			t.Fatalf("isValidInstanceID(%q) = true, want false", bad)
		}
	}

	for _, s := range []string{"eng", "biz", "ent", "biz+voice"} {
		if !validPaidSet(s) {
			t.Fatalf("validPaidSet(%q) = false, want true", s)
		}
	}
	for _, s := range []string{"", "community", "pro"} {
		if validPaidSet(s) {
			t.Fatalf("validPaidSet(%q) = true, want false", s)
		}
	}

	if !SetMatchesEdition("eng", "engineer") || SetMatchesEdition("biz", "engineer") {
		t.Fatalf("engineer edition match failed")
	}
	if !SetMatchesEdition("biz", "business") || !SetMatchesEdition("biz+voice", "business") || SetMatchesEdition("ent", "business") {
		t.Fatalf("business edition match failed")
	}
	if !SetMatchesEdition("ent", "enterprise") || SetMatchesEdition("biz", "enterprise") {
		t.Fatalf("enterprise edition match failed")
	}
	if SetMatchesEdition("eng", "community") {
		t.Fatalf("unknown edition must not match")
	}
}

func TestActivationAcceptAndRefresherHelpers(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	if !(Accepted{CredentialWritten: true}).Changed(now) {
		t.Fatalf("CredentialWritten=true must report Changed")
	}
	if (Accepted{Installed: false, CredentialWritten: false}).Changed(now) {
		t.Fatalf("Installed=false and CredentialWritten=false must not report Changed")
	}
	if !(Accepted{Installed: true, BeforeValid: false}).Changed(now) {
		t.Fatalf("Installed=true with BeforeValid=false must report Changed")
	}
	if !(Accepted{Installed: true, BeforeValid: true, BeforeEdition: "enterprise"}).Changed(now) {
		t.Fatalf("Installed=true with changed edition must report Changed")
	}

	if !valid(license.StatusValid) || !valid(license.StatusGrace) || valid(license.StatusExpired) {
		t.Fatalf("unexpected valid(status) results")
	}
	if _, ok := verifyLicense("   ", nil); ok {
		t.Fatalf("verifyLicense(blank) must fail")
	}
	if _, ok := verifyLicense("not-a-license", nil); ok {
		t.Fatalf("verifyLicense(no keys) must fail")
	}

	r := &Refresher{DataDir: t.TempDir()}
	if r.NeedsRefresh(nil, now) {
		t.Fatalf("NeedsRefresh(nil) must be false")
	}
	if r.NeedsRefresh(&RefreshState{State: StateRefused, InstanceID: "inst_1", RefreshToken: "tok"}, now) {
		t.Fatalf("NeedsRefresh(StateRefused) must be false")
	}
	if r.NeedsRefresh(&RefreshState{InstanceID: "", RefreshToken: "tok"}, now) {
		t.Fatalf("NeedsRefresh(empty InstanceID) must be false")
	}
	if r.NeedsRefresh(&RefreshState{InstanceID: "inst_1", RefreshToken: ""}, now) {
		t.Fatalf("NeedsRefresh(empty RefreshToken) must be false")
	}
	if !r.NeedsRefresh(&RefreshState{
		InstanceID:   "inst_1",
		RefreshToken: "tok",
		RefreshAfter: now.Add(-time.Minute),
	}, now) {
		t.Fatalf("NeedsRefresh(past RefreshAfter) must be true")
	}
}
