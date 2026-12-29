// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
)

// unansweredEgressResolver is a DNS server that answers no name: every lookup fails as a
// lookup on a host without working DNS fails.
type unansweredEgressResolver struct {
	mu    sync.Mutex
	asked []string
}

func (r *unansweredEgressResolver) LookupIP(_ context.Context, _ string, host string) ([]net.IP, error) {
	r.mu.Lock()
	r.asked = append(r.asked, strings.ToLower(host))
	r.mu.Unlock()
	return nil, &net.DNSError{Err: "server misbehaving", Name: host, IsTemporary: true}
}

func (*unansweredEgressResolver) LookupPort(ctx context.Context, network, service string) (int, error) {
	return net.DefaultResolver.LookupPort(ctx, network, service)
}

// A module built outside the runtime harness (the journeys' and the steering fixture's New)
// resolves its proxies' destinations with the test's resolver too, never the host's DNS.
func TestEveryTestModuleResolvesWithoutTheHostsDNS(t *testing.T) {
	m, _, _, _ := journeyOnProductionTransport(t)
	if _, ok := m.egressResolver.(*testEgressResolver); !ok {
		t.Fatalf("a module built with New in a test has resolver %T, want the test's fixed answers", m.egressResolver)
	}
	// A test that starts the child itself, past Module.launch, uses the spec as childSpec made it.
	spec := m.childSpec(CreateRunParams{Isolation: IsolationNative, ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverClaude}}, childDecision{})
	if spec.NetworkPolicy == nil || spec.NetworkPolicy.Resolver != m.egressResolver {
		t.Fatal("the spec of a child does not carry the module's resolver, so its proxy asks the host's DNS")
	}
}

// When the bound provider's name does not resolve, the session does not start: the launch
// answers 502 naming the name, and no session of that person is left running. The resolver is
// the test's own, so the verdict does not depend on the host's DNS.
func TestALaunchWhoseProviderDoesNotResolveIsRefused(t *testing.T) {
	f := newSteeringFixture(t)
	dns := &unansweredEgressResolver{}
	f.m.egressResolver = dns
	created := f.h.doJSON("POST", "/v1/m/sessions/runs", f.owner, map[string]any{
		"workspace_ref": f.workspaceRef, "provider_profile_ref": f.profileRef,
		"transport": "stream-json", "isolation": "native", "permission_mode": "default",
	}, tenantHdr(f.tenant))
	if created.code != http.StatusBadGateway {
		t.Fatalf("launch with no DNS answer = %d %s, want 502", created.code, created.raw)
	}
	const why = "session provider DNS resolution failed for "
	_, named, found := strings.Cut(created.raw, why)
	if !strings.Contains(created.raw, "network boundary could not be set up") || !found {
		t.Fatalf("the refusal does not say why: %s", created.raw)
	}
	named, _, _ = strings.Cut(named, `"`)
	dns.mu.Lock()
	asked := slices.Clone(dns.asked)
	dns.mu.Unlock()
	if named == "" || !slices.Contains(asked, named) {
		t.Fatalf("the refusal names %q, which the controlled resolver was not asked for (it was asked for %q)", named, asked)
	}
	f.m.rt.mu.Lock()
	running := len(f.m.rt.live)
	f.m.rt.mu.Unlock()
	if running != 0 {
		t.Fatalf("%d session(s) running after the refused launch, want none", running)
	}
}
