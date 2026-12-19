// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package content

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestValidateBaseURL(t *testing.T) {
	valid := []string{
		"https://graph.microsoft.com/v1.0",
		"https://example.salesforce.com/",
		"http://127.0.0.1:8080",
		"http://localhost:9000",
		"http://[::1]:8443",
	}
	for _, raw := range valid {
		if _, err := ValidateBaseURL(raw); err != nil {
			t.Errorf("ValidateBaseURL(%q) unexpected error: %v", raw, err)
		}
	}

	invalid := []string{
		"",
		"http://example.com",
		"ftp://example.com",
		"https://user:pass@example.com",
		"not-a-url",
	}
	for _, raw := range invalid {
		if _, err := ValidateBaseURL(raw); err == nil {
			t.Errorf("ValidateBaseURL(%q) expected error, got nil", raw)
		}
	}
}

func TestValidateSameOriginURL(t *testing.T) {
	const httpsBase = "https://api.example.com/v1"

	// Valid same-origin absolute, explicit default port, and relative path.
	cases := []struct {
		target string
		want   string
	}{
		{"https://api.example.com/v1/next?page=2", "https://api.example.com/v1/next?page=2"},
		{"https://api.example.com:443/v1/next", "https://api.example.com:443/v1/next"},
		{"/v1/next?page=2", "https://api.example.com/v1/next?page=2"},
	}
	for _, tc := range cases {
		got, err := ValidateSameOriginURL(httpsBase, tc.target)
		if err != nil {
			t.Errorf("ValidateSameOriginURL(%q) unexpected error: %v", tc.target, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ValidateSameOriginURL(%q) = %q, want %q", tc.target, got, tc.want)
		}
	}

	// Rejected targets: cross-origin, scheme downgrade, protocol-relative, userinfo, backslash, non-root relative.
	bad := []string{
		"",
		"https://evil.example.com/steal",
		"http://api.example.com/v1/next",
		"https://api.example.com:8443/v1/next",
		"//evil.example.com/steal",
		`/\evil.example.com/steal`,
		"https://user:pass@api.example.com/v1/next",
		"relative/no/leading/slash",
		"javascript:alert(1)",
	}
	for _, target := range bad {
		if got, err := ValidateSameOriginURL(httpsBase, target); err == nil {
			t.Errorf("ValidateSameOriginURL(%q) = %q, want error", target, got)
		}
	}
}

func TestValidateRFC3339(t *testing.T) {
	ts, canonical, err := ValidateRFC3339("2026-06-22T00:00:00Z")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if canonical != "2026-06-22T00:00:00Z" || ts.Year() != 2026 {
		t.Fatalf("got (%v, %q)", ts, canonical)
	}

	// Millisecond precision (Salesforce format) must be accepted.
	if _, _, err := ValidateRFC3339("2026-05-15T14:22:00.123Z"); err != nil {
		t.Fatalf("expected millisecond RFC3339 to pass: %v", err)
	}

	injections := []string{
		"",
		"' OR '1'='1",
		"2026-06-22T00:00:00Z' OR 1=1 --",
		"2026-06-22T00:00:00Z or true",
		"2026-06-22T00:00:00Z; DROP TABLE users;",
	}
	for _, bad := range injections {
		if _, _, err := ValidateRFC3339(bad); err == nil {
			t.Errorf("ValidateRFC3339(%q) expected error, got nil", bad)
		}
	}
}

func TestNewLiveHTTPClientRefusesCrossOriginRedirect(t *testing.T) {
	evilReached := false
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		evilReached = true
		w.WriteHeader(http.StatusOK)
	}))
	defer evil.Close()

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, evil.URL+"/steal", http.StatusFound)
	}))
	defer origin.Close()

	c := NewLiveHTTPClient(5 * time.Second)
	if c.Timeout != 5*time.Second {
		t.Fatalf("Timeout = %v, want 5s", c.Timeout)
	}
	req, _ := http.NewRequest(http.MethodGet, origin.URL+"/start", nil)
	req.Header.Set("Authorization", "Bearer secret-token")
	resp, err := c.Do(req)
	if resp != nil {
		_ = resp.Body.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "cross-origin redirect") {
		t.Fatalf("expected cross-origin redirect error, got %v", err)
	}
	if evilReached {
		t.Fatal("cross-origin redirect target was reached")
	}
}

func TestNewDownloadHTTPClientStripsAuthOnCrossOriginRedirect(t *testing.T) {
	var leakedAuth, leakedAPIKey string
	download := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leakedAuth = r.Header.Get("Authorization")
		leakedAPIKey = r.Header.Get("api-key")
		w.WriteHeader(http.StatusOK)
	}))
	defer download.Close()

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, download.URL+"/file", http.StatusFound)
	}))
	defer origin.Close()

	c := NewDownloadHTTPClient(5 * time.Second)
	req, _ := http.NewRequest(http.MethodGet, origin.URL+"/content", nil)
	req.Header.Set("Authorization", "Bearer top-secret")
	req.Header.Set("api-key", "key-secret")
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	_ = resp.Body.Close()
	if leakedAuth != "" || leakedAPIKey != "" {
		t.Fatalf("credentials leaked across redirect: auth=%q api-key=%q", leakedAuth, leakedAPIKey)
	}
}
