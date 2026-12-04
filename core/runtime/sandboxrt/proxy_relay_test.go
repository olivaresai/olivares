// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sandboxrt

import (
	"context"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestProxySocketFixturesWithLongTMPDIR(t *testing.T) {
	base := filepath.Join(t.TempDir(), strings.Repeat("long", 30))
	if err := os.Mkdir(base, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", base)
	t.Run("authorized-target", TestGVisorProxySocketReachesOnlyAuthorizedTargetWithoutNIC)
	t.Run("active-connections", TestProxyRelayClosesActiveConnections)
}

// Unix socket paths must fit sun_path even when the runner's TMPDIR is long.
// Only the small socket fixtures use /tmp; other test files remain in TMPDIR.
func shortProxySocketDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "uds-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	return dir
}

func TestProxyRelayClosesActiveConnections(t *testing.T) {
	upstream, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer upstream.Close()
	accepted := make(chan net.Conn, 1)
	go func() { c, _ := upstream.Accept(); accepted <- c }()
	path := filepath.Join(shortProxySocketDir(t), "proxy.sock")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	authority := url.UserPassword(jobKeyUser, strings.Repeat("ab", 32)).String() + "@" + upstream.Addr().String()
	closeRelay, err := startProxyRelay(ctx, path, authority)
	if err != nil {
		t.Fatal(err)
	}
	defer closeRelay()
	guest, err := net.DialTimeout("unix", path, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer guest.Close()
	// The job's guest: its first request presents the job's key; the tunnel's bytes follow.
	sent := "CONNECT 203.0.113.7:443 HTTP/1.1\r\nHost: 203.0.113.7:443\r\n" + proxyCredential(authority) + "\r\nPING"
	if _, err := guest.Write([]byte(sent)); err != nil {
		t.Fatal(err)
	}
	var proxy net.Conn
	select {
	case proxy = <-accepted:
	case <-time.After(testHangBound):
		t.Fatal("no upstream connection")
	}
	if proxy == nil {
		t.Fatal("upstream accept failed")
	}
	defer proxy.Close()
	_ = proxy.SetReadDeadline(time.Now().Add(time.Second))
	buf := make([]byte, len(sent))
	if _, err := io.ReadFull(proxy, buf); err != nil || string(buf) != sent {
		t.Fatalf("relay read = %q, %v", buf, err)
	}
	cancel()
	done := make(chan struct{})
	go func() { closeRelay(); close(done) }()
	select {
	case <-done:
	case <-time.After(testHangBound):
		t.Fatal("active relay prevented cleanup")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("relay socket persists: %v", err)
	}
	if _, err := guest.Read(buf); err != io.EOF {
		t.Fatalf("guest remained connected after cleanup: %v", err)
	}
}

// A relay socket path over the 107-byte Unix socket limit fails with the remedy, before the
// bind would fail with a bare "invalid argument".
func TestProxyRelaySocketPathOverTheLimitNamesTheRemedy(t *testing.T) {
	path := filepath.Join(shortProxySocketDir(t), strings.Repeat("d", 100), "proxy.sock")
	authority := url.UserPassword(jobKeyUser, strings.Repeat("ab", 32)).String() + "@127.0.0.1:9"
	closeRelay, err := startProxyRelay(context.Background(), path, authority)
	if err == nil {
		closeRelay()
		t.Fatal("a relay socket path over the limit was accepted")
	}
	if !strings.Contains(err.Error(), "107-byte") || !strings.Contains(err.Error(), "bundle_root") {
		t.Fatalf("err = %v, want the limit and the remedy (a shorter bundle_root)", err)
	}
}
