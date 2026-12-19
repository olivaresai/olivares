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
	"sync"
	"testing"
	"time"
)

func p67WriteSelfSignedPair(t *testing.T, dir, prefix string, isCA bool) (string, string) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate ecdsa key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: prefix + ".example.invalid"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		IsCA:                  isCA,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		t.Fatalf("marshal private key: %v", err)
	}

	certPath := filepath.Join(dir, prefix+".crt")
	keyPath := filepath.Join(dir, prefix+".key")
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})

	if err := os.WriteFile(certPath, certPEM, 0o600); err != nil {
		t.Fatalf("write cert file: %v", err)
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		t.Fatalf("write key file: %v", err)
	}
	return certPath, keyPath
}

func TestOptionsConfiguredMatrixP67(t *testing.T) {
	cases := []struct {
		name string
		opts Options
		want bool
	}{
		{name: "empty", opts: Options{}, want: false},
		{name: "insecure_only_is_not_configured", opts: Options{InsecureSkipVerify: true}, want: false},
		{name: "enable_only", opts: Options{Enable: true}, want: true},
		{name: "ca_only", opts: Options{CAFile: "/tmp/ca.pem"}, want: true},
		{name: "cert_only", opts: Options{CertFile: "/tmp/client.crt"}, want: true},
		{name: "key_only", opts: Options{KeyFile: "/tmp/client.key"}, want: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.opts.Configured(); got != tc.want {
				t.Errorf("Options%+v.Configured() = %v, want %v", tc.opts, got, tc.want)
			}
		})
	}

	cfg, err := Build(Options{InsecureSkipVerify: true})
	if err != nil || cfg != nil {
		t.Fatalf("Build with only InsecureSkipVerify = (%+v, %v), want (nil, nil)", cfg, err)
	}
}

func TestBuildWithValidCAFilePinsRootCAsP67(t *testing.T) {
	dir := t.TempDir()
	caCert, _ := p67WriteSelfSignedPair(t, dir, "ca-p67", true)

	cfg, err := Build(Options{CAFile: caCert})
	if err != nil {
		t.Fatalf("Build with valid CA file failed: %v", err)
	}
	if cfg == nil {
		t.Fatal("expected non-nil *tls.Config when CAFile is provided")
	}
	if cfg.MinVersion != tls.VersionTLS12 {
		t.Errorf("MinVersion = %x, want TLS 1.2 (%x)", cfg.MinVersion, tls.VersionTLS12)
	}
	if cfg.InsecureSkipVerify {
		t.Error("InsecureSkipVerify must remain false by default")
	}
	if cfg.RootCAs == nil {
		t.Error("RootCAs must be populated from CAFile")
	}
	if len(cfg.Certificates) != 0 {
		t.Errorf("expected no client certificates, got %d", len(cfg.Certificates))
	}
}

func TestBuildWithValidMTLSKeyPairAndCAP67(t *testing.T) {
	dir := t.TempDir()
	caCert, _ := p67WriteSelfSignedPair(t, dir, "ca-mtls-p67", true)
	clientCert, clientKey := p67WriteSelfSignedPair(t, dir, "client-mtls-p67", false)

	cfg, err := Build(Options{
		CAFile:   caCert,
		CertFile: clientCert,
		KeyFile:  clientKey,
	})
	if err != nil {
		t.Fatalf("Build with valid mTLS material failed: %v", err)
	}
	if cfg == nil {
		t.Fatal("expected non-nil *tls.Config for mTLS")
	}
	if cfg.MinVersion != tls.VersionTLS12 {
		t.Errorf("MinVersion = %x, want TLS 1.2 (%x)", cfg.MinVersion, tls.VersionTLS12)
	}
	if cfg.RootCAs == nil {
		t.Error("expected non-nil RootCAs")
	}
	if len(cfg.Certificates) != 1 {
		t.Fatalf("expected 1 client certificate, got %d", len(cfg.Certificates))
	}
}

func TestBuildErrorPathsInvalidCAAndMismatchedKeyPairP67(t *testing.T) {
	dir := t.TempDir()
	certA, _ := p67WriteSelfSignedPair(t, dir, "pair-a-p67", false)
	_, keyB := p67WriteSelfSignedPair(t, dir, "pair-b-p67", false)

	badFile := filepath.Join(dir, "corrupt.pem")
	if err := os.WriteFile(badFile, []byte("-----BEGIN CERTIFICATE-----\ninvalid\n-----END CERTIFICATE-----\n"), 0o600); err != nil {
		t.Fatalf("write corrupt pem: %v", err)
	}

	cases := []struct {
		name string
		opts Options
	}{
		{name: "missing_ca", opts: Options{CAFile: filepath.Join(dir, "missing-ca.pem")}},
		{name: "corrupt_ca", opts: Options{CAFile: badFile}},
		{name: "missing_client_pair", opts: Options{CertFile: filepath.Join(dir, "no.crt"), KeyFile: filepath.Join(dir, "no.key")}},
		{name: "corrupt_client_pair", opts: Options{CertFile: badFile, KeyFile: badFile}},
		{name: "mismatched_cert_and_key", opts: Options{CertFile: certA, KeyFile: keyB}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := Build(tc.opts)
			if err == nil {
				t.Fatalf("expected error for %s, got config %+v", tc.name, cfg)
			}
			if cfg != nil {
				t.Fatalf("expected nil config on error for %s", tc.name)
			}
		})
	}
}

func TestCAPoolAndBuildConcurrentSafetyP67(t *testing.T) {
	dir := t.TempDir()
	caCert, _ := p67WriteSelfSignedPair(t, dir, "concurrent-ca-p67", true)

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 15; i++ {
				pool, err := CAPool(caCert)
				if err != nil || pool == nil {
					t.Errorf("CAPool failed: pool=%v err=%v", pool, err)
					return
				}
				cfg, err := Build(Options{CAFile: caCert})
				if err != nil || cfg == nil || cfg.RootCAs == nil || cfg.MinVersion != tls.VersionTLS12 {
					t.Errorf("Build failed: cfg=%+v err=%v", cfg, err)
					return
				}
			}
		}()
	}
	wg.Wait()
}
