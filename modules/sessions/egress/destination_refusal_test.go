// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"context"
	"errors"
	"fmt"
	"net"
	"reflect"
	"sync"
	"testing"
)

// countingResolver answers from its table and counts each name it is asked.
type countingResolver struct {
	hostResolver
	mu    sync.Mutex
	asked map[string]int
}

func (r *countingResolver) LookupIP(ctx context.Context, network, host string) ([]net.IP, error) {
	r.mu.Lock()
	r.asked[host]++
	r.mu.Unlock()
	return r.hostResolver.LookupIP(ctx, network, host)
}

// A run's grants are checked on the addresses the proxy pins, in the one
// resolution of its start: a grant that resolves to loopback or link-local, or
// does not resolve, is left out without failing the launch; an ssh grant is an
// exact host:port tunnel; a literal loopback address or localhost never becomes
// a destination at all.
func TestGrantsAreCheckedOnTheProxysOwnPins(t *testing.T) {
	policy := Policy{Providers: []string{"https://api.bound.example/"}, Granted: []string{
		"https://ok.example:8443", "ssh://git.example:22", "https://loop.example:443",
		"http://meta.example:80", "https://gone.example:443", "https://127.0.0.1:9000", "https://localhost:443",
		"https://api.bound.example:443",
	}}
	ds, err := destinations(policy)
	if err != nil {
		t.Fatalf("a grant failed the launch: %v", err)
	}
	for _, d := range ds {
		if d.host == "127.0.0.1" || d.host == "localhost" {
			t.Fatalf("a loopback grant became a destination: %+v", d)
		}
	}
	resolver := &countingResolver{hostResolver: hostResolver{
		"api.bound.example": net.ParseIP("93.184.216.30"), "ok.example": net.ParseIP("93.184.216.31"),
		"git.example": net.ParseIP("93.184.216.32"), "loop.example": net.ParseIP("127.0.0.1"),
		"meta.example": net.ParseIP("169.254.169.254"),
	}, asked: map[string]int{}}
	p, err := startProxyWithResolver(context.Background(), ds, resolver)
	if err != nil {
		t.Fatalf("a refused grant failed the launch: %v", err)
	}
	defer p.close()
	var kept []string
	for _, d := range p.destinations {
		kept = append(kept, d.scheme+"://"+d.address())
	}
	want := []string{"https://api.bound.example:443", "https://ok.example:8443", "ssh://git.example:22"}
	if !reflect.DeepEqual(kept, want) {
		t.Fatalf("destinations at start %v, want %v", kept, want)
	}
	for host, n := range resolver.asked {
		if n != 1 {
			t.Errorf("%s resolved %d times, want once", host, n)
		}
	}
}

// A grant never takes the room of the policy's own endpoints: past the bound,
// grants are left out, never an error.
func TestGrantsBeyondTheBoundAreLeftOut(t *testing.T) {
	policy := Policy{Providers: []string{"https://api.bound.example/"}}
	for i := 0; i < MaxEndpoints+5; i++ {
		policy.Granted = append(policy.Granted, fmt.Sprintf("https://g%d.example:443", i))
	}
	ds, err := destinations(policy)
	if err != nil {
		t.Fatal(err)
	}
	if len(ds) != MaxEndpoints {
		t.Fatalf("%d destinations, want %d", len(ds), MaxEndpoints)
	}
}

// A grant is never offered nor applied for a destination that is a cloud metadata
// service, whatever its address class (not only the link-local one), for a literal and for
// a name's answers. A private LAN address stays grantable, and when the server's own
// addresses cannot be listed nothing is granted, for it cannot be shown not to be one.
func TestGrantRefusedNamesMetadataAndFailsClosed(t *testing.T) {
	inventory := func(addrs ...string) func() ([]net.Addr, error) {
		return func() ([]net.Addr, error) {
			var out []net.Addr
			for _, a := range addrs {
				out = append(out, &net.IPNet{IP: net.ParseIP(a), Mask: net.CIDRMask(24, 32)})
			}
			return out, nil
		}
	}
	failing := func() ([]net.Addr, error) { return nil, errors.New("no interfaces") }
	for _, tc := range []struct {
		name      string
		ips       []string
		inventory func() ([]net.Addr, error)
		refused   bool
	}{
		{name: "alibaba metadata", ips: []string{"100.100.100.200"}, inventory: inventory(), refused: true},
		{name: "aws ipv6 metadata", ips: []string{"fd00:ec2::254"}, inventory: inventory(), refused: true},
		{name: "aws ipv6 metadata mapped", ips: []string{"::ffff:100.100.100.200"}, inventory: inventory(), refused: true},
		{name: "byteplus and volcengine metadata", ips: []string{"100.96.0.96"}, inventory: inventory(), refused: true},
		{name: "byteplus and volcengine metadata mapped", ips: []string{"::ffff:100.96.0.96"}, inventory: inventory(), refused: true},
		{name: "azure wire server", ips: []string{"168.63.129.16"}, inventory: inventory(), refused: true},
		{name: "one metadata answer among others", ips: []string{"93.184.216.34", "100.100.100.200"}, inventory: inventory(), refused: true},
		{name: "private LAN v4", ips: []string{"192.168.1.10"}, inventory: inventory("10.0.0.5")},
		{name: "private LAN v4 10/8", ips: []string{"10.2.3.4"}, inventory: inventory("10.0.0.5")},
		{name: "private LAN v6", ips: []string{"fd12:3456::1"}, inventory: inventory("10.0.0.5")},
		{name: "public", ips: []string{"93.184.216.34"}, inventory: inventory("10.0.0.5")},
		{name: "a non-loopback address of this server", ips: []string{"10.0.0.5"}, inventory: inventory("10.0.0.5"), refused: true},
		{name: "inventory fails", ips: []string{"93.184.216.34"}, inventory: failing, refused: true},
		{name: "inventory fails, private LAN", ips: []string{"192.168.1.10"}, inventory: failing, refused: true},
		{name: "no address, inventory fails", inventory: failing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ips []net.IP
			for _, s := range tc.ips {
				ips = append(ips, net.ParseIP(s))
			}
			if why := grantRefused(ips, tc.inventory); (why != "") != tc.refused {
				t.Fatalf("grantRefused(%v) = %q, want refused: %v", tc.ips, why, tc.refused)
			}
		})
	}
}

// The proxy leaves out a grant whose literal or pinned address is a metadata service,
// and keeps a private LAN one.
func TestGrantsRefuseMetadataLiteralsAndAnswers(t *testing.T) {
	policy := Policy{Providers: []string{"https://api.bound.example/"}, Granted: []string{
		"https://100.100.100.200:80", "https://[fd00:ec2::254]:80", "https://alibaba.example:80", "https://awsv6.example:80",
		"https://lan.example:8443", "https://192.168.1.10:9443",
	}}
	ds, err := destinations(policy)
	if err != nil {
		t.Fatalf("a grant failed the launch: %v", err)
	}
	for _, d := range ds {
		if d.host == "100.100.100.200" || d.host == "fd00:ec2::254" {
			t.Fatalf("a metadata literal became a destination: %+v", d)
		}
	}
	resolver := &countingResolver{hostResolver: hostResolver{
		"api.bound.example": net.ParseIP("93.184.216.30"), "alibaba.example": net.ParseIP("100.100.100.200"),
		"awsv6.example": net.ParseIP("fd00:ec2::254"), "lan.example": net.ParseIP("192.168.1.11"),
		"192.168.1.10": net.ParseIP("192.168.1.10"),
	}, asked: map[string]int{}}
	p, err := startProxyWithResolver(context.Background(), ds, resolver)
	if err != nil {
		t.Fatalf("a refused grant failed the launch: %v", err)
	}
	defer p.close()
	var kept []string
	for _, d := range p.destinations {
		kept = append(kept, d.scheme+"://"+d.address())
	}
	want := []string{"https://api.bound.example:443", "https://lan.example:8443", "https://192.168.1.10:9443"}
	if !reflect.DeepEqual(kept, want) {
		t.Fatalf("destinations at start %v, want %v", kept, want)
	}
}
