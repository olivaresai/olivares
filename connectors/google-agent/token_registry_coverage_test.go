// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package googleagent

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/connectors/internal/httpx"
)

func TestParseRSAPrivateKeyCoverage(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	pkcs8DER, err := x509.MarshalPKCS8PrivateKey(rsaKey)
	if err != nil {
		t.Fatalf("marshal pkcs8: %v", err)
	}
	pkcs8PEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8DER}))
	pkcs1PEM := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(rsaKey)}))

	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate ecdsa key: %v", err)
	}
	ecDER, err := x509.MarshalPKCS8PrivateKey(ecKey)
	if err != nil {
		t.Fatalf("marshal ecdsa pkcs8: %v", err)
	}
	ecPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: ecDER}))
	badDERPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("not-der")}))

	tests := []struct {
		name    string
		pemStr  string
		wantErr bool
	}{
		{name: "valid pkcs8 rsa", pemStr: pkcs8PEM, wantErr: false},
		{name: "valid pkcs1 rsa", pemStr: pkcs1PEM, wantErr: false},
		{name: "non-pem rejected", pemStr: "not-a-pem", wantErr: true},
		{name: "ecdsa key rejected", pemStr: ecPEM, wantErr: true},
		{name: "corrupt der rejected", pemStr: badDERPEM, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseRSAPrivateKey(tc.pemStr)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got key %v", got)
				}
				return
			}
			if err != nil || got == nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestLoadSAKeyCoverage(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	pkcs8DER, err := x509.MarshalPKCS8PrivateKey(rsaKey)
	if err != nil {
		t.Fatalf("marshal pkcs8: %v", err)
	}
	pkcs8PEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8DER}))

	validDoc, err := json.Marshal(map[string]string{
		"client_email": "agent@example.iam.gserviceaccount.com",
		"private_key":  pkcs8PEM,
	})
	if err != nil {
		t.Fatalf("marshal valid doc: %v", err)
	}

	credFile := filepath.Join(t.TempDir(), "sa.json")
	if err := os.WriteFile(credFile, validDoc, 0o600); err != nil {
		t.Fatalf("write cred file: %v", err)
	}

	tests := []struct {
		name       string
		inlineJSON string
		file       string
		wantNil    bool
		wantErr    bool
	}{
		{name: "both empty means offline", inlineJSON: "", file: "", wantNil: true, wantErr: false},
		{name: "valid inline json", inlineJSON: string(validDoc), file: "", wantNil: false, wantErr: false},
		{name: "valid credentials file", inlineJSON: "", file: credFile, wantNil: false, wantErr: false},
		{name: "missing credentials file errors", inlineJSON: "", file: filepath.Join(t.TempDir(), "missing.json"), wantErr: true},
		{name: "invalid json errors", inlineJSON: "{not-json", file: "", wantErr: true},
		{name: "missing client_email errors", inlineJSON: `{"private_key":"x"}`, file: "", wantErr: true},
		{name: "missing private_key errors", inlineJSON: `{"client_email":"a@b.c"}`, file: "", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := loadSAKey(tc.inlineJSON, tc.file)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %+v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantNil && got != nil {
				t.Errorf("expected nil key, got %+v", got)
			}
			if !tc.wantNil && (got == nil || got.rsa == nil) {
				t.Errorf("expected parsed key with rsa, got %+v", got)
			}
		})
	}
}

func TestRegistryAndResourceHelpersCoverage(t *testing.T) {
	attrs := map[string]json.RawMessage{
		"agent":     json.RawMessage(`{"framework":"adk","count":3}`),
		"malformed": json.RawMessage(`{bad`),
	}
	attrTests := []struct {
		name  string
		key   string
		field string
		want  string
	}{
		{name: "existing string field", key: "agent", field: "framework", want: "adk"},
		{name: "non-string field yields empty", key: "agent", field: "count", want: ""},
		{name: "missing field yields empty", key: "agent", field: "missing", want: ""},
		{name: "missing key yields empty", key: "none", field: "framework", want: ""},
		{name: "malformed json yields empty", key: "malformed", field: "framework", want: ""},
	}
	for _, tc := range attrTests {
		t.Run(tc.name, func(t *testing.T) {
			if got := registryAttributeString(attrs, tc.key, tc.field); got != tc.want {
				t.Errorf("registryAttributeString(%q, %q) = %q, want %q", tc.key, tc.field, got, tc.want)
			}
		})
	}

	statusTests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "403 forbidden is unreadable", err: &httpx.StatusError{Status: http.StatusForbidden}, want: true},
		{name: "404 not found is unreadable", err: &httpx.StatusError{Status: http.StatusNotFound}, want: true},
		{name: "500 server error is not unreadable", err: &httpx.StatusError{Status: http.StatusInternalServerError}, want: false},
		{name: "plain error is not unreadable", err: errors.New("network"), want: false},
	}
	for _, tc := range statusTests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isUnreadableStatus(tc.err); got != tc.want {
				t.Errorf("isUnreadableStatus(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}

	labelTests := []struct {
		name    string
		resName string
		display string
		want    string
	}{
		{name: "prefers display name", resName: "projects/p/agents/a1", display: "Planner", want: "Planner"},
		{name: "falls back to last segment", resName: "projects/p/agents/a1", display: "", want: "a1"},
		{name: "bare resource name", resName: "a1", display: "", want: "a1"},
		{name: "both empty yields unknown", resName: "", display: "", want: "unknown"},
	}
	for _, tc := range labelTests {
		t.Run(tc.name, func(t *testing.T) {
			if got := registryResourceLabel(tc.resName, tc.display); got != tc.want {
				t.Errorf("registryResourceLabel(%q, %q) = %q, want %q", tc.resName, tc.display, got, tc.want)
			}
		})
	}
}

func TestCSVAndEngineTailHelpersCoverage(t *testing.T) {
	tailTests := []struct {
		in   string
		want string
	}{
		{"projects/p/locations/us-central1/reasoningEngines/123", "locations/us-central1/reasoningEngines/123"},
		{"projects/p/locations/us-central1/agents/123", ""},
		{"no-locations-marker", ""},
	}
	for _, tc := range tailTests {
		if got := reasoningEngineTail(tc.in); got != tc.want {
			t.Errorf("reasoningEngineTail(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	if got := formatList([]string{"us-central1", "europe-west4"}); got != "[us-central1,europe-west4]" {
		t.Errorf("formatList() = %q", got)
	}
	if got := splitCSV(" a , , b ,c "); !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Errorf("splitCSV() = %v", got)
	}
	if got := splitCSVDefault(" , ", "global"); !slices.Equal(got, []string{"global"}) {
		t.Errorf("splitCSVDefault() = %v", got)
	}
	if got := splitCSVDefault("us-east1", "global"); !slices.Equal(got, []string{"us-east1"}) {
		t.Errorf("splitCSVDefault(non-empty) = %v", got)
	}
}
