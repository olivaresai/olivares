// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package redact

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
)

type p66ErrReader struct {
	err error
}

func (r p66ErrReader) Read([]byte) (int, error) {
	return 0, r.err
}

func TestCleanJSONSensitiveFieldsAndStructuresP66(t *testing.T) {
	raw := []byte(`{
		"name": "service-a",
		"count": 9007199254740993,
		"api_key": {"nested": "top-secret-value", "items": [1, 2]},
		"client_secret": ["a", "b"],
		"notes": ["ok", "password=mysecretvalue"],
		"nested": {"token": 123456, "safe": true}
	}`)
	cleaned, err := CleanJSON(raw)
	if err != nil {
		t.Fatalf("CleanJSON returned unexpected error: %v", err)
	}
	out := string(cleaned)
	for _, forbidden := range []string{"top-secret-value", "mysecretvalue", "123456"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("CleanJSON leaked %q in %s", forbidden, out)
		}
	}
	var decoded map[string]any
	dec := json.NewDecoder(strings.NewReader(out))
	dec.UseNumber()
	if err := dec.Decode(&decoded); err != nil {
		t.Fatalf("decoded output is invalid JSON: %v", err)
	}
	if decoded["api_key"] != Placeholder || decoded["client_secret"] != Placeholder {
		t.Fatalf("expected structured sensitive values to be replaced with Placeholder, got %#v", decoded)
	}
	if num, ok := decoded["count"].(json.Number); !ok || num.String() != "9007199254740993" {
		t.Fatalf("exact json.Number spelling lost: %#v", decoded["count"])
	}

	// Invalid JSON, trailing JSON, and sensitive JSON keys must all error.
	badInputs := [][]byte{
		[]byte(`{invalid`),
		[]byte(`{"a":1}{"b":2}`),
		[]byte(`{"AKIA` + `IOSFODNN7EXAMPLE":"val"}`),
		[]byte(`{"token=abc":"val"}`),
	}
	for _, in := range badInputs {
		if _, err := CleanJSON(in); err == nil {
			t.Errorf("CleanJSON(%s) = nil error, want error", string(in))
		}
	}
}

func TestReviewableJSONGuardAndLiteralSecretsP66(t *testing.T) {
	if _, err := ReviewableJSON([]byte(`{"ok":true}`), nil); err == nil {
		t.Fatal("ReviewableJSON with nil guard must return an error")
	}

	reviewErr := errors.New("review rejected")
	passGuard := func(raw, placeholder string) (string, error) {
		return placeholder, nil
	}
	failGuard := func(raw, placeholder string) (string, error) {
		return "", reviewErr
	}

	// Literal known credential inside a credential field is accepted and masked.
	literal := []byte(`{"api_key":"AKIA` + `IOSFODNN7EXAMPLE","safe":"hello"}`)
	out, err := ReviewableJSON(literal, failGuard)
	if err != nil {
		t.Fatalf("ReviewableJSON rejected literal known credential: %v", err)
	}
	if strings.Contains(string(out), "AKIA"+"IOSFODNN7EXAMPLE") || !strings.Contains(string(out), Placeholder) {
		t.Fatalf("ReviewableJSON output = %s, want masked credential", string(out))
	}

	// Non-string structured value in a credential field is rejected.
	if _, err := ReviewableJSON([]byte(`{"api_key":["AKIA`+`IOSFODNN7EXAMPLE"]}`), passGuard); err == nil {
		t.Fatal("ReviewableJSON must reject non-string masked argument structure")
	}

	// Control characters or PEM header are not accepted as complete literal secrets.
	if _, err := ReviewableJSON([]byte(`{"token":"Bearer abcdef123456\nrm -rf /"}`), failGuard); !errors.Is(err, reviewErr) {
		t.Fatalf("expected reviewErr for control-char credential, got %v", err)
	}
	if _, err := ReviewableJSON([]byte(`{"token":"-----BEGIN `+`PRIVATE KEY-----"}`), passGuard); err == nil {
		t.Fatal("ReviewableJSON must reject PEM header-only match")
	}

	// Even when the guard returns nil, masking mixed non-secret content is refused.
	if _, err := ReviewableJSON([]byte(`{"cmd":"echo AKIA`+`IOSFODNN7EXAMPLE"}`), passGuard); err == nil {
		t.Fatal("ReviewableJSON must refuse masking mixed non-secret content")
	}
}

func TestCleanMaskedPreservesGeneratedSpansP66(t *testing.T) {
	// Empty generated slice delegates to Clean.
	raw := "curl https://user:secretpass@example.test/v1?api_key=abcdef1234"
	if got, want := CleanMasked(raw, nil), Clean(raw); got != want {
		t.Fatalf("CleanMasked with nil spans = %q, want %q", got, want)
	}

	// Preserve a generated mask span verbatim while scrubbing surrounding secrets.
	marker := "[MASKED:1]"
	text := "prefix " + marker + " password=" + "super" + "secretvalue and AKIA" + "IOSFODNN7EXAMPLE"
	start := strings.Index(text, marker)
	end := start + len(marker)
	got := CleanMasked(text, []GeneratedMaskSpan{{Start: start, End: end}})
	if !strings.Contains(got, marker) {
		t.Fatalf("generated marker was altered or removed: %q", got)
	}
	if strings.Contains(got, "supersecretvalue") || strings.Contains(got, "AKIA"+"IOSFODNN7EXAMPLE") {
		t.Fatalf("secrets outside generated span leaked: %q", got)
	}

	// Partial overlap with a token pattern must preserve the generated span while
	// scrubbing adjacent credential bytes outside it.
	overlapText := "AKIA" + marker + "IOSFODNN7EXAMPLE tail"
	oStart := strings.Index(overlapText, marker)
	oEnd := oStart + len(marker)
	overlapGot := CleanMasked(overlapText, []GeneratedMaskSpan{{Start: oStart, End: oEnd}})
	if !strings.Contains(overlapGot, marker) {
		t.Fatalf("overlapping generated marker was damaged: %q", overlapGot)
	}
	if strings.Contains(overlapGot, "IOSFODNN7EXAMPLE") {
		t.Fatalf("adjacent credential tail survived overlap scrub: %q", overlapGot)
	}
}

func TestHTTPErrorWebhookCredentialsAndBOMCompactP66(t *testing.T) {
	webhook := "https://hooks.example.invalid/services/T000/B111/secretHookToken?sig=querySecret#fragSecret"
	raw := append([]byte("\xef\xbb\xbf"), []byte(`{"status":"error","message":"failed for secretHookToken and querySecret and fragSecret"}`)...)
	out := HTTPError(raw, 256, nil, webhook)
	for _, leak := range []string{"secretHookToken", "querySecret", "fragSecret"} {
		if strings.Contains(out, leak) {
			t.Fatalf("HTTPError leaked webhook credential part %q in %s", leak, out)
		}
	}
	if !json.Valid([]byte(out)) {
		t.Fatalf("BOM-prefixed JSON lost JSON validity: %s", out)
	}

	// Request URL userinfo, sensitive query params, cookies, and Authorization pairs.
	req, err := http.NewRequest(http.MethodGet, "https://alice:urlpass@api.example.invalid/v1?access_token=qtok999&page=2", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Authorization", "Custom clientid99:clientsec88")
	req.AddCookie(&http.Cookie{Name: "sid", Value: "cookieval77"})

	diag := HTTPError([]byte("denied urlpass qtok999 clientsec88 cookieval77 page=2"), 256, req)
	for _, leak := range []string{"urlpass", "qtok999", "clientsec88", "cookieval77"} {
		if strings.Contains(diag, leak) {
			t.Fatalf("HTTPError leaked request credential %q in %q", leak, diag)
		}
	}

	// ReadHTTPError returns OmittedHTTPError on read failure.
	if got := ReadHTTPError(p66ErrReader{err: io.ErrUnexpectedEOF}, 128, req); got != OmittedHTTPError {
		t.Fatalf("ReadHTTPError on failing reader = %q, want %q", got, OmittedHTTPError)
	}
}

func TestSanitizeURLAndDSNConcurrentEdgeCasesP66(t *testing.T) {
	// Edge cases: empty username in URL DSN, whitespace padding, hostless URI.
	if got := SanitizeDSN("  postgres://:onlypass@db.example.invalid:5432/app?password=leak  "); strings.Contains(got, "onlypass") || strings.Contains(got, "leak") || !strings.Contains(got, "db.example.invalid") {
		t.Fatalf("SanitizeDSN empty-user edge case unexpected: %q", got)
	}
	if got := SanitizeURL("  https://u:p@host.example.invalid/a/b?k=v#f  "); got != "https://host.example.invalid/a/b" {
		t.Fatalf("SanitizeURL whitespace-padded = %q, want clean URL", got)
	}

	const workers = 12
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			for j := 0; j < 25; j++ {
				if !ContainsSecret("olvsess_1234567890abcdef") {
					t.Errorf("ContainsSecret missed session token")
				}
				if got := Clean("token=supersecret999"); strings.Contains(got, "supersecret999") {
					t.Errorf("Clean leaked token: %q", got)
				}
				if h1, h2 := Hash("deterministic-value"), Hash("deterministic-value"); h1 != h2 || len(h1) != 64 {
					t.Errorf("Hash inconsistent: %q vs %q", h1, h2)
				}
			}
		}()
	}
	wg.Wait()
}
