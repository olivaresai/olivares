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
	"time"
)

type doerP57 struct {
	fn func(*http.Request) (int, string, error)
}

func (d doerP57) Do(req *http.Request) (*http.Response, error) {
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

func envP57(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestVaultNamespaceTokenFileAndErrorsP57(t *testing.T) {
	tokPath := filepath.Join(t.TempDir(), "vault.token")
	if err := os.WriteFile(tokPath, []byte("tok-v1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var seenNS, seenTok string
	doer := doerP57{fn: func(req *http.Request) (int, string, error) {
		seenNS = req.Header.Get("X-Vault-Namespace")
		seenTok = req.Header.Get("X-Vault-Token")
		return 200, `{"data":{"data":{"num":42,"flag":true,"nilVal":null,"obj":{"a":1}},"metadata":{"version":1}}}`, nil
	}}

	r, ok := newVaultReader(envP57(map[string]string{
		"OLIVARES_SECRETREF_VAULT_ADDR":       "https://vault.local:8200/",
		"OLIVARES_SECRETREF_VAULT_TOKEN_FILE": tokPath,
		"OLIVARES_SECRETREF_VAULT_NAMESPACE":  "prod/ai",
	}), doer)
	if !ok {
		t.Fatal("vault reader not configured")
	}

	got, err := r.Resolve(context.Background(), "secret/data/cfg#num")
	if err != nil || string(got) != "42" {
		t.Fatalf("Resolve(#num) = (%q, %v), want 42", string(got), err)
	}
	if seenNS != "prod/ai" || seenTok != "tok-v1" {
		t.Fatalf("headers ns=%q tok=%q", seenNS, seenTok)
	}

	// Rotate token file on disk and verify re-read picks up new token.
	if err := os.WriteFile(tokPath, []byte("tok-v2"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err = r.Resolve(context.Background(), "secret/data/cfg#flag")
	if err != nil || string(got) != "true" || seenTok != "tok-v2" {
		t.Fatalf("rotated Resolve(#flag) = (%q, %v), tok=%q", string(got), err, seenTok)
	}

	// Error paths: empty path, multi-field without key, missing key, null field, object field.
	for _, tc := range []struct {
		locator string
		wantSub string
	}{
		{locator: " / #key", wantSub: "empty secret path"},
		{locator: "secret/data/cfg", wantSub: "name one with #<key>"},
		{locator: "secret/data/cfg#missing", wantSub: `has no field "missing"`},
		{locator: "secret/data/cfg#nilVal", wantSub: "null/empty"},
		{locator: "secret/data/cfg#obj", wantSub: "not a scalar value"},
	} {
		if _, err := r.Resolve(context.Background(), tc.locator); err == nil || !strings.Contains(err.Error(), tc.wantSub) {
			t.Fatalf("Resolve(%q) err = %v, want substring %q", tc.locator, err, tc.wantSub)
		}
	}

	if _, err := vaultFields([]byte(`not-json`)); err == nil || !strings.Contains(err.Error(), "decode secret data") {
		t.Fatalf("vaultFields(invalid) err = %v", err)
	}
}

func TestAWSReaderBinaryCustomEndpointAndErrorsP57(t *testing.T) {
	b64 := base64.StdEncoding.EncodeToString([]byte("raw-binary-secret"))
	var seenHost, seenSess string
	doer := doerP57{fn: func(req *http.Request) (int, string, error) {
		seenHost = req.URL.Host
		seenSess = req.Header.Get("X-Amz-Security-Token")
		return 200, `{"SecretBinary":"` + b64 + `"}`, nil
	}}

	r, ok := newAWSReader(envP57(map[string]string{
		"OLIVARES_SECRETREF_AWS_REGION":    "us-east-1",
		"AWS_ACCESS_KEY_ID":                "AKIAEXAMPLE",
		"AWS_SECRET_ACCESS_KEY":            "SECRETEXAMPLE",
		"AWS_SESSION_TOKEN":                "SESSTOKEN",
		"AWS_ENDPOINT_URL_SECRETS_MANAGER": "https://vpce.secrets.local/",
	}), doer)
	if !ok {
		t.Fatal("aws reader not configured")
	}
	ar := r.(*awsReader)
	ar.now = func() time.Time { return time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC) }

	got, err := r.Resolve(context.Background(), "prod/bin-secret")
	if err != nil || string(got) != "raw-binary-secret" {
		t.Fatalf("Resolve(binary) = (%q, %v)", string(got), err)
	}
	if seenHost != "vpce.secrets.local" || seenSess != "SESSTOKEN" {
		t.Fatalf("host=%q session=%q", seenHost, seenSess)
	}

	// Non-JSON SecretBinary cannot select #key.
	if _, err := r.Resolve(context.Background(), "prod/bin-secret#k"); err == nil || !strings.Contains(err.Error(), "not a JSON object") {
		t.Fatalf("Resolve(#k on non-json) = %v", err)
	}
	if _, err := r.Resolve(context.Background(), "  "); err == nil || !strings.Contains(err.Error(), "empty SecretId") {
		t.Fatalf("Resolve(empty) = %v", err)
	}

	// materialize errors: invalid base64 and empty payload.
	if _, err := ar.materialize("", "%%%not-b64%%%"); err == nil || !strings.Contains(err.Error(), "decode SecretBinary") {
		t.Fatalf("materialize(bad b64) = %v", err)
	}
	if _, err := ar.materialize("", ""); err == nil || !strings.Contains(err.Error(), "neither SecretString nor SecretBinary") {
		t.Fatalf("materialize(empty) = %v", err)
	}

	// Non-2xx status error.
	ar.doer = doerP57{fn: func(_ *http.Request) (int, string, error) {
		return 403, `{"message":"AccessDenied SECRETEXAMPLE"}`, nil
	}}
	if _, err := ar.Resolve(context.Background(), "prod/denied"); err == nil || !strings.Contains(err.Error(), "status 403") || strings.Contains(err.Error(), "SECRETEXAMPLE") {
		t.Fatalf("403 error = %v (must report 403 and redact secret)", err)
	}
}

func TestAzureReaderVersionsDefaultVaultAndErrorsP57(t *testing.T) {
	var seenURL string
	doer := doerP57{fn: func(req *http.Request) (int, string, error) {
		seenURL = req.URL.String()
		return 200, `{"value":"az-v2-val"}`, nil
	}}

	r, ok := newAzureReader(envP57(map[string]string{
		"OLIVARES_SECRETREF_AZURE_TOKEN":       "az-tok",
		"OLIVARES_SECRETREF_AZURE_VAULT_URL":   "https://custom-kv.local/",
		"OLIVARES_SECRETREF_AZURE_API_VERSION": "7.5",
	}), doer)
	if !ok {
		t.Fatal("azure reader not configured")
	}

	// Single-segment locator uses default full-URL vault.
	got, err := r.Resolve(context.Background(), "api-key")
	if err != nil || string(got) != "az-v2-val" {
		t.Fatalf("Resolve(default vault) = (%q, %v)", string(got), err)
	}
	if seenURL != "https://custom-kv.local/secrets/api-key?api-version=7.5" {
		t.Fatalf("url = %q", seenURL)
	}

	// Three-segment locator uses short vault name + explicit version.
	if _, err := r.Resolve(context.Background(), "shortkv/api-key/ver99"); err != nil {
		t.Fatalf("Resolve(versioned): %v", err)
	}
	if seenURL != "https://shortkv.vault.azure.net/secrets/api-key/ver99?api-version=7.5" {
		t.Fatalf("versioned url = %q", seenURL)
	}

	// Too many segments fails.
	if _, err := r.Resolve(context.Background(), "a/b/c/d"); err == nil || !strings.Contains(err.Error(), "locator must be") {
		t.Fatalf("4-segment err = %v", err)
	}

	// Single segment without default vault fails.
	rNoDefault, _ := newAzureReader(envP57(map[string]string{"OLIVARES_SECRETREF_AZURE_TOKEN": "t"}), doer)
	if _, err := rNoDefault.Resolve(context.Background(), "only-name"); err == nil || !strings.Contains(err.Error(), "no vault") {
		t.Fatalf("no-vault err = %v", err)
	}

	// Empty value fails closed.
	rEmpty, _ := newAzureReader(envP57(map[string]string{"OLIVARES_SECRETREF_AZURE_TOKEN": "t"}), doerP57{
		fn: func(_ *http.Request) (int, string, error) { return 200, `{"value":""}`, nil },
	})
	if _, err := rEmpty.Resolve(context.Background(), "kv/empty"); err == nil || !strings.Contains(err.Error(), "empty value") {
		t.Fatalf("empty value err = %v", err)
	}
}

func TestGCPAndInfisicalEdgeCasesP57(t *testing.T) {
	var gcpPath string
	gcpDoer := doerP57{fn: func(req *http.Request) (int, string, error) {
		gcpPath = req.URL.Path
		return 200, `{"payload":{"data":"` + base64.StdEncoding.EncodeToString([]byte("gcp-v3")) + `"}}`, nil
	}}
	gr, ok := newGCPReader(envP57(map[string]string{
		"OLIVARES_SECRETREF_GCP_TOKEN":    "gtok",
		"OLIVARES_SECRETREF_GCP_ENDPOINT": "https://sm.local/",
	}), gcpDoer)
	if !ok {
		t.Fatal("gcp reader not configured")
	}
	got, err := gr.Resolve(context.Background(), "proj-x/my-sec#3")
	if err != nil || string(got) != "gcp-v3" {
		t.Fatalf("GCP Resolve = (%q, %v)", string(got), err)
	}
	if gcpPath != "/v1/projects/proj-x/secrets/my-sec/versions/3:access" {
		t.Fatalf("gcp path = %q", gcpPath)
	}
	if _, err := gr.Resolve(context.Background(), "no-project-sec"); err == nil || !strings.Contains(err.Error(), "no project") {
		t.Fatalf("GCP missing project err = %v", err)
	}
	if _, err := gr.Resolve(context.Background(), "proj-x/"); err == nil || !strings.Contains(err.Error(), "empty secret name") {
		t.Fatalf("GCP empty name err = %v", err)
	}

	var infPath, infSecretPath string
	infDoer := doerP57{fn: func(req *http.Request) (int, string, error) {
		infPath = req.URL.Path
		infSecretPath = req.URL.Query().Get("secretPath")
		return 200, `{"secret":{"secretValue":"inf-v2"}}`, nil
	}}
	ir, ok := newInfisicalReader(envP57(map[string]string{
		"OLIVARES_SECRETREF_INFISICAL_TOKEN": "itok",
		"OLIVARES_SECRETREF_INFISICAL_URL":   "https://inf.local/",
	}), infDoer)
	if !ok {
		t.Fatal("infisical reader not configured")
	}
	got, err = ir.Resolve(context.Background(), "ws9/staging/API_KEY#/services/ai")
	if err != nil || string(got) != "inf-v2" {
		t.Fatalf("Infisical Resolve = (%q, %v)", string(got), err)
	}
	if infPath != "/api/v3/secrets/raw/API_KEY" || infSecretPath != "/services/ai" {
		t.Fatalf("infisical path=%q secretPath=%q", infPath, infSecretPath)
	}
	if _, err := ir.Resolve(context.Background(), "ONLY_NAME"); err == nil || !strings.Contains(err.Error(), "no default workspace/environment") {
		t.Fatalf("Infisical missing defaults err = %v", err)
	}
	if _, err := ir.Resolve(context.Background(), "ws/onlytwo"); err == nil || !strings.Contains(err.Error(), "locator must be") {
		t.Fatalf("Infisical 2-segment err = %v", err)
	}
}

func TestK8sReaderErrorsAndDefaultClientP57(t *testing.T) {
	if c := defaultClient(nil); c == nil {
		t.Fatal("defaultClient(nil) returned nil")
	}

	// Missing CA file with nil doer fails closed (not wired).
	if _, ok := newK8sReader(envP57(map[string]string{
		"OLIVARES_SECRETREF_K8S_APISERVER": "https://kube.local:6443",
		"OLIVARES_SECRETREF_K8S_CA_FILE":   filepath.Join(t.TempDir(), "does-not-exist.crt"),
	}), nil); ok {
		t.Fatal("newK8sReader with missing CA file should fail closed")
	}

	tokPath := filepath.Join(t.TempDir(), "sa.token")
	if err := os.WriteFile(tokPath, []byte("sa-tok"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, ok := newK8sReader(envP57(map[string]string{
		"KUBERNETES_SERVICE_HOST":           "10.96.0.1",
		"OLIVARES_SECRETREF_K8S_TOKEN_FILE": tokPath,
	}), doerP57{fn: func(_ *http.Request) (int, string, error) {
		return 200, `{"data":{"bad":"!!!not-b64!!!"}}`, nil
	}})
	if !ok {
		t.Fatal("k8s reader not configured")
	}
	if kr := r.(*k8sReader); kr.apiserver != "https://10.96.0.1:443" {
		t.Fatalf("default port apiserver = %q, want https://10.96.0.1:443", kr.apiserver)
	}
	if _, err := r.Resolve(context.Background(), "ns/onlytwo"); err == nil || !strings.Contains(err.Error(), "locator must be") {
		t.Fatalf("k8s bad locator err = %v", err)
	}
	if _, err := r.Resolve(context.Background(), "ns/sec/missing"); err == nil || !strings.Contains(err.Error(), `has no key "missing"`) {
		t.Fatalf("k8s missing key err = %v", err)
	}
	if _, err := r.Resolve(context.Background(), "ns/sec/bad"); err == nil || !strings.Contains(err.Error(), "decode data") {
		t.Fatalf("k8s bad base64 err = %v", err)
	}
}
