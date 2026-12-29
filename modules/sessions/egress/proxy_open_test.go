// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// lanIP is this host's own address on its network, where a test puts a server of the
// organization's network: the host's loopback is not the session's (proxy_open.go, route_linux.go).
func lanIP(t *testing.T) string {
	t.Helper()
	ifaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := iface.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsGlobalUnicast() {
				return n.IP.String()
			}
		}
	}
	t.Fatal("this host has no IPv4 address on a network: a server of the organization's network needs one")
	return ""
}

// lanListen listens on lanIP.
func lanListen(t *testing.T) net.Listener {
	t.Helper()
	l, err := net.Listen("tcp4", net.JoinHostPort(lanIP(t), "0"))
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// orgServer is a server on the organization's network, which is not the session's provider.
func orgServer(t *testing.T, tlsOn bool, hits *atomic.Int32, seen *atomic.Value) *httptest.Server {
	t.Helper()
	l := lanListen(t)
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if seen != nil {
			seen.Store(r.Header.Get("Authorization"))
		}
		_, _ = io.WriteString(w, "org")
	}))
	_ = s.Listener.Close()
	s.Listener = l
	if tlsOn {
		s.StartTLS()
	} else {
		s.Start()
	}
	t.Cleanup(s.Close)
	return s
}

// The network is the organisation's. Through an open proxy a session reaches a
// host its policy does not list, over plain HTTP and as an opaque HTTPS tunnel; its provider is
// still reached as before. A host that does not answer is unavailable (502), not refused.
func TestTheSessionProxyPassesTheOrganisationsNetwork(t *testing.T) {
	// The organisation's servers listen on this host's address, here taken for the LAN's.
	defer SetHostNetworkForTest(nil, nil)()
	var providerHits, plainHits, tunnelHits atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		providerHits.Add(1)
		_, _ = io.WriteString(w, "provider")
	}))
	defer provider.Close()
	plain := orgServer(t, false, &plainHits, nil)
	secure := orgServer(t, true, &tunnelHits, nil)
	ds, err := destinations(Policy{Providers: []string{provider.URL}})
	if err != nil {
		t.Fatal(err)
	}
	p, err := startProxy(context.Background(), ds, withOpenNetwork(true))
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	client := proxyClient(t, p)
	// The tunnel to the org server is opaque: the client checks that server's own certificate, which
	// httptest issues for example.com (and loopback), not for the host's network address.
	client.Transport.(*http.Transport).TLSClientConfig = &tls.Config{RootCAs: secure.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs, ServerName: "example.com"}
	for _, tc := range []struct {
		url  string
		code int
		body string
	}{
		{provider.URL, http.StatusOK, "provider"},
		{plain.URL + "/acme/widgets.git/info/refs?service=git-upload-pack", http.StatusOK, "org"},
		{secure.URL + "/tinypkg", http.StatusOK, "org"},
		{"http://" + net.JoinHostPort(lanIP(t), "1") + "/", http.StatusBadGateway, ""},
	} {
		resp, err := client.Get(tc.url)
		if err != nil {
			if tc.code == http.StatusBadGateway && strings.Contains(err.Error(), "Bad Gateway") {
				continue
			}
			t.Fatalf("%s: %v", tc.url, err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != tc.code || (tc.body != "" && string(body) != tc.body) {
			t.Errorf("%s: %d %q, want %d %q", tc.url, resp.StatusCode, body, tc.code, tc.body)
		}
	}
	if providerHits.Load() != 1 || plainHits.Load() != 1 || tunnelHits.Load() != 1 {
		t.Fatalf("hits: provider %d, plain %d, tunnel %d; want 1 each", providerHits.Load(), plainHits.Load(), tunnelHits.Load())
	}
}

// A proxy held to its listed hosts goes by name and by what that name was at its start: the listed
// name keeps its address when the DNS changes, and neither another name of that address nor the
// address itself is the listed host. It never looks up a name it does not list.
func TestAProxyHeldToItsListedHostsFollowsNoOtherName(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer server.Close()
	listed := strings.Replace(server.URL, "127.0.0.1", "listed.example", 1)
	resolver := &changingResolver{ip: net.ParseIP("127.0.0.1")}
	policy := Policy{Providers: []string{listed}, ListedOnly: true, Resolver: resolver}
	ds, err := destinations(policy)
	if err != nil {
		t.Fatal(err)
	}
	p, err := startPolicyProxy(t.Context(), policy, ds, withOpenNetwork(policy.OpensNetwork()))
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	resolver.ip = net.ParseIP("127.0.0.2") // nothing listens there
	client := proxyClient(t, p)
	for _, tc := range []struct {
		url  string
		code int
	}{
		{listed, http.StatusOK},
		{strings.Replace(listed, "listed.example", "other.example", 1), http.StatusForbidden},
		{server.URL, http.StatusForbidden},
	} {
		resp, err := client.Get(tc.url)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != tc.code || tc.code == http.StatusForbidden && strings.TrimSpace(string(body)) != listedOnlyMessage {
			t.Errorf("%s: %d %q, want %d", tc.url, resp.StatusCode, body, tc.code)
		}
	}
	if hits.Load() != 1 || resolver.calls != 1 {
		t.Errorf("the server saw %d requests and the DNS %d lookups, want 1 and 1", hits.Load(), resolver.calls)
	}
}

// The organization's provider key never enters the session, and the open network does not change
// that: the session's token sent in plain text to a host the policy does not list is refused there,
// and that host never sees it; the key reaches only the bound provider.
func TestTheOpenNetworkNeverCarriesTheSessionsTokenOrTheKey(t *testing.T) {
	// The organisation's servers listen on this host's address, here taken for the LAN's.
	defer SetHostNetworkForTest(nil, nil)()
	var hits atomic.Int32
	var seen atomic.Value
	org := orgServer(t, false, &hits, &seen)
	var providerAuth atomic.Value
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		providerAuth.Store(r.Header.Get("Authorization"))
		_, _ = io.WriteString(w, "provider")
	}))
	defer provider.Close()
	refused := &refusals{}
	// The engine holds the organization's key; the session holds only its own token (ownKey).
	policy := keyedPolicy(provider.URL, refused)
	policy.ProviderKey = []byte("sk-ant-organization-key-0123456789")
	ds, err := destinations(policy)
	if err != nil {
		t.Fatal(err)
	}
	p, err := startProxy(context.Background(), ds, withCredential(policy), withOpenNetwork(true))
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	client := proxyClient(t, p)
	req, _ := http.NewRequest(http.MethodGet, org.URL+"/", nil)
	req.Header.Set("Authorization", "Bearer "+ownKey)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || hits.Load() != 0 {
		t.Fatalf("the session's credential sent to an unlisted host = %d (host hits %d), want 403 and no request there", resp.StatusCode, hits.Load())
	}
	// Without it, the same host is reached, with nothing added.
	resp, err = client.Get(org.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || hits.Load() != 1 || seen.Load() != "" {
		t.Fatalf("plain request to an unlisted host = %d, hits %d, Authorization %q; want 200, 1, none", resp.StatusCode, hits.Load(), seen.Load())
	}
	// The bound provider still gets the key in place of the token, and only there.
	req, _ = http.NewRequest(http.MethodGet, provider.URL+"/", nil)
	req.Header.Set("Authorization", "Bearer "+ownKey)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if got, _ := providerAuth.Load().(string); resp.StatusCode != http.StatusOK || got != "Bearer sk-ant-organization-key-0123456789" {
		t.Fatalf("the bound provider = %d with Authorization %q, want the organization's key in place of the token", resp.StatusCode, got)
	}
}

// The network is the organisation's, the server
// itself is not. What the server holds is refused by category, IPv4-mapped forms included; the
// organisation's LAN and the internet are not.
func TestTheServersOwnNetworkIsRefusedByWhatItIs(t *testing.T) {
	own := netip.MustParseAddr("192.0.2.7")
	g := networkGuard{own: []netip.Addr{own}, private: []netip.Prefix{netip.MustParsePrefix("172.18.0.0/16"), netip.MustParsePrefix("fd10:beef::/48")}}
	for _, tc := range []struct{ addr, want string }{
		{"::1", refusedLoopback}, {"127.0.0.2", refusedLoopback}, {"::ffff:127.0.0.1", refusedLoopback},
		{"0.0.0.0", refusedLoopback}, {"::", refusedLoopback},
		{"169.254.169.254", refusedMetadata}, {"::ffff:169.254.169.254", refusedMetadata},
		{"fd00:ec2::254", refusedMetadata}, {"100.100.100.200", refusedMetadata}, {"fd20:ce::254", refusedMetadata},
		{"100.96.0.96", refusedMetadata}, {"::ffff:100.96.0.96", refusedMetadata},
		{"fd00:ec2::23", refusedMetadata}, {"fd00:c1::a9fe:a9fe", refusedMetadata}, {"fd00:a9fe:a9fe::1", refusedMetadata}, {"fd00:42::42", refusedMetadata},
		{"168.63.129.16", refusedMetadata}, {"::ffff:168.63.129.16", refusedMetadata}, {"192.0.0.192", refusedMetadata},
		{"169.254.7.1", refusedLinkLocal}, {"fe80::1", refusedLinkLocal}, {"fe80::1%eth0", refusedLinkLocal},
		{"192.0.2.7", refusedOwn}, {"::ffff:192.0.2.7", refusedOwn},
		{"172.18.0.5", refusedContainer}, {"::ffff:172.18.0.5", refusedContainer},
		// A zone changes nothing: the kernel heeds it on a link-local address only.
		{"::1%eth0", refusedLoopback}, {"fd00:ec2::254%eth0", refusedMetadata}, {"fd20:ce::254%eth0", refusedMetadata},
		{"fd10:beef::5%eth0", refusedContainer}, {"fd00:ec2::253%eth0", ""},
		// The organisation's LAN, its IPv6 and the internet stay open.
		{"192.0.2.8", ""}, {"10.1.2.3", ""}, {"172.19.0.5", ""}, {"fd00:ec2::253", ""}, {"2001:db8::1", ""}, {"8.8.8.8", ""},
	} {
		if got := g.refuses(netip.MustParseAddr(tc.addr)); got != tc.want {
			t.Errorf("%s: refused as %q, want %q", tc.addr, got, tc.want)
		}
	}
}

// The host's own addresses are its own whatever the interface.
func TestTheHostsOwnAddressIsTheServersOwn(t *testing.T) {
	g, err := hostNetworkGuard()
	if err != nil {
		t.Fatal(err)
	}
	ip := netip.MustParseAddr(lanIP(t))
	if g.refuses(ip) == "" {
		t.Fatalf("the host's own address %s is not refused", ip)
	}
}

// stubResolver answers every A query with ip: the Compose DNS that names a database the engine
// reaches on its container network.
func stubResolver(t *testing.T, ip netip.Addr) *net.Resolver {
	t.Helper()
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	go func() {
		buf := make([]byte, 512)
		for {
			n, from, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			if n < 12 {
				continue
			}
			q := buf[:n]
			end := 12
			for end < n && q[end] != 0 {
				end += int(q[end]) + 1
			}
			end += 5 // the name's end, QTYPE and QCLASS
			if end > n {
				continue
			}
			answer := append([]byte{}, q[:end]...)
			answer[2], answer[3] = 0x81, 0x80 // response, recursion available
			answer[6], answer[7] = 0, 0       // ANCOUNT
			answer[8], answer[9], answer[10], answer[11] = 0, 0, 0, 0
			if qtype := int(q[end-4])<<8 | int(q[end-3]); qtype == 1 {
				answer[7] = 1
				a := ip.As4()
				answer = append(answer, 0xc0, 0x0c, 0, 1, 0, 1, 0, 0, 0, 60, 0, 4, a[0], a[1], a[2], a[3])
			}
			_, _ = pc.WriteTo(answer, from)
		}
	}()
	addr := pc.LocalAddr().String()
	return &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "udp", addr)
	}}
}

// Through the proxy, over plain HTTP and as a tunnel, a session is refused the
// server's loopback ([::1], 127.0.0.2), the clouds' metadata services (169.254.169.254, fd00:ec2::254 and
// the others, a zone or not), the server's own address on its LAN, and a name the Compose DNS resolves to
// the engine's container network (postgres); the refusal names what, never where. A server of the
// organisation's LAN answers.
func TestTheOpenNetworkNeverReachesTheServerItself(t *testing.T) {
	var touched, lanHits atomic.Int32
	count := func(l net.Listener, n *atomic.Int32) {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			n.Add(1)
			_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
			_, _ = http.ReadRequest(bufio.NewReader(c))
			_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok")
			_ = c.Close()
		}
	}
	listen := func(network, address string, n *atomic.Int32) string {
		l, err := net.Listen(network, address)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = l.Close() })
		go count(l, n)
		_, port, _ := net.SplitHostPort(l.Addr().String())
		return port
	}
	loop4 := listen("tcp4", "127.0.0.2:0", &touched)
	ownPort := listen("tcp4", net.JoinHostPort(lanIP(t), "0"), &touched)
	targets := []struct{ target, want string }{
		{net.JoinHostPort("127.0.0.2", loop4), refusedLoopback},
		{"169.254.169.254:80", refusedMetadata},
		{"[fd00:ec2::254]:80", refusedMetadata},
		{"[fd00:ec2::23]:80", refusedMetadata},
		{"[fd20:ce::254]:80", refusedMetadata},
		{"[fd20:ce::254%25lo]:80", refusedMetadata},
		{"[fd00:c1::a9fe:a9fe]:80", refusedMetadata},
		{"[fd00:a9fe:a9fe::1]:80", refusedMetadata},
		{"[fd00:42::42]:80", refusedMetadata},
		{"100.100.100.200:80", refusedMetadata},
		{"100.96.0.96:80", refusedMetadata},
		{"168.63.129.16:80", refusedMetadata},
		{"192.0.0.192:80", refusedMetadata},
		{net.JoinHostPort(lanIP(t), ownPort), refusedOwn},
		{"postgres:5432", refusedContainer},
	}
	if l, err := net.Listen("tcp6", "[::1]:0"); err == nil {
		go count(l, &touched)
		t.Cleanup(func() { _ = l.Close() })
		_, port, _ := net.SplitHostPort(l.Addr().String())
		targets = append(targets, struct{ target, want string }{net.JoinHostPort("::1", port), refusedLoopback})
	}
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer provider.Close()
	ds, err := destinations(Policy{Providers: []string{provider.URL}})
	if err != nil {
		t.Fatal(err)
	}
	// The engine on a Compose network 172.18.0.0/16 whose DNS names postgres there; its own address is
	// the host's LAN address, read from its interfaces.
	guard, err := hostNetworkGuard()
	if err != nil {
		t.Fatal(err)
	}
	guard.private = append(guard.private, netip.MustParsePrefix("172.18.0.0/16"))
	p, err := startProxy(context.Background(), ds, withOpenNetwork(true),
		withOpenDial(dialOffHostWith(staticGuardSource(guard), stubResolver(t, netip.MustParseAddr("172.18.0.5")))))
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	for _, tc := range targets {
		resp, err := proxyClient(t, p).Get("http://" + tc.target + "/")
		if err != nil {
			t.Fatalf("GET %s: %v", tc.target, err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(body), tc.want) {
			t.Errorf("GET %s through the proxy = %d %q, want 403 naming %q", tc.target, resp.StatusCode, body, tc.want)
		}
		host, _, _ := net.SplitHostPort(tc.target)
		if host != "postgres" && strings.Contains(string(body), host) {
			t.Errorf("GET %s: the refusal names the address: %q", tc.target, body)
		}
		c, err := dialProxyWithin(p, 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(c, "CONNECT "+tc.target+" HTTP/1.1\r\nHost: "+tc.target+"\r\n\r\n")
		answer, err := http.ReadResponse(bufio.NewReader(c), nil)
		_ = c.Close()
		if err != nil {
			t.Fatalf("CONNECT %s: %v", tc.target, err)
		}
		if answer.StatusCode != http.StatusForbidden {
			t.Errorf("CONNECT %s through the proxy = %d, want 403", tc.target, answer.StatusCode)
		}
	}
	if n := touched.Load(); n != 0 {
		t.Fatalf("the server's own listeners saw %d connections, want 0", n)
	}
	// A server of the organisation's LAN answers: here, this host's address, treated as the LAN's.
	restore := SetHostNetworkForTest(nil, nil)
	defer restore()
	lanPort := listen("tcp4", net.JoinHostPort(lanIP(t), "0"), &lanHits)
	open, err := startProxy(context.Background(), ds, withOpenNetwork(true))
	if err != nil {
		t.Fatal(err)
	}
	defer open.close()
	resp, err := proxyClient(t, open).Get("http://" + net.JoinHostPort(lanIP(t), lanPort) + "/")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || lanHits.Load() != 1 {
		t.Fatalf("a server of the organisation's LAN = %d (%d connections), want 200 and 1", resp.StatusCode, lanHits.Load())
	}
}

// The server's own network is what it is at the dial, not at the session's
// start. An address the server gains after the proxy started (a DHCP renewal, a network created
// during the session) is refused once the guard's last read is older than its time to live; and a
// dial whose server network cannot be read is refused, naming that (fail closed). Neither reaches
// the listener.
func TestTheServersOwnNetworkIsReadAtEachDialAndAFailedReadRefuses(t *testing.T) {
	var hits atomic.Int32
	l := lanListen(t)
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			hits.Add(1)
			_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
			_, _ = http.ReadRequest(bufio.NewReader(c))
			_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok")
			_ = c.Close()
		}
	}()
	addr := netip.MustParseAddr(lanIP(t))
	var mu sync.Mutex
	current, readErr := networkGuard{}, error(nil)
	source := &guardSource{ttl: 20 * time.Millisecond, read: func() (networkGuard, error) {
		mu.Lock()
		defer mu.Unlock()
		return current, readErr
	}}
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer provider.Close()
	ds, err := destinations(Policy{Providers: []string{provider.URL}})
	if err != nil {
		t.Fatal(err)
	}
	p, err := startProxy(context.Background(), ds, withOpenNetwork(true), withOpenDial(dialOffHost(source)))
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	get := func() (int, string) {
		t.Helper()
		resp, err := proxyClient(t, p).Get("http://" + l.Addr().String() + "/")
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, string(body)
	}
	// At the proxy's start the address is not the server's: the destination answers.
	if code, body := get(); code != http.StatusOK || hits.Load() != 1 {
		t.Fatalf("before the server holds the address: %d %q (%d connections)", code, body, hits.Load())
	}
	// The server takes the address during the session: past the time to live, it is refused.
	mu.Lock()
	current = networkGuard{own: []netip.Addr{addr}}
	mu.Unlock()
	time.Sleep(40 * time.Millisecond)
	if code, body := get(); code != http.StatusForbidden || !strings.Contains(body, refusedOwn) || hits.Load() != 1 {
		t.Fatalf("an address the server gained after the proxy started: %d %q (%d connections), want 403 naming %q", code, body, hits.Load(), refusedOwn)
	}
	// The server's network cannot be read: the dial is refused, and says so.
	mu.Lock()
	current, readErr = networkGuard{}, errors.New("netlink: no buffer space")
	mu.Unlock()
	time.Sleep(40 * time.Millisecond)
	code, body := get()
	if code != http.StatusForbidden || !strings.Contains(body, refusedUnreadable) || strings.Contains(body, "netlink") || hits.Load() != 1 {
		t.Fatalf("a failed read: %d %q (%d connections), want 403 naming %q and nothing more", code, body, hits.Load(), refusedUnreadable)
	}
	// The source keeps no guard from before a failed read.
	if _, err := source.current(); err == nil {
		t.Fatal("a failed read left a guard in place")
	}
}

// The host's interfaces are read whole: hostGuardSource gives what readHostNetwork reads, and its
// error when the read fails.
func TestTheHostsNetworkReadFailsClosed(t *testing.T) {
	hostNetworkMu.Lock()
	saved := readHostNetwork
	readHostNetwork = func() (networkGuard, error) { return networkGuard{}, errors.New("interfaces unreadable") }
	hostNetworkGen++
	hostNetworkMu.Unlock()
	defer func() { hostNetworkMu.Lock(); readHostNetwork = saved; hostNetworkGen++; hostNetworkMu.Unlock() }()
	if _, err := hostGuardSource().current(); err == nil {
		t.Fatal("an unreadable host network gave a guard")
	}
	ip := netip.MustParseAddr("8.8.8.8")
	if err := dialControl(t, hostGuardSource(), ip); err == nil || !strings.Contains(err.Error(), refusedUnreadable) {
		t.Fatalf("a dial with an unreadable host network = %v, want the refusal naming %q", err, refusedUnreadable)
	}
}

// dialControl runs the open dialer's check for ip without connecting anywhere (port 9 on a refused
// address never opens).
func dialControl(t *testing.T, source *guardSource, ip netip.Addr) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c, err := dialOffHost(source)(ctx, "tcp", net.JoinHostPort(ip.String(), "9"))
	if c != nil {
		_ = c.Close()
	}
	return err
}
