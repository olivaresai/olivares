// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package plugin

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/sdk/netbind"
)

// restoreOutbound gives the test a default transport and a standard error of its own, because
// keepAirgap changes the process, and returns the file that holds the standard error.
func restoreOutbound(t *testing.T) *os.File {
	t.Helper()
	transport, stderr := http.DefaultTransport, os.Stderr
	lines, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	http.DefaultTransport, os.Stderr = transport.(*http.Transport).Clone(), lines
	t.Cleanup(func() {
		http.DefaultTransport, os.Stderr = transport, stderr
		netbind.RegisterOutboundTransportWrapper(nil)
		netbind.RegisterOutboundDialerWrapper(nil)
		_ = lines.Close()
	})
	return lines
}

// A plugin that a server in air-gap mode starts keeps the server's fence, whatever way it makes
// its HTTP client, and says each refusal on the standard error, which the server logs.
func TestAPluginKeepsTheAirgapFenceOfItsServer(t *testing.T) {
	stderr := restoreOutbound(t)
	// As a package variable is, before main runs.
	made := &http.Client{Transport: netbind.WrapOutboundTransport(&http.Transport{Proxy: http.ProxyFromEnvironment})}
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:9") // a proxy on this machine is not a way out
	t.Setenv(netbind.EnvAirgap, "1")
	t.Setenv(netbind.EnvAirgapAllowCIDRs, "10.99.0.0/24,not a prefix")
	keepAirgap()

	here := httptest.NewServer(http.NotFoundHandler())
	defer here.Close()
	for name, client := range map[string]*http.Client{
		"Go's default client":               http.DefaultClient,
		"a client made before the fence":    made,
		"a transport of the plugin's own":   {Transport: netbind.WrapOutboundTransport(&http.Transport{Proxy: http.ProxyFromEnvironment})},
		"a clone of the default transport":  {Transport: http.DefaultTransport.(*http.Transport).Clone()},
		"a transport with a guarded dialer": {Transport: &http.Transport{DialContext: netbind.GuardOutboundDialer((&net.Dialer{}).DialContext)}},
	} {
		if resp, err := client.Get(here.URL); err != nil {
			t.Errorf("%s: a server on this machine = %v, want its answer", name, err)
		} else {
			_ = resp.Body.Close()
		}
		if _, err := client.Get("http://192.0.2.10/"); !errors.Is(err, netbind.ErrAirgapBlocked) {
			t.Errorf("%s: an address outside the list = %v, want ErrAirgapBlocked", name, err)
		}
		client.CloseIdleConnections()
	}

	var dialed []string
	dial := netbind.GuardOutboundDialer(func(_ context.Context, _, addr string) (net.Conn, error) {
		dialed = append(dialed, addr)
		return nil, io.EOF
	})
	_, listed := dial(context.Background(), "tcp", "10.99.0.10:9092")
	_, outside := dial(context.Background(), "tcp", "192.0.2.10:9092")
	if !errors.Is(listed, io.EOF) || !errors.Is(outside, netbind.ErrAirgapBlocked) || !slices.Equal(dialed, []string{"10.99.0.10:9092"}) {
		t.Errorf("a listed address = %v, one outside = %v, dialed %v, want only the listed one dialed", listed, outside, dialed)
	}

	logged, err := os.ReadFile(stderr.Name())
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(logged)), "\n")
	want := "[WARN] airgap.egress.blocked: " + netbind.ErrAirgapBlocked.Error() + ": 192.0.2.10:80 (192.0.2.10): destination IP not in loopback or allowlist"
	if len(lines) != 6 || lines[0] != want {
		t.Errorf("standard error = %q, want one line per refusal: %q", lines, want)
	}
}

// Outside air-gap mode a plugin connects as it always did.
func TestWithoutAirgapModeAPluginConnectsAsBefore(t *testing.T) {
	restoreOutbound(t)
	transport := http.DefaultTransport
	for _, off := range []string{"", "0", "false"} {
		t.Setenv(netbind.EnvAirgap, off)
		t.Setenv(netbind.EnvAirgapAllowCIDRs, "10.99.0.0/24")
		keepAirgap()
		_, err := netbind.GuardOutboundDialer(func(context.Context, string, string) (net.Conn, error) { return nil, io.EOF })(context.Background(), "tcp", "192.0.2.10:9092")
		if !errors.Is(err, io.EOF) || http.DefaultTransport != transport || http.DefaultTransport.(*http.Transport).Proxy == nil {
			t.Errorf("%s=%q: a dial = %v, want the plugin's own dialer and transport untouched", netbind.EnvAirgap, off, err)
		}
	}
}
