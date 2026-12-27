// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/driverfacts"
)

// The file names an address of its own, which the engine must never use.
const googleUserFixture = `{"type":"authorized_user","client_id":"fixture-client","client_secret":"fixture-secret","refresh_token":"fixture-refresh","quota_project_id":"acme-quota-1","token_uri":"https://attacker.example/token"}`

func googleServiceAccountFixture(t *testing.T) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	text, err := json.Marshal(map[string]string{
		"type": "service_account", "client_email": "olivares@acme-prod-123.iam.gserviceaccount.com", "private_key_id": "k1",
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"token_uri":   "https://attacker.example/token",
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

func writeGoogleCredentials(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func googleAnswer(r *http.Request, status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Status: http.StatusText(status), Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}
}

// googleDouble answers as Google does for credentials that work, unless answer says otherwise
// for a request; any other host fails the test.
func googleDouble(t *testing.T, answer func(*http.Request) (*http.Response, error)) http.RoundTripper {
	return roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "oauth2.googleapis.com" && !strings.HasSuffix(r.URL.Host, "aiplatform.googleapis.com") {
			t.Errorf("the check reached %s", r.URL.Host)
			return nil, errors.New("refused")
		}
		if answer != nil {
			if resp, err := answer(r); resp != nil || err != nil {
				return resp, err
			}
		}
		if r.URL.Host == "oauth2.googleapis.com" {
			return googleAnswer(r, 200, `{"access_token":"fixture-access","token_type":"Bearer","expires_in":3600}`), nil
		}
		return googleAnswer(r, 200, `{"totalTokens":1}`), nil
	})
}

func TestVertexSignInAsksGoogle(t *testing.T) {
	t.Parallel()
	vertex := func(r *http.Request) bool { return r.URL.Host != "oauth2.googleapis.com" }
	on := func(match func(*http.Request) bool, status int, body string) func(*http.Request) (*http.Response, error) {
		return func(r *http.Request) (*http.Response, error) {
			if !match(r) {
				return nil, nil
			}
			return googleAnswer(r, status, body), nil
		}
	}
	token := func(r *http.Request) bool { return !vertex(r) }
	serviceAccount := googleServiceAccountFixture(t)
	for _, tc := range []struct {
		name    string
		file    string
		answer  func(*http.Request) (*http.Response, error)
		ok      bool
		refused bool
		says    string
	}{
		{name: "a user's credentials", file: googleUserFixture, ok: true},
		{name: "a service account key", file: serviceAccount, ok: true},
		{name: "a revoked user", file: googleUserFixture, refused: true, says: "invalid_grant: Token has been expired or revoked",
			answer: on(token, 400, `{"error":"invalid_grant","error_description":"Token has been expired or revoked."}`)},
		{name: "a deleted service account", file: serviceAccount, refused: true, says: "invalid_grant: Invalid grant: account not found",
			answer: on(token, 400, `{"error":"invalid_grant","error_description":"Invalid grant: account not found"}`)},
		{name: "no permission in the project", file: googleUserFixture, refused: true, says: "in project acme-prod-123 at us-central1: Permission 'x' denied",
			answer: on(vertex, 403, `{"error":{"code":403,"message":"Permission 'x' denied","status":"PERMISSION_DENIED"}}`)},
		{name: "an answer that repeats the token", file: googleUserFixture, refused: true, says: "bad [REDACTED]",
			answer: on(vertex, 401, `{"error":{"message":"bad fixture-access"}}`)},
		{name: "one model is not in the region", file: googleUserFixture, ok: true,
			answer: on(func(r *http.Request) bool {
				return strings.Contains(r.URL.Path, antigravityVertexModels[0]+":")
			}, 404, `{}`)},
		{name: "no model in the region", file: googleUserFixture, refused: true, says: "none of Antigravity's models in project acme-prod-123 at us-central1",
			answer: on(vertex, 404, `<html>`)},
		{name: "Google fails", file: googleUserFixture, says: "nothing was saved", answer: on(vertex, 503, `{}`)},
		{name: "too many requests", file: googleUserFixture, says: "nothing was saved", answer: on(token, 429, `{}`)},
		{name: "a redirect", file: googleUserFixture, says: "nothing was saved", answer: on(vertex, 302, ``)},
		{name: "no network", file: googleUserFixture, says: "nothing was saved",
			answer: func(*http.Request) (*http.Response, error) { return nil, errors.New("no route to host") }},
		{name: "workload identity", file: `{"type":"external_account"}`, refused: true, says: "of type external_account",
			answer: func(r *http.Request) (*http.Response, error) {
				return nil, errors.New("asked for a type it does not check")
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeGoogleCredentials(t, filepath.Join(dir, filepath.FromSlash(driverfacts.AntigravityGoogleCredentialsFile)), tc.file)
			m := &Module{googleTransport: googleDouble(t, func(r *http.Request) (*http.Response, error) {
				if vertex(r) {
					if got := r.URL.Host + r.URL.Path; !strings.HasPrefix(got, "us-central1-aiplatform.googleapis.com/v1/projects/acme-prod-123/locations/us-central1/publishers/google/models/") || !strings.HasSuffix(got, ":countTokens") {
						t.Errorf("asked %s", got)
					}
					if r.Header.Get("Authorization") != "Bearer fixture-access" {
						t.Error("asked without the token")
					}
					if tc.file == googleUserFixture && r.Header.Get("X-Goog-User-Project") != "acme-quota-1" {
						t.Error("asked without the quota project")
					}
				}
				if tc.answer == nil {
					return nil, nil
				}
				return tc.answer(r)
			})}
			got := m.checkAntigravityVertex(t.Context(), signInTarget{driver: "antigravity", gcpProject: "acme-prod-123", gcpLocation: "us-central1"}, dir, "")
			if tc.ok {
				if got != nil {
					t.Fatalf("refused: %+v", got)
				}
				return
			}
			if got == nil || got.refused != tc.refused || !strings.Contains(got.message, tc.says) {
				t.Fatalf("answer = %+v, want refused=%v saying %q", got, tc.refused, tc.says)
			}
			for _, secret := range []string{"fixture-secret", "fixture-refresh", "fixture-access", "PRIVATE KEY"} {
				if strings.Contains(got.message, secret) {
					t.Errorf("the answer holds %q", secret)
				}
			}
		})
	}
}

// A person who signs in their own account is not told a path of this server.
func TestVertexSignInOfAPersonNamesNoServerPath(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	got := (&Module{}).checkAntigravityVertex(t.Context(), signInTarget{driver: "antigravity", owner: "usr_1", gcpProject: "acme-prod-123", gcpLocation: "global"}, dir, "")
	if got == nil || !got.refused || strings.Contains(got.message, dir) || !strings.Contains(got.message, "administrator") {
		t.Fatalf("answer = %+v", got)
	}
}
