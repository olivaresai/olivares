// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"testing"

	"github.com/olivaresai/olivares/modules/sessions"
)

// The address rule of a provider record's connections, on the concrete address: a person's own
// record reaches public addresses only; internal addresses are for an administrator's record of
// a model server on the organization's network; a call priced as local reaches only a local
// address; no record reaches a cloud's metadata service. Every refusal names its rule.
func TestProviderDialRuleDecidesEachAddress(t *testing.T) {
	saved := serverAddress
	t.Cleanup(func() { serverAddress = saved })
	own := netip.MustParseAddr("203.0.113.40")
	serverAddress = func(ip netip.Addr) bool { return ip == own }

	owned := sessions.ProviderReach{Owned: true}
	vendor := sessions.ProviderReach{}
	inside := sessions.ProviderReach{Internal: true}
	for _, tc := range []struct {
		name string
		rule providerDialRule
		ip   string
		want string
	}{
		{"a person's record to a public address", providerDialRule{reach: owned}, "8.8.8.8", ""},
		{"a person's record to loopback", providerDialRule{reach: owned}, "127.0.0.1", providerDialOwned},
		{"a person's record to IPv6 loopback", providerDialRule{reach: owned}, "::1", providerDialOwned},
		{"a person's record to a private address", providerDialRule{reach: owned}, "10.1.2.3", providerDialOwned},
		{"a person's record to a mapped private address", providerDialRule{reach: owned}, "::ffff:192.168.1.9", providerDialOwned},
		{"a person's record to the metadata service", providerDialRule{reach: owned}, "169.254.169.254", providerDialCloud},
		{"a person's record to this server's own address", providerDialRule{reach: owned}, own.String(), providerDialOwned},
		{"a vendor's record to a private address", providerDialRule{reach: vendor}, "172.16.0.9", providerDialVendor},
		{"a vendor's record to a public address", providerDialRule{reach: vendor}, "1.1.1.1", ""},
		{"an administrator's model server on the network", providerDialRule{reach: inside}, "10.0.0.5", ""},
		{"an administrator's model server on loopback", providerDialRule{reach: inside}, "127.0.0.1", ""},
		{"an administrator's record to the metadata service", providerDialRule{reach: inside}, "169.254.169.254", providerDialCloud},
		{"an administrator's record to its mapped form", providerDialRule{reach: inside}, "::ffff:169.254.169.254", providerDialCloud},
		{"an administrator's record to one in the shared range", providerDialRule{reach: inside}, "100.96.0.96", providerDialCloud},
		{"an administrator's record to a public one", providerDialRule{reach: inside}, "168.63.129.16", providerDialCloud},
		{"a vendor's record to a public one", providerDialRule{reach: vendor}, "168.63.129.16", providerDialCloud},
		{"a call priced as local to a private one", providerDialRule{reach: inside, local: true}, "fd00:ec2::254", providerDialCloud},
		{"a call priced as local to a private address", providerDialRule{reach: inside, local: true}, "192.168.1.20", ""},
		{"a call priced as local to a public address", providerDialRule{reach: inside, local: true}, "8.8.4.4", providerDialLocal},
		{"a call priced as local to link-local", providerDialRule{reach: inside, local: true}, "169.254.10.10", providerDialLocal},
		{"a person's call priced as local to loopback", providerDialRule{reach: owned, local: true}, "127.0.0.1", providerDialOwned},
	} {
		err := tc.rule.check(netip.MustParseAddr(tc.ip))
		var refused *providerDialRefusal
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: refused: %v", tc.name, err)
		case tc.want != "" && (!errors.As(err, &refused) || refused.rule != tc.want):
			t.Errorf("%s: got %v, want the rule %q", tc.name, err, tc.want)
		}
	}
}

// The rule holds on the connection itself: the client refuses to dial an address its rule
// does not allow, and connects where it does; through a proxy the endpoint's addresses are
// decided before the request leaves.
func TestProviderClientRefusesAtTheDial(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	t.Cleanup(srv.Close)

	_, err := newProviderClient(providerProbeTimeout, providerDialRule{reach: sessions.ProviderReach{Owned: true}}).Get(srv.URL)
	var refused *providerDialRefusal
	if !errors.As(err, &refused) || refused.rule != providerDialOwned {
		t.Fatalf("a person's record dialing loopback = %v, want the owner rule", err)
	}
	resp, err := newProviderClient(providerProbeTimeout, providerDialRule{reach: sessions.ProviderReach{Internal: true}}).Get(srv.URL)
	if err != nil {
		t.Fatalf("an administrator's local model server: %v", err)
	}
	_ = resp.Body.Close()

	proxied := newProviderTransport(providerDialRule{reach: sessions.ProviderReach{Owned: true}})
	proxy, _ := url.Parse("http://192.0.2.1:3128")
	proxied.base.Proxy = func(*http.Request) (*url.URL, error) { return proxy, nil }
	_, err = (&http.Client{Transport: proxied}).Get(srv.URL)
	if !errors.As(err, &refused) || refused.rule != providerDialOwned {
		t.Fatalf("a person's record through a proxy to loopback = %v, want the owner rule before the request leaves", err)
	}
}

// A connection test is held to its record's rule: a person's own record pointed at this
// server's loopback is refused with the rule's sentence.
func TestProviderConnectionTestKeepsTheRecordsReach(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":"house-model"}]}`))
	}))
	t.Cleanup(srv.Close)
	probe := newProviderProbe()
	_, err := probe.Probe(t.Context(), sessions.ProviderProbeRequest{
		Kind: sessions.ProviderKindOpenAICompatible, BaseURL: srv.URL + "/v1", Reach: sessions.ProviderReach{Owned: true},
	})
	var refused *providerDialRefusal
	if !errors.As(err, &refused) || refused.rule != providerDialOwned {
		t.Fatalf("a person's own record's test to loopback = %v, want the owner rule", err)
	}
	res, err := probe.Probe(t.Context(), sessions.ProviderProbeRequest{
		Kind: sessions.ProviderKindOpenAICompatible, BaseURL: srv.URL + "/v1", Reach: sessions.ProviderReach{Internal: true},
	})
	if err != nil || len(res.Models) != 1 {
		t.Fatalf("an administrator's local server test = %+v, %v", res, err)
	}
}
