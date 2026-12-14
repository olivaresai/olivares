// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/stepup"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secure"
)

// Settings › Server address on a server that serves its own authority (J1: «the server's own
// authority, installed once per machine from a page the server offers»). After the address is
// saved and the engine restarts, a machine that trusts the authority the server offers
// (/v1/server/ca.crt) verifies the server by the saved address, by its LAN address and by its own
// name: the certificate never loses the names it covered. An address the authority covers keeps
// it byte for byte. An address it does not cover makes the new authority the confirmation
// announces, at the administrator's save and never at a start; the new authority is limited to
// exactly the certificate's names and addresses, and the ledger says who asked, with the old and
// new authority's fingerprints.
func TestSettingTheServerAddressKeepsTheOfferedAuthorityVouchingByNameAndLANAddress(t *testing.T) {
	t.Setenv(publicURLEnv, "")
	prepareCompositionTestBoot(t)
	lan := firstLANAddress()
	if !lan.IsValid() {
		t.Skip("this host has no LAN address: the certificate's LAN names cannot be measured here")
	}
	host, _ := os.Hostname()
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "" || host == "localhost" {
		t.Skip("this host has no name of its own: the certificate's machine names cannot be measured here")
	}
	const uncovered = "olivares.example.test" // .test is never this machine's name, nor in its authority

	dir := t.TempDir()
	caFile := filepath.Join(dir, "tls.crt.ca")
	opts := serveOptions{dataDir: dir, engine: "sqlite"}
	holdLoopbackListeners(t, &opts)
	_, port, err := net.SplitHostPort(opts.listen)
	if err != nil {
		t.Fatal(err)
	}
	tokens := make(chan string, 1)
	var running *engine
	announce := func(ctx context.Context, _ io.Writer, eng *engine, addr consoleAddress) error {
		running = eng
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
	// A TOTP code is accepted once: each step-up sends the code of a period after the last one sent, and records
	// that code's own period (nextTOTP). Recording the period before the sign-in and computing the code after it
	// sent one period's code twice when the sign-in crossed a period's end (root-b, 2026-12-08: 401).
	stepUpSession := func() string {
		code := nextTOTP(t, secret, &usedPeriod)
		_, login := call("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": password})
		_, done := call("POST", "/v1/auth/totp/challenge", "", map[string]any{"mfa_token": login["mfa_token"], "code": code})
		session, _ := done["token"].(string)
		return session
	}
	// offered is the authority the server offers for machines to trust, as /trust downloads it.
	offered := func() (*x509.CertPool, *x509.Certificate) {
		t.Helper()
		resp, err := client.Get(base + "/v1/server/ca.crt")
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		block, _ := pem.Decode(data)
		if resp.StatusCode != http.StatusOK || block == nil {
			t.Fatalf("GET /v1/server/ca.crt = %d, want the server's own authority", resp.StatusCode)
		}
		ca, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			t.Fatal(err)
		}
		roots := x509.NewCertPool()
		roots.AddCert(ca)
		return roots, ca
	}
	// vouches says whether a machine that trusts roots verifies the server as name.
	vouches := func(roots *x509.CertPool, name string) error {
		conn, err := tls.Dial("tcp", opts.listen, &tls.Config{RootCAs: roots, ServerName: name, MinVersion: tls.VersionTLS12})
		if err == nil {
			conn.Close()
		}
		return err
	}
	// saveAddress saves an address the server restarts for. Its call goes through stepup.Send: a step-up gate that cannot
	// read the step-up policy within its bound answers 503 policy_unavailable, which a -race engine met
	// (a loaded host, 2026-12-11), and that answer, and only it, is sent again after its Retry-After.
	saveAddress := func(session, address string) map[string]any {
		t.Helper()
		code, state := call("PUT", "/v1/server/address", session, map[string]any{"public_url": address})
		if code != http.StatusOK || state["restarting"] != true {
			t.Fatalf("PUT /v1/server/address %s = %d %v, want 200 and a restart", address, code, state)
		}
		return state
	}

	// First start: setup, a second factor and the step-up the address needs; the server's own
	// authority, made for this machine's names, covers its LAN address. Save the LAN address.
	err = serve(func() {
		if code, body := call("POST", "/v1/setup", "", map[string]any{"token": <-tokens, "email": email, "password": password}); code/100 != 2 {
			t.Fatalf("setup = %d %v", code, body)
		}
		_, login := call("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": password})
		session, _ := login["token"].(string)
		_, enrollment := call("POST", "/v1/auth/totp/enrol", session, map[string]any{}) //nolint:misspell // the route is the API contract
		secret, _ = enrollment["secret"].(string)
		if code, body := call("POST", "/v1/auth/totp/activate", session, map[string]any{"code": totpNow(t, secret)}); code != http.StatusOK {
			t.Fatalf("activate TOTP = %d %v", code, body)
		}
		session = stepUpSession()
		if code, body := call("PUT", "/v1/auth/step-up-policy", session, map[string]any{"admin_step_up": "totp"}); code != http.StatusOK {
			t.Fatalf("step-up policy = %d %v", code, body)
		}
		if state := saveAddress(session, "https://"+net.JoinHostPort(lan.String(), port)); state["ca_replaced"] == true {
			t.Errorf("an address the authority covers replaced it: %v", state)
		}
	})
	if !errors.Is(err, errSelfRestart) {
		t.Fatalf("the first start ended with %v, want the restart the address asked for", err)
	}
	authority, err := os.ReadFile(caFile)
	if err != nil {
		t.Fatal(err)
	}

	// Second start, at the LAN address: the same authority, and a certificate it vouches for at
	// that address and at every name the machine had. Then save a name the authority does not cover.
	var oldFingerprint string
	err = serve(func() {
		if after, _ := os.ReadFile(caFile); !bytes.Equal(after, authority) {
			t.Error("saving an address the authority covers changed the authority")
		}
		roots, _ := offered()
		for _, name := range []string{lan.String(), host, "localhost", "127.0.0.1"} {
			if err := vouches(roots, name); err != nil {
				t.Errorf("at the saved LAN address, a machine that trusts the offered authority cannot verify %s: %v", name, err)
			}
		}
		_, info := call("GET", "/v1/server-info", "", nil)
		oldFingerprint, _ = info["ca_fingerprint_sha256"].(string)
		state := saveAddress(stepUpSession(), "https://"+uncovered+":"+port)
		if state["ca_replaced"] != true {
			t.Errorf("saving %s, which the authority does not cover, made no new authority: %v", uncovered, state)
		}
	})
	if !errors.Is(err, errSelfRestart) {
		t.Fatalf("the second start ended with %v, want the restart the address asked for", err)
	}

	// Third start, at the new name: the new authority the save made, offered for machines to trust
	// once, vouching for the new name, the LAN address and the machine's names, and limited to
	// exactly the certificate's names and addresses.
	err = serve(func() {
		if after, _ := os.ReadFile(caFile); bytes.Equal(after, authority) {
			t.Error("the authority that does not cover the saved name is still the one served")
		}
		roots, ca := offered()
		for _, name := range []string{uncovered, lan.String(), host, "localhost"} {
			if err := vouches(roots, name); err != nil {
				t.Errorf("at %s, a machine that trusts the new offered authority cannot verify %s: %v", uncovered, name, err)
			}
		}
		conn, err := tls.Dial("tcp", opts.listen, &tls.Config{InsecureSkipVerify: true, ServerName: uncovered}) //nolint:gosec // reads the served chain
		if err != nil {
			t.Fatal(err)
		}
		leaf := conn.ConnectionState().PeerCertificates[0]
		conn.Close()
		wantDNS := slices.Sorted(slices.Values(leaf.DNSNames))
		if gotDNS := slices.Sorted(slices.Values(ca.PermittedDNSDomains)); !slices.Equal(gotDNS, wantDNS) {
			t.Errorf("the new authority permits the names %v, want exactly the certificate's %v", gotDNS, wantDNS)
		}
		var wantIPs, gotIPs []string
		for _, ip := range leaf.IPAddresses {
			wantIPs = append(wantIPs, ip.String())
		}
		for _, r := range ca.PermittedIPRanges {
			if ones, bits := r.Mask.Size(); ones != bits {
				t.Errorf("the new authority permits the range %s, want single addresses", r)
			}
			gotIPs = append(gotIPs, r.IP.String())
		}
		slices.Sort(wantIPs)
		slices.Sort(gotIPs)
		if !slices.Equal(gotIPs, wantIPs) {
			t.Errorf("the new authority permits the addresses %v, want exactly the certificate's %v", gotIPs, wantIPs)
		}
		session := stepUpSession()
		if _, state := call("GET", "/v1/server/address", session, nil); state["ca_rotated_at"] == nil || state["ca_uncovered"] != nil {
			t.Errorf("GET /v1/server/address = %v, want the replacement noted and no name left uncovered", state)
		}
		_, info := call("GET", "/v1/server-info", "", nil)
		newFingerprint, _ := info["ca_fingerprint_sha256"].(string)
		// The ledger says who asked, and which authority replaced which; never key material.
		events := map[string]canonicalLedgerEvent{}
		for _, e := range canonicalLedgerEventsFrom(t, running.store, model.SystemTenantID, 1) {
			if strings.HasPrefix(e.event.Action, "server.ca.") {
				events[e.event.Action] = e
			}
		}
		for _, action := range []string{"server.ca.replace.requested", "server.ca.replaced"} {
			e, ok := events[action]
			if !ok {
				t.Errorf("the ledger holds no %s", action)
				continue
			}
			if e.event.ActorKind == model.ActorSystem || e.event.Actor == "" {
				t.Errorf("%s names no administrator: actor %q (%s)", action, e.event.Actor, e.event.ActorKind)
			}
			if e.meta["old_ca_sha256"] != oldFingerprint || oldFingerprint == "" {
				t.Errorf("%s: old_ca_sha256 = %v, want %q", action, e.meta["old_ca_sha256"], oldFingerprint)
			}
			for key, value := range e.meta {
				if s, ok := value.(string); ok && strings.Contains(s, "PRIVATE KEY") {
					t.Errorf("%s carries key material in %s", action, key)
				}
			}
		}
		if e := events["server.ca.replaced"]; e.meta["new_ca_sha256"] != newFingerprint || newFingerprint == oldFingerprint {
			t.Errorf("server.ca.replaced: new_ca_sha256 = %v, want %q (the authority served now)", e.meta["new_ca_sha256"], newFingerprint)
		}
		if _, ok := events["server.ca.rotated"]; ok {
			t.Error("the administrator's replacement was audited again as one the server made on its own")
		}
	})
	if err != nil {
		t.Fatalf("the third start: %v", err)
	}
}

// firstLANAddress is the first LAN address this host serves on, IPv4 first, as the certificate
// lists them.
func firstLANAddress() netip.Addr {
	if addrs := secure.LocalLANAddresses(); len(addrs) > 0 {
		return addrs[0]
	}
	return netip.Addr{}
}
