// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package secretref

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEnvTokenAndFirstEnvCoverage(t *testing.T) {
	dir := t.TempDir()
	tokPath := filepath.Join(dir, "tok")
	if err := os.WriteFile(tokPath, []byte("  file-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Run("neither set returns false", func(t *testing.T) {
		if _, ok := loadEnvToken(env(map[string]string{}), "MY_TOK"); ok {
			t.Fatal("expected ok=false when neither static nor file env is set")
		}
	})

	t.Run("file wins over static", func(t *testing.T) {
		tok, ok := loadEnvToken(env(map[string]string{
			"MY_TOK":      "static-secret",
			"MY_TOK_FILE": tokPath,
		}), "MY_TOK")
		if !ok {
			t.Fatal("expected ok=true")
		}
		got, err := tok.value()
		if err != nil || got != "file-secret" {
			t.Fatalf("value() = (%q, %v), want (file-secret, nil)", got, err)
		}
	})

	t.Run("missing file returns error", func(t *testing.T) {
		tok := envToken{file: filepath.Join(dir, "nonexistent")}
		if _, err := tok.value(); err == nil {
			t.Fatal("expected error for missing token file")
		}
	})

	t.Run("firstEnv returns first non-empty trimmed value", func(t *testing.T) {
		got := firstEnv(env(map[string]string{"A": "   ", "B": " val ", "C": "other"}), "A", "B", "C")
		if got != "val" {
			t.Errorf("firstEnv = %q, want val", got)
		}
		if got := firstEnv(env(map[string]string{}), "A", "B"); got != "" {
			t.Errorf("firstEnv(empty) = %q, want empty", got)
		}
	})
}

func TestVaultReaderEdgeCasesCoverage(t *testing.T) {
	t.Run("unconfigured when missing addr or token", func(t *testing.T) {
		if _, ok := newVaultReader(env(map[string]string{"VAULT_ADDR": "https://v.example"}), nil); ok {
			t.Fatal("expected false without token")
		}
		if _, ok := newVaultReader(env(map[string]string{"VAULT_TOKEN": "tok"}), nil); ok {
			t.Fatal("expected false without addr")
		}
	})

	t.Run("namespace header sent and empty path rejected", func(t *testing.T) {
		var gotNS string
		doer := fakeDoer{fn: func(req *http.Request) (int, string, error) {
			gotNS = req.Header.Get("X-Vault-Namespace")
			return 200, `{"data":{"k":"v"}}`, nil
		}}
		r, ok := newVaultReader(env(map[string]string{
			"OLIVARES_SECRETREF_VAULT_ADDR":      "https://v.example/",
			"OLIVARES_SECRETREF_VAULT_TOKEN":     "tok",
			"OLIVARES_SECRETREF_VAULT_NAMESPACE": "admin/ns1",
		}), doer)
		if !ok {
			t.Fatal("expected vault reader")
		}
		if _, err := r.Resolve(context.Background(), "   #k"); err == nil {
			t.Fatal("expected error for empty vault path")
		}
		val, err := r.Resolve(context.Background(), "kv/app#k")
		if err != nil || string(val) != "v" || gotNS != "admin/ns1" {
			t.Fatalf("Resolve = (%q, %v) ns=%q", val, err, gotNS)
		}
	})

	t.Run("selectField and jsonScalar table", func(t *testing.T) {
		fields := map[string]json.RawMessage{
			"str":  json.RawMessage(`"hello"`),
			"num":  json.RawMessage(`42`),
			"bool": json.RawMessage(`true`),
			"null": json.RawMessage(`null`),
			"obj":  json.RawMessage(`{"a":1}`),
			"arr":  json.RawMessage(`[1,2]`),
		}
		tests := []struct {
			name    string
			key     string
			hasKey  bool
			want    string
			wantErr bool
		}{
			{"string scalar", "str", true, "hello", false},
			{"number scalar", "num", true, "42", false},
			{"bool scalar", "bool", true, "true", false},
			{"null rejected", "null", true, "", true},
			{"object rejected", "obj", true, "", true},
			{"array rejected", "arr", true, "", true},
			{"missing key rejected", "absent", true, "", true},
			{"multiple fields without key rejected", "", false, "", true},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				got, err := selectField(fields, tc.key, tc.hasKey, "vault")
				if tc.wantErr {
					if err == nil {
						t.Fatalf("expected error, got %q", got)
					}
					return
				}
				if err != nil || string(got) != tc.want {
					t.Fatalf("selectField = (%q, %v), want (%q, nil)", got, err, tc.want)
				}
			})
		}
	})
}

func TestAWSReaderEdgeCasesCoverage(t *testing.T) {
	if _, ok := newAWSReader(env(map[string]string{"AWS_REGION": "us-east-1"}), nil); ok {
		t.Fatal("expected false without AWS credentials")
	}

	t.Run("binary secret and raw string and errors", func(t *testing.T) {
		tests := []struct {
			name    string
			locator string
			status  int
			body    string
			want    string
			wantErr bool
		}{
			{
				name:    "empty locator rejected",
				locator: "   ",
				wantErr: true,
			},
			{
				name:    "plain SecretString",
				locator: "prod/plain",
				status:  200,
				body:    `{"SecretString":"plain-value"}`,
				want:    "plain-value",
			},
			{
				name:    "base64 SecretBinary",
				locator: "prod/bin",
				status:  200,
				body:    `{"SecretBinary":"` + base64.StdEncoding.EncodeToString([]byte("bin-value")) + `"}`,
				want:    "bin-value",
			},
			{
				name:    "neither SecretString nor SecretBinary",
				locator: "prod/empty",
				status:  200,
				body:    `{}`,
				wantErr: true,
			},
			{
				name:    "non-JSON secret with key selector fails",
				locator: "prod/plain#key",
				status:  200,
				body:    `{"SecretString":"not-json"}`,
				wantErr: true,
			},
			{
				name:    "HTTP 403 fails",
				locator: "prod/denied",
				status:  403,
				body:    `{"message":"AccessDeniedException"}`,
				wantErr: true,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				r, ok := newAWSReader(env(map[string]string{
					"OLIVARES_SECRETREF_AWS_REGION":    "us-east-1",
					"AWS_ACCESS_KEY_ID":                "AKIAEXAMPLE",
					"AWS_SECRET_ACCESS_KEY":            "secret-example",
					"AWS_ENDPOINT_URL_SECRETS_MANAGER": "https://sm.local/",
				}), fakeDoer{fn: func(_ *http.Request) (int, string, error) {
					return tc.status, tc.body, nil
				}})
				if !ok {
					t.Fatal("expected AWS reader")
				}
				r.(*awsReader).now = func() time.Time { return time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC) }
				got, err := r.Resolve(context.Background(), tc.locator)
				if tc.wantErr {
					if err == nil {
						t.Fatalf("expected error, got %q", got)
					}
					return
				}
				if err != nil || string(got) != tc.want {
					t.Fatalf("Resolve = (%q, %v), want (%q, nil)", got, err, tc.want)
				}
			})
		}
	})
}

func TestGCPAzureInfisicalK8sLocatorErrorsCoverage(t *testing.T) {
	t.Run("GCP explicit project and version and error cases", func(t *testing.T) {
		var gotPath string
		doer := fakeDoer{fn: func(req *http.Request) (int, string, error) {
			gotPath = req.URL.Path
			return 200, `{"payload":{"data":"` + base64.StdEncoding.EncodeToString([]byte("v3-val")) + `"}}`, nil
		}}
		r, ok := newGCPReader(env(map[string]string{
			"OLIVARES_SECRETREF_GCP_TOKEN": "gtok",
		}), doer)
		if !ok {
			t.Fatal("expected GCP reader")
		}
		if _, err := r.Resolve(context.Background(), "just-name"); err == nil {
			t.Fatal("expected error when no default project and no <project>/<name>")
		}
		if _, err := r.Resolve(context.Background(), "proj/"); err == nil {
			t.Fatal("expected error for empty secret name")
		}
		got, err := r.Resolve(context.Background(), "proj-a/my-secret#3")
		if err != nil || string(got) != "v3-val" {
			t.Fatalf("Resolve = (%q, %v), want v3-val", got, err)
		}
		if gotPath != "/v1/projects/proj-a/secrets/my-secret/versions/3:access" {
			t.Errorf("path = %q", gotPath)
		}
	})

	t.Run("Azure parseLocator and azureVaultURL", func(t *testing.T) {
		if got := azureVaultURL("myvault"); got != "https://myvault.vault.azure.net" {
			t.Errorf("azureVaultURL(short) = %q", got)
		}
		if got := azureVaultURL("https://custom.vault.local/"); got != "https://custom.vault.local" {
			t.Errorf("azureVaultURL(url) = %q", got)
		}
		r := &azureReader{defaultVault: ""}
		if _, _, _, err := r.parseLocator("only-name"); err == nil {
			t.Fatal("expected error without default vault")
		}
		if _, _, _, err := r.parseLocator("a/b/c/d"); err == nil {
			t.Fatal("expected error for 4-segment locator")
		}
		v, n, ver, err := r.parseLocator("kv1/sec1/ver9")
		if err != nil || v != "https://kv1.vault.azure.net" || n != "sec1" || ver != "ver9" {
			t.Fatalf("parseLocator = (%q, %q, %q, %v)", v, n, ver, err)
		}
	})

	t.Run("Infisical parseLocator and custom secretPath", func(t *testing.T) {
		var gotSecretPath string
		doer := fakeDoer{fn: func(req *http.Request) (int, string, error) {
			gotSecretPath = req.URL.Query().Get("secretPath")
			return 200, `{"secret":{"secretValue":"inf-val"}}`, nil
		}}
		r, ok := newInfisicalReader(env(map[string]string{
			"OLIVARES_SECRETREF_INFISICAL_TOKEN": "itok",
		}), doer)
		if !ok {
			t.Fatal("expected Infisical reader")
		}
		if _, err := r.Resolve(context.Background(), "ONLY_NAME"); err == nil {
			t.Fatal("expected error without default workspace/env")
		}
		if _, err := r.Resolve(context.Background(), "ws/env"); err == nil {
			t.Fatal("expected error for 2-segment locator")
		}
		got, err := r.Resolve(context.Background(), "ws1/staging/API_KEY#/nested")
		if err != nil || string(got) != "inf-val" || gotSecretPath != "/nested" {
			t.Fatalf("Resolve = (%q, %v) secretPath=%q", got, err, gotSecretPath)
		}
	})

	t.Run("K8s locator validation and missing key", func(t *testing.T) {
		dir := t.TempDir()
		tokFile := filepath.Join(dir, "token")
		if err := os.WriteFile(tokFile, []byte("sa-tok"), 0o600); err != nil {
			t.Fatal(err)
		}
		doer := fakeDoer{fn: func(_ *http.Request) (int, string, error) {
			return 200, `{"data":{"present":"dmFs"}}`, nil
		}}
		r, ok := newK8sReader(env(map[string]string{
			"OLIVARES_SECRETREF_K8S_APISERVER":  "https://kube.local:6443",
			"OLIVARES_SECRETREF_K8S_TOKEN_FILE": tokFile,
		}), doer)
		if !ok {
			t.Fatal("expected k8s reader")
		}
		if _, err := r.Resolve(context.Background(), "ns/only-two"); err == nil {
			t.Fatal("expected error for 2-segment k8s locator")
		}
		if _, err := r.Resolve(context.Background(), "ns/sec/missing"); err == nil || !strings.Contains(err.Error(), "no key") {
			t.Fatalf("expected missing key error, got %v", err)
		}
	})
}
