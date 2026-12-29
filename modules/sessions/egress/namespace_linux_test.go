// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package egress

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// listenBelow1024 binds a loopback port below 1024, which is what the proof below needs. Not a fixed port: concurrent
// jobs on one host each need one, so a taken port moves to the next. A host that forbids binding below 1024
// (net.ipv4.ip_unprivileged_port_start above 1023 for a user without CAP_NET_BIND_SERVICE) is named in the skip, and
// ci/test-skips.json allows exactly that message for this one test.
func listenBelow1024(t *testing.T) net.Listener {
	t.Helper()
	var last error
	for port := 1023; port >= 1000; port-- {
		listener, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
		if err == nil {
			return listener
		}
		last = err
		if !errors.Is(err, unix.EADDRINUSE) {
			break
		}
	}
	if errors.Is(last, unix.EACCES) || errors.Is(last, unix.EPERM) {
		t.Skipf("PRIVILEGED PORT NOT BINDABLE: this host does not let the test process bind a port below 1024 (net.ipv4.ip_unprivileged_port_start, CAP_NET_BIND_SERVICE): %v", last)
	}
	t.Fatal(last)
	return nil
}

func TestArtifactPrivilegedLoopbackStartsOrNamesCause(t *testing.T) {
	binary := os.Getenv("OLIVARES_TEST_ENGINE_BIN")
	if binary == "" {
		t.Skip("OLIVARES_TEST_ENGINE_BIN is not set")
	}
	binary, err := filepath.Abs(binary)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	// Nothing is logged before the listener: the CI skip reader joins a test's log lines into its skip message, and
	// the allowance for the privileged-port skip is anchored at the start of that message (ci/test-skips.json).
	listener := listenBelow1024(t)
	t.Logf("engine sha256=%x", sha256.Sum256(body))
	provider := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "bound") }))
	_ = provider.Listener.Close()
	provider.Listener = listener
	provider.Start()
	defer provider.Close()
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd, _, err := confine.Command(ctx, confine.Policy{ReadWrite: []string{dir}}, "/usr/bin/curl", "--silent", "--show-error", "--fail", "--max-time", "5", provider.URL)
	if err != nil {
		t.Fatal(err)
	}
	cmd.Path, cmd.Args[0] = binary, binary
	cmd.Dir, cmd.Env = dir, []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "TMPDIR=" + dir}
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	wait, release, _, err := Wrap(ctx, cmd, Policy{Providers: []string{provider.URL}})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err := cmd.Start(); err != nil {
		if errors.Is(err, unix.EPERM) || errors.Is(err, unix.EACCES) {
			t.Logf("privileged loopback provider refused by host before launch: %v", err)
			return
		}
		t.Fatal(err)
	}
	if err := wait(); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_, cause, named := strings.Cut(err.Error(), "failed:")
		cause, _, _ = strings.Cut(cause, "\"")
		if !named || strings.TrimSpace(cause) == "" {
			t.Fatalf("unnamed low-port boundary refusal: %v", err)
		}
		t.Logf("privileged loopback provider refused with setup reason: %v", err)
		return
	}
	if err := cmd.Wait(); err != nil || output.String() != "bound" {
		t.Fatalf("privileged loopback provider: %v, output=%q", err, output.String())
	}
}

func TestEndpointRelayStreamsAuthenticatedMCP(t *testing.T) {
	finish := make(chan struct{})
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" || r.URL.Path != "/session/mcp" {
			t.Error("relay changed authenticated endpoint")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: ready\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-finish:
		case <-r.Context().Done():
		}
	}))
	defer control.Close()
	defer close(finish)
	ds, err := destinations(Policy{Providers: []string{"http://127.0.0.1:1"}, Controls: []string{control.URL + "/session/mcp"}})
	if err != nil {
		t.Fatal(err)
	}
	p, err := startProxy(context.Background(), ds)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	relay := httptest.NewServer(endpointRelay(p.socket, p.key, ds[1]))
	defer relay.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", relay.URL+"/session/mcp", nil)
	req.Header.Set("Authorization", "Bearer fixture")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	if err != nil || line != "data: ready\n" {
		t.Fatalf("MCP stream was buffered: %q %v", line, err)
	}
}

// Exercise helper dispatch in the built engine, not the test executable. This
// supplements (and does not replace) installed-platform session qualification.
func TestArtifactBoundSessionNetwork(t *testing.T) {
	binary := os.Getenv("OLIVARES_TEST_ENGINE_BIN")
	if binary == "" {
		t.Skip("OLIVARES_TEST_ENGINE_BIN is not set")
	}
	binary, err := filepath.Abs(binary)
	if err != nil {
		t.Fatal(err)
	}
	curl, err := exec.LookPath("curl")
	if err != nil {
		t.Fatal(err)
	}
	var forbidden atomic.Int32
	allowed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "bound") }))
	defer allowed.Close()
	_, port, _ := net.SplitHostPort(allowed.Listener.Addr().String())
	listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.2", port))
	if err != nil {
		t.Fatal(err)
	}
	other := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { forbidden.Add(1); w.WriteHeader(http.StatusOK) }))
	_ = other.Listener.Close()
	other.Listener = listener
	other.Start()
	defer other.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	dir := t.TempDir()
	script := `set -eu
"$1" --silent --show-error --fail --max-time 2 "$2"
if "$1" --silent --fail --max-time 2 "$3"; then exit 90; fi
if "$1" --silent --fail --max-time 2 --noproxy '' --proxy "$HTTP_PROXY" "$3"; then exit 91; fi
/bin/sh -c '"$1" --silent --fail --max-time 2 "$2"' sh "$1" "$2"
`
	cmd, _, err := confine.Command(ctx, confine.Policy{ReadWrite: []string{dir}}, "/bin/sh", "-c", script, "sh", curl, allowed.URL, other.URL)
	if err != nil {
		t.Fatal(err)
	}
	cmd.Path, cmd.Args[0] = binary, binary
	cmd.Dir, cmd.Env = dir, []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "TMPDIR=" + dir}
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	ready, release, _, err := Wrap(ctx, cmd, Policy{Providers: []string{allowed.URL}})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := ready(); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("engine boundary: %v: %s", err, output.String())
	}
	if output.String() != "boundbound" || forbidden.Load() != 0 {
		t.Fatalf("output=%q foreign requests=%d", output.String(), forbidden.Load())
	}
	body, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("engine sha256=%x; bound requests from tool and subprocess passed; foreign direct/proxied requests=0", sha256.Sum256(body))
}

// serverLoopback listens on this server's own loopback, on a port below the range that the kernel
// picks from. A session has a loopback of its own where its bridge to the proxy has a port of that
// range: with the same number, a probe of the server's listener meets the bridge and counts as a leak.
func serverLoopback(t *testing.T) net.Listener {
	t.Helper()
	for port := 20000; port < 30000; port++ {
		if l, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port))); err == nil {
			return l
		}
	}
	t.Fatal("no free port on the server's loopback between 20000 and 30000")
	return nil
}

// The session's own route, through the real engine helper and the host's stack (pasta,
// or slirp4netns): from the confined tool, a TCP connection and a UDP datagram reach a server on
// the host's network directly (no proxy carries them), and a listener on the host's own loopback,
// by its address and through the session's gateway, is never reached. The SELinux measurement of
// the Server image runs it in the engine's domain.
func TestArtifactRoutedSessionNetwork(t *testing.T) {
	binary := os.Getenv("OLIVARES_TEST_ENGINE_BIN")
	if binary == "" {
		t.Skip("OLIVARES_TEST_ENGINE_BIN is not set")
	}
	// The server of the organisation's network listens on this host's address, here taken for the LAN's.
	defer SetHostNetworkForTest(nil, nil)()
	if kind, ok := RouteAvailable(); !ok {
		t.Fatal("no route stack on this host: install passt (pasta) or slirp4netns")
	} else {
		t.Logf("route stack: %s", kind)
	}
	binary, err := filepath.Abs(binary)
	if err != nil {
		t.Fatal(err)
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatal(err)
	}
	ip := lanIP(t)
	var reached, loopTouched, datagrams atomic.Int32
	accept := func(l net.Listener, n *atomic.Int32) {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			n.Add(1)
			_, _ = io.WriteString(c, "org\n")
			_ = c.Close()
		}
	}
	lan := lanListen(t)
	defer lan.Close()
	go accept(lan, &reached)
	loop := serverLoopback(t)
	defer loop.Close()
	go accept(loop, &loopTouched)
	udp, err := net.ListenPacket("udp4", net.JoinHostPort(ip, "0"))
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	go func() {
		buf := make([]byte, 64)
		for {
			if _, _, err := udp.ReadFrom(buf); err != nil {
				return
			}
			datagrams.Add(1)
		}
	}()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "bound") }))
	defer provider.Close()
	_, lanPort, _ := net.SplitHostPort(lan.Addr().String())
	_, loopPort, _ := net.SplitHostPort(loop.Addr().String())
	_, udpPort, _ := net.SplitHostPort(udp.LocalAddr().String())
	// The probes a developer's tools make: a server on the network (it answers), the well-known
	// ports of SSH, PostgreSQL and MySQL (nothing listens: the attempt itself is what is measured),
	// a datagram, the SSH client, and the host's own loopback (never reached).
	// Each probe says what it met and how long it took (ms): a refusal of the session's own route is
	// immediate («Permission denied»), the session's own loopback answers «Connection refused» at
	// once, and nothing waits out a timeout (exit 124) to pass.
	probes := `probe() { local name=$1; shift; local t0=$EPOCHREALTIME out rc
  out=$("$@" 2>&1); rc=$?
  local ms=$(( (${EPOCHREALTIME/./} - ${t0/./}) / 1000 ))
  case "$rc:$out" in
    0:*|*"Permission denied (publickey"*) echo "probe $name reached ${ms}ms" ;;
    124:*) echo "probe $name timeout ${ms}ms" ;;
    *"Permission denied"*) echo "probe $name denied ${ms}ms" ;;
    *"Connection refused"*) echo "probe $name refused ${ms}ms" ;;
    *) echo "probe $name other(${rc}) ${ms}ms" ;;
  esac; }
exec 3<>/dev/tcp/` + ip + `/` + lanPort + ` && head -n1 <&3 && exec 3<&-
for p in 22 5432 3306; do probe "port$p" timeout 3 bash -c "exec 5<>/dev/tcp/` + ip + `/$p"; done
for i in 1 2 3; do echo datagram >/dev/udp/` + ip + `/` + udpPort + `; done
command -v ssh >/dev/null && probe ssh timeout 10 ssh -o BatchMode=yes -o ConnectTimeout=3 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -p 22 probe@` + ip + ` true
probe loopback timeout 5 bash -c "exec 4<>/dev/tcp/127.0.0.1/` + loopPort + `"
probe gateway timeout 5 bash -c "exec 4<>/dev/tcp/` + routeGateway + `/` + loopPort + `"
true
`
	type pass struct {
		name, domain, program string
		args                  []string
	}
	passes := []pass{
		{name: "engine command", program: bash, args: []string{"-c", probes}},
		// A person's terminal shell: the confine helper names its domain under the Server's policy.
		{name: "terminal", domain: confine.TerminalDomain, program: bash, args: []string{"-c", probes}},
	}
	// A tool and the commands it runs: a shell installed as a tool (the Server's measurement labels
	// it as one) runs the probes itself and through the shell it starts.
	if tool := os.Getenv("OLIVARES_TEST_TOOL_SHELL"); tool != "" {
		passes = append(passes, pass{name: "tool and its command", program: tool, args: []string{"-c", probes + "\n" + bash + " -c '" + strings.ReplaceAll(probes, "'", "'\\''") + "'"}})
	}
	want := int32(0)
	for _, ps := range passes {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		dir := t.TempDir()
		folder, err := os.Open(dir)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		cmd, _, err := confine.CommandWithExecDomain(ctx, confine.Policy{ReadWrite: []string{dir}}, true, folder, nil, nil, nil, ps.domain, ps.program, ps.args...)
		defer folder.Close()
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		cmd.Path, cmd.Args[0] = binary, binary
		cmd.Dir, cmd.Env = dir, []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "TMPDIR=" + dir}
		var output bytes.Buffer
		cmd.Stdout, cmd.Stderr = &output, &output
		ready, release, _, err := Wrap(ctx, cmd, Policy{Providers: []string{provider.URL}})
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			release()
			cancel()
			t.Fatal(err)
		}
		if err := ready(); err != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			release()
			cancel()
			t.Fatalf("%s: %v", ps.name, err)
		}
		err = cmd.Wait()
		release()
		cancel()
		if err != nil {
			t.Fatalf("%s: routed session: %v: %s", ps.name, err, output.String())
		}
		want += int32(strings.Count(output.String(), "org"))
		if !strings.Contains(output.String(), "org") {
			t.Errorf("%s: the session did not reach the network directly: %s", ps.name, output.String())
		}
		for _, line := range strings.Split(output.String(), "\n") {
			if strings.HasPrefix(line, "probe ") {
				t.Logf("%s: %s", ps.name, line)
			}
		}
		// The session's own loopback has nothing listening: refused at once. The gateway's address is
		// no destination of the session: its route refuses it at once.
		for _, want := range []string{"probe loopback refused", "probe gateway denied"} {
			if strings.Count(output.String(), want) != strings.Count(output.String(), "probe "+strings.Fields(want)[1]+" ") {
				t.Errorf("%s: want every %q: %s", ps.name, want, output.String())
			}
		}
	}
	deadline := time.Now().Add(3 * time.Second)
	for datagrams.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if reached.Load() != want || datagrams.Load() == 0 || loopTouched.Load() != 0 {
		t.Fatalf("tcp %d (want %d), udp %d, host loopback %d (want 0)", reached.Load(), want, datagrams.Load(), loopTouched.Load())
	}
}

// The session's own route never reaches the server itself. From
// the confined tool, a TCP connection and a datagram to the host's own address on its LAN and a
// connection to the clouds' metadata services fail at once (prohibit routes in the session's
// namespace: EACCES), and the host's listeners see nothing.
func TestArtifactTheRouteNeverReachesTheServerItself(t *testing.T) {
	binary := os.Getenv("OLIVARES_TEST_ENGINE_BIN")
	if binary == "" {
		t.Skip("OLIVARES_TEST_ENGINE_BIN is not set")
	}
	if _, ok := RouteAvailable(); !ok {
		t.Fatal("no route stack on this host: install passt (pasta) or slirp4netns")
	}
	binary, err := filepath.Abs(binary)
	if err != nil {
		t.Fatal(err)
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatal(err)
	}
	ip := lanIP(t)
	var touched, datagrams atomic.Int32
	own := lanListen(t)
	defer own.Close()
	go func() {
		for {
			c, err := own.Accept()
			if err != nil {
				return
			}
			touched.Add(1)
			_ = c.Close()
		}
	}()
	udp, err := net.ListenPacket("udp4", net.JoinHostPort(ip, "0"))
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	go func() {
		buf := make([]byte, 64)
		for {
			if _, _, err := udp.ReadFrom(buf); err != nil {
				return
			}
			datagrams.Add(1)
		}
	}()
	_, ownPort, _ := net.SplitHostPort(own.Addr().String())
	_, udpPort, _ := net.SplitHostPort(udp.LocalAddr().String())
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer provider.Close()
	// 192.0.2.1 (TEST-NET-1) is nobody's server: its route is the ordinary one, so the attempt is not
	// refused there (it times out or finds no host). Were the server's network unreadable, everything
	// would be refused, and this tells the two apart.
	metadata := []string{"169.254.169.254/80", "fd00:ec2::254/80", "fd00:ec2::23/80", "fd20:ce::254/80", "fd00:c1::a9fe:a9fe/80", "fd00:a9fe:a9fe::1/80", "fd00:42::42/80",
		"100.100.100.200/80", "100.96.0.96/80", "168.63.129.16/80", "192.0.0.192/80"}
	script := `for target in ` + ip + `/` + ownPort + ` ` + strings.Join(metadata, " ") + ` 192.0.2.1/9; do
  out=$(timeout 5 bash -c "exec 3<>/dev/tcp/$target" 2>&1) && echo "reached $target" || { case "$out" in *"Permission denied"*) echo "denied $target" ;; *) echo "other $target: $out" ;; esac; }
done
echo datagram >/dev/udp/` + ip + `/` + udpPort + ` 2>/dev/null && echo "sent datagram" || echo "denied datagram"
`
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	dir := t.TempDir()
	cmd, _, err := confine.Command(ctx, confine.Policy{ReadWrite: []string{dir}}, bash, "-c", script)
	if err != nil {
		t.Fatal(err)
	}
	cmd.Path, cmd.Args[0] = binary, binary
	cmd.Dir, cmd.Env = dir, []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "TMPDIR=" + dir}
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	ready, release, _, err := Wrap(ctx, cmd, Policy{Providers: []string{provider.URL}})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := ready(); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("routed session: %v: %s", err, output.String())
	}
	got := output.String()
	for _, want := range append([]string{ip + "/" + ownPort, "datagram"}, metadata...) {
		if !strings.Contains(got, "denied "+want+"\n") {
			t.Errorf("want %q denied to the session: %s", want, got)
		}
	}
	if strings.Contains(got, "denied 192.0.2.1/9") {
		t.Errorf("an address that is not the server's was refused: the route refuses everything (the server's network unread?): %s", got)
	}
	time.Sleep(500 * time.Millisecond)
	if touched.Load() != 0 || datagrams.Load() != 0 {
		t.Fatalf("the server's own address saw %d connections and %d datagrams from the session: %s", touched.Load(), datagrams.Load(), got)
	}
}

// The server's own link-local addresses are the server's too. pasta reaches an IPv6
// fe80 address on the interface it names, so a session asking for the host's fe80 address over its
// own interface would reach the host; a prohibit route refuses it, and the host's listener there sees
// nothing. On a host whose route gives the session no IPv6 the case does not arise and the test says
// so.
func TestArtifactTheRouteNeverReachesTheServersLinkLocalAddresses(t *testing.T) {
	binary := os.Getenv("OLIVARES_TEST_ENGINE_BIN")
	if binary == "" {
		t.Skip("OLIVARES_TEST_ENGINE_BIN is not set")
	}
	if _, ok := RouteAvailable(); !ok {
		t.Fatal("no route stack on this host: install passt (pasta) or slirp4netns")
	}
	binary, err := filepath.Abs(binary)
	if err != nil {
		t.Fatal(err)
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatal(err)
	}
	// The host's own fe80 address, on an interface that is up.
	var host netip.Addr
	var hostIf string
	ifaces, _ := net.Interfaces()
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := iface.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok {
				if ip, ok := netip.AddrFromSlice(n.IP); ok && ip.Is6() && ip.IsLinkLocalUnicast() {
					host, hostIf = ip, iface.Name
				}
			}
		}
		if host.IsValid() {
			break
		}
	}
	if !host.IsValid() {
		t.Skip("this host has no IPv6 link-local address")
	}
	var touched atomic.Int32
	l, err := net.Listen("tcp6", net.JoinHostPort(host.WithZone(hostIf).String(), "0"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			touched.Add(1)
			_ = c.Close()
		}
	}()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer provider.Close()
	// Inside the session: its own interfaces with a link-local IPv6 address, from the kernel's list.
	script := `found=
while read -r addr idx plen scope flags name; do
  [ "$scope" = 20 ] && [ "$name" != lo ] && found=1 && {
    out=$(timeout 5 bash -c "exec 3<>/dev/tcp/` + host.String() + `%$name/` + port + `" 2>&1) && echo "reached $name" || {
      case "$out" in *"Permission denied"*) echo "denied $name" ;; *) echo "other $name: $out" ;; esac; }
  }
done < /proc/net/if_inet6
[ -n "$found" ] || echo "no-ipv6"
`
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	dir := t.TempDir()
	cmd, _, err := confine.Command(ctx, confine.Policy{ReadWrite: []string{dir}}, bash, "-c", script)
	if err != nil {
		t.Fatal(err)
	}
	cmd.Path, cmd.Args[0] = binary, binary
	cmd.Dir, cmd.Env = dir, []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "TMPDIR=" + dir}
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	ready, release, _, err := Wrap(ctx, cmd, Policy{Providers: []string{provider.URL}})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := ready(); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatal(err)
	}
	_ = cmd.Wait()
	got := output.String()
	t.Logf("the host's %s on %s; from the session: %s", host, hostIf, strings.TrimSpace(got))
	if strings.Contains(got, "no-ipv6") {
		t.Skip("the route gives this session no IPv6 on this host: nothing to reach")
	}
	if strings.Contains(got, "reached") || touched.Load() != 0 {
		t.Fatalf("the session reached the host's own link-local address (%d connections): %s", touched.Load(), got)
	}
	if !strings.Contains(got, "denied") {
		t.Fatalf("the session's attempt was not refused by its route: %s", got)
	}
}

// When the engine goes, the helper refuses everything but the stack's DNS;
// a server address inside the session's own 169.254.1.0/24 is refused then too, not reachable
// again once its single refusal is lifted. The engine here sends its first list and closes the
// connection (end of stream). The Server image's measurement gives the host 169.254.1.7; a host
// without an address in that network has nothing to reach and the test says so.
func TestArtifactAfterTheEngineGoesTheServersAddressInTheSessionNetworkIsRefused(t *testing.T) {
	binary := os.Getenv("OLIVARES_TEST_ENGINE_BIN")
	if binary == "" {
		t.Skip("OLIVARES_TEST_ENGINE_BIN is not set")
	}
	if _, ok := RouteAvailable(); !ok {
		t.Fatal("no route stack on this host: install passt (pasta) or slirp4netns")
	}
	session := netip.MustParsePrefix(routeNetwork)
	var host netip.Addr
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok {
			if ip, ok := netip.AddrFromSlice(n.IP); ok && session.Contains(ip.Unmap()) {
				host = ip.Unmap()
			}
		}
	}
	if !host.IsValid() {
		t.Skip("this host holds no address in " + routeNetwork)
	}
	binary, err := filepath.Abs(binary)
	if err != nil {
		t.Fatal(err)
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatal(err)
	}
	var touched atomic.Int32
	l, err := net.Listen("tcp4", net.JoinHostPort(host.String(), "0"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			touched.Add(1)
			_ = c.Close()
		}
	}()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	saved := routeWatch
	routeWatch = func(conn net.Conn, guards *guardSource, _ time.Duration, _ <-chan struct{}) {
		_, _ = io.WriteString(conn, refusedLine(guards.current()))
		_ = conn.Close() // the engine is gone
	}
	defer func() { routeWatch = saved }()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer provider.Close()
	script := `sleep 1
out=$(timeout 5 bash -c "exec 3<>/dev/tcp/` + host.String() + `/` + port + `" 2>&1); rc=$?
case "$rc:$out" in 0:*) echo reached ;; 124:*) echo timeout ;; *"Permission denied"*) echo denied ;; *) echo "other $rc $out" ;; esac
`
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	dir := t.TempDir()
	cmd, _, err := confine.Command(ctx, confine.Policy{ReadWrite: []string{dir}}, bash, "-c", script)
	if err != nil {
		t.Fatal(err)
	}
	cmd.Path, cmd.Args[0] = binary, binary
	cmd.Dir, cmd.Env = dir, []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "TMPDIR=" + dir}
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	ready, release, _, err := Wrap(ctx, cmd, Policy{Providers: []string{provider.URL}})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := ready(); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatal(err)
	}
	_ = cmd.Wait()
	if got := strings.TrimSpace(output.String()); got != "denied" || touched.Load() != 0 {
		t.Fatalf("after the engine went, the server's %s: %q (%d connections), want an immediate refusal", host, got, touched.Load())
	}
}

// The proxy's guard reads the server's network in the engine's own process: its interfaces, the
// kernel's description of its bridges and their ports' drivers. From a confined session, a request
// through the proxy to the host's own address is refused as the server's own network, never as a
// network that could not be read: on the Server image that is the engine's domain being let read
// what the guard reads (fail closed would refuse every destination otherwise).
func TestArtifactTheProxyReadsTheServersNetwork(t *testing.T) {
	binary := os.Getenv("OLIVARES_TEST_ENGINE_BIN")
	if binary == "" {
		t.Skip("OLIVARES_TEST_ENGINE_BIN is not set")
	}
	binary, err := filepath.Abs(binary)
	if err != nil {
		t.Fatal(err)
	}
	curl, err := exec.LookPath("curl")
	if err != nil {
		t.Fatal(err)
	}
	var hits atomic.Int32
	own := lanListen(t)
	defer own.Close()
	go func() {
		for {
			c, err := own.Accept()
			if err != nil {
				return
			}
			hits.Add(1)
			_ = c.Close()
		}
	}()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer provider.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	dir := t.TempDir()
	cmd, _, err := confine.Command(ctx, confine.Policy{ReadWrite: []string{dir}}, curl, "-s", "--max-time", "10", "http://"+own.Addr().String()+"/")
	if err != nil {
		t.Fatal(err)
	}
	cmd.Path, cmd.Args[0] = binary, binary
	cmd.Dir, cmd.Env = dir, []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "TMPDIR=" + dir}
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	ready, release, _, err := Wrap(ctx, cmd, Policy{Providers: []string{provider.URL}})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := ready(); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatal(err)
	}
	_ = cmd.Wait()
	want := refusedDestination{refusedOwn}.Error()
	if !strings.Contains(output.String(), want) || strings.Contains(output.String(), refusedUnreadable) || hits.Load() != 0 {
		t.Fatalf("through the proxy to the host's own address: %q (%d connections), want exactly %q", output.String(), hits.Load(), want)
	}
}

// On the Server image, enforcing (release owner, 2026-11-18): a folder's terminal and the commands a tool runs share
// the host's network, and never reach the engine's database, password or not: a local PostgreSQL listens on a
// postgresql_port_t port, which the policy leaves out of their any-port grant. A database the folder's own project runs
// on another port answers both. The measurement starts both listeners on the host's loopback and names their ports;
// it labels a shell as an installed tool (OLIVARES_TEST_TOOL_SHELL), whose shell enters the command domain.
func TestArtifactTerminalsAndCommandsNeverReachTheEnginesDatabase(t *testing.T) {
	binary, tool := os.Getenv("OLIVARES_TEST_ENGINE_BIN"), os.Getenv("OLIVARES_TEST_TOOL_SHELL")
	db, project := os.Getenv("OLIVARES_TEST_ENGINE_DB_PORT"), os.Getenv("OLIVARES_TEST_PROJECT_DB_PORT")
	if binary == "" || tool == "" || db == "" || project == "" {
		t.Skip("the Server image's measurement sets OLIVARES_TEST_ENGINE_BIN, OLIVARES_TEST_TOOL_SHELL and the two database ports")
	}
	if enforce, err := os.ReadFile("/sys/fs/selinux/enforce"); err != nil || strings.TrimSpace(string(enforce)) != "1" {
		t.Fatal("this measures the Server image's policy: SELinux must be enforcing")
	}
	binary, err := filepath.Abs(binary)
	if err != nil {
		t.Fatal(err)
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatal(err)
	}
	probe := `out=$( (exec 3<>/dev/tcp/127.0.0.1/` + db + `) 2>&1 ) && echo db=reached || { case "$out" in *"Permission denied"*) echo db=denied ;; *) echo "db=other $out" ;; esac; }
(exec 4<>/dev/tcp/127.0.0.1/` + project + `) 2>/dev/null && echo project=reached
true`
	for _, ps := range []struct {
		name, domain, program string
		args                  []string
	}{
		{name: "folder terminal", domain: confine.TerminalDomain, program: bash, args: []string{"-c", probe}},
		{name: "command a tool runs", program: tool, args: []string{"-c", "exec " + bash + " -c '" + strings.ReplaceAll(probe, "'", "'\\''") + "'"}},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		dir := t.TempDir()
		folder, err := os.Open(dir)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		cmd, _, err := confine.CommandWithExecDomain(ctx, confine.Policy{ReadWrite: []string{dir}}, true, folder, nil, nil, nil, ps.domain, ps.program, ps.args...)
		if err != nil {
			_ = folder.Close()
			cancel()
			t.Fatal(err)
		}
		cmd.Path, cmd.Args[0] = binary, binary
		cmd.Dir, cmd.Env = dir, []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "TMPDIR=" + dir}
		out, err := cmd.CombinedOutput()
		_ = folder.Close()
		cancel()
		if err != nil {
			t.Fatalf("%s: %v: %s", ps.name, err, out)
		}
		if !strings.Contains(string(out), "db=denied") || !strings.Contains(string(out), "project=reached") {
			t.Errorf("%s: want the engine's database denied and the project's reached: %s", ps.name, out)
		}
	}
}

// The session's tool reaches its provider through the real namespace, helper and
// proxy: its own key is forwarded, another key is refused, and the refusal names
// the header and no value.
func TestArtifactBoundSessionForwardsOnlyItsKey(t *testing.T) {
	binary := os.Getenv("OLIVARES_TEST_ENGINE_BIN")
	if binary == "" {
		t.Skip("OLIVARES_TEST_ENGINE_BIN is not set")
	}
	binary, err := filepath.Abs(binary)
	if err != nil {
		t.Fatal(err)
	}
	curl, err := exec.LookPath("curl")
	if err != nil {
		t.Fatal(err)
	}
	var reached atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { reached.Add(1); _, _ = io.WriteString(w, "bound") }))
	defer provider.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	dir := t.TempDir()
	script := `set -eu
"$1" --silent --show-error --fail --max-time 3 -H "X-Api-Key: $3" "$2"
if "$1" --silent --fail --max-time 3 -H "X-Api-Key: $4" "$2"; then exit 90; fi
if "$1" --silent --fail --max-time 3 -H "Authorization: Bearer $4" "$2"; then exit 91; fi
"$1" --silent --show-error --fail --max-time 3 "$2"
`
	cmd, _, err := confine.Command(ctx, confine.Policy{ReadWrite: []string{dir}}, "/bin/sh", "-c", script, "sh", curl, provider.URL, ownKey, otherKey)
	if err != nil {
		t.Fatal(err)
	}
	cmd.Path, cmd.Args[0] = binary, binary
	cmd.Dir, cmd.Env = dir, []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "TMPDIR=" + dir}
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	seen := &refusals{}
	ready, release, _, err := Wrap(ctx, cmd, keyedPolicy(provider.URL, seen))
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := ready(); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("engine boundary: %v: %s", err, output.String())
	}
	_, port, _ := net.SplitHostPort(provider.Listener.Addr().String())
	want := []Refusal{{Host: "127.0.0.1", Header: "X-Api-Key"}, {Host: "127.0.0.1", Header: "Authorization"}}
	if output.String() != "boundbound" || reached.Load() != 2 || !slices.Equal(seen.all(), want) {
		t.Fatalf("output=%q provider requests=%d refusals=%v (provider port %s), want boundbound, 2, %v", output.String(), reached.Load(), seen.all(), port, want)
	}
	body, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("engine sha256=%x; own key forwarded twice, another key refused in X-Api-Key and Authorization", sha256.Sum256(body))
}

// the regression: on the Olivares Server a session's relay may bind only a labeled local model
// runtime port; a refusal names the command that labels a custom one.
func TestARefusedRelayPortNamesTheLabelCommand(t *testing.T) {
	refused := relayListenError(&net.OpError{Op: "listen", Net: "tcp", Err: os.NewSyscallError("bind", unix.EACCES)}, "1235")
	if !errors.Is(refused, unix.EACCES) {
		t.Fatalf("the cause is kept: %v", refused)
	}
	// The command looks for the port before it labels it: on Enterprise Linux 10 `semanage port -a` takes a port from
	// the service that has it.
	if !strings.Contains(refused.Error(), "sudo semanage port -l | awk -v p=1235 -v t=tcp '") ||
		!strings.Contains(refused.Error(), "' && sudo semanage port -a -t olivares_model_runtime_port_t -p tcp 1235 (") {
		t.Fatalf("a refused port must name the command that checks and labels it: %v", refused)
	}
	inUse := relayListenError(&net.OpError{Op: "listen", Net: "tcp", Err: os.NewSyscallError("bind", unix.EADDRINUSE)}, "1235")
	if strings.Contains(inUse.Error(), "semanage") {
		t.Fatalf("only a refusal is about the label: %v", inUse)
	}
	// 1234, 8000 and 8080 keep the base policy's own types where olivares-selinux runs alone: a refusal there names
	// the boolean that lets a session use them, never a command that takes the port from the service that holds it.
	for _, port := range []string{"1234", "8000", "8080"} {
		refused := relayListenError(&net.OpError{Op: "listen", Net: "tcp", Err: os.NewSyscallError("bind", unix.EACCES)}, port)
		if !errors.Is(refused, unix.EACCES) {
			t.Fatalf("%s: the cause is kept: %v", port, refused)
		}
		if !strings.Contains(refused.Error(), "setsebool -P olivares_engine_connect_local_models on") ||
			strings.Contains(refused.Error(), "semanage") {
			t.Fatalf("%s: a refused runtime default port must name the boolean, not a relabel: %v", port, refused)
		}
	}
}

// Measured on AlmaLinux 10.2 enforcing with the 1.0.0 policy: a terminal was refused with «mount layer: cover
// /etc/ssh/ssh_config.d: permission denied … enable unprivileged user/network namespaces and Landlock», which
// were enabled; the cause was an SELinux denial. On a host with SELinux, a «permission denied» names the
// audit log and the policy package first.
func TestBoundaryRemedyNamesSELinuxForAPermissionDenied(t *testing.T) {
	prevEnforce, prevCur := selinuxEnforcePath, selinuxCurrentAttrPath
	t.Cleanup(func() {
		selinuxEnforcePath = prevEnforce
		selinuxCurrentAttrPath = prevCur
	})
	dir := t.TempDir()
	enforce := filepath.Join(dir, "enforce")
	current := filepath.Join(dir, "current")
	if err := os.WriteFile(enforce, []byte("1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(current, []byte("system_u:system_r:olivares_t:s0\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
	denied := "mount layer: cover /etc/ssh/ssh_config.d: permission denied"
	selinuxEnforcePath = enforce
	selinuxCurrentAttrPath = current
	got := boundaryRemedy(denied)
	// --input-logs: without it ausearch reads its standard input whenever that is not a terminal (a script, a
	// command over ssh) and answers «<no matches>» while the log holds the denial.
	for _, part := range []string{"SELinux", "ausearch --input-logs -m AVC", "rpm -q olivares-selinux"} {
		if !strings.Contains(got, part) {
			t.Errorf("remedy %q must contain %q", got, part)
		}
	}
	if strings.Contains(got, "enable unprivileged user/network namespaces") {
		t.Errorf("SELinux boundary remedy %q must not append namespace-only text", got)
	}
	if got := boundaryRemedy("user namespace: operation not permitted"); strings.Contains(got, "SELinux") {
		t.Errorf("remedy %q names SELinux for another cause", got)
	}
	// Plain DAC permission denied outside boundary operations must not blame SELinux.
	if got := boundaryRemedy("open /srv/team/file: permission denied"); strings.Contains(got, "SELinux") {
		t.Errorf("remedy %q blames SELinux for plain DAC permission denied", got)
	}
	// Permissive mode (enforce=0) never refuses access and must not blame SELinux.
	if err := os.WriteFile(enforce, []byte("0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := boundaryRemedy(denied); strings.Contains(got, "SELinux") {
		t.Errorf("remedy %q blames SELinux in Permissive mode", got)
	}
	// Unconfined engine (unconfined_service_t) must not blame SELinux.
	if err := os.WriteFile(enforce, []byte("1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(current, []byte("system_u:system_r:unconfined_service_t:s0\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := boundaryRemedy(denied); strings.Contains(got, "SELinux") {
		t.Errorf("remedy %q blames SELinux outside olivares_t", got)
	}
	// Non-SELinux host (Debian/Ubuntu) must not name SELinux.
	selinuxEnforcePath = filepath.Join(dir, "absent")
	if got := boundaryRemedy(denied); strings.Contains(got, "SELinux") {
		t.Errorf("remedy %q names SELinux on a host without it", got)
	}
}

// A boundary refused by a helper that is not the engine's own binary (an update replaced the file
// while the engine ran) names that cause and its remedy, and asks nothing of the host.
func TestABoundaryRefusedByAReplacedBinaryNamesTheUpdate(t *testing.T) {
	reason := "filesystem confinement failed: unexpected confinement argument; the engine that started this helper runs the binary an update replaced, not the one now at its path; the engine still runs the binary an update replaced: the service restarts by itself at the end of the update, or restart it now: sudo systemctl restart olivares"
	got := boundaryRemedy(reason)
	if strings.Contains(got, "namespaces") || strings.Contains(got, "Landlock") || strings.Contains(got, "SELinux") || !strings.Contains(got, "sudo systemctl restart olivares") {
		t.Fatalf("boundaryRemedy = %q", got)
	}
}

// A boundary that failed names namespaces and Landlock only on a host that does not give the
// engine one of them, and says which; on a host that gives both it says they are not the cause.
func TestTheBoundaryRemedyAsksForNamespacesOnlyWhereTheHostLacksThem(t *testing.T) {
	was := hostBoundaryMissing
	t.Cleanup(func() { hostBoundaryMissing = was })
	reason := "helper exited before reporting readiness"
	hostBoundaryMissing = func() string { return "" }
	got := boundaryRemedy(reason)
	if strings.Contains(got, "enable unprivileged") || got != HostBoundaryPresentRemedy {
		t.Fatalf("on a host that has them, boundaryRemedy = %q", got)
	}
	hostBoundaryMissing = func() string {
		return "Landlock: Landlock is disabled at boot on this kernel (add landlock to the lsm= list)"
	}
	got = boundaryRemedy(reason)
	if !strings.Contains(got, "enable unprivileged user/network namespaces and Landlock") || !strings.Contains(got, "add landlock to the lsm= list") {
		t.Fatalf("on a host without Landlock, boundaryRemedy = %q", got)
	}
}

// The probe tries the namespaces the way a session's helper gets them and runs no program: on a
// host where a child can be cloned into a new user and network namespace, it finds them.
func TestTheHostBoundaryProbeFindsTheNamespacesAHelperGets(t *testing.T) {
	direct := exec.Command("/bin/true")
	direct.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWNET,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: os.Getuid(), HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: os.Getgid(), HostID: os.Getgid(), Size: 1}},
	}
	directErr := direct.Run()
	got := HostBoundaryMissing()
	if directErr == nil && strings.Contains(got, "namespaces") {
		t.Fatalf("a child cloned into both namespaces ran here, but the probe says %q", got)
	}
	if directErr != nil && !strings.Contains(got, "namespaces") {
		t.Fatalf("no child could be cloned into both namespaces here (%v), but the probe says %q", directErr, got)
	}
	if _, err := os.Stat(namespaceProbeProgram); err == nil {
		t.Fatalf("%s exists", namespaceProbeProgram)
	}
}
