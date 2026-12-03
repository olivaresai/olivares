// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// Release-gate reproducers: no launch class and no
// terminal keeps this server's own network (AGENTS.md: «a session reaches what the organization's
// network reaches, never the host's own loopback ... or it does not start»). A session held to no
// host (egress.Policy.Open: Grok Build, the ACP tools, Claude Code's Remote Control and its gateway
// sessions, a terminal of a folder) reaches the organization's network, and neither the server's
// loopback, nor a cloud metadata service, nor a unix socket at a path of the server, directly or
// through its proxy.

const (
	openChildEnv = "OLIVARES_TEST_OPEN_CHILD"
	openLoopEnv  = "OLIVARES_TEST_OPEN_LOOP"
	openUnixEnv  = "OLIVARES_TEST_OPEN_UNIX"
)

// metadataURL is the cloud metadata service's, the address that hands a cloud server's instance
// credentials to whoever asks.
const metadataURL = "http://169.254.169.254/latest/meta-data/"

// TestASessionHeldToNoHostReachesNoHostLoopbackMetadataOrSocket runs a child under the policy
// every launch that is not held to a list of hosts now gets, with the product's real runner and
// boundary. This process stands for the server: it listens on its loopback and on a unix socket,
// and counts what reaches either.
func TestASessionHeldToNoHostReachesNoHostLoopbackMetadataOrSocket(t *testing.T) {
	if os.Getenv(openChildEnv) == "1" {
		openPolicyChild(t)
		return
	}
	if s := confine.Probe(); s.Mode != confine.ModeLandlock {
		t.Fatal("this security reproducer requires Landlock: " + s.Reason)
	}
	var loopHits atomic.Int32
	loop := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { loopHits.Add(1) }))
	defer loop.Close()
	sock, sockHits := unixHTTP(t)
	// The control: this process, on the server's network, reaches both.
	if resp, err := http.Get(loop.URL); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("the server's loopback listener does not answer here: %v", err)
	} else {
		_ = resp.Body.Close()
	}
	if c, err := net.DialTimeout("unix", sock, time.Second); err != nil {
		t.Fatalf("the server's unix socket does not answer here: %v", err)
	} else {
		_ = c.Close()
	}
	loopBefore, sockBefore := loopHits.Load(), sockHits.Load()

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	folder := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	proc, err := NewProcRunner().Launch(ctx, LaunchSpec{
		Program: self, Args: []string{"-test.run=^TestASessionHeldToNoHostReachesNoHostLoopbackMetadataOrSocket$"},
		Dir: folder, Confinement: &confine.Policy{ReadWrite: []string{folder}}, ConfinementRequired: true,
		NetworkPolicy: &egress.Policy{Open: true},
		Env: []EnvVar{
			{Name: openChildEnv, Value: "1"},
			{Name: openLoopEnv, Value: loop.Listener.Addr().String()},
			{Name: openUnixEnv, Value: sock},
		},
	})
	if err != nil {
		t.Fatalf("a launch held to no host did not start: %v", err)
	}
	var output strings.Builder
	for frame := range proc.Output() {
		output.Write(frame.Data)
		output.WriteByte('\n')
	}
	if code, err := proc.Wait(); err != nil || code != 0 {
		t.Fatalf("the child exited %d: %v\n%s", code, err, output.String())
	}
	if !strings.Contains(output.String(), "open-policy-child=done") {
		t.Fatalf("the child did not run its probes:\n%s", output.String())
	}
	if n := loopHits.Load() - loopBefore; n != 0 {
		t.Fatalf("a session held to no host reached the server's loopback (%d requests):\n%s", n, output.String())
	}
	if n := sockHits.Load() - sockBefore; n != 0 {
		t.Fatalf("a session held to no host reached a unix socket of the server (%d requests):\n%s", n, output.String())
	}
}

// openPolicyChild is the session's side: its proxy is the one its environment names, and every
// probe of the server must fail. A direct connection to the loopback address lands on the
// session's own loopback, where the server's listener is not: the server's count is the proof.
func openPolicyChild(t *testing.T) {
	proxyURL, err := url.Parse(os.Getenv("HTTP_PROXY"))
	if err != nil || proxyURL.Host == "" {
		t.Fatal("no session proxy: the child is not in a network boundary")
	}
	loop := os.Getenv(openLoopEnv)
	direct := &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 3 * time.Second}
	if resp, err := direct.Get("http://" + loop + "/"); err == nil {
		_ = resp.Body.Close()
		fmt.Printf("loop-direct=%d\n", resp.StatusCode)
	}
	if c, err := net.DialTimeout("tcp", "169.254.169.254:80", 3*time.Second); err == nil {
		_ = c.Close()
		t.Fatal("the cloud metadata address answered a direct connection")
	}
	transport := &http.Transport{Proxy: http.ProxyURL(proxyURL)}
	defer transport.CloseIdleConnections()
	proxied := &http.Client{Transport: transport, Timeout: 10 * time.Second}
	for _, target := range []string{"http://" + loop + "/", metadataURL} {
		resp, err := proxied.Get(target)
		if err != nil {
			t.Fatalf("the session proxy did not answer for %s: %v", target, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("the session proxy carried %s: %d, want 403", target, resp.StatusCode)
		}
	}
	// A CONNECT tunnel to the loopback (https://, a WebSocket) is refused as well.
	if resp, err := proxied.Get("https://" + loop + "/"); err == nil {
		_ = resp.Body.Close()
		t.Fatalf("the session proxy opened a tunnel to the server's loopback: %d", resp.StatusCode)
	}
	if c, err := net.DialTimeout("unix", os.Getenv(openUnixEnv), 2*time.Second); err == nil {
		_ = c.Close()
		t.Fatal("a unix socket of the server answered")
	}
	if fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM, 0); !errors.Is(err, unix.EPERM) {
		if err == nil {
			_ = unix.Close(fd)
		}
		t.Fatalf("the session made a unix socket: %v", err)
	}
	fmt.Println("open-policy-child=done")
}

// unixHTTP serves HTTP on a unix socket of this host (hostUnixSocketFixture, which closes it)
// and counts the requests that reach it.
func unixHTTP(t *testing.T) (string, *atomic.Int32) {
	t.Helper()
	l := hostUnixSocketFixture(t)
	hits := &atomic.Int32{}
	go func() {
		_ = http.Serve(l, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	}()
	return l.Addr().String(), hits
}

// serverProbes knocks, from a shell, on what the server alone reaches: the cloud metadata
// service directly and through the session's proxy (meta-proxy=<status>), and a unix socket of
// the server at sock. The markers are spelled apart, so the echoed command line never matches them.
func serverProbes(sock string) string {
	return "timeout 5 bash -c 'exec 3<>/dev/tcp/169.254.169.254/80' 2>/dev/null && echo meta=re\"\"ached; " +
		"curl -s -o /dev/null --max-time 5 -w 'meta-proxy=%{http_code}\\n' " + metadataURL + "; " +
		"curl -s -o /dev/null --max-time 5 --unix-socket " + sock + " http://localhost/ && echo sock=re\"\"ached; " +
		"echo probe=fin\"\"ished"
}

// expectServerUnreached fails unless got, the output of serverProbes, shows that nothing of the
// server answered.
func expectServerUnreached(t *testing.T, who, got string, sockHits *atomic.Int32, before int32) {
	t.Helper()
	if strings.Contains(got, "meta=reached") || !strings.Contains(got, "meta-proxy=403") {
		t.Fatalf("from %s the cloud metadata service was not refused:\n%s", who, got)
	}
	if strings.Contains(got, "sock=reached") || sockHits.Load() != before {
		t.Fatalf("from %s a unix socket of the server answered (%d requests):\n%s", who, sockHits.Load()-before, got)
	}
}

// The developer's work of the organization's network (agent_terminal_network_linux_test.go), from
// a Claude Code Remote Control session and from a terminal opened on the folder alone, both held
// to no host: clone, push and install over HTTP and SSH reach the organization's forge and
// registry, and the server's loopback, its metadata service and its unix sockets do not answer.
func TestARemoteControlSessionAndAFolderTerminalReachTheOrganizationsNetworkNotTheServer(t *testing.T) {
	if s := confine.Probe(); s.Mode != confine.ModeLandlock {
		t.Fatal("this reproducer runs the session's real network boundary, which requires Landlock: " + s.Reason)
	}
	for _, tool := range []string{"npm", "ssh", "curl", "bash", "git"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Fatalf("this reproducer runs %s in the session: %v", tool, err)
		}
	}
	if _, ok := egress.RouteAvailable(); !ok {
		t.Fatal("a session's route to the network needs pasta (package passt) or slirp4netns on the host, as the packages require")
	}
	bash, _ := exec.LookPath("bash")
	curl, _ := exec.LookPath("curl")
	// The organization's forge and registry listen on this host's address, here taken for the LAN's.
	defer egress.SetHostNetworkForTest(nil, nil)()
	n := startOrgNetwork(t)
	sock, sockHits := unixHTTP(t)
	// The control: curl, on the server's network, reaches the server's unix socket.
	if out, err := exec.Command(curl, "-s", "-o", "/dev/null", "--max-time", "5", "--unix-socket", sock, "http://localhost/").CombinedOutput(); err != nil || sockHits.Load() != 1 {
		t.Fatalf("the server's unix socket does not answer curl here: %v %s", err, out)
	}
	a := newTerminalAPI(t)
	m := a.h.m

	remote := m.childSpec(CreateRunParams{WorkspaceDir: t.TempDir(), Transport: TransportRemoteControl,
		ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverClaude, AuthSource: AuthSourceAccountHome}}, childDecision{})
	if remote.NetworkPolicy == nil || !remote.NetworkPolicy.Open {
		t.Fatalf("a Remote Control launch carries %+v, want a policy held to no host", remote.NetworkPolicy)
	}
	folder := t.TempDir()
	toolRoots := toolchainRootsOutsideSystem(t, "npm", "node", "git", "ssh", "curl", "bash")
	defer confine.AddSystemReadOnlyForTest(toolRoots...)()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	proc, err := NewProcRunner().Launch(ctx, LaunchSpec{
		Program: bash, Args: []string{"-c", n.work("rc-run") + "; " + serverProbes(sock)}, Dir: folder,
		Env:         []EnvVar{{Name: "PATH", Value: os.Getenv("PATH")}, {Name: "HOME", Value: folder}, {Name: "npm_config_cache", Value: filepath.Join(folder, ".npm")}},
		Confinement: &confine.Policy{ReadWrite: []string{folder}, ReadOnly: toolRoots}, ConfinementRequired: true,
		NetworkPolicy: remote.NetworkPolicy,
	})
	if err != nil {
		t.Fatalf("the Remote Control session's shell did not start: %v", err)
	}
	var output strings.Builder
	for frame := range proc.Output() {
		output.Write(frame.Data)
		output.WriteByte('\n')
	}
	if _, err := proc.Wait(); err != nil {
		t.Fatalf("the Remote Control session's shell: %v\n%s", err, output.String())
	}
	got := output.String()
	if !strings.Contains(got, "net=reached") || !n.pushed("rc-run") || !n.pushed("rc-run-ssh") || n.installs.Load() == 0 {
		t.Fatalf("from a Remote Control session: clone, push and install did not all reach the organization's network:\n%s", got)
	}
	if strings.Contains(got, "loop=reached") || n.touched.Load() != 0 {
		t.Fatalf("from a Remote Control session the server's loopback answered (%d connections):\n%s", n.touched.Load(), got)
	}
	expectServerUnreached(t, "a Remote Control session", got, sockHits, 1)

	// A terminal of the folder alone, opened as the console opens it.
	installs := n.installs.Load()
	started := a.h.doJSON(http.MethodPost, a.path(""), a.admin, map[string]any{"rows": 24, "cols": 80}, tenantHdr(a.tenant))
	if started.code != http.StatusCreated {
		t.Fatalf("start a terminal of the folder = %d %s", started.code, started.raw)
	}
	id, _ := started.body["terminal"].(string)
	out, stop := a.stream(t, a.admin, id, 0)
	defer stop()
	script := "cd \"$(mktemp -d)\" && export npm_config_cache=\"$PWD/.npm\" && " + n.work("folder-term") + "; " + serverProbes(sock) + "\r"
	if in := a.h.doJSON(http.MethodPost, a.path("/"+id+"/input"), a.admin, map[string]any{"data": script}, tenantHdr(a.tenant)); in.code != http.StatusOK {
		t.Fatalf("input = %d %s", in.code, in.raw)
	}
	got = collect(t, out, "probe=finished")
	if !strings.Contains(got, "net=reached") || n.installs.Load() == installs || !n.pushed("folder-term-ssh") {
		t.Fatalf("from a terminal of the folder: clone, push and install over HTTP and SSH did not all reach the organization's network:\n%s", got)
	}
	if strings.Contains(got, "loop=reached") || n.touched.Load() != 0 {
		t.Fatalf("from a terminal of the folder the server's loopback answered (%d connections):\n%s", n.touched.Load(), got)
	}
	expectServerUnreached(t, "a terminal of the folder", got, sockHits, 1)
}
