// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package egress

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/sessions/internal/unixsock"
)

// longTempDir sets TMPDIR to a directory under which every relay socket path (the eg-
// directory, then proxy.sock, ready.sock or pv.sock) is over the limit for a unix socket
// (108 bytes with its NUL), as a runner's work directory or an operator's TMPDIR can be,
// and returns it. The path is not shortened anywhere: the engine is what must cope.
func longTempDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), strings.Repeat("a-long-temporary-directory-", 4))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if n := len(filepath.Join(dir, "eg-0000000000", "pv.sock")); n <= unixsock.PathMax {
		t.Fatalf("the shortest relay socket path would be %d bytes, within the limit: the test would prove nothing", n)
	}
	t.Setenv("TMPDIR", dir)
	return dir
}

// proxy.sock: the engine binds it, and the relay in the session dials it for every
// connection the tool makes. Under a TMPDIR longer than a socket path, the proxy starts, a
// request the policy admits reaches the endpoint through the relay, and the proxy, reached
// over the same long path, still refuses a destination the policy does not admit. Before,
// startProxy refused: «session proxy socket path is N bytes, over the 107-byte Unix socket
// limit».
func TestTheProxySocketIsReachedUnderATempDirLongerThanASocketPath(t *testing.T) {
	longTempDir(t)
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "the-endpoint-answered\n")
	}))
	defer control.Close()
	ds, err := destinations(Policy{Providers: []string{"http://127.0.0.1:1"}, Controls: []string{control.URL + "/session/mcp"}})
	if err != nil {
		t.Fatal(err)
	}
	p, err := startProxy(t.Context(), ds)
	if err != nil {
		t.Fatalf("the proxy did not start: %v", err)
	}
	defer p.close()
	if len(p.socket) <= unixsock.PathMax {
		t.Fatalf("proxy.sock is %d bytes, within the limit: the test would prove nothing", len(p.socket))
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	// Admitted: a control endpoint takes GET, POST or DELETE on its exact path, with a
	// bearer token (allowedDestination), as TestEndpointRelayStreamsAuthenticatedMCP sends.
	relay := httptest.NewServer(endpointRelay(p.socket, p.key, ds[1]))
	defer relay.Close()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, relay.URL+"/session/mcp", nil)
	req.Header.Set("Authorization", "Bearer fixture")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	if resp.StatusCode != http.StatusOK || line != "the-endpoint-answered\n" {
		t.Fatalf("through the relay: %s %q %v, want the endpoint's answer", resp.Status, line, err)
	}

	// Not admitted: the proxy itself, dialed as the relay dials it, refuses a destination
	// outside the policy.
	conn, err := dialSessionProxy(ctx, p.socket, p.key)
	if err != nil {
		t.Fatalf("the proxy socket was not reached: %v", err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(testHangBound)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, "GET http://192.0.2.1/ HTTP/1.1\r\nHost: 192.0.2.1\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	refused, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(refused.Body)
	refused.Body.Close()
	if refused.StatusCode != http.StatusForbidden || !strings.Contains(string(body), "session destination denied") {
		t.Fatalf("a destination outside the policy: %s %q, want the proxy's 403", refused.Status, body)
	}
}

// ready.sock: the engine binds it, and the relay helper in the container, another
// process, dials it to report. Under a TMPDIR longer than a socket path, the helper's
// report reaches the engine. Here the helper is given an empty policy, so what it reports is
// its setup failure. Before, PrepareContainer refused at the proxy socket.
func TestTheReadySocketIsReachedUnderATempDirLongerThanASocketPath(t *testing.T) {
	longTempDir(t)
	args, dir, ready, release, err := PrepareContainer(t.Context(), Policy{Providers: []string{"http://127.0.0.1:1"}}, []string{"tool"})
	if err != nil {
		t.Fatalf("the container relay was not prepared: %v", err)
	}
	defer release()
	if n := len(filepath.Join(dir, "ready.sock")); n <= 107 {
		t.Fatalf("ready.sock is %d bytes, within the limit: the test would prove nothing", n)
	}
	var req helperSpec
	if err := json.Unmarshal([]byte(args[2]), &req); err != nil {
		t.Fatal(err)
	}
	req.Policy = Policy{}
	payload, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, os.Args[0], "__olivares_confine", containerArg, string(payload)).CombinedOutput()
	if err == nil {
		t.Fatal("the helper accepted an empty policy")
	}
	if err := ready(); err == nil || !strings.Contains(err.Error(), "bounded provider endpoint list") {
		t.Fatalf("the helper's report did not reach the engine: %v; helper said %s", err, out)
	}
}

// pv.sock: the relay helper of a native session binds it in the session's namespaces, and
// the engine dials it for each preview. Under a TMPDIR longer than a socket path, the session
// starts and the engine reaches its preview relay. Before, Wrap refused at the proxy socket.
func TestThePreviewSocketIsReachedUnderATempDirLongerThanASocketPath(t *testing.T) {
	confine.RequireLandlock(t, 0)
	longTempDir(t)
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd, _, err := confine.Command(ctx, confine.Policy{ReadWrite: []string{dir}}, "/bin/sh", "-c", "sleep 60")
	if err != nil {
		t.Fatal(err)
	}
	// The helper then also enters its own mount namespace, where it reaches the relay's
	// directory on its own view of the path.
	if err := confine.WrapMounts(cmd, confine.Mounts{ReadOnly: []string{dir}}); errors.Is(err, confine.ErrMountsUnavailable) {
		confine.RequireConfined(t, err)
	} else if err != nil {
		t.Fatal(err)
	}
	cmd.Dir, cmd.Env = dir, []string{"PATH=/usr/bin:/bin"}
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	wait, release, preview, err := Wrap(ctx, cmd, Policy{Offline: true})
	if err != nil {
		t.Fatalf("the session network was not prepared: %v", err)
	}
	defer release()
	if len(preview) <= 107 {
		t.Fatalf("pv.sock is %d bytes, within the limit: the test would prove nothing", len(preview))
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	if err := wait(); err != nil {
		t.Fatalf("the session did not start: %v: %s", err, output.String())
	}
	c, err := DialPreview(ctx, preview, "127.0.0.1:9")
	if err != nil {
		t.Fatalf("the engine did not reach the session's preview relay: %v", err)
	}
	_ = c.Close()
}

// A TMPDIR too long for a unix socket path no longer stops the proxy where /proc gives a
// shorter route to its socket: it starts, its socket stays at its own path with the mode it
// had (0600, in a 0700 directory), and closing it leaves nothing behind. Only on a host with
// no /proc is it refused, by name and in the folder check's words, never a bare EINVAL, and
// again leaving nothing behind. (It replaces TestProxyLongTMPDIRFailsClearly, which asserted
// the refusal everywhere.)
func TestProxyUnderALongTMPDIRStartsAndIsRefusedByNameOnlyWithoutProc(t *testing.T) {
	dir := longTempDir(t)
	t.Run("with /proc", func(t *testing.T) {
		p, err := startProxy(t.Context(), nil)
		if err != nil {
			t.Fatalf("long TMPDIR with /proc: %v", err)
		}
		if len(p.socket) <= unixsock.PathMax {
			p.close()
			t.Fatalf("proxy.sock is %d bytes, within the limit: the test would prove nothing", len(p.socket))
		}
		for path, mode := range map[string]os.FileMode{p.dir: 0o700, p.socket: 0o600} {
			info, err := os.Stat(path)
			if err != nil || info.Mode().Perm() != mode {
				p.close()
				t.Fatalf("%s: %v %v, want mode %v", path, info, err, mode)
			}
		}
		if info, err := os.Stat(p.socket); err != nil || info.Mode().Type() != os.ModeSocket {
			p.close()
			t.Fatalf("proxy.sock is not a socket at its own path: %v %v", info, err)
		}
		p.close()
		if entries, _ := filepath.Glob(filepath.Join(dir, "eg-*")); len(entries) != 0 {
			t.Fatalf("the closed proxy left %v behind", entries)
		}
	})
	t.Run("without /proc", func(t *testing.T) {
		restore := unixsock.ProcFDRoute
		unixsock.ProcFDRoute = func() bool { return false }
		t.Cleanup(func() { unixsock.ProcFDRoute = restore })
		p, err := startProxy(t.Context(), nil)
		if err == nil {
			p.close()
			t.Fatal("the proxy started with a socket path over the limit and no /proc route")
		}
		var tooLong *unixsock.TooLong
		if !errors.As(err, &tooLong) {
			t.Fatalf("err = %v, want the socket path named as over the limit", err)
		}
		want := "session proxy socket path is " + strconv.Itoa(tooLong.N) + " bytes, over the 107-byte limit for a unix socket, " +
			"and this host has no /proc to reach it by a shorter path. Set TMPDIR for the engine to a shorter directory"
		if err.Error() != want {
			t.Fatalf("refusal = %q, want %q", err.Error(), want)
		}
		if entries, _ := filepath.Glob(filepath.Join(dir, "eg-*")); len(entries) != 0 {
			t.Fatalf("the refused proxy left %v behind", entries)
		}
	})
}
