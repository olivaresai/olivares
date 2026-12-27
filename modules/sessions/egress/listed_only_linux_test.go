// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package egress

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// askEveryWay is a session's program that asks for its listed host ($1) and, by every way out it
// has, for another host ($2, and $3 over UDP), and prints one line for each: the first line its
// proxy answers, and whether a socket of its own that ignores the proxy got anywhere. Last comes
// what a program of Node.js would read to know whether to use that proxy.
const askEveryWay = `proxy=${HTTP_PROXY#http://}
ask() {
  local answer=nothing
  exec 3<>"/dev/tcp/${proxy%:*}/${proxy##*:}" && printf '%b' "$2" >&3 && IFS= read -r -t 30 answer <&3
  exec 3>&-
  echo "$1: ${answer%$'\r'}"
}
ask listed "GET http://$1/ HTTP/1.1\r\nHost: $1\r\nConnection: close\r\n\r\n"
ask request "GET http://$2/ HTTP/1.1\r\nHost: $2\r\nConnection: close\r\n\r\n"
ask tunnel "CONNECT $2 HTTP/1.1\r\nHost: $2\r\n\r\n"
if (exec 4<>"/dev/tcp/${2%:*}/${2##*:}") 2>/dev/null; then echo "socket: reached"; else echo "socket: blocked"; fi
if (echo datagram >"/dev/udp/${3%:*}/${3##*:}") 2>/dev/null; then echo "datagram: sent"; else echo "datagram: blocked"; fi
echo "node: ${NODE_USE_ENV_PROXY-unset}"
`

// A child held to its listed hosts (Policy.ListedOnly) reaches them and nothing else, whichever way
// it asks. The same child under a session's own policy reaches the other host every way, on a host
// that has a route stack: the list alone makes the difference.
func TestAChildHeldToItsListedHostsReachesNoOther(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatal(err)
	}
	// The other host listens on this host's address, here taken for the organisation's network.
	defer SetHostNetworkForTest(nil, nil)()
	listed := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer listed.Close()
	var connections, datagrams atomic.Int32
	other := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	_ = other.Listener.Close()
	other.Listener = lanListen(t)
	other.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connections.Add(1)
		}
	}
	other.Start()
	defer other.Close()
	udp, err := net.ListenPacket("udp4", net.JoinHostPort(lanIP(t), "0"))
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
	socket, datagram := "blocked", "blocked"
	if stack, ok := RouteAvailable(); ok {
		socket, datagram = "reached", "sent"
		t.Logf("route stack: %s", stack)
	} else {
		t.Log("no route stack on this host: a session's own sockets reach nothing here, listed or not")
	}
	for _, tc := range []struct {
		name   string
		policy Policy
		env    []string
		want   []string
		other  bool // the other host may see something
	}{
		{"a session's own policy", Policy{Providers: []string{listed.URL}}, nil,
			[]string{"listed: HTTP/1.1 200 OK", "request: HTTP/1.1 200 OK", "tunnel: HTTP/1.1 200 Connection Established", "socket: " + socket, "datagram: " + datagram, "node: unset"}, true},
		{"held to its listed hosts", Policy{Providers: []string{listed.URL}, ListedOnly: true}, nil,
			[]string{"listed: HTTP/1.1 200 OK", "request: HTTP/1.1 403 Forbidden", "tunnel: HTTP/1.1 403 Forbidden", "socket: blocked", "datagram: blocked", "node: 1"}, false},
		{"held to its listed hosts, with a value of its own for Node.js", Policy{Providers: []string{listed.URL}, ListedOnly: true}, []string{"NODE_USE_ENV_PROXY=0"},
			[]string{"listed: HTTP/1.1 200 OK", "request: HTTP/1.1 403 Forbidden", "tunnel: HTTP/1.1 403 Forbidden", "socket: blocked", "datagram: blocked", "node: 0"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), testHangBound)
			defer cancel()
			dir := t.TempDir()
			cmd, _, err := confine.Command(ctx, confine.Policy{ReadWrite: []string{dir}}, bash, "-c", askEveryWay, "child",
				listed.Listener.Addr().String(), other.Listener.Addr().String(), udp.LocalAddr().String())
			if err != nil {
				t.Fatal(err)
			}
			cmd.Dir, cmd.Env = dir, append([]string{"PATH=/usr/bin:/bin", "HOME=" + dir, "TMPDIR=" + dir}, tc.env...)
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			ready, release, _, err := Wrap(ctx, cmd, tc.policy)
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
				t.Fatalf("the child: %v: %s", err, stderr.String())
			}
			if got, want := stdout.String(), strings.Join(tc.want, "\n")+"\n"; got != want {
				t.Errorf("the child met\n%swant\n%sstderr: %s", got, want, stderr.String())
			}
			if n, d := connections.Swap(0), datagrams.Swap(0); !tc.other && n+d != 0 {
				t.Errorf("the other host saw %d connections and %d datagrams, want none", n, d)
			}
		})
	}
}

// A container's proxy follows the policy as the native one does: it passes the organisation's
// network for a session and refuses it to a program held to its listed hosts, saying so.
func TestAContainersProxyIsHeldToTheListedHosts(t *testing.T) {
	defer SetHostNetworkForTest(nil, nil)()
	var hits atomic.Int32
	other := orgServer(t, false, &hits, nil)
	listed := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer listed.Close()
	for _, held := range []bool{false, true} {
		args, _, _, release, err := PrepareContainer(t.Context(), Policy{Providers: []string{listed.URL}, ListedOnly: held}, []string{"tool"})
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		var spec helperSpec
		if err := json.Unmarshal([]byte(args[2]), &spec); err != nil {
			t.Fatal(err)
		}
		key, err := ReadSessionKey(filepath.Dir(spec.Socket))
		if err != nil {
			t.Fatal(err)
		}
		transport := &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: "proxy"}), DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialSessionProxy(ctx, spec.Socket, key)
		}}
		defer transport.CloseIdleConnections()
		client := &http.Client{Transport: transport, Timeout: testHangBound}
		ask := func(address string) (int, string) {
			t.Helper()
			response, err := client.Get(address)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			body, _ := io.ReadAll(response.Body)
			return response.StatusCode, strings.TrimSpace(string(body))
		}
		if code, _ := ask(listed.URL); code != http.StatusOK {
			t.Errorf("held %v: the listed host answered %d, want 200", held, code)
		}
		code, body := ask(other.URL)
		if held && (code != http.StatusForbidden || body != listedOnlyMessage) || !held && code != http.StatusOK {
			t.Errorf("held %v: another host answered %d %q", held, code, body)
		}
	}
	if n := hits.Load(); n != 1 {
		t.Errorf("the other host saw %d requests, want the session's one", n)
	}
}
