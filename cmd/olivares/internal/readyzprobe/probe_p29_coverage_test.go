// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package readyzprobe

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type errReaderP29 struct{}

func (errReaderP29) Read([]byte) (int, error) {
	return 0, errors.New("simulated read error")
}

func selfSignedCertPEMP29(t *testing.T, dnsNames []string, ips []net.IP) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "test-readyz"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		DNSNames:     dnsNames,
		IPAddresses:  ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func TestLocalEndpointValidationMatrixP29(t *testing.T) {
	valid := []struct {
		raw        string
		wantEndp   string
		wantScheme string
	}{
		{"http://127.0.0.1:8080", "http://127.0.0.1:8080/readyz", "http"},
		{"https://127.0.0.1:8443/", "https://127.0.0.1:8443/readyz", "https"},
		{"http://[::1]:8080", "http://[::1]:8080/readyz", "http"},
		{"HTTPS://127.0.0.1:9443", "https://127.0.0.1:9443/readyz", "https"},
	}
	for _, tc := range valid {
		ep, scheme, err := localEndpoint(tc.raw)
		if err != nil {
			t.Errorf("localEndpoint(%q) unexpected err = %v", tc.raw, err)
			continue
		}
		if ep != tc.wantEndp || scheme != tc.wantScheme {
			t.Errorf("localEndpoint(%q) = (%q, %q), want (%q, %q)", tc.raw, ep, scheme, tc.wantEndp, tc.wantScheme)
		}
	}

	invalid := []string{
		"",
		"ftp://127.0.0.1:21",
		"http:127.0.0.1:8080",
		"http://localhost:8080",
		"http://192.0.2.10:8080",
		"http://user@127.0.0.1:8080",
		"http://127.0.0.1:8080/readyz",
		"http://127.0.0.1:8080?",
		"http://127.0.0.1:8080?a=1",
		"http://127.0.0.1:8080#frag",
	}
	for _, raw := range invalid {
		if _, _, err := localEndpoint(raw); err == nil {
			t.Errorf("localEndpoint(%q) succeeded, want error", raw)
		}
	}
}

func TestCheckInputValidationGuardsP29(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name string
		cfg  Config
	}{
		{"zero timeout", Config{Origin: "http://127.0.0.1:8080", Timeout: 0}},
		{"negative timeout", Config{Origin: "http://127.0.0.1:8080", Timeout: -time.Second}},
		{"ca-cert on http", Config{Origin: "http://127.0.0.1:8080", CACert: "/tmp/ca.pem", Timeout: time.Second}},
		{"ca-pem on http", Config{Origin: "http://127.0.0.1:8080", CAPEM: []byte("x"), Timeout: time.Second}},
		{"missing ca-cert file", Config{Origin: "https://127.0.0.1:8443", CACert: filepath.Join(t.TempDir(), "absent.pem"), Timeout: time.Second}},
		{"non-pem ca-pem", Config{Origin: "https://127.0.0.1:8443", CAPEM: []byte("not a certificate"), Timeout: time.Second}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := Check(ctx, tc.cfg)
			if err == nil || res.Outcome != Unmeasurable {
				t.Fatalf("Check(%s) = (%+v, %v), want Unmeasurable error", tc.name, res, err)
			}
		})
	}
}

func TestDiagnoseRecognizedStatesAndRejectionsP29(t *testing.T) {
	for facts, want := range readinessDiagnostics {
		body := `{"status":"` + facts.status + `","code":"` + facts.code + `","extra":{"nested":[1,2,3]}}`
		d, r := diagnose(strings.NewReader(body))
		if d != want.diagnosis || r != want.remedy {
			t.Errorf("diagnose(%+v) = (%q, %q), want (%q, %q)", facts, d, r, want.diagnosis, want.remedy)
		}
	}

	rejected := []string{
		`{"status":"setup_blocked","code":"unknown_code"}`,
		`{"status":"setup_blocked","code":"cross_tenant_admin_pool_not_configured","code":"cross_tenant_admin_pool_not_configured"}`,
		`{"status":123,"code":"cross_tenant_admin_pool_not_configured"}`,
		`{"status":"setup_blocked","code":{"nested":"bad"}}`,
		`{"status":"setup_blocked","code":"cross_tenant_admin_pool_not_configured"}{"extra":true}`,
		`["not","an","object"]`,
		`{"status":"setup_blocked"`,
	}
	for _, body := range rejected {
		if d, r := diagnose(strings.NewReader(body)); d != "" || r != "" {
			t.Errorf("diagnose(%s) = (%q, %q), want empty", body, d, r)
		}
	}
}

func TestReadBoundedExactLimitAndErrorP29(t *testing.T) {
	exact := bytes.Repeat([]byte("a"), maxDiagnosticBody)
	got, ok := readBounded(bytes.NewReader(exact))
	if !ok || len(got) != maxDiagnosticBody {
		t.Fatalf("readBounded(exact) = (len=%d, ok=%v), want (%d, true)", len(got), ok, maxDiagnosticBody)
	}

	oversized := bytes.Repeat([]byte("b"), maxDiagnosticBody+1)
	if _, ok := readBounded(bytes.NewReader(oversized)); ok {
		t.Error("readBounded(max+1) succeeded, want false")
	}

	if _, ok := readBounded(errReaderP29{}); ok {
		t.Error("readBounded(errReader) succeeded, want false")
	}
}

func TestAnchorServerNameSelectionP29(t *testing.T) {
	const endpoint = "https://127.0.0.1:8443/readyz"

	if got := anchorServerName([]byte("not-pem"), endpoint); got != "" {
		t.Errorf("invalid PEM serverName = %q, want empty", got)
	}
	nonCertPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: []byte("abc")})
	if got := anchorServerName(nonCertPEM, endpoint); got != "" {
		t.Errorf("non-cert PEM serverName = %q, want empty", got)
	}

	loopbackCert := selfSignedCertPEMP29(t, []string{"engine.example.com"}, []net.IP{net.ParseIP("127.0.0.1")})
	if got := anchorServerName(loopbackCert, endpoint); got != "" {
		t.Errorf("cert already covering loopback returned %q, want empty", got)
	}

	dnsCert := selfSignedCertPEMP29(t, []string{"engine.example.com", "alt.example.com"}, nil)
	if got := anchorServerName(dnsCert, endpoint); got != "engine.example.com" {
		t.Errorf("DNS cert serverName = %q, want engine.example.com", got)
	}

	ipCert := selfSignedCertPEMP29(t, nil, []net.IP{net.ParseIP("10.20.30.40")})
	if got := anchorServerName(ipCert, endpoint); got != "10.20.30.40" {
		t.Errorf("IP cert serverName = %q, want 10.20.30.40", got)
	}

	namelessCert := selfSignedCertPEMP29(t, nil, nil)
	if got := anchorServerName(namelessCert, endpoint); got != "" {
		t.Errorf("nameless cert serverName = %q, want empty", got)
	}
}
