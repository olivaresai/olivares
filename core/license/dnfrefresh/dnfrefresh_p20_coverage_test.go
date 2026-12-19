// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dnfrefresh

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/license/connectv1"
)

type p20Refusal struct {
	status int
	code   connectv1.ErrorCode
	reason string
}

func (r p20Refusal) Error() string                    { return "refusal" }
func (r p20Refusal) RefusalStatus() int               { return r.status }
func (r p20Refusal) RefusalCode() connectv1.ErrorCode { return r.code }
func (r p20Refusal) RefusalReason() string            { return r.reason }

type p20TimeoutErr struct{}

func (p20TimeoutErr) Error() string   { return "timeout" }
func (p20TimeoutErr) Timeout() bool   { return true }
func (p20TimeoutErr) Temporary() bool { return true }

func p20MakeCredential(t *testing.T, claims map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("marshal claims: %v", err)
	}
	payload := base64.RawURLEncoding.EncodeToString(raw)
	mac := strings.Repeat("A", 43)
	return CredentialPrefix + payload + "." + mac
}

func p20ValidAnswerAndBinding(t *testing.T, now time.Time) (map[string]any, Binding, map[string]any) {
	t.Helper()
	b := Binding{
		DeploymentID: "dep-0123456789abcdef",
		PopKID:       "kid-1",
		BindingEpoch: 3,
	}
	ctxHex := strings.Repeat("a", 32)
	exp := now.Unix() + 3600
	claims := map[string]any{
		"s":   credentialSchema,
		"aud": CredentialAudience,
		"cls": "current",
		"h":   "holder-1",
		"d":   b.DeploymentID,
		"k":   b.PopKID,
		"ep":  b.BindingEpoch,
		"lin": map[string]any{"serial": "SER-001", "issue_seq": int64(2)},
		"set": "biz+reg",
		"su":  []any{"entitled-security", "entitled-stable"},
		"ctx": ctxHex,
		"rsn": "active",
		"iat": now.Unix() - 10,
		"exp": exp,
		"jti": "jti-001",
	}
	cred := p20MakeCredential(t, claims)
	obj := map[string]any{
		"deployment_id":  b.DeploymentID,
		"binding_epoch":  b.BindingEpoch,
		"class":          "current",
		"set":            "biz+reg",
		"suites":         []any{"entitled-security", "entitled-stable"},
		"context":        ctxHex,
		"dnf_credential": cred,
		"exp":            exp,
		"reason":         "active",
	}
	return obj, b, claims
}

func TestCheckCycleAndInvocationP20(t *testing.T) {
	t.Parallel()

	good := "0123456789abcdef0123456789abcdef"
	if err := CheckCycle(good); err != nil {
		t.Fatalf("CheckCycle(good) = %v, want nil", err)
	}
	for _, bad := range []string{"", "0123456789abcdef", strings.ToUpper(good), good + "0", strings.Repeat("g", 32)} {
		if err := CheckCycle(bad); !errors.Is(err, ErrCycleInvalid) {
			t.Fatalf("CheckCycle(%q) = %v, want ErrCycleInvalid", bad, err)
		}
	}

	got := Invocation(func(k string) string {
		if k == "INVOCATION_ID" {
			return good
		}
		return ""
	})
	if got == nil || *got != good {
		t.Fatalf("Invocation(valid) = %v, want %q", got, good)
	}
	if got := Invocation(func(string) string { return "not-hex" }); got != nil {
		t.Fatalf("Invocation(invalid) = %v, want nil", got)
	}
}

func TestOutcomeOfAndSupersedesP20(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		err         error
		wantOutcome Outcome
		wantCode    string
	}{
		{
			name:        "401 is unknown",
			err:         p20Refusal{status: http.StatusUnauthorized, code: connectv1.ErrAuthorityDenied, reason: "revoked"},
			wantOutcome: OutcomeUnknown,
			wantCode:    string(connectv1.ErrAuthorityDenied.Display()),
		},
		{
			name:        "403 authority_denied revoked is refused",
			err:         p20Refusal{status: http.StatusForbidden, code: connectv1.ErrAuthorityDenied, reason: "revoked"},
			wantOutcome: OutcomeRefused,
			wantCode:    string(connectv1.ErrAuthorityDenied.Display()),
		},
		{
			name:        "403 authority_denied refunded is refused",
			err:         p20Refusal{status: http.StatusForbidden, code: connectv1.ErrAuthorityDenied, reason: "refunded"},
			wantOutcome: OutcomeRefused,
			wantCode:    string(connectv1.ErrAuthorityDenied.Display()),
		},
		{
			name:        "403 authority_denied non-r7 reason is unknown",
			err:         p20Refusal{status: http.StatusForbidden, code: connectv1.ErrAuthorityDenied, reason: "temporary"},
			wantOutcome: OutcomeUnknown,
			wantCode:    "",
		},
		{
			name:        "400 other code is refused",
			err:         p20Refusal{status: http.StatusBadRequest, code: connectv1.ErrorCode("bad_request")},
			wantOutcome: OutcomeRefused,
			wantCode:    string(connectv1.ErrorCode("bad_request").Display()),
		},
		{
			name:        "503 is unavailable",
			err:         p20Refusal{status: http.StatusServiceUnavailable, code: connectv1.ErrorCode("service_unavailable")},
			wantOutcome: OutcomeUnavailable,
			wantCode:    string(connectv1.ErrorCode("service_unavailable").Display()),
		},
		{
			name:        "deadline exceeded is unavailable",
			err:         context.DeadlineExceeded,
			wantOutcome: OutcomeUnavailable,
			wantCode:    "",
		},
		{
			name:        "dns error is unavailable",
			err:         &net.DNSError{Err: "no such host", Name: "licenses.olivares.ai"},
			wantOutcome: OutcomeUnavailable,
			wantCode:    "",
		},
		{
			name:        "dial op error is unavailable",
			err:         &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")},
			wantOutcome: OutcomeUnavailable,
			wantCode:    "",
		},
		{
			name:        "net timeout error is unavailable",
			err:         p20TimeoutErr{},
			wantOutcome: OutcomeUnavailable,
			wantCode:    "",
		},
		{
			name:        "generic error is unknown",
			err:         errors.New("unexpected parse failure"),
			wantOutcome: OutcomeUnknown,
			wantCode:    "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotO, gotCode := OutcomeOf(tc.err)
			if gotO != tc.wantOutcome || gotCode != tc.wantCode {
				t.Fatalf("OutcomeOf() = (%q, %q), want (%q, %q)", gotO, gotCode, tc.wantOutcome, tc.wantCode)
			}
		})
	}

	if Supersedes("", connectv1.OpDnfRefresh) {
		t.Fatal("Supersedes(empty) should be false")
	}
	if Supersedes(connectv1.OpDnfRefresh, connectv1.OpDnfRefresh) {
		t.Fatal("Supersedes(same op) should be false")
	}
	if !Supersedes(connectv1.OpDnfRefresh, connectv1.OpAptRefresh) {
		t.Fatal("Supersedes(dnf->apt) should be true")
	}
	if !Supersedes(connectv1.OpAptRefresh, connectv1.OpDnfRefresh) {
		t.Fatal("Supersedes(apt->dnf) should be true")
	}
	if Supersedes("bind", connectv1.OpDnfRefresh) {
		t.Fatal("Supersedes(bind->dnf) should be false")
	}
}

func TestCheckAnswerP20(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	obj, b, _ := p20ValidAnswerAndBinding(t, now)

	ans, err := CheckAnswer(obj, b, now)
	if err != nil {
		t.Fatalf("CheckAnswer(valid) error = %v", err)
	}
	if ans.Class != "current" || ans.Set != "biz+reg" || len(ans.Suites) != 2 {
		t.Fatalf("CheckAnswer(valid) = %+v", ans)
	}

	mutations := []struct {
		name   string
		mutate func(obj, claims map[string]any)
	}{
		{name: "wrong deployment", mutate: func(obj, _ map[string]any) { obj["deployment_id"] = "dep-other" }},
		{name: "wrong epoch", mutate: func(obj, _ map[string]any) { obj["binding_epoch"] = int64(99) }},
		{name: "invalid class", mutate: func(obj, _ map[string]any) { obj["class"] = "unknown-class" }},
		{name: "invalid set", mutate: func(obj, _ map[string]any) { obj["set"] = "BIZ+REG" }},
		{name: "suites mismatch class", mutate: func(obj, _ map[string]any) { obj["suites"] = []any{"entitled-security"} }},
		{name: "invalid context", mutate: func(obj, _ map[string]any) { obj["context"] = "short" }},
		{name: "expired exp", mutate: func(obj, claims map[string]any) {
			past := now.Unix() - 5
			obj["exp"] = past
			claims["exp"] = past
			claims["iat"] = past - 10
		}},
		{name: "lifetime above max", mutate: func(obj, claims map[string]any) {
			far := now.Unix() + maxLifetimeSeconds + 10
			obj["exp"] = far
			claims["exp"] = far
		}},
		{name: "wrong claim aud", mutate: func(_, claims map[string]any) { claims["aud"] = "https://licenses.olivares.ai/apt/v1/" }},
		{name: "wrong claim pop kid", mutate: func(_, claims map[string]any) { claims["k"] = "other-kid" }},
		{name: "iat not before exp", mutate: func(_, claims map[string]any) { claims["iat"] = claims["exp"] }},
		{name: "bad lineage", mutate: func(_, claims map[string]any) { claims["lin"] = map[string]any{"serial": "SER-001"} }},
	}

	for _, tc := range mutations {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mObj, mB, mClaims := p20ValidAnswerAndBinding(t, now)
			tc.mutate(mObj, mClaims)
			mObj["dnf_credential"] = p20MakeCredential(t, mClaims)
			if _, err := CheckAnswer(mObj, mB, now); !errors.Is(err, ErrAnswer) {
				t.Fatalf("CheckAnswer(%s) err = %v, want ErrAnswer", tc.name, err)
			}
		})
	}
}

func TestDocumentMarshalAndValidationP20(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	cycle := strings.Repeat("b", 32)
	inv := strings.Repeat("c", 32)
	obj, b, _ := p20ValidAnswerAndBinding(t, now)
	ans, err := CheckAnswer(obj, b, now)
	if err != nil {
		t.Fatalf("CheckAnswer: %v", err)
	}

	issuedDoc := Issued(cycle, &inv, ans, now)
	rawIssued, err := issuedDoc.Marshal()
	if err != nil || !strings.HasSuffix(string(rawIssued), "\n") {
		t.Fatalf("Issued.Marshal() = (%d bytes, %v)", len(rawIssued), err)
	}

	notIssuedDoc := NotIssued(cycle, nil, OutcomeUnavailable, "service_unavailable", now)
	if _, err := notIssuedDoc.Marshal(); err != nil {
		t.Fatalf("NotIssued.Marshal() error = %v", err)
	}

	badCode := "BAD-CODE"
	badClass := "unknown"
	badExp := int64(0)
	badCred := "not-oad1"

	invalidDocs := []struct {
		name string
		doc  Document
	}{
		{name: "wrong schema", doc: func() Document { d := notIssuedDoc; d.Schema = "other"; return d }()},
		{name: "bad cycle", doc: func() Document { d := notIssuedDoc; d.Cycle = "short"; return d }()},
		{name: "unknown outcome", doc: func() Document { d := notIssuedDoc; d.Outcome = Outcome("bogus"); return d }()},
		{name: "bad code", doc: func() Document { d := notIssuedDoc; d.Code = &badCode; return d }()},
		{name: "bad timestamp", doc: func() Document { d := notIssuedDoc; d.At = "not-a-time"; return d }()},
		{name: "not issued with issued field", doc: func() Document { d := notIssuedDoc; d.Class = issuedDoc.Class; return d }()},
		{name: "issued missing field", doc: func() Document { d := issuedDoc; d.Set = nil; return d }()},
		{name: "issued with code", doc: func() Document { d := issuedDoc; c := "ok_code"; d.Code = &c; return d }()},
		{name: "issued bad class", doc: func() Document { d := issuedDoc; d.Class = &badClass; return d }()},
		{name: "issued bad exp", doc: func() Document { d := issuedDoc; d.Exp = &badExp; return d }()},
		{name: "issued bad credential", doc: func() Document { d := issuedDoc; d.Credential = &badCred; return d }()},
	}

	for _, tc := range invalidDocs {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := tc.doc.Marshal(); err == nil {
				t.Fatalf("Marshal(%s) succeeded, want error", tc.name)
			}
		})
	}
}
