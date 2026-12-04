// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // RFC 6238 TOTP is defined over HMAC-SHA1.
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// An administrator names the server in the browser: the engine stores the address, restarts
// itself, and the next start serves a new leaf for that name, signed by the SAME local CA. The
// CA is long-lived and never rotates on its own: every device that installed it keeps trusting
// the server. A name the CA does not permit is said, and only an administrator replaces the CA
// (TestAnAddressOutsideTheLocalCAKeepsItUntilAnAdministratorRenewsIt); this name is one it
// permits: the first start's CA is limited to this host's names, localhost among them, and a
// dNSName constraint permits the names below it.
func TestStoredPublicURLReissuesLeafAndRestarts(t *testing.T) {
	t.Setenv(publicURLEnv, "")
	prepareCompositionTestBoot(t)
	dir := t.TempDir()
	opts := serveOptions{dataDir: dir, engine: "sqlite"}
	holdLoopbackListeners(t, &opts)
	tokens := make(chan string, 1)
	announce := func(ctx context.Context, _ io.Writer, eng *engine, addr consoleAddress) error {
		var out bytes.Buffer
		err := announceSetup(ctx, &out, eng, addr, false)
		if token := bindAnnounceTokenRE.FindString(out.String()); token != "" {
			tokens <- token
		}
		return err
	}
	tr := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}} //nolint:gosec // first contact, before the CA is trusted
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 30 * time.Second}
	base := "https://" + opts.listen
	call := func(method, path, bearer string, body any) (int, map[string]any) {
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
		out := map[string]any{}
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	// serve runs one start of the engine, calls during while it serves, then stops it.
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

	caFile := filepath.Join(dir, "tls.crt.ca")
	var caBefore []byte
	var leafBefore [32]byte
	// served is the leaf the console serves for name, verified against roots.
	served := func(roots *x509.CertPool, name string) (*x509.Certificate, error) {
		conn, err := tls.Dial("tcp", opts.listen, &tls.Config{RootCAs: roots, ServerName: name, MinVersion: tls.VersionTLS12})
		if err != nil {
			return nil, err
		}
		defer conn.Close()
		return conn.ConnectionState().PeerCertificates[0], nil
	}
	const email, password = "it@olivares.test", "a-long-first-admin-passphrase"
	var session string
	err := serve(func() {
		var err error
		if caBefore, err = os.ReadFile(caFile); err != nil {
			t.Fatalf("the first start made no local CA: %v", err)
		}
		roots := x509.NewCertPool()
		roots.AppendCertsFromPEM(caBefore)
		leaf, err := served(roots, "localhost")
		if err != nil {
			t.Fatalf("the first start's leaf does not verify against its own CA: %v", err)
		}
		leafBefore = sha256.Sum256(leaf.Raw)
		if code, body := call("POST", "/v1/setup", "", map[string]any{"token": <-tokens, "email": email, "password": password}); code/100 != 2 {
			t.Fatalf("setup = %d %v", code, body)
		}
		// Naming the server is managed exposure: it needs a second factor (core/auth).
		_, login := call("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": password})
		session, _ = login["token"].(string)
		_, enroll := call("POST", "/v1/auth/totp/enrol", session, map[string]any{}) //nolint:misspell // API route, a user contract
		secret, _ := enroll["secret"].(string)
		if code, body := call("POST", "/v1/auth/totp/activate", session, map[string]any{"code": totpNow(t, secret)}); code != http.StatusOK {
			t.Fatalf("activate TOTP = %d %v", code, body)
		}
		_, login = call("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": password})
		_, done := call("POST", "/v1/auth/totp/challenge", "", map[string]any{"mfa_token": login["mfa_token"], "code": totpNow(t, secret)})
		session, _ = done["token"].(string)
		if code, body := call("PUT", "/v1/auth/step-up-policy", session, map[string]any{"admin_step_up": "totp"}); code != http.StatusOK {
			t.Fatalf("step-up policy = %d %v", code, body)
		}
		code, body := call("PUT", "/v1/server/address", session, map[string]any{"public_url": "https://olivares.localhost:8443"})
		if code != http.StatusOK || body["restarting"] != true {
			t.Fatalf("PUT /v1/server/address = %d %v, want 200 and a restart", code, body)
		}
	})
	if !errors.Is(err, errSelfRestart) {
		t.Fatalf("the first start ended with %v, want the restart the saved address asked for", err)
	}

	err = serve(func() {
		resp, err := client.Get(base + "/v1/server/ca.crt")
		if err != nil {
			t.Fatal(err)
		}
		ca, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || strings.Contains(string(ca), "PRIVATE KEY") || !bytes.Equal(ca, caBefore) {
			t.Fatalf("GET /v1/server/ca.crt = %d, want the same public CA certificate the first start made:\n%s", resp.StatusCode, ca)
		}
		// A device that installed the first start's CA trusts the server under its new name.
		roots := x509.NewCertPool()
		roots.AppendCertsFromPEM(caBefore)
		leaf, err := served(roots, "olivares.localhost")
		if err != nil {
			t.Fatalf("a browser that trusts the server's CA refuses https://olivares.localhost:8443: %v", err)
		}
		if sha256.Sum256(leaf.Raw) == leafBefore || !slices.Contains(leaf.DNSNames, "olivares.localhost") {
			t.Errorf("the restarted engine serves leaf %v, want a new leaf that names olivares.localhost", leaf.DNSNames)
		}
		// Nothing it serves is outside its CA, so there is nothing to say and nothing to renew.
		code, address := call("GET", "/v1/server/address", session, nil)
		if code != http.StatusOK {
			t.Fatalf("GET /v1/server/address = %d %v", code, address)
		}
		if uncovered, ok := address["ca_uncovered"]; ok {
			t.Errorf("GET /v1/server/address names %v outside the CA, want none", uncovered)
		}
	})
	if err != nil {
		t.Fatalf("the restarted engine: %v", err)
	}
	if after, _ := os.ReadFile(caFile); !bytes.Equal(after, caBefore) {
		t.Error("a stored public URL replaced the local CA; only an administrator does")
	}
}

// totpNow is the authenticator app's side of RFC 6238 for a base32 seed.
func totpNow(t *testing.T, secret string) string {
	t.Helper()
	return totpAt(t, secret, time.Now().Unix()/30)
}

// totpAt is the code of one 30-second step.
func totpAt(t *testing.T, secret string, step int64) string {
	t.Helper()
	seed, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		t.Fatalf("TOTP seed: %v", err)
	}
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(step))
	mac := hmac.New(sha1.New, seed)
	mac.Write(counter[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	code := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", code%1000000)
}

// nextTOTP is the code of the first step after *used, the last step this test gave the server, and records it.
// The server refuses a code from a step at or below the last one it accepted, so a test that signs in more than
// once waits for a new step; the step is read once and its code computed from it, so a 30-second boundary that
// falls between reading the clock and sending the code cannot make the test send a step it did not record.
func nextTOTP(t *testing.T, secret string, used *int64) string {
	t.Helper()
	step := time.Now().Unix() / 30
	for step <= *used {
		time.Sleep(500 * time.Millisecond)
		step = time.Now().Unix() / 30
	}
	*used = step
	return totpAt(t, secret, step)
}
