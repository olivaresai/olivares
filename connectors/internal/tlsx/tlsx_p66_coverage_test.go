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

func p66WriteSelfSignedPEM(t *testing.T, dir, prefix string, isCA bool) (certPath, keyPath string) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: prefix + ".example.invalid"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		BasicConstraintsValid: true,
		IsCA:                  isCA,
	}
	if isCA {
		tmpl.KeyUsage |= x509.KeyUsageCertSign
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("create cert: %v", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}

	certPath = filepath.Join(dir, prefix+".pem")
	keyPath = filepath.Join(dir, prefix+".key")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatalf("write cert: %v", err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatalf("write key: %v", err)
	}
	return certPath, keyPath
}

func TestOptionsConfiguredMatrixP66(t *testing.T) {
	cases := []struct {
		name string
		opts Options
		want bool
	}{
		{"zero", Options{}, false},
		{"insecure only does not enable tls", Options{InsecureSkipVerify: true}, false},
		{"enable flag", Options{Enable: true}, true},
		{"ca file", Options{CAFile: "ca.pem"}, true},
		{"cert file", Options{CertFile: "client.pem"}, true},
		{"key file", Options{KeyFile: "client.key"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.opts.Configured(); got != tc.want {
				t.Fatalf("Configured() = %v, want %v", got, tc.want)
			}
		})
	}

	cfg, err := Build(Options{InsecureSkipVerify: true})
	if err != nil || cfg != nil {
		t.Fatalf("Build(InsecureSkipVerify only) = (%v, %v), want (nil, nil)", cfg, err)
	}
}

func TestBuildWithValidCAPoolP66(t *testing.T) {
	dir := t.TempDir()
	caPath, _ := p66WriteSelfSignedPEM(t, dir, "ca", true)

	cfg, err := Build(Options{CAFile: caPath})
	if err != nil {
		t.Fatalf("Build with valid CA: %v", err)
	}
	if cfg == nil {
		t.Fatal("expected non-nil *tls.Config")
	}
	if cfg.MinVersion != tls.VersionTLS12 {
		t.Fatalf("MinVersion = %x, want TLS 1.2 (%x)", cfg.MinVersion, tls.VersionTLS12)
	}
	if cfg.InsecureSkipVerify {
		t.Fatal("InsecureSkipVerify must default to false")
	}
	if cfg.RootCAs == nil {
		t.Fatal("expected non-nil RootCAs")
	}
	if len(cfg.Certificates) != 0 {
		t.Fatalf("len(Certificates) = %d, want 0", len(cfg.Certificates))
	}
}

func TestBuildWithValidMTLSKeyPairAndCAP66(t *testing.T) {
	dir := t.TempDir()
	caPath, _ := p66WriteSelfSignedPEM(t, dir, "ca", true)
	certPath, keyPath := p66WriteSelfSignedPEM(t, dir, "client", false)

	cfg, err := Build(Options{
		CAFile:   caPath,
		CertFile: certPath,
		KeyFile:  keyPath,
	})
	if err != nil {
		t.Fatalf("Build mTLS: %v", err)
	}
	if cfg == nil || cfg.RootCAs == nil || len(cfg.Certificates) != 1 {
		t.Fatalf("unexpected mTLS config: %+v", cfg)
	}
	if cfg.MinVersion != tls.VersionTLS12 || cfg.InsecureSkipVerify {
		t.Fatalf("unexpected security posture: min=%x insecure=%v", cfg.MinVersion, cfg.InsecureSkipVerify)
	}
}

func TestBuildErrorPathsP66(t *testing.T) {
	dir := t.TempDir()
	emptyFile := filepath.Join(dir, "empty.pem")
	if err := os.WriteFile(emptyFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	certA, _ := p66WriteSelfSignedPEM(t, dir, "a", false)
	_, keyB := p66WriteSelfSignedPEM(t, dir, "b", false)

	cases := []struct {
		name string
		opts Options
	}{
		{"missing ca file", Options{CAFile: filepath.Join(dir, "missing.pem")}},
		{"empty ca file", Options{CAFile: emptyFile}},
		{"mismatched cert and key", Options{CertFile: certA, KeyFile: keyB}},
		{"enable with cert only", Options{Enable: true, CertFile: certA}},
		{"enable with key only", Options{Enable: true, KeyFile: keyB}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if cfg, err := Build(tc.opts); err == nil || cfg != nil {
				t.Fatalf("Build(%+v) = (%v, %v), want nil config and error", tc.opts, cfg, err)
			}
		})
	}

	if pool, err := CAPool(emptyFile); err == nil || pool != nil {
		t.Fatalf("CAPool(empty) = (%v, %v), want error", pool, err)
	}
}

func TestBuildConcurrentCallsP66(t *testing.T) {
	dir := t.TempDir()
	caPath, _ := p66WriteSelfSignedPEM(t, dir, "ca", true)
	certPath, keyPath := p66WriteSelfSignedPEM(t, dir, "client", false)

	opts := Options{CAFile: caPath, CertFile: certPath, KeyFile: keyPath}
	const workers = 12
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				cfg, err := Build(opts)
				if err != nil {
					t.Errorf("Build failed: %v", err)
					return
				}
				if cfg == nil || cfg.RootCAs == nil || len(cfg.Certificates) != 1 {
					t.Errorf("unexpected tls.Config: %+v", cfg)
					return
				}
			}
		}()
	}
	wg.Wait()
}
