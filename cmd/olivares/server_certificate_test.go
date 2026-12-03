// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

// J1.4 (B4 step 2): IT uploads the company's certificate in Settings › Server address and the
// running engine serves it at once: a machine that trusts only the company's root reaches the
// server with no warning and no restart. A later start keeps it, and going back to the server's
// own authority is one call.
func TestUploadedPairServedWithoutRestart(t *testing.T) {
	const host = "ai.corp.example"
	prepareCompositionTestBoot(t)
	dir := t.TempDir()
	opts := serveOptions{dataDir: dir, engine: "sqlite"}
	holdLoopbackListeners(t, &opts)
	_, port, _ := net.SplitHostPort(opts.listen)
	t.Setenv(publicURLEnv, "https://"+host+":"+port)
	tokens := make(chan string, 1)
	announce := func(ctx context.Context, _ io.Writer, eng *engine, addr consoleAddress) error {
		var out bytes.Buffer
		err := announceSetup(ctx, &out, eng, addr, false)
		if token := bindAnnounceTokenRE.FindString(out.String()); token != "" {
			tokens <- token
		}
		return err
	}
	tr := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}} //nolint:gosec // the test reads the API; trust is checked by dialTrusting
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 30 * time.Second}
	base := "https://" + opts.listen
	call := func(method, path, bearer string, body any) (int, map[string]any, string) {
		t.Helper()
		var in io.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			in = bytes.NewReader(raw)
		}
		req, _ := http.NewRequest(method, base+path, in)
		req.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		out := map[string]any{}
		_ = json.Unmarshal(raw, &out)
		return resp.StatusCode, out, string(raw)
	}
	serve := func(during func()) error {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- runEngine(ctx, io.Discard, opts, announce) }()
		for {
			select {
			case err := <-done:
				return err
			case <-time.After(50 * time.Millisecond):
				if resp, err := client.Get(base + "/healthz"); err == nil {
					resp.Body.Close()
					during()
					cancel()
					return <-done
				}
			}
		}
	}
	// dialTrusting opens a TLS connection to the engine as a browser that trusts only roots.
	dialTrusting := func(roots *x509.CertPool, name string) (*x509.Certificate, error) {
		conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp", opts.listen,
			&tls.Config{RootCAs: roots, ServerName: name, MinVersion: tls.VersionTLS12})
		if err != nil {
			return nil, err
		}
		defer conn.Close()
		return conn.ConnectionState().PeerCertificates[0], nil
	}
	pki := newTestCorpPKI(t)
	corpRoots := x509.NewCertPool()
	corpRoots.AddCert(pki.root)

	const email, password = "it@olivares.test", "a-long-first-admin-passphrase"
	var secret string
	var usedPeriod int64
	stepUpSession := func() string {
		code := nextTOTP(t, secret, &usedPeriod)
		status, login, _ := call("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": password})
		if status != http.StatusOK {
			t.Fatalf("sign-in = %d %v", status, login)
		}
		status, done, _ := call("POST", "/v1/auth/totp/challenge", "", map[string]any{"mfa_token": login["mfa_token"], "code": code})
		session, _ := done["token"].(string)
		if status != http.StatusOK || session == "" {
			t.Fatalf("second factor = %d %v, want 200 and a session token", status, done)
		}
		return session
	}
	var uploadedLeaf *x509.Certificate
	err := serve(func() {
		if code, body, _ := call("POST", "/v1/setup", "", map[string]any{"token": <-tokens, "email": email, "password": password}); code/100 != 2 {
			t.Fatalf("setup = %d %v", code, body)
		}
		_, login, _ := call("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": password})
		session, _ := login["token"].(string)
		_, enroll, _ := call("POST", "/v1/auth/totp/enrol", session, map[string]any{}) //nolint:misspell // API route, a user contract
		secret, _ = enroll["secret"].(string)
		if code, body, _ := call("POST", "/v1/auth/totp/activate", session, map[string]any{"code": nextTOTP(t, secret, &usedPeriod)}); code != http.StatusOK {
			t.Fatalf("activate TOTP = %d %v", code, body)
		}
		session = stepUpSession()
		if code, body, _ := call("PUT", "/v1/auth/step-up-policy", session, map[string]any{"admin_step_up": "totp"}); code != http.StatusOK {
			t.Fatalf("step-up policy = %d %v", code, body)
		}
		if _, err := dialTrusting(corpRoots, host); err == nil {
			t.Fatal("before the upload a machine trusting only the company's root reached the server")
		}
		if code, state, raw := call("GET", "/v1/server/certificate", session, nil); code != http.StatusOK || state["source"] != "own_authority" || state["uploadable"] != true {
			t.Fatalf("GET /v1/server/certificate = %d %s", code, raw)
		}
		// A key that is not the certificate's changes nothing.
		chain, key, leaf := pki.upload(t, host)
		_, otherKey, _ := pki.upload(t, host)
		if code, body, _ := call("PUT", "/v1/server/certificate", session, map[string]any{"certificate_pem": chain, "private_key_pem": otherKey}); code != http.StatusBadRequest {
			t.Errorf("PUT with another key = %d %v, want 400", code, body)
		}
		if _, err := dialTrusting(corpRoots, host); err == nil {
			t.Fatal("a refused upload is served")
		}
		code, state, raw := call("PUT", "/v1/server/certificate", session, map[string]any{"certificate_pem": chain, "private_key_pem": key})
		if code != http.StatusOK || state["source"] != "uploaded" || strings.Contains(raw, "PRIVATE KEY") {
			t.Fatalf("PUT /v1/server/certificate = %d %s, want the company certificate served", code, raw)
		}
		// The same running engine, no restart: the company's root is enough.
		served, err := dialTrusting(corpRoots, host)
		if err != nil {
			t.Fatalf("after the upload a machine trusting only the company's root does not reach the server: %v", err)
		}
		if !bytes.Equal(served.Raw, leaf.Raw) {
			t.Fatal("the engine does not serve the uploaded certificate")
		}
		// The server's own authority is no longer offered while the company's is served.
		if _, info, _ := call("GET", "/v1/server-info", "", nil); info["ca_fingerprint_sha256"] != nil {
			t.Errorf("server-info = %v, want no own-authority fingerprint", info)
		}
		if code, _, _ := call("GET", "/v1/server/ca.crt", "", nil); code != http.StatusNotFound {
			t.Errorf("GET /v1/server/ca.crt = %d, want 404 while the company certificate is served", code)
		}
		// One action brings the server's own authority back, again with no restart.
		if code, state, raw := call("DELETE", "/v1/server/certificate", session, nil); code != http.StatusOK || state["source"] != "own_authority" {
			t.Fatalf("DELETE /v1/server/certificate = %d %s", code, raw)
		}
		resp, err := client.Get(base + "/v1/server/ca.crt")
		if err != nil {
			t.Fatal(err)
		}
		ca, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		own := x509.NewCertPool()
		own.AppendCertsFromPEM(ca)
		if _, err := dialTrusting(own, host); err != nil {
			t.Fatalf("after the revert a device trusting the server's own authority does not reach it: %v", err)
		}
		// Upload once more and stop: the next start keeps it.
		chain, key, uploadedLeaf = pki.upload(t, host)
		if code, _, raw := call("PUT", "/v1/server/certificate", session, map[string]any{"certificate_pem": chain, "private_key_pem": key}); code != http.StatusOK {
			t.Fatalf("second PUT = %d %s", code, raw)
		}
		_, _, raw = call("GET", "/v1/audit/system?limit=200", session, nil)
		for _, action := range []string{"server.certificate.upload.requested", "server.certificate.uploaded", "server.certificate.reverted"} {
			if !strings.Contains(raw, action) {
				t.Errorf("the system ledger has no %s", action)
			}
		}
	})
	if err != nil {
		t.Fatalf("the first start ended with %v; an upload asks for no restart", err)
	}
	err = serve(func() {
		served, err := dialTrusting(corpRoots, host)
		if err != nil {
			t.Fatalf("after a restart the company certificate is not served: %v", err)
		}
		if !bytes.Equal(served.Raw, uploadedLeaf.Raw) {
			t.Error("the start replaced the uploaded certificate")
		}
	})
	if err != nil && !errors.Is(err, context.Canceled) {
		t.Fatalf("the second start: %v", err)
	}
}

type testCorpPKI struct {
	root, inter *x509.Certificate
	interKey    crypto.Signer
}

func testCorpKey(t *testing.T) crypto.Signer {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func testCorpIssue(t *testing.T, tmpl, parent *x509.Certificate, pub crypto.PublicKey, signer crypto.Signer) *x509.Certificate {
	t.Helper()
	tmpl.SerialNumber, _ = rand.Int(rand.Reader, big.NewInt(1<<62))
	if parent == nil {
		parent = tmpl
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, pub, signer)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := x509.ParseCertificate(der)
	return c
}

func newTestCorpPKI(t *testing.T) testCorpPKI {
	t.Helper()
	now := time.Now()
	rootKey, interKey := testCorpKey(t), testCorpKey(t)
	ca := func(cn string) *x509.Certificate {
		return &x509.Certificate{Subject: pkix.Name{CommonName: cn}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * 365 * time.Hour),
			IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	}
	root := testCorpIssue(t, ca("Corp Root CA"), nil, rootKey.Public(), rootKey)
	return testCorpPKI{root: root, inter: testCorpIssue(t, ca("Corp Issuing CA"), root, interKey.Public(), rootKey), interKey: interKey}
}

// upload is the PEM chain (leaf, intermediate, root) for host, the PEM key of its leaf, and the leaf.
func (p testCorpPKI) upload(t *testing.T, host string) (chain, key string, leaf *x509.Certificate) {
	t.Helper()
	k := testCorpKey(t)
	leaf = testCorpIssue(t, &x509.Certificate{Subject: pkix.Name{CommonName: host}, DNSNames: []string{host},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(90 * 24 * time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, KeyUsage: x509.KeyUsageDigitalSignature}, p.inter, k.Public(), p.interKey)
	for _, c := range []*x509.Certificate{leaf, p.inter, p.root} {
		chain += string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw}))
	}
	der, _ := x509.MarshalPKCS8PrivateKey(k)
	return chain, string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), leaf
}
