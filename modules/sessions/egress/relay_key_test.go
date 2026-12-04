// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// testRelayKey is a well-formed key for the tests that drive a relay against a stand-in proxy.
var testRelayKey = strings.Repeat("0", sessionKeyLength)

// dialProxyWithin connects to p's socket as the session's own network helper does: with p's key.
func dialProxyWithin(p *proxy, bound time.Duration) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), bound)
	defer cancel()
	return dialSessionProxy(ctx, p.socket, p.key)
}

// answerTo sends request on c and returns every byte c answers before it closes or the bound
// passes. A connection the server closes unserved answers nothing.
func answerTo(t *testing.T, c net.Conn, request string) string {
	t.Helper()
	defer c.Close()
	if err := c.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(c, request)
	answer, _ := io.ReadAll(c)
	return string(answer)
}

// Another process of the engine's user connects to a session's proxy socket, as a terminal of
// another person on the host's network can: the proxy closes the connection without serving
// it, with no key, with a wrong key and with a key of the right length that is not its own.
// The session's own helper, which presents the key, is served.
func TestProxyClosesAConnectionThatDoesNotPresentTheSessionKey(t *testing.T) {
	p, err := startProxy(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.close)
	const request = "GET http://127.0.0.1:1/ HTTP/1.1\r\nHost: 127.0.0.1:1\r\nConnection: close\r\n\r\n"
	for name, prefix := range map[string]string{
		"no key":          "",
		"a short key":     "olivares\n",
		"another key":     strings.Repeat("a", sessionKeyLength) + "\n",
		"the key, no end": p.key,
	} {
		c, err := net.DialTimeout("unix", p.socket, 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if got := answerTo(t, c, prefix+request); got != "" {
			t.Errorf("%s: the proxy answered %q, want the connection closed unserved", name, got)
		}
	}
	c, err := dialProxyWithin(p, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if got := answerTo(t, c, request); !strings.HasPrefix(got, "HTTP/1.1 403") {
		t.Fatalf("the session's own helper got %q, want the proxy's answer (403: the offline proxy grants nothing)", got)
	}
	// The proxy keeps its key in memory: nothing beside its sockets, in the engine's temporary
	// directory, holds it.
	entries, err := os.ReadDir(p.dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if raw, err := os.ReadFile(filepath.Join(p.dir, e.Name())); err == nil && strings.Contains(string(raw), p.key) {
			t.Fatalf("%s beside the proxy's sockets holds its key", e.Name())
		}
	}
}

// A key written for a container's relay is a file only the engine's user may read, at the path
// the caller chose, and it is never written over one that is there.
func TestAKeyFileIsTheEngineUsersOwnAndNeverReplaced(t *testing.T) {
	key, err := newKey()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "relay.key")
	if err := WriteKeyFile(path, key); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the key file: %v, %v; want mode 0600", info, err)
	}
	if held, err := ReadKeyFile(path); err != nil || held != key {
		t.Fatalf("the key file holds another key (%v)", err)
	}
	if err := WriteKeyFile(path, strings.Repeat("b", sessionKeyLength)); err == nil {
		t.Fatal("a key file was written over one that was there")
	}
}
