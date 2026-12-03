// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/driverfacts"
)

// fakeVendor stands in for a vendor's servers: one TLS listener whose certificate, from
// a test authority, names every host of the vendor, and that counts the requests each
// host name receives.
type fakeVendor struct {
	*httptest.Server
	authority *x509.Certificate
	mu        sync.Mutex
	hits      map[string]int
}

func newFakeVendor(t *testing.T, hosts []string) *fakeVendor {
	t.Helper()
	f := &fakeVendor{hits: map[string]int{}}
	f.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.hits[r.Host]++
		f.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Vendor test authority"},
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	if f.authority, err = x509.ParseCertificate(caDER); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, h := range hosts {
		u, err := url.Parse(h)
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, u.Hostname())
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: names[0]}, DNSNames: names,
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, leaf, f.authority, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	f.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	f.StartTLS()
	t.Cleanup(f.Close)
	return f
}

func (f *fakeVendor) hit(host string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits[host]
}

// dev row 7.5b, against a fake vendor endpoint: the policy a session on Claude
// Code's, Codex's or Gemini CLI's own sign-in is launched with (VendorPolicy over the
// tool's SessionHosts) passes each of the vendor's hosts, at a public address. Any other
// host is for the organization's network to decide (open_network_secret_test.go). The
// vendor's names resolve, through the proxy's own
// pinning, to a public address the test carries to the fake.
func TestOwnLoginVendorHostsPass(t *testing.T) {
	tools := 0
	for _, facts := range driverfacts.All() {
		if len(facts.SessionHosts) == 0 {
			continue
		}
		tools++
		t.Run(facts.Key, func(t *testing.T) {
			vendor := newFakeVendor(t, facts.SessionHosts)
			names, carried := hostResolver{}, map[string]string{}
			for i, h := range facts.SessionHosts {
				u, _ := url.Parse(h)
				ip := net.IPv4(93, 184, 216, byte(10+i))
				names[u.Hostname()] = ip
				carried[net.JoinHostPort(ip.String(), "443")] = vendor.Listener.Addr().String()
			}
			policy := *VendorPolicy(facts.SessionHosts)
			p := startSecretProxy(t, policy, names, carried, vendor.authority)
			for _, h := range facts.SessionHosts {
				u, _ := url.Parse(h)
				if status, _, _ := sessionRequest(t, p, http.MethodGet, h+"/session-check", nil); status != http.StatusOK || vendor.hit(u.Hostname()) != 1 {
					t.Fatalf("%s: status %d, hits %d; the vendor's host must pass", h, status, vendor.hit(u.Hostname()))
				}
			}
		})
	}
	if tools != 3 {
		t.Fatalf("%d tools list their own sign-in's hosts, want Claude Code, Codex and Gemini CLI", tools)
	}
}

// A vendor's host that resolves to an address of the organization's network refuses
// the launch by name: the vendor's names are public, and the proxy's allowed
// addresses are global to the session.
func TestOwnLoginVendorHostAtAReservedAddressRefusesTheLaunch(t *testing.T) {
	facts, _ := driverfacts.Lookup("claude")
	ds, err := destinations(*VendorPolicy(facts.SessionHosts))
	if err != nil {
		t.Fatal(err)
	}
	names := hostResolver{"api.anthropic.com": net.ParseIP("10.0.0.5"), "claude.ai": net.ParseIP("93.184.216.10"), "platform.claude.com": net.ParseIP("93.184.216.11")}
	if p, err := startProxyWithResolver(t.Context(), ds, names); err == nil {
		p.close()
		t.Fatal("the session started with its vendor's API at a private address")
	}
}
