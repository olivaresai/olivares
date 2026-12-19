// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package tlsx

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func generateTestCertFiles(t *testing.T, dir, prefix string) (certPath, keyPath string) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: prefix + ".example.invalid"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})

	certPath = filepath.Join(dir, prefix+".crt")
	keyPath = filepath.Join(dir, prefix+".key")
	if err := os.WriteFile(certPath, certPEM, 0o600); err != nil {
		t.Fatalf("write cert: %v", err)
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		t.Fatalf("write key: %v", err)
	}
	return certPath, keyPath
}

func TestOptionsConfigured(t *testing.T) {
	cases := []struct {
		name string
		opts Options
		want bool
	}{
		{name: "zero_value", opts: Options{}, want: false},
		{name: "insecure_only_not_configured", opts: Options{InsecureSkipVerify: true}, want: false},
		{name: "enable_only", opts: Options{Enable: true}, want: true},
		{name: "ca_file_only", opts: Options{CAFile: "/ca.pem"}, want: true},
		{name: "cert_file_only", opts: Options{CertFile: "/c.pem"}, want: true},
		{name: "key_file_only", opts: Options{KeyFile: "/k.pem"}, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.opts.Configured(); got != tc.want {
				t.Fatalf("Options(%+v).Configured() = %v, want %v", tc.opts, got, tc.want)
			}
		})
	}
}

func TestBuildValidCAAndMTLS(t *testing.T) {
	dir := t.TempDir()
	caCert, _ := generateTestCertFiles(t, dir, "ca")
	clientCert, clientKey := generateTestCertFiles(t, dir, "client")

	pool, err := CAPool(caCert)
	if err != nil {
		t.Fatalf("CAPool valid cert: %v", err)
	}
	if pool == nil {
		t.Fatal("CAPool returned nil pool")
	}

	cfg, err := Build(Options{
		CAFile:   caCert,
		CertFile: clientCert,
		KeyFile:  clientKey,
	})
	if err != nil {
		t.Fatalf("Build with CA + mTLS: %v", err)
	}
	if cfg == nil {
		t.Fatal("Build returned nil config")
	}
	if cfg.MinVersion != tls.VersionTLS12 {
		t.Fatalf("MinVersion = %x, want TLS 1.2", cfg.MinVersion)
	}
	if cfg.InsecureSkipVerify {
		t.Fatal("InsecureSkipVerify must remain false by default")
	}
	if cfg.RootCAs == nil {
		t.Fatal("RootCAs should be populated when CAFile is set")
	}
	if len(cfg.Certificates) != 1 {
		t.Fatalf("Certificates len = %d, want 1", len(cfg.Certificates))
	}
}

func TestBuildInvalidCAAndMismatchedKeypair(t *testing.T) {
	dir := t.TempDir()
	certA, _ := generateTestCertFiles(t, dir, "a")
	_, keyB := generateTestCertFiles(t, dir, "b")

	if _, err := Build(Options{CAFile: filepath.Join(dir, "missing-ca.pem")}); err == nil {
		t.Fatal("Build with missing CAFile must fail")
	}
	if _, err := Build(Options{CertFile: certA, KeyFile: keyB}); err == nil {
		t.Fatal("Build with mismatched cert and key must fail")
	}
}
