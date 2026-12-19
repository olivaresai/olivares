// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package pgtest

import (
	"io"
	"net"
	"net/url"
	"testing"
	"time"
)

func startEchoServerCoverage(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()
	return ln.Addr().String()
}

func TestSeverProxyForwardsAndSeversLiveConnectionsCoverage(t *testing.T) {
	t.Parallel()

	upstreamAddr := startEchoServerCoverage(t)
	origDSN := "postgres://user:pass@" + upstreamAddr + "/testdb?sslmode=disable"
	proxy := NewSeverProxy(t, origDSN)

	gotDSN := proxy.DSN()
	parsed, err := url.Parse(gotDSN)
	if err != nil {
		t.Fatalf("url.Parse(%q): %v", gotDSN, err)
	}
	if parsed.Scheme != "postgres" || parsed.Path != "/testdb" || parsed.RawQuery != "sslmode=disable" {
		t.Fatalf("proxy DSN mutated non-host parts: %q", gotDSN)
	}
	if parsed.User.Username() != "user" {
		t.Fatalf("proxy DSN user = %q, want user", parsed.User.Username())
	}
	if parsed.Host == "" || parsed.Host == upstreamAddr {
		t.Fatalf("proxy DSN host = %q, want distinct loopback proxy address (upstream=%q)", parsed.Host, upstreamAddr)
	}

	conn1, err := net.DialTimeout("tcp", parsed.Host, 2*time.Second)
	if err != nil {
		t.Fatalf("dial proxy conn1: %v", err)
	}
	defer conn1.Close()

	const payload = "ping-1"
	if err := conn1.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatalf("SetDeadline: %v", err)
	}
	if _, err := conn1.Write([]byte(payload)); err != nil {
		t.Fatalf("write conn1: %v", err)
	}
	buf := make([]byte, len(payload))
	if _, err := io.ReadFull(conn1, buf); err != nil {
		t.Fatalf("read echo conn1: %v", err)
	}
	if string(buf) != payload {
		t.Fatalf("conn1 echo = %q, want %q", string(buf), payload)
	}

	proxy.Sever()

	if err := conn1.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatalf("SetReadDeadline: %v", err)
	}
	one := make([]byte, 1)
	if n, err := conn1.Read(one); err == nil {
		t.Fatalf("conn1 read after Sever succeeded with %d bytes; want EOF/error", n)
	}

	// Upstream server is untouched: a fresh connection through the proxy still works.
	conn2, err := net.DialTimeout("tcp", parsed.Host, 2*time.Second)
	if err != nil {
		t.Fatalf("dial proxy conn2 after Sever: %v", err)
	}
	defer conn2.Close()

	const payload2 = "ping-2"
	if err := conn2.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatalf("SetDeadline conn2: %v", err)
	}
	if _, err := conn2.Write([]byte(payload2)); err != nil {
		t.Fatalf("write conn2: %v", err)
	}
	buf2 := make([]byte, len(payload2))
	if _, err := io.ReadFull(conn2, buf2); err != nil {
		t.Fatalf("read echo conn2: %v", err)
	}
	if string(buf2) != payload2 {
		t.Fatalf("conn2 echo = %q, want %q", string(buf2), payload2)
	}
}

func TestSeverProxyEmptySeverIsSafeCoverage(t *testing.T) {
	t.Parallel()

	upstreamAddr := startEchoServerCoverage(t)
	proxy := NewSeverProxy(t, "postgres://user:pass@"+upstreamAddr+"/testdb")
	proxy.Sever()
	proxy.Sever()
}
