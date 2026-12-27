// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sandboxrt

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/runtime/confine"
)

// intruderArg runs this test binary as a process that is not the job: it uses the
// job's egress proxy and the job's guest relay socket with no key of its own.
const intruderArg = "__sandboxrt_proxy_intruder"

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == ConfinedGuestArg {
		if could := overreach(); could != "" {
			fmt.Fprintln(os.Stderr, "the confined process could "+could)
			os.Exit(3)
		}
		os.Exit(RunConfinedGuest())
	}
	if len(os.Args) > 1 && os.Args[1] == confine.HelperArg {
		os.Exit(confine.RunHelper(os.Args[2:]))
	}
	if len(os.Args) == 5 && os.Args[1] == intruderArg {
		intrude(os.Args[2], os.Args[3], os.Args[4])
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// intrude asks the proxy (TCP) and the relay (Unix socket) for the target, by a
// forwarded GET and by CONNECT, and prints one line per attempt: "<via> <method> <status>",
// where status 0 means the connection was closed without an answer.
func intrude(proxyAddr, socket, target string) {
	for _, via := range []struct{ name, network, address string }{
		{"proxy", "tcp", proxyAddr}, {"relay", "unix", socket},
	} {
		for _, method := range []string{http.MethodGet, http.MethodConnect} {
			fmt.Printf("%s %s %d\n", via.name, method, keylessAttempt(via.network, via.address, method, target))
		}
	}
}

// keylessAttempt sends one proxy request for target (host:port) and returns the status
// of the answer, 0 when there is none, -1 when the connection itself failed.
func keylessAttempt(network, address, method, target string) int {
	c, err := net.DialTimeout(network, address, testHangBound)
	if err != nil {
		return -1
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(testHangBound))
	request := "CONNECT " + target + " HTTP/1.1\r\nHost: " + target + "\r\n\r\n"
	if method == http.MethodGet {
		request = "GET http://" + target + "/ HTTP/1.1\r\nHost: " + target + "\r\nConnection: close\r\n\r\n"
	}
	if _, err := io.WriteString(c, request); err != nil {
		return 0
	}
	resp, err := http.ReadResponse(bufio.NewReader(c), &http.Request{Method: method})
	if err != nil {
		return 0
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

// intrudedBackend stands in for a real backend. While its job runs, two processes that
// are not the job (another session's confined child on the host's network, and an
// unconfined process of the engine's user) use the job's proxy and relay with no key;
// then the job's own guest reaches its target the way a guest harness does, from the
// proxy address the engine handed the backend, directly and through the relay.
type intrudedBackend struct {
	t        *testing.T
	dir      string
	intruded map[string][]string // kind -> the intruder's lines
	skipped  map[string]string   // kind -> why it did not run
	guest    []string            // the guest's "<via> <status> <body>"
	key      string              // the job's key, from the authority the engine handed it
}

func (b *intrudedBackend) Name() string                    { return "gvisor" }
func (b *intrudedBackend) Isolated() bool                  { return true }
func (b *intrudedBackend) Preflight(context.Context) error { return nil }

func (b *intrudedBackend) Execute(ctx context.Context, job Job, _ Profile, proxyAddr string) (BackendResult, error) {
	t := b.t
	proxyURL, err := url.Parse("http://" + proxyAddr)
	if err != nil {
		t.Fatal(err)
	}
	b.key, _ = proxyURL.User.Password()
	socket := filepath.Join(b.dir, "proxy.sock")
	closeRelay, err := startProxyRelay(ctx, socket, proxyAddr)
	if err != nil {
		t.Fatal(err)
	}
	defer closeRelay()
	target := strings.TrimSuffix(strings.TrimPrefix(job.Target, "http://"), "/")

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b.intruded, b.skipped = map[string][]string{}, map[string]string{}
	for _, kind := range []string{"unconfined", "confined"} {
		// The intruder knows the listener's address (it is in /proc/net/tcp) and the
		// socket's path (it is in /proc/net/unix); it never had the job's key.
		cmd := exec.CommandContext(ctx, self, intruderArg, proxyURL.Host, socket, target)
		if kind == "confined" {
			state := confine.Probe()
			if state.Mode != confine.ModeLandlock {
				b.skipped[kind] = "Landlock is not available on this host: " + state.Reason
				continue
			}
			// Another person's session on the host's network: its own folder, the
			// system read-only, and nothing of the job's.
			policy := confine.Policy{ReadWrite: []string{t.TempDir()}}
			for _, dir := range []string{"/usr", "/lib", "/lib64", "/bin", "/etc", filepath.Dir(self)} {
				if _, err := os.Stat(dir); err == nil {
					policy.ReadOnly = append(policy.ReadOnly, dir)
				}
			}
			if _, err := confine.Wrap(cmd, policy); err != nil {
				t.Fatal(err)
			}
		}
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s intruder: %v", kind, err)
		}
		b.intruded[kind] = strings.Split(strings.TrimSpace(string(out)), "\n")
	}

	// The job's own guest: the proxy URL it is given, as the guest harness uses it.
	for _, via := range []string{"proxy", "relay"} {
		transport := &http.Transport{Proxy: http.ProxyURL(proxyURL), DisableKeepAlives: true}
		if via == "relay" {
			transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", socket)
			}
		}
		client := &http.Client{Transport: transport, Timeout: testHangBound}
		resp, err := client.Get(job.Target)
		if err != nil {
			b.guest = append(b.guest, via+" error "+err.Error())
			continue
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		b.guest = append(b.guest, fmt.Sprintf("%s %d %s", via, resp.StatusCode, body))
	}
	return BackendResult{InstanceID: "gvisor-intruded", Destroyed: true, DestroyVerified: true}, nil
}

// A job's egress proxy and its guest relay socket serve that job only. Both
// listen where any process of the engine's user can connect (127.0.0.1, and a socket at a
// path, which Landlock does not govern). A process that is not the job is refused before a
// byte reaches the job's allowed destination, and nothing it tried is recorded as the
// job's; the job's own guest still reaches its target, directly and through the relay.
func TestEgressProxyAndRelayServeOnlyTheirJob(t *testing.T) {
	var hits atomic.Int32
	var mu sync.Mutex
	var seen []http.Header // what the destination received, for the key check below
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		mu.Lock()
		seen = append(seen, r.Header.Clone())
		mu.Unlock()
		_, _ = io.WriteString(w, "job-target")
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())

	b := &intrudedBackend{t: t, dir: shortProxySocketDir(t)}
	res, err := New(WithBackend(b)).Run(context.Background(), Job{
		RunID: "run-guarded", Target: srv.URL + "/",
		Egress: EgressPolicy{Engagement: "t/run-guarded", Allow: []EgressRule{{Host: u.Hostname(), Ports: []int{port}}}},
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, kind := range []string{"unconfined", "confined"} {
		t.Run(kind+" process without the job's key", func(t *testing.T) {
			if reason, ok := b.skipped[kind]; ok {
				t.Skip(reason)
			}
			// Each attempt is refused for want of the key (407), not by a broken listener
			// or socket path (-1, 0) or a destination verdict (403, 502).
			want := []string{"proxy GET 407", "proxy CONNECT 407", "relay GET 407", "relay CONNECT 407"}
			if got := b.intruded[kind]; strings.Join(got, "\n") != strings.Join(want, "\n") {
				t.Errorf("intruder got %q, want %q", got, want)
			}
		})
	}

	for i, via := range []string{"proxy", "relay"} {
		if i >= len(b.guest) || b.guest[i] != via+" 200 job-target" {
			t.Errorf("the job's own guest through its %s: %q, want its target's answer", via, b.guest)
		}
	}
	// The key stays on the host: the destination never sees the proxy credential, or the
	// key in any header.
	if b.key == "" {
		t.Error("the engine handed the backend no key")
	}
	mu.Lock()
	for _, h := range seen {
		if v := h.Values("Proxy-Authorization"); len(v) > 0 {
			t.Errorf("the destination received Proxy-Authorization %q", v)
		}
		for name, values := range h {
			for _, v := range values {
				if b.key != "" && strings.Contains(v, b.key) {
					t.Errorf("the destination received the job's key in %s", name)
				}
			}
		}
	}
	mu.Unlock()
	if got := hits.Load(); got != 2 {
		t.Errorf("the job's destination answered %d requests, want only the guest's 2", got)
	}
	if len(res.EgressLog) != 2 {
		t.Errorf("the job's egress log has %d entries, want only the guest's 2: %+v", len(res.EgressLog), res.EgressLog)
	}
	for _, ev := range res.EgressLog {
		if !ev.Allowed {
			t.Errorf("a refused attempt is recorded as the job's: %+v", ev)
		}
	}
	if res.Attestation.EgressDenied != 0 {
		t.Errorf("the job's attestation counts %d denied attempts it never made", res.Attestation.EgressDenied)
	}
}

// The relay refuses a connection without the job's key before it dials the proxy: no
// byte of it is forwarded. A connection that presents the key is forwarded unchanged.
func TestProxyRelayRefusesAConnectionWithoutTheJobsKey(t *testing.T) {
	upstream, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer upstream.Close()
	accepted := make(chan []byte, 4)
	go func() {
		for {
			c, err := upstream.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_ = c.SetReadDeadline(time.Now().Add(testHangBound))
				head, _ := bufio.NewReader(c).ReadString('\n')
				accepted <- []byte(head)
			}()
		}
	}()
	key := strings.Repeat("ab", 32)
	authority := url.UserPassword("sandbox", key).String() + "@" + upstream.Addr().String()
	socket := filepath.Join(shortProxySocketDir(t), "proxy.sock")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	closeRelay, err := startProxyRelay(ctx, socket, authority)
	if err != nil {
		t.Fatal(err)
	}
	defer closeRelay()

	for name, credential := range map[string]string{
		"no key":      "",
		"another key": "Proxy-Authorization: Basic " + basicCredential("sandbox", strings.Repeat("cd", 32)) + "\r\n",
	} {
		c, err := net.DialTimeout("unix", socket, testHangBound)
		if err != nil {
			t.Fatal(err)
		}
		_ = c.SetDeadline(time.Now().Add(testHangBound))
		_, _ = io.WriteString(c, "GET http://203.0.113.7/keyless HTTP/1.1\r\nHost: 203.0.113.7\r\n"+credential+"\r\n")
		_, _ = io.Copy(io.Discard, c) // the relay answers and closes
		_ = c.Close()
		select {
		case head := <-accepted:
			t.Fatalf("%s: the relay forwarded %q to the proxy", name, head)
		default:
		}
	}

	c, err := net.DialTimeout("unix", socket, testHangBound)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	request := "GET http://203.0.113.7/ HTTP/1.1\r\nHost: 203.0.113.7\r\nProxy-Authorization: Basic " + basicCredential("sandbox", key) + "\r\n\r\n"
	if _, err := io.WriteString(c, request); err != nil {
		t.Fatal(err)
	}
	select {
	case head := <-accepted:
		if string(head) != "GET http://203.0.113.7/ HTTP/1.1\r\n" {
			t.Fatalf("the proxy got %q, want the guest's request line unchanged", head)
		}
	case <-time.After(testHangBound):
		t.Fatal("the relay did not forward the job's own connection")
	}
}

// basicCredential is the Basic credential an HTTP client sends for a proxy URL's userinfo.
func basicCredential(user, password string) string {
	req := &http.Request{Header: http.Header{}}
	req.SetBasicAuth(user, password)
	return strings.TrimPrefix(req.Header.Get("Authorization"), "Basic ")
}
