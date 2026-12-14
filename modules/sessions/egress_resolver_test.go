// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net"
	"slices"
	"strings"
	"sync"

	"github.com/stripe/smokescreen/pkg/smokescreen"
)

// testEgressAddress is what every name a session test's proxy looks up resolves to: a public
// address, so a vendor's host (a public-only destination) is admitted. Nothing connects to it.
var testEgressAddress = net.ParseIP("93.184.216.34")

// testEgressResolver answers a session proxy's lookups in tests, so that no test's verdict
// depends on the host's DNS: a session on Codex's own sign-in pins chatgpt.com,
// auth.openai.com and api.openai.com when it starts, and a host whose DNS did not answer for
// chatgpt.com failed TestRuntimeApprovalFailureNoticePrecedesInterruptionOnReplay. An address
// is itself, localhost is loopback, a name under a reserved top-level domain (RFC 2606, RFC
// 6761) does not exist, as on the real network, and any other name has testEgressAddress. A
// test of the real network (OLIVARES_TEST_REAL_EGRESS_HOSTS) clears it to resolve through the host.
// Every module built in this package's tests gets its own (init below): a harness that called
// New directly (journeyModule, the steering fixture) resolved platform.claude.com through the
// host, and a hosted runner whose DNS did not answer failed
// TestDeleteRun_EditorDeletesOwnStoppedSession with 502.
type testEgressResolver struct {
	mu    sync.Mutex
	asked []string
}

func init() {
	testEgressResolverFor = func() smokescreen.Resolver { return &testEgressResolver{} }
}

func (r *testEgressResolver) LookupIP(_ context.Context, _ string, host string) ([]net.IP, error) {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	r.mu.Lock()
	r.asked = append(r.asked, host)
	r.mu.Unlock()
	if ip := net.ParseIP(host); ip != nil {
		return []net.IP{ip}, nil
	}
	if host == "localhost" {
		return []net.IP{net.IPv4(127, 0, 0, 1)}, nil
	}
	for _, tld := range []string{".example", ".invalid", ".test", ".localhost"} {
		if strings.HasSuffix(host, tld) {
			return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
		}
	}
	return []net.IP{testEgressAddress}, nil
}

func (*testEgressResolver) LookupPort(ctx context.Context, network, service string) (int, error) {
	return net.DefaultResolver.LookupPort(ctx, network, service)
}

func (r *testEgressResolver) names() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.asked)
}
