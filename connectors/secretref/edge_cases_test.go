// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package secretref

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type edgeDoer struct {
	fn func(*http.Request) (int, string, error)
}

func (d edgeDoer) Do(req *http.Request) (*http.Response, error) {
	code, body, err := d.fn(req)
	if err != nil {
		return nil, err
	}
	return &http.Response{
		StatusCode: code,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}, nil
}

func edgeEnv(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestAWSReaderEdgeCasesAndErrorRedaction(t *testing.T) {
	t.Run("empty_secret_id_rejected", func(t *testing.T) {
		r, ok := newAWSReader(edgeEnv(map[string]string{
			"AWS_REGION":            "us-east-1",
			"AWS_ACCESS_KEY_ID":     "AKIA" + "EXAMPLE000000001",
			"AWS_SECRET_ACCESS_KEY": "aws-" + "secret-fixture-value",
		}), edgeDoer{fn: func(_ *http.Request) (int, string, error) {
			t.Fatal("doer must not be called for empty SecretId")
			return 0, "", nil
		}})
		if !ok {
			t.Fatal("expected awsReader to configure")
		}
		if _, err := r.Resolve(context.Background(), "   "); err == nil {
			t.Fatal("expected error for empty SecretId")
		}
	})

	t.Run("secret_binary_and_endpoint_override_and_session_token", func(t *testing.T) {
		wantHost := "vpce.secrets.example.invalid"
		wantToken := "sess" + "ion-tok-fixture"
		r, ok := newAWSReader(edgeEnv(map[string]string{
			"AWS_REGION":                       "eu-central-1",
			"AWS_ACCESS_KEY_ID":                "AKIA" + "EXAMPLE000000002",
			"AWS_SECRET_ACCESS_KEY":            "aws-secret-fixture-value-2",
			"AWS_SESSION_TOKEN":                wantToken,
			"AWS_ENDPOINT_URL_SECRETS_MANAGER": "https://" + wantHost + "/",
		}), edgeDoer{fn: func(req *http.Request) (int, string, error) {
			if req.URL.Host != wantHost {
				t.Errorf("host = %q, want %q", req.URL.Host, wantHost)
			}
			if req.Header.Get("X-Amz-Security-Token") != wantToken {
				t.Errorf("X-Amz-Security-Token = %q, want %q", req.Header.Get("X-Amz-Security-Token"), wantToken)
			}
			encoded := base64.StdEncoding.EncodeToString([]byte("binary-secret"))
			return 200, `{"SecretBinary":"` + encoded + `"}`, nil
		}})
		if !ok {
			t.Fatal("expected awsReader to configure")
		}
		got, err := r.Resolve(context.Background(), "prod/bin")
		if err != nil {
			t.Fatalf("Resolve: %v", err)
		}
		if string(got) != "binary-secret" {
			t.Fatalf("got %q, want %q", string(got), "binary-secret")
		}
	})

	t.Run("http_error_redacts_aws_credentials", func(t *testing.T) {
		akid := "AKIA" + "EXAMPLE000000099"
		secret := "super-secret-aws-key-99999"
		sessTok := "session-token-99999"
		r, ok := newAWSReader(edgeEnv(map[string]string{
			"AWS_REGION":            "us-west-2",
			"AWS_ACCESS_KEY_ID":     akid,
			"AWS_SECRET_ACCESS_KEY": secret,
			"AWS_SESSION_TOKEN":     sessTok,
		}), edgeDoer{fn: func(_ *http.Request) (int, string, error) {
			return 403, "denied for " + akid + " " + secret + " " + sessTok, nil
		}})
		if !ok {
			t.Fatal("expected awsReader to configure")
		}
		_, err := r.Resolve(context.Background(), "prod/denied")
		if err == nil {
			t.Fatal("expected error for HTTP 403")
		}
		for _, leaked := range []string{akid, secret, sessTok} {
			if strings.Contains(err.Error(), leaked) {
				t.Fatalf("credential %q leaked in error: %v", leaked, err)
			}
		}
	})

	t.Run("missing_secret_payload_and_bad_json_key", func(t *testing.T) {
		cases := []struct {
			name    string
			locator string
			body    string
		}{
			{name: "neither_string_nor_binary", locator: "prod/empty", body: `{}`},
			{name: "invalid_base64_binary", locator: "prod/badbin", body: `{"SecretBinary":"%%%notbase64%%%"}`},
			{name: "non_json_with_key_selector", locator: "prod/plain#k", body: `{"SecretString":"plain-text"}`},
			{name: "missing_json_key", locator: "prod/obj#missing", body: `{"SecretString":"{\"other\":\"v\"}"}`},
			{name: "non_scalar_json_value", locator: "prod/obj#nested", body: `{"SecretString":"{\"nested\":{\"a\":1}}"}`},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				r, ok := newAWSReader(edgeEnv(map[string]string{
					"AWS_REGION":            "us-east-1",
					"AWS_ACCESS_KEY_ID":     "AKIA" + "EXAMPLE000000003",
					"AWS_SECRET_ACCESS_KEY": "aws-" + "secret-fixture-value-3",
				}), edgeDoer{fn: func(_ *http.Request) (int, string, error) {
					return 200, tc.body, nil
				}})
				if !ok {
					t.Fatal("expected awsReader to configure")
				}
				if _, err := r.Resolve(context.Background(), tc.locator); err == nil {
					t.Fatalf("expected error for %s", tc.name)
				}
			})
		}
	})
}

func TestVaultReaderEdgeCasesAndTokenFile(t *testing.T) {
	dir := t.TempDir()
	tokFile := filepath.Join(dir, "vault-token")
	if err := os.WriteFile(tokFile, []byte("file-tok-1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var gotNS, gotTok string
	r, ok := newVaultReader(edgeEnv(map[string]string{
		"OLIVARES_SECRETREF_VAULT_ADDR":       "https://vault.example.invalid/",
		"OLIVARES_SECRETREF_VAULT_TOKEN_FILE": tokFile,
		"OLIVARES_SECRETREF_VAULT_NAMESPACE":  "tenant-a",
	}), edgeDoer{fn: func(req *http.Request) (int, string, error) {
		gotNS = req.Header.Get("X-Vault-Namespace")
		gotTok = req.Header.Get("X-Vault-Token")
		return 200, `{"data":{"a":"secret-val-a","b":"secret-val-b"}}`, nil
	}})
	if !ok {
		t.Fatal("expected vaultReader to configure")
	}

	if _, err := r.Resolve(context.Background(), "///"); err == nil {
		t.Fatal("empty vault path must fail")
	}

	// Multi-field without #key must error and never leak field values.
	_, err := r.Resolve(context.Background(), "kv/multi")
	if err == nil {
		t.Fatal("multi-field secret without #key must fail")
	}
	if strings.Contains(err.Error(), "secret-val-a") || strings.Contains(err.Error(), "secret-val-b") {
		t.Fatalf("vault error leaked secret values: %v", err)
	}
	if gotNS != "tenant-a" || gotTok != "file-tok-1" {
		t.Fatalf("headers namespace=%q token=%q, want tenant-a / file-tok-1", gotNS, gotTok)
	}

	// Missing #key must fail.
	if _, err := r.Resolve(context.Background(), "kv/multi#nonexistent"); err == nil {
		t.Fatal("missing field selector must fail")
	}

	// Rotate token file in place and verify re-read.
	if err := os.WriteFile(tokFile, []byte("file-tok-2"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := r.Resolve(context.Background(), "kv/multi#a")
	if err != nil {
		t.Fatalf("Resolve after rotation: %v", err)
	}
	if string(got) != "secret-val-a" || gotTok != "file-tok-2" {
		t.Fatalf("got=%q token=%q, want secret-val-a / file-tok-2", string(got), gotTok)
	}
}

func TestGCPReaderEdgeCases(t *testing.T) {
	t.Run("missing_project_and_empty_name", func(t *testing.T) {
		r, ok := newGCPReader(edgeEnv(map[string]string{
			"OLIVARES_SECRETREF_GCP_TOKEN": "gcp-" + "tok-fixture",
		}), edgeDoer{fn: func(_ *http.Request) (int, string, error) {
			t.Fatal("doer must not be called for invalid locator")
			return 0, "", nil
		}})
		if !ok {
			t.Fatal("expected gcpReader to configure")
		}
		if _, err := r.Resolve(context.Background(), "only-name"); err == nil {
			t.Fatal("expected error when project is missing")
		}
		if _, err := r.Resolve(context.Background(), "proj/"); err == nil {
			t.Fatal("expected error when secret name is empty")
		}
	})

	t.Run("explicit_project_version_and_endpoint_override", func(t *testing.T) {
		var gotHost, gotPath string
		r, ok := newGCPReader(edgeEnv(map[string]string{
			"OLIVARES_SECRETREF_GCP_TOKEN":    "gcp-" + "tok-fixture",
			"OLIVARES_SECRETREF_GCP_ENDPOINT": "https://sm.example.invalid/",
		}), edgeDoer{fn: func(req *http.Request) (int, string, error) {
			gotHost = req.URL.Host
			gotPath = req.URL.Path
			return 200, `{"payload":{"data":"` + base64.StdEncoding.EncodeToString([]byte("gcp-val")) + `"}}`, nil
		}})
		if !ok {
			t.Fatal("expected gcpReader to configure")
		}
		got, err := r.Resolve(context.Background(), "proj-x/sec-y#7")
		if err != nil {
			t.Fatalf("Resolve: %v", err)
		}
		if string(got) != "gcp-val" || gotHost != "sm.example.invalid" || gotPath != "/v1/projects/proj-x/secrets/sec-y/versions/7:access" {
			t.Fatalf("got=%q host=%q path=%q", string(got), gotHost, gotPath)
		}
	})

	t.Run("empty_and_invalid_base64_payload", func(t *testing.T) {
		for _, body := range []string{`{"payload":{"data":""}}`, `{"payload":{"data":"%%%bad%%%"}}`} {
			r, ok := newGCPReader(edgeEnv(map[string]string{
				"OLIVARES_SECRETREF_GCP_PROJECT": "proj-x",
				"OLIVARES_SECRETREF_GCP_TOKEN":   "gcp-" + "tok-fixture",
			}), edgeDoer{fn: func(_ *http.Request) (int, string, error) {
				return 200, body, nil
			}})
			if !ok {
				t.Fatal("expected gcpReader to configure")
			}
			if _, err := r.Resolve(context.Background(), "sec-y"); err == nil {
				t.Fatalf("expected error for body %s", body)
			}
		}
	})
}

func TestHandlersEmptyEnvReturnsEmptyMap(t *testing.T) {
	h := Handlers(edgeEnv(map[string]string{}), edgeDoer{fn: func(_ *http.Request) (int, string, error) {
		return 200, `{}`, nil
	}}, nil)
	if len(h) != 0 {
		t.Fatalf("expected 0 handlers for empty env, got %d", len(h))
	}
}
