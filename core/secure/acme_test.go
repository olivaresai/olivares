// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secure

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/go-acme/lego/v4/challenge/dns01"
	legolog "github.com/go-acme/lego/v4/log"
	"github.com/letsencrypt/pebble/v2/ca"
	"github.com/letsencrypt/pebble/v2/db"
	"github.com/letsencrypt/pebble/v2/va"
	"github.com/letsencrypt/pebble/v2/wfe"
	"github.com/miekg/dns"

	"github.com/olivaresai/olivares/core/airgap"
)

// fakeDNS is the company's DNS provider as a test double: Present publishes the TXT record in a
// resolver only the test authority asks, CleanUp removes it, and fail makes the provider refuse.
type fakeDNS struct {
	mu      sync.Mutex
	records map[string][]string
	fail    error
	addr    string
}

func (f *fakeDNS) Present(domain, _, keyAuth string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return f.fail
	}
	info := dns01.GetChallengeInfo(domain, keyAuth)
	f.records[strings.ToLower(info.EffectiveFQDN)] = append(f.records[strings.ToLower(info.EffectiveFQDN)], info.Value)
	return nil
}

func (f *fakeDNS) CleanUp(domain, _, keyAuth string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.records, strings.ToLower(dns01.GetChallengeInfo(domain, keyAuth).EffectiveFQDN))
	return nil
}

func (f *fakeDNS) ServeDNS(w dns.ResponseWriter, r *dns.Msg) {
	m := new(dns.Msg)
	m.SetReply(r)
	f.mu.Lock()
	if r.Opcode == dns.OpcodeUpdate {
		if tsig := r.IsTsig(); tsig == nil || w.TsigStatus() != nil {
			m.Rcode = dns.RcodeRefused
		} else {
			for _, record := range r.Ns {
				name := strings.ToLower(record.Header().Name)
				switch record.Header().Class {
				case dns.ClassANY, dns.ClassNONE:
					delete(f.records, name)
				case dns.ClassINET:
					if txt, ok := record.(*dns.TXT); ok {
						f.records[name] = append(f.records[name], txt.Txt...)
					}
				}
			}
			m.SetTsig(tsig.Hdr.Name, tsig.Algorithm, 300, time.Now().Unix())
		}
	}
	for _, q := range r.Question {
		if q.Qtype == dns.TypeSOA && strings.EqualFold(q.Name, "example.test.") {
			m.Authoritative = true
			m.Answer = append(m.Answer, &dns.SOA{Hdr: dns.RR_Header{Name: q.Name, Rrtype: dns.TypeSOA, Class: dns.ClassINET, Ttl: 1}, Ns: "ns.example.test.", Mbox: "hostmaster.example.test.", Serial: 1})
		}
		if q.Qtype != dns.TypeTXT {
			continue
		}
		for _, v := range f.records[strings.ToLower(q.Name)] {
			m.Answer = append(m.Answer, &dns.TXT{Hdr: dns.RR_Header{Name: q.Name, Rrtype: dns.TypeTXT, Class: dns.ClassINET, Ttl: 1}, Txt: []string{v}})
		}
	}
	f.mu.Unlock()
	_ = w.WriteMsg(m)
}

func startFakeDNS(t *testing.T) *fakeDNS {
	t.Helper()
	return startSignedFakeDNS(t, nil)
}

func startSignedFakeDNS(t *testing.T, keys map[string]string) *fakeDNS {
	t.Helper()
	// The authority asks over TCP, a resolver over UDP: both on the same port.
	pc, ln, err := listenUDPAndTCPOnOnePort(func() (net.PacketConn, error) { return net.ListenPacket("udp", "127.0.0.1:0") })
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeDNS{records: map[string][]string{}, addr: pc.LocalAddr().String()}
	for _, srv := range []*dns.Server{{PacketConn: pc, Handler: f, TsigSecret: keys}, {Listener: ln, Handler: f, TsigSecret: keys}} {
		if keys != nil {
			srv.MsgAcceptFunc = func(h dns.Header) dns.MsgAcceptAction {
				if h.Bits>>15 == 0 && int(h.Bits>>11)&0xf == dns.OpcodeUpdate {
					return dns.MsgAccept
				}
				return dns.DefaultMsgAcceptFunc(h)
			}
		}
		go func() { _ = srv.ActivateAndServe() }()
		t.Cleanup(func() { _ = srv.Shutdown() })
	}
	return f
}

// listenUDPAndTCPOnOnePort binds a UDP port that the kernel picks (udp) and TCP on the same
// number. The kernel picks a UDP port without looking at TCP, and another process may already
// hold TCP on that number: then the pair is let go and asked again, so a port somebody else holds
// is never this test's red («bind: address already in use»).
func listenUDPAndTCPOnOnePort(udp func() (net.PacketConn, error)) (net.PacketConn, net.Listener, error) {
	var last error
	for range 20 {
		pc, err := udp()
		if err != nil {
			return nil, nil, err
		}
		ln, err := net.Listen("tcp", pc.LocalAddr().String())
		if err == nil {
			return pc, ln, nil
		}
		_ = pc.Close()
		if !errors.Is(err, syscall.EADDRINUSE) {
			return nil, nil, err
		}
		last = err
	}
	return nil, nil, fmt.Errorf("no port free on both UDP and TCP after 20 tries: %w", last)
}

// A UDP port whose TCP twin another process holds is not the fake DNS's: the pair moves to a
// port free on both.
func TestFakeDNSPairSkipsAPortWhoseTCPTwinIsHeld(t *testing.T) {
	held, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	tries := 0
	pc, ln, err := listenUDPAndTCPOnOnePort(func() (net.PacketConn, error) {
		tries++
		if tries == 1 {
			// The kernel's first answer: the UDP twin of the TCP port another process holds.
			return net.ListenPacket("udp", held.Addr().String())
		}
		return net.ListenPacket("udp", "127.0.0.1:0")
	})
	if err != nil {
		t.Fatalf("the pair after a held TCP twin: %v", err)
	}
	defer pc.Close()
	defer ln.Close()
	if tries < 2 || pc.LocalAddr().String() == held.Addr().String() || ln.Addr().String() != pc.LocalAddr().String() {
		t.Fatalf("after %d tries the pair is UDP %s and TCP %s, with TCP %s held elsewhere", tries, pc.LocalAddr(), ln.Addr(), held.Addr())
	}
}

// startPebble runs Let's Encrypt's test authority in the process: its DNS-01 checks ask the
// fake provider's resolver. It returns the directory URL, a client that trusts its TLS, and the
// pool of the roots it issues under.
func startPebble(t *testing.T, resolver string) (string, *http.Client, *x509.CertPool) {
	t.Helper()
	t.Setenv("PEBBLE_VA_NOSLEEP", "1")
	t.Setenv("PEBBLE_WFE_NONCEREJECT", "0")
	t.Setenv("PEBBLE_AUTHZREUSE", "0")
	logger := log.New(io.Discard, "", 0)
	store := db.NewMemoryStore()
	authority := ca.New(logger, store, "", "ecdsa", 0, 1, map[string]ca.Profile{"default": {Description: "test", ValidityPeriod: 90 * 24 * 60 * 60}})
	validator := va.New(logger, 0, 0, false, resolver, store)
	front := wfe.New(logger, store, validator, authority, nil, false, false, 0, 0)
	srv := httptest.NewTLSServer(front.Handler())
	t.Cleanup(srv.Close)
	roots := x509.NewCertPool()
	roots.AddCert(authority.GetRootCert(0).Cert)
	return srv.URL + wfe.DirectoryPath, srv.Client(), roots
}

// The server obtains a certificate for its real name by DNS-01 and serves it from the same pair
// an upload uses; 30 days before it ends the next renewal replaces it there; a renewal that fails
// leaves the served certificate as it was (the Community source).
func TestACMERenewsIntoServedPair(t *testing.T) {
	const host = "olivares.example.test"
	dnsProvider := startFakeDNS(t)
	dir, client, roots := startPebble(t, dnsProvider.addr)
	data := t.TempDir()
	certPath, keyPath := filepath.Join(data, "tls.crt"), filepath.Join(data, "tls.key")
	// The server starts on its own authority, as every installation does.
	if _, _, err := EnsureTLSCertForHost(certPath, keyPath, host, false); err != nil {
		t.Fatal(err)
	}
	loader, err := NewCertificateLoader(certPath, keyPath)
	if err != nil {
		t.Fatal(err)
	}
	served := func() *x509.Certificate {
		t.Helper()
		if err := loader.Load(); err != nil {
			t.Fatal(err)
		}
		cert, err := loader.GetCertificate(&tls.ClientHelloInfo{ServerName: host})
		if err != nil {
			t.Fatal(err)
		}
		leaf, err := x509.ParseCertificate(cert.Certificate[0])
		if err != nil {
			t.Fatal(err)
		}
		return leaf
	}
	own := served()
	acme := &ACME{
		Directory: dir, Email: "it@example.test", AccountKeyPath: filepath.Join(data, "acme-account.key"),
		DNS: dnsProvider, HTTPClient: client, Roots: roots, SkipPropagationCheck: true,
	}
	now := time.Now()
	ctx := context.Background()

	// First issuance, as saving the ACME settings asks: it replaces the own leaf.
	if err := acme.IssueInto(ctx, certPath, keyPath, host, time.Now()); err != nil {
		t.Fatalf("first issuance: %v", err)
	}
	first := served()
	if _, err := first.Verify(x509.VerifyOptions{DNSName: host, Roots: roots, Intermediates: intermediatesOf(t, certPath)}); err != nil {
		t.Fatalf("the served certificate does not reach the authority's root for %s: %v", host, err)
	}
	if first.Equal(own) {
		t.Fatal("the own leaf is still served after the issuance")
	}

	// Not due: nothing changes.
	if renewed, err := acme.RenewInto(ctx, certPath, keyPath, host, now); err != nil || renewed {
		t.Fatalf("a renewal 90 days before the end = %v, %v; want nothing to do", renewed, err)
	}

	// A renewal that fails leaves the served certificate as it is. It asks from an account the
	// authority holds no valid authorization for: Pebble still reuses the first issuance's one
	// 1 time in 100 at PEBBLE_AUTHZREUSE=0 (its test is rand.Intn(100) > percent), and lego then
	// never asks the provider, so the renewal would succeed with the provider refusing.
	dnsProvider.fail = errors.New("the provider refused the token")
	refused := *acme
	refused.AccountKeyPath = filepath.Join(data, "acme-account-refused.key")
	due := first.NotAfter.Add(-29 * 24 * time.Hour)
	if renewed, err := refused.RenewInto(ctx, certPath, keyPath, host, due); err == nil || renewed {
		t.Fatalf("a renewal with the provider refusing = %v, %v; want the error", renewed, err)
	}
	if !served().Equal(first) {
		t.Fatal("a failed renewal changed the served certificate")
	}

	// Due, provider working: a new certificate in the same pair, served at the next handshake.
	dnsProvider.fail = nil
	if renewed, err := acme.RenewInto(ctx, certPath, keyPath, host, due); err != nil || !renewed {
		t.Fatalf("a renewal 29 days before the end = %v, %v; want a new certificate", renewed, err)
	}
	if second := served(); second.Equal(first) || second.SerialNumber.Cmp(first.SerialNumber) == 0 {
		t.Fatal("the renewal did not replace the served certificate")
	}

	// Going back to the server's own authority works as after an upload.
	if err := RevertToLocalTLS(certPath, keyPath, host, time.Now()); err != nil {
		t.Fatal(err)
	}
	if !signedByLocalCA(certPath, certPath+".ca") {
		t.Fatal("after the revert the server does not serve its own authority's certificate")
	}
	if _, err := served().Verify(x509.VerifyOptions{DNSName: host, Roots: roots}); err == nil {
		t.Fatal("after the revert the served certificate is still the ACME authority's")
	}
}

// intermediatesOf is every certificate after the first in the PEM file at path.
func intermediatesOf(t *testing.T, path string) *x509.CertPool {
	t.Helper()
	pool := x509.NewCertPool()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; ; i++ {
		var block *pem.Block
		block, raw = pem.Decode(raw)
		if block == nil {
			return pool
		}
		if i == 0 {
			continue
		}
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			t.Fatal(err)
		}
		pool.AddCert(c)
	}
}

func TestUpstreamACMELoggerCannotWriteCredentialsToTheConsole(t *testing.T) {
	const canary = "example-private-dns-key-aba061"
	const child = "OLIVARES_TEST_ACME_UPSTREAM_LOG"
	if os.Getenv(child) == "1" {
		legolog.Warnf("DNS challenge refused: %s", canary)
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestUpstreamACMELoggerCannotWriteCredentialsToTheConsole$")
	cmd.Env = append(os.Environ(), child+"=1")
	output, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(output), "PASS") {
		t.Fatal("the upstream logger fixture did not complete")
	}
	if strings.Contains(string(output), canary) {
		t.Fatal("the upstream DNS logger wrote a credential to the process output")
	}
}

func TestProviderFieldsRenewAgainstSignedDNS(t *testing.T) {
	const key = "renewal.example.test."
	const secret = "ZXhhbXBsZS10ZXN0LWNyZWRlbnRpYWw="
	resolver := startSignedFakeDNS(t, map[string]string{key: secret})
	fields := map[string]string{"DNSUPDATE_NAMESERVER": resolver.addr, "DNSUPDATE_TSIG_KEY": key, "DNSUPDATE_TSIG_SECRET": secret, "DNSUPDATE_TSIG_ALGORITHM": "hmac-sha256"}
	provider, err := BuildACMEDNSProvider("rfc2136", fields)
	if err != nil {
		t.Fatal(err)
	}
	directory, client, roots := startPebble(t, resolver.addr)
	dir := t.TempDir()
	acme := ACME{Directory: directory, Email: "it@example.test", AccountKeyPath: filepath.Join(dir, "account.key"), DNS: provider, HTTPClient: client, Roots: roots, SkipPropagationCheck: true}
	cert, keyPath := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	const host = "signed.example.test"
	if err := acme.IssueInto(t.Context(), cert, keyPath, host, time.Now()); err != nil {
		t.Fatal(err)
	}
	first, err := readLeaf(cert)
	if err != nil {
		t.Fatal(err)
	}
	if renewed, err := acme.RenewInto(t.Context(), cert, keyPath, host, first.NotAfter.Add(-24*time.Hour)); err != nil || !renewed {
		t.Fatalf("renewal=%v, error=%v", renewed, err)
	}
	second, err := readLeaf(cert)
	if err != nil {
		t.Fatal(err)
	}
	if second.Equal(first) {
		t.Fatal("renewal kept the previous certificate")
	}
	if _, err := second.Verify(x509.VerifyOptions{DNSName: host, Roots: roots, Intermediates: intermediatesOf(t, cert)}); err != nil {
		t.Fatal(err)
	}
}

func TestStoredDNSCredentialsRefuseWireDumps(t *testing.T) {
	t.Setenv("LEGO_DEBUG_DNS_API_HTTP_CLIENT", "true")
	const canary = "dns-credential-canary"
	provider, err := ACMEDNSProvider("cloudflare", canary)
	if provider != nil || err == nil || strings.Contains(err.Error(), canary) {
		t.Fatal("a stored DNS credential was handed to a transport that logs request bodies and headers")
	}
}

// The certificate library brings an HTTP client of its own: in air-gap mode it asks no directory
// outside the operator's list.
func TestAirgapHoldsForTheCertificateDirectory(t *testing.T) {
	t.Setenv(airgap.EnvAirgap, "1")
	acme := &ACME{Directory: "https://192.0.2.10/directory", Email: "it@example.test", AccountKeyPath: filepath.Join(t.TempDir(), "account.key"), DNS: &fakeDNS{}}
	if _, err := acme.Obtain(t.Context(), "console.example.test", time.Now()); !errors.Is(err, airgap.ErrAirgapEgressBlocked) {
		t.Fatalf("a directory outside = %v, want ErrAirgapEgressBlocked", err)
	}
}
