// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

type cliErrReader struct {
	err error
}

func (r cliErrReader) Read([]byte) (int, error) { return 0, r.err }

func TestCLIStatusAcceptedCoverage(t *testing.T) {
	cases := []struct {
		name     string
		status   int
		accepted []int
		want     bool
	}{
		{name: "default accepts 200", status: http.StatusOK, want: true},
		{name: "default rejects 201", status: http.StatusCreated, want: false},
		{name: "explicit list match", status: http.StatusCreated, accepted: []int{http.StatusOK, http.StatusCreated}, want: true},
		{name: "explicit list miss", status: http.StatusAccepted, accepted: []int{http.StatusOK, http.StatusCreated}, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := cliStatusAccepted(tc.status, tc.accepted...); got != tc.want {
				t.Fatalf("cliStatusAccepted(%d, %v) = %v, want %v", tc.status, tc.accepted, got, tc.want)
			}
		})
	}
}

func TestReadCLIResponseCoverage(t *testing.T) {
	const secret = "tok-super-secret-value-1234"

	t.Run("accepted response returned byte-exact", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodGet, "https://engine.local/v1/test", nil)
		req.Header.Set("Authorization", "Bearer "+secret)
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader("raw-bytes-" + secret)),
		}
		got, err := readCLIResponse(resp, req, 1024, true)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if string(got) != "raw-bytes-"+secret {
			t.Fatalf("got %q, want byte-exact body", string(got))
		}
	})

	t.Run("uninspectable JSON request body withholds refusal details", func(t *testing.T) {
		req := &http.Request{
			Method:        http.MethodPost,
			Header:        http.Header{"Content-Type": []string{"application/json"}},
			Body:          io.NopCloser(strings.NewReader(`{"password":"secret"}`)),
			ContentLength: -1,
		}
		resp := &http.Response{
			StatusCode: http.StatusBadRequest,
			Body:       io.NopCloser(strings.NewReader(`{"error":"bad"}`)),
		}
		got, err := readCLIResponse(resp, req, 1024, false)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if !strings.Contains(string(got), "withheld because request credentials could not be inspected") {
			t.Fatalf("got %q, want withheld message", string(got))
		}
	})

	t.Run("uninspectable JSON request body with read error returns cliSafeError", func(t *testing.T) {
		readErr := errors.New("broken pipe")
		req := &http.Request{
			Method:        http.MethodPost,
			Header:        http.Header{"Content-Type": []string{"application/json"}},
			Body:          io.NopCloser(strings.NewReader(`{}`)),
			ContentLength: maxBootstrapCLIResponseSize + 10,
		}
		resp := &http.Response{
			StatusCode: http.StatusInternalServerError,
			Body:       io.NopCloser(cliErrReader{err: readErr}),
		}
		_, err := readCLIResponse(resp, req, 1024, false)
		if !errors.Is(err, readErr) {
			t.Fatalf("err = %v, want cause %v", err, readErr)
		}
		if !strings.Contains(err.Error(), "details withheld") {
			t.Fatalf("err.Error() = %q, want withheld text", err.Error())
		}
	})

	t.Run("capped refusal body with secrets is withheld", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodGet, "https://engine.local/v1/test", nil)
		req.Header.Set("Authorization", "Bearer "+secret)
		resp := &http.Response{
			StatusCode: http.StatusBadRequest,
			Body:       io.NopCloser(strings.NewReader("1234567890")),
		}
		got, err := readCLIResponse(resp, req, 10, false)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if !strings.Contains(string(got), "reached its byte limit") {
			t.Fatalf("got %q, want byte-limit withholding", string(got))
		}
	})

	t.Run("refusal JSON body redacts request secret", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodGet, "https://engine.local/v1/test?token="+secret, nil)
		resp := &http.Response{
			StatusCode: http.StatusUnauthorized,
			Body:       io.NopCloser(strings.NewReader(`{"error":"invalid token ` + secret + `"}`)),
		}
		got, err := readCLIResponse(resp, req, 1024, false)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if strings.Contains(string(got), secret) {
			t.Fatalf("secret leaked in redacted response: %q", string(got))
		}
	})
}

func TestGuardAndWrapCLIRefusalCoverage(t *testing.T) {
	const secret = "cred-secret-998877"

	if got := guardCLIRefusalError(nil, http.StatusBadRequest, []string{secret}); got != nil {
		t.Fatalf("guardCLIRefusalError(nil) = %v, want nil", got)
	}

	base := errors.New("leaked " + secret)
	guarded := guardCLIRefusalError(base, http.StatusForbidden, []string{secret}, errors.New("close err"))
	if !errors.Is(guarded, base) {
		t.Fatal("guarded refusal must unwrap to base cause")
	}
	if strings.Contains(guarded.Error(), secret) || !strings.Contains(guarded.Error(), "HTTP 403") {
		t.Fatalf("guarded.Error() = %q, want withheld HTTP 403", guarded.Error())
	}

	// wrapCLIResponseReadError preserves *cliRefusalError and wraps other errors as Server.
	if got := wrapCLIResponseReadError(guarded, "read failed"); got != guarded {
		t.Fatalf("wrapCLIResponseReadError did not preserve *cliRefusalError: %v", got)
	}
	other := errors.New("eof")
	wrapped := wrapCLIResponseReadError(other, "read failed")
	if exitcode.From(wrapped) != exitcode.Server {
		t.Fatalf("exitcode = %d, want Server (%d)", exitcode.From(wrapped), exitcode.Server)
	}

	// readCLIHTTPResponse wraps refusal callback result.
	req, _ := http.NewRequest(http.MethodGet, "https://engine.local/v1/x", nil)
	req.Header.Set("Authorization", "Bearer "+secret)
	resp := &http.Response{
		StatusCode: http.StatusBadGateway,
		Body:       io.NopCloser(strings.NewReader(`{"error":"upstream"}`)),
	}
	_, err := readCLIHTTPResponse(resp, req, 1024, false, func(status int, _ []byte) error {
		return fmt.Errorf("status %d saw %s", status, secret)
	})
	if err == nil || strings.Contains(err.Error(), secret) || !strings.Contains(err.Error(), "HTTP 502") {
		t.Fatalf("readCLIHTTPResponse err = %v, want withheld HTTP 502", err)
	}
}

func TestCLIErrorJSONAndPrintCLIErrorCoverage(t *testing.T) {
	t.Run("apiRefusal JSON separates status, code, and remedy", func(t *testing.T) {
		ref := &apiRefusal{
			status: http.StatusForbidden,
			code:   "policy_denied",
			text:   "Action denied by policy.\nRun with an approved role.",
			remedy: "Run with an approved role.",
		}
		raw := cliErrorJSON(ref.Error(), ref)
		var decoded struct {
			Error struct {
				Message string `json:"message"`
				Status  int    `json:"status"`
				Code    string `json:"code"`
				Remedy  string `json:"remedy"`
			} `json:"error"`
		}
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatalf("unmarshal cliErrorJSON: %v", err)
		}
		if decoded.Error.Status != http.StatusForbidden || decoded.Error.Code != "policy_denied" ||
			decoded.Error.Remedy != "Run with an approved role." || decoded.Error.Message != "Action denied by policy." {
			t.Fatalf("decoded = %+v", decoded.Error)
		}
	})

	t.Run("printCLIErrorAs withholds secret across wrapped and redacted chains", func(t *testing.T) {
		const secret = "tok-hidden-445566"
		inner := guardCLIRefusalError(errors.New("safe inner"), http.StatusUnauthorized, []string{secret})
		wrapped := fmt.Errorf("outer mentions %s: %w", secret, &cliRedactedError{message: "redacted", cause: inner})

		var plain bytes.Buffer
		if err := printCLIError(&plain, wrapped); err != nil {
			t.Fatalf("printCLIError: %v", err)
		}
		if strings.Contains(plain.String(), secret) || !strings.Contains(plain.String(), "HTTP 401") {
			t.Fatalf("plain output = %q, want withheld HTTP 401", plain.String())
		}

		var js bytes.Buffer
		if err := printCLIErrorAs(&js, wrapped, true); err != nil {
			t.Fatalf("printCLIErrorAs JSON: %v", err)
		}
		if strings.Contains(js.String(), secret) || !strings.Contains(js.String(), "HTTP 401") {
			t.Fatalf("JSON output = %q, want withheld HTTP 401", js.String())
		}
	})
}

func TestScanCLIOutputCredentialsCoverage(t *testing.T) {
	cases := []struct {
		name        string
		output      string
		secrets     []string
		wantMatch   bool
		wantLimited bool
	}{
		{name: "no secrets", output: "anything", secrets: nil, wantMatch: false},
		{name: "clean text", output: "normal error message", secrets: []string{"secret123"}, wantMatch: false},
		{name: "direct match", output: "saw secret123 here", secrets: []string{"secret123"}, wantMatch: true},
		{name: "unicode escape match", output: `saw \u0073ecret123 here`, secrets: []string{"secret123"}, wantMatch: true},
		{name: "double escaped json string", output: `saw \\u0073ecret123 here`, secrets: []string{"secret123"}, wantMatch: true},
		{name: "unknown escape harmless", output: `path C:\temp\file.txt`, secrets: []string{"secret123"}, wantMatch: false},
		{
			name:        "deep escape chain hits max decode passes",
			output:      strings.Repeat(`\`, 1<<maxCLIOutputDecodePasses) + `x`,
			secrets:     []string{"never-present-secret"},
			wantMatch:   true,
			wantLimited: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			matched, scan := scanCLIOutputCredentials(tc.output, tc.secrets)
			if matched != tc.wantMatch {
				t.Fatalf("scanCLIOutputCredentials matched = %v, want %v (scan=%+v)", matched, tc.wantMatch, scan)
			}
			if tc.wantLimited && !scan.limited {
				t.Fatalf("expected scan.limited=true, got %+v", scan)
			}
		})
	}
}

func TestCLIRequestSecretsAndRedactCLIResponseCoverage(t *testing.T) {
	if got := cliRequestSecrets(nil); got != nil {
		t.Fatalf("cliRequestSecrets(nil) = %v, want nil", got)
	}

	body := `{"nested":{"api_key":"k-secret-one","items":[{"password":"p-secret-two"}]},"public":"ok"}`
	req, err := http.NewRequest(http.MethodPost, "https://engine.local/v1/login?token=q-secret-three", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer h-secret-four")

	secrets := cliRequestSecrets(req)
	for _, want := range []string{"k-secret-one", "p-secret-two", "q-secret-three", "h-secret-four"} {
		found := false
		for _, s := range secrets {
			if s == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("cliRequestSecrets missing %q in %v", want, secrets)
		}
	}

	// redactCLIResponse passthrough when no secrets.
	raw := []byte(`{"ok":true}`)
	if got := redactCLIResponse(raw, nil); !bytes.Equal(got, raw) {
		t.Fatalf("redactCLIResponse(nil secrets) = %q, want %q", got, raw)
	}

	// Valid JSON redacts nested string values, arrays, and map keys.
	in := []byte(`{"k-secret-one":["p-secret-two","safe"]}`)
	out := redactCLIResponse(in, secrets)
	if strings.Contains(string(out), "k-secret-one") || strings.Contains(string(out), "p-secret-two") {
		t.Fatalf("redactCLIResponse leaked secrets: %q", string(out))
	}
	if !strings.Contains(string(out), "safe") {
		t.Fatalf("redactCLIResponse dropped non-secret value: %q", string(out))
	}

	// Unparseable JSON or trailing garbage is withheld completely.
	for _, bad := range []string{`{"a":`, `{"a":1}{"b":2}`, `not json at all`} {
		if got := string(redactCLIResponse([]byte(bad), secrets)); got != "response details withheld" {
			t.Fatalf("redactCLIResponse(%q) = %q, want withheld", bad, got)
		}
	}
}
