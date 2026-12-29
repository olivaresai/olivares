// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/stepup"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
)

// An install from before the local CA was limited to this server's name keeps serving with that CA:
// nobody is made to trust again on their own. server-info and Settings say it is not limited, and an
// administrator past the step-up replaces it: the next start serves a CA limited to this server.
func TestAnOlderLocalCAIsReplacedOnlyWhenAnAdministratorAsks(t *testing.T) {
	t.Setenv(publicURLEnv, "")
	prepareCompositionTestBoot(t)
	dir := t.TempDir()
	caFile, caKeyFile := filepath.Join(dir, "tls.crt.ca"), filepath.Join(dir, "tls.key.ca")
	writeUnlimitedCA(t, caFile, caKeyFile)
	legacy, err := os.ReadFile(caFile)
	if err != nil {
		t.Fatal(err)
	}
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
		code, text := stepup.Send(t, client, req)
		out := map[string]any{}
		_ = json.Unmarshal(text, &out)
		return code, out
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
	const email, password = "it@olivares.test", "a-long-first-admin-passphrase"
	var secret string
	var usedPeriod int64
	// A TOTP code is accepted once: ask for the second factor once per start, in a new period.
	stepUpSession := func() string {
		code := nextTOTP(t, secret, &usedPeriod)
		status, login := call("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": password})
		if status != http.StatusOK {
			t.Fatalf("sign-in = %d %v", status, login)
		}
		status, done := call("POST", "/v1/auth/totp/challenge", "", map[string]any{"mfa_token": login["mfa_token"], "code": code})
		session, _ := done["token"].(string)
		if status != http.StatusOK || session == "" {
			t.Fatalf("second factor = %d %v, want 200 and a session token", status, done)
		}
		return session
	}

	err = serve(func() {
		if code, body := call("POST", "/v1/setup", "", map[string]any{"token": <-tokens, "email": email, "password": password}); code/100 != 2 {
			t.Fatalf("setup = %d %v", code, body)
		}
		_, login := call("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": password})
		session, _ := login["token"].(string)
		_, enroll := call("POST", "/v1/auth/totp/enrol", session, map[string]any{}) //nolint:misspell // API route, a user contract
		secret, _ = enroll["secret"].(string)
		if code, body := call("POST", "/v1/auth/totp/activate", session, map[string]any{"code": nextTOTP(t, secret, &usedPeriod)}); code != http.StatusOK {
			t.Fatalf("activate TOTP = %d %v", code, body)
		}
		session = stepUpSession()
		if code, body := call("PUT", "/v1/auth/step-up-policy", session, map[string]any{"admin_step_up": "totp"}); code != http.StatusOK {
			t.Fatalf("step-up policy = %d %v", code, body)
		}
		// The older CA keeps serving: nothing replaced it on its own, and the server says it is not limited.
		if after, _ := os.ReadFile(caFile); !bytes.Equal(after, legacy) {
			t.Fatal("the start replaced an older local CA without being asked")
		}
		if _, info := call("GET", "/v1/server-info", "", nil); info["ca_fingerprint_sha256"] == nil || info["ca_limited_to"] != nil {
			t.Fatalf("server-info = %v, want a CA fingerprint and no ca_limited_to", info)
		}
		if _, state := call("GET", "/v1/server/address", session, nil); state["ca_replaceable"] != true {
			t.Fatalf("GET /v1/server/address = %v, want ca_replaceable", state)
		}
		code, body := call("POST", "/v1/server/ca/replace", session, nil)
		if code != http.StatusOK || body["restarting"] != true {
			t.Fatalf("POST /v1/server/ca/replace = %d %v, want 200 and a restart", code, body)
		}
	})
	if !errors.Is(err, errSelfRestart) {
		t.Fatalf("the first start ended with %v, want the restart the replacement asked for", err)
	}

	var limited, serverKey []byte // the authority and the key the last start replaces
	err = serve(func() {
		if after, _ := os.ReadFile(caFile); bytes.Equal(after, legacy) {
			t.Fatal("the restart kept the older local CA")
		}
		_, info := call("GET", "/v1/server-info", "", nil)
		if names, _ := info["ca_limited_to"].([]any); names == nil {
			t.Fatalf("server-info = %v, want ca_limited_to", info)
		}
		session := stepUpSession()
		if _, state := call("GET", "/v1/server/address", session, nil); state["ca_replaceable"] != false {
			t.Errorf("GET /v1/server/address = %v, want nothing left to replace", state)
		}
		// The ledger holds the request and the replacement (the files are not touched before the first is committed).
		code, events := call("GET", "/v1/audit/system?limit=200", session, nil)
		raw, _ := json.Marshal(events)
		asked, done := bytes.Index(raw, []byte("server.ca.replace.requested")), bytes.Index(raw, []byte("server.ca.replaced"))
		if code != http.StatusOK || asked < 0 || done < 0 {
			t.Errorf("GET /v1/audit/system = %d, want both server.ca.replace.requested and server.ca.replaced: %s", code, raw)
		}
		if code, body := call("POST", "/v1/server/ca/replace", session, nil); code != http.StatusConflict {
			t.Errorf("replacing a limited CA = %d %v, want 409", code, body)
		}
		// The new CA vouches for loopback and the old one's key no longer signs what is served.
		resp, err := client.Get(base + "/v1/server/ca.crt")
		if err != nil {
			t.Fatal(err)
		}
		ca, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		roots := x509.NewCertPool()
		roots.AppendCertsFromPEM(ca)
		conn, err := tls.Dial("tcp", opts.listen, &tls.Config{RootCAs: roots, ServerName: "localhost", MinVersion: tls.VersionTLS12})
		if err != nil {
			t.Fatalf("the replacement CA does not vouch for the server: %v", err)
		}
		conn.Close()

		// Only an explicit request with a reason replaces a limited authority: any other body is
		// answered as a call without one.
		for _, body := range []any{map[string]any{}, map[string]any{"new_authority": false}, map[string]any{"new_authority": "yes"}, "new_authority"} {
			if code, answer := call("POST", "/v1/server/ca/replace", session, body); code != http.StatusConflict {
				t.Errorf("replacing a limited CA with the body %v = %d %v, want 409", body, code, answer)
			}
		}
		if code, body := call("POST", "/v1/server/ca/replace", session, map[string]any{"new_authority": true, "reason": " "}); code != http.StatusBadRequest {
			t.Errorf("a new authority without a reason = %d %v, want 400", code, body)
		}
		if after, _ := os.ReadFile(caFile); !bytes.Equal(after, ca) {
			t.Fatal("a refused request replaced the authority")
		}
		limited = ca
		if serverKey, err = os.ReadFile(filepath.Join(dir, "tls.key")); err != nil {
			t.Fatal(err)
		}
		code, answer := call("POST", "/v1/server/ca/replace", session, map[string]any{"new_authority": true, "reason": "the key may have been read"})
		if code != http.StatusOK || answer["restarting"] != true {
			t.Fatalf("a new authority = %d %v, want 200 and a restart", code, answer)
		}
	})
	if !errors.Is(err, errSelfRestart) {
		t.Fatalf("the restarted engine ended with %v, want the restart the new authority asked for", err)
	}
	err = serve(func() {
		now, _ := os.ReadFile(caFile)
		if key, _ := os.ReadFile(filepath.Join(dir, "tls.key")); bytes.Equal(key, serverKey) || bytes.Equal(now, limited) {
			t.Fatal("the restart kept the authority or the server's key")
		}
		if _, info := call("GET", "/v1/server-info", "", nil); info["ca_limited_to"] == nil {
			t.Errorf("server-info = %v, want ca_limited_to", info)
		}
		for _, authority := range []struct {
			name   string
			pem    []byte
			serves bool
		}{{"the new authority", now, true}, {"the old authority", limited, false}} {
			roots := x509.NewCertPool()
			roots.AppendCertsFromPEM(authority.pem)
			conn, err := tls.Dial("tcp", opts.listen, &tls.Config{RootCAs: roots, ServerName: "localhost", MinVersion: tls.VersionTLS12})
			if err == nil {
				conn.Close()
			}
			if (err == nil) != authority.serves {
				t.Errorf("a device that trusts only %s: %v, want it to reach the server %v", authority.name, err, authority.serves)
			}
		}
	})
	if err != nil {
		t.Fatalf("the engine with the new authority: %v", err)
	}
	// The list of the record leaves the reason out; the record keeps it in the request and in the
	// replacement.
	prepareCompositionTestBoot(t)
	eng, err := drBoot(t.Context(), drFlags{dataDir: dir, engineKind: "sqlite"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Close() }()
	var reasons []string
	if err := eng.store.View(t.Context(), model.SystemTenantID, func(sc store.Scope) error {
		walker, ok := sc.Audit().(store.CanonicalWalker)
		if !ok {
			return errors.New("the record does not give its stored meta")
		}
		return walker.WalkCanonical(t.Context(), 1, func(ev model.AuditEvent, meta string, _ []byte) error {
			if strings.Contains(meta, "the key may have been read") {
				reasons = append(reasons, ev.Action)
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(reasons, " "), "server.ca.replace.requested server.ca.replaced"; got != want {
		t.Errorf("the record keeps the reason in %q, want %q", got, want)
	}
}

// writeUnlimitedCA writes a local CA the way versions before the name limit did: no NameConstraints.
func writeUnlimitedCA(t *testing.T, certPath, keyPath string) {
	t.Helper()
	keyPEM, err := secure.NewTLSKeyPEM()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(keyPEM)
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	signer, ok := parsed.(crypto.Signer)
	if !ok {
		t.Fatalf("key %T cannot sign", parsed)
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 100))
	now := time.Now()
	tpl := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{Organization: []string{"Olivares AI"}, CommonName: "Olivares AI local CA"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(10, 0, 0), BasicConstraintsValid: true, IsCA: true, MaxPathLenZero: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, signer.Public(), signer)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeLoopbackOnlyCA writes a local CA limited to localhost and loopback, as a limited one made for an
// address the server no longer has.
func writeLoopbackOnlyCA(t *testing.T, certPath, keyPath string) {
	t.Helper()
	keyPEM, err := secure.NewTLSKeyPEM()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(keyPEM)
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	signer, ok := parsed.(crypto.Signer)
	if !ok {
		t.Fatalf("key %T cannot sign", parsed)
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 100))
	now := time.Now()
	tpl := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{Organization: []string{"Olivares AI"}, CommonName: "Olivares AI local CA"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(10, 0, 0), BasicConstraintsValid: true, IsCA: true, MaxPathLenZero: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign, PermittedDNSDomainsCritical: true, PermittedDNSDomains: []string{"localhost"},
		PermittedIPRanges: []*net.IPNet{{IP: net.IPv4(127, 0, 0, 1).To4(), Mask: net.CIDRMask(32, 32)}, {IP: net.IPv6loopback, Mask: net.CIDRMask(128, 128)}}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, signer.Public(), signer)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		t.Fatal(err)
	}
}

// An address change that no longer fits the limited authority never replaces it at start: every
// device trusts it, and a new one would make every device trust the server again without anyone
// asking. The start keeps it byte for byte and audits no rotation; the server address read says
// the authority can be renewed, and only an administrator's request does it.
func TestAnAddressOutsideTheLocalCAKeepsItUntilAnAdministratorRenewsIt(t *testing.T) {
	// Declared: an address the authority does not cover. Not declared (R3, 65b3fcb3): the machine's
	// names and LAN addresses the authority does not permit, as after a DHCP change; the
	// replacement answered 409 there, so nothing in the product could bring the address back.
	for _, declared := range []string{"https://192.0.2.7:8443", ""} {
		t.Run("declared="+declared, func(t *testing.T) {
			prepareCompositionTestBoot(t)
			dir := t.TempDir()
			caFile, caKeyFile := filepath.Join(dir, "tls.crt.ca"), filepath.Join(dir, "tls.key.ca")
			writeLoopbackOnlyCA(t, caFile, caKeyFile)
			before, err := os.ReadFile(caFile)
			if err != nil {
				t.Fatal(err)
			}
			opts := serveOptions{dataDir: dir, engine: "sqlite"}
			holdLoopbackListeners(t, &opts)
			t.Setenv(publicURLEnv, declared)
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
				code, text := stepup.Send(t, client, req)
				out := map[string]any{}
				_ = json.Unmarshal(text, &out)
				return code, out
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- runEngine(ctx, io.Discard, opts, announce) }()
			for ready := false; !ready; {
				select {
				case err := <-done:
					t.Fatalf("the engine ended before it served: %v", err)
				case <-time.After(50 * time.Millisecond):
					if resp, err := client.Get(base + "/healthz"); err == nil {
						resp.Body.Close()
						ready = true
					}
				}
			}
			const email, password = "it@olivares.test", "a-long-first-admin-passphrase"
			if code, body := call("POST", "/v1/setup", "", map[string]any{"token": <-tokens, "email": email, "password": password}); code/100 != 2 {
				t.Fatalf("setup = %d %v", code, body)
			}
			_, login := call("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": password})
			session, _ := login["token"].(string)
			if after, _ := os.ReadFile(caFile); !bytes.Equal(after, before) {
				t.Fatal("the start replaced the authority every device trusts")
			}
			_, state := call("GET", "/v1/server/address", session, nil)
			if state["ca_rotated_at"] != nil || state["ca_replaceable"] != true {
				t.Errorf("GET /v1/server/address = %v, want no rotation and ca_replaceable", state)
			}
			code, events := call("GET", "/v1/audit/system?limit=200", session, nil)
			raw, _ := json.Marshal(events)
			if code != http.StatusOK || bytes.Contains(raw, []byte("server.ca.rotated")) {
				t.Errorf("GET /v1/audit/system = %d, want no server.ca.rotated: %s", code, raw)
			}
			// The one explicit act that renews it: an administrator's request, audited, then a restart.
			if code, body := call("POST", "/v1/server/ca/replace", session, nil); code != http.StatusOK || body["restarting"] != true {
				t.Errorf("POST /v1/server/ca/replace = %d %v, want 200 and a restart", code, body)
			}
			cancel()
			<-done
			if declared == "" && (state["ca_uncovered"] == nil) {
				t.Errorf("GET /v1/server/address = %v, want ca_uncovered naming what the authority does not permit", state)
			}
		})
	}
}

// A start that died between appending the rotation's audit event and marking the record recorded
// must not audit it again: the event is keyed by the hash of the authority it is about.
func TestTheRotationAuditIsNotRepeatedAfterACrashBeforeTheMark(t *testing.T) {
	h := newHarness(t)
	dir := t.TempDir()
	cert := filepath.Join(dir, "tls.crt")
	writeLoopbackOnlyCA(t, cert+".ca", filepath.Join(dir, "tls.key.ca"))
	block, _ := pem.Decode(mustRead(t, cert+".ca"))
	sum := sha256.Sum256(block.Bytes)
	record, _ := json.Marshal(map[string]any{"at": time.Now().UTC(), "names": []string{"192.0.2.7"}, "ca_sha256": hex.EncodeToString(sum[:]), "recorded": false})
	if err := os.WriteFile(cert+".ca.rotated", record, 0o600); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	for i := 0; i < 2; i++ {
		if err := recordCARotation(t.Context(), h.st, log, cert); err != nil {
			t.Fatal(err)
		}
		// The crash: the mark did not happen.
		if err := os.WriteFile(cert+".ca.rotated", record, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	count := 0
	if err := h.st.View(t.Context(), model.SystemTenantID, func(sc store.Scope) error {
		return sc.Audit().Walk(t.Context(), 1, func(e model.AuditEvent) error {
			if e.Action == "server.ca.rotated" {
				count++
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("server.ca.rotated was audited %d times, want once", count)
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
