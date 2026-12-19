// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gitpublish

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestCovGitPublishSecretRedaction(t *testing.T) {
	if !NewSecret("").IsZero() {
		t.Fatal("NewSecret(\"\").IsZero() = false, want true")
	}
	if NewSecret("").Reveal() != "" {
		t.Fatal("NewSecret(\"\").Reveal() != empty")
	}

	raw := "super-sensitive-credential-value"
	s := NewSecret(raw)
	if s.IsZero() {
		t.Fatal("non-empty secret reported IsZero")
	}
	if s.Reveal() != raw {
		t.Fatalf("Reveal() = %q, want %q", s.Reveal(), raw)
	}
	if s.String() != redacted || s.GoString() != redacted {
		t.Fatalf("String/GoString = (%q, %q), want %q", s.String(), s.GoString(), redacted)
	}
	if got := fmt.Sprintf("%s %v %#v", s, s, s); strings.Contains(got, raw) || got != redacted+" "+redacted+" "+redacted {
		t.Fatalf("fmt.Sprintf leaked or mismatched: %q", got)
	}
	if jb, err := json.Marshal(s); err != nil || string(jb) != `"`+redacted+`"` {
		t.Fatalf("MarshalJSON = (%q, %v), want %q", string(jb), err, `"`+redacted+`"`)
	}
	if tb, err := s.MarshalText(); err != nil || string(tb) != redacted {
		t.Fatalf("MarshalText = (%q, %v), want %q", string(tb), err, redacted)
	}
	if lv := s.LogValue().String(); lv != redacted {
		t.Fatalf("LogValue() = %q, want %q", lv, redacted)
	}
}

func TestCovGitPublishTokenRedaction(t *testing.T) {
	if !NewToken(Secret{}).IsZero() {
		t.Fatal("empty token should be zero")
	}
	raw := "installation-token-value"
	tok := NewToken(NewSecret(raw))
	if tok.IsZero() {
		t.Fatal("non-empty token reported IsZero")
	}
	if tok.Value().Reveal() != raw {
		t.Fatalf("Value().Reveal() = %q, want %q", tok.Value().Reveal(), raw)
	}
	want := "token" + redacted
	if tok.String() != want || tok.GoString() != want {
		t.Fatalf("String/GoString = (%q, %q), want %q", tok.String(), tok.GoString(), want)
	}
	if got := fmt.Sprintf("%s %v", tok, tok); strings.Contains(got, raw) || got != want+" "+want {
		t.Fatalf("fmt.Sprintf = %q, want %q", got, want+" "+want)
	}
	if lv := tok.LogValue().String(); lv != want {
		t.Fatalf("LogValue() = %q, want %q", lv, want)
	}
	if jb, err := json.Marshal(tok); err != nil || string(jb) != `"`+want+`"` {
		t.Fatalf("MarshalJSON = (%q, %v), want %q", string(jb), err, `"`+want+`"`)
	}
}

func TestCovGitPublishClassAndHostError(t *testing.T) {
	if Applied.String() != "applied" || Rejected.String() != "rejected" || Ambiguous.String() != "ambiguous" || Class(0).String() != "unknown" || Class(99).String() != "unknown" {
		t.Fatalf("unexpected Class.String values: %q %q %q %q %q", Applied, Rejected, Ambiguous, Class(0), Class(99))
	}

	hReq := http.Header{}
	hReq.Set("X-GitHub-Request-Id", "req-123")
	he := hostError(http.StatusTooManyRequests, hReq, ErrRateLimited)
	if !errors.Is(&he, ErrRateLimited) {
		t.Fatal("HostError.Unwrap did not match ErrRateLimited")
	}
	if got := he.Error(); got != "git host: status 429 code rate_limited request req-123" {
		t.Fatalf("HostError.Error() = %q", got)
	}

	heNoID := hostError(http.StatusBadGateway, nil, nil)
	if got := heNoID.Error(); got != "git host: status 502 code server_error" {
		t.Fatalf("HostError(no id).Error() = %q", got)
	}
}

func TestCovGitPublishCodeForRequestIDAndClassifyWrite(t *testing.T) {
	statusCodes := map[int]string{
		0:                              "transport",
		http.StatusBadRequest:          "bad_request",
		http.StatusUnauthorized:        "unauthorized",
		http.StatusForbidden:           "forbidden",
		http.StatusNotFound:            "not_found",
		http.StatusMethodNotAllowed:    "method_not_allowed",
		http.StatusConflict:            "conflict",
		http.StatusUnprocessableEntity: "validation_failed",
		http.StatusTooManyRequests:     "rate_limited",
		http.StatusInternalServerError: "server_error",
		http.StatusServiceUnavailable:  "server_error",
		http.StatusTeapot:              "unexpected",
	}
	for status, want := range statusCodes {
		if got := codeFor(status); got != want {
			t.Fatalf("codeFor(%d) = %q, want %q", status, got, want)
		}
	}

	// requestID header priority, length bound, and character validation.
	hPrio := http.Header{}
	hPrio.Set("X-GitHub-Request-Id", "gh-1")
	hPrio.Set("X-Request-Id", "gl-1")
	if got := requestID(hPrio); got != "gh-1" {
		t.Fatalf("requestID priority = %q, want gh-1", got)
	}
	if got := requestID(http.Header{"X-Request-Id": []string{"gl:1.2_3-a"}}); got != "gl:1.2_3-a" {
		t.Fatalf("requestID fallback = %q, want gl:1.2_3-a", got)
	}
	longID := strings.Repeat("a", 200)
	if got := requestID(http.Header{"X-Request-Id": []string{longID}}); len(got) != 128 {
		t.Fatalf("requestID length = %d, want 128", len(got))
	}
	if got := requestID(http.Header{"X-Request-Id": []string{"bad id/with spaces"}}); got != "" {
		t.Fatalf("requestID invalid chars = %q, want empty", got)
	}

	// classifyWrite outcomes.
	definite := map[int]string{http.StatusConflict: "already_exists"}
	if r := classifyWrite(http.StatusCreated, nil, http.StatusCreated, definite); r.Class != Applied {
		t.Fatalf("classifyWrite(201) = %+v, want Applied", r)
	}
	if r := classifyWrite(http.StatusConflict, nil, http.StatusCreated, definite); r.Class != Rejected || r.Reason != "already_exists" {
		t.Fatalf("classifyWrite(409) = %+v, want Rejected/already_exists", r)
	}
	for status, wantReason := range map[int]string{
		http.StatusUnauthorized: "unauthorized",
		http.StatusForbidden:    "forbidden",
		http.StatusNotFound:     "not_found",
	} {
		if r := classifyWrite(status, nil, http.StatusOK, nil); r.Class != Rejected || r.Reason != wantReason {
			t.Fatalf("classifyWrite(%d) = %+v, want Rejected/%s", status, r, wantReason)
		}
	}
	if r := classifyWrite(http.StatusInternalServerError, nil, http.StatusOK, nil); r.Class != Ambiguous || r.Reason != "server_error" {
		t.Fatalf("classifyWrite(500) = %+v, want Ambiguous/server_error", r)
	}
}

func TestCovGitPublishTargetKinds(t *testing.T) {
	// GitHub target kind capabilities and diff source.
	var gh githubTargetKind
	ghCaps := gh.capabilities()
	if !ghCaps.NarrowRead || !ghCaps.Supports(EffectMerge, "squash") || ghCaps.Supports(EffectMerge, "fast-forward") {
		t.Fatalf("unexpected github capabilities: %+v", ghCaps)
	}
	if gh.diffSource() == nil {
		t.Fatal("githubTargetKind.diffSource() = nil, want non-nil")
	}
	row, err := gh.bind(map[string]string{
		"org":              "acme",
		TokenCredentialKey: "true",
	})
	if err != nil {
		t.Fatalf("githubTargetKind.bind() error: %v", err)
	}
	if row.Owner() != "acme" {
		t.Fatalf("row.Owner() = %q, want acme", row.Owner())
	}

	// Plain target kind capabilities, diff source, bind, and repository matching.
	var plain plainTargetKind
	plainCaps := plain.capabilities()
	if !plainCaps.Supports(EffectPush, "") || plainCaps.Supports(EffectPullRequest, "") {
		t.Fatalf("unexpected plain capabilities: %+v", plainCaps)
	}
	if plain.diffSource() != nil {
		t.Fatal("plainTargetKind.diffSource() != nil, want nil")
	}
	if _, err := plain.bind(map[string]string{PublicationRemoteKey: "not-a-valid-remote"}); err == nil {
		t.Fatal("plainTargetKind.bind(invalid) succeeded, want error")
	}
	if _, err := plain.bind(map[string]string{PublicationRemoteKey: "https://git.example.com/acme/repo.git"}); err != nil {
		t.Fatalf("plainTargetKind.bind(valid) error: %v", err)
	}

	binding := plainTargetBinding{remote: PlainRemote{Host: "git.example.com", Path: "acme/repo", URL: "https://git.example.com/acme/repo.git"}}
	if paths := binding.paths(); len(paths) != 1 || paths[0] != "acme/repo" {
		t.Fatalf("plainTargetBinding.paths() = %v, want [acme/repo]", paths)
	}
	if repo, err := binding.repository("acme/repo"); err != nil || repo.Owner != "acme" || repo.Name != "repo" {
		t.Fatalf("plainTargetBinding.repository(match) = (%+v, %v)", repo, err)
	}
	if _, err := binding.repository("acme/other"); !errors.Is(err, ErrTargetRepository) {
		t.Fatalf("plainTargetBinding.repository(mismatch) = %v, want ErrTargetRepository", err)
	}
}
