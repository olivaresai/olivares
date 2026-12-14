// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// listenNotify stands in for systemd's notification socket and returns what it received.
func listenNotify(t *testing.T) func() []string {
	t.Helper()
	dir, err := os.MkdirTemp("", "ntf") // short: a socket path stays under 108 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "notify")
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	t.Setenv("NOTIFY_SOCKET", path)
	return func() []string {
		var got []string
		buf := make([]byte, 4096)
		for {
			_ = conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
			n, err := conn.Read(buf)
			if err != nil {
				return got
			}
			got = append(got, string(buf[:n]))
		}
	}
}

func TestServiceStatusReachesTheServiceManager(t *testing.T) {
	received := listenNotify(t)
	serviceStatus("Preparing the store")
	if got := received(); len(got) != 1 || got[0] != "STATUS=Preparing the store" {
		t.Fatalf("received %q, want one STATUS= line", got)
	}
	t.Setenv("NOTIFY_SOCKET", "")
	serviceStatus("not run by systemd: nothing is sent and nothing fails")
}

// A start says on its service's status line that it is preparing the store, which on the
// first start after an edition switch took minutes while the service only looked down.
func TestAStartSaysOnItsStatusLineThatItPreparesTheStore(t *testing.T) {
	received := listenNotify(t)
	prepareCompositionTestBoot(t)
	eng, err := boot(withServiceStatus(context.Background()), bootConfig{
		DataDir: t.TempDir(), Engine: "sqlite", Version: version, Logger: discardLogger(), ApplyModuleProfile: true,
	})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	defer func() { _ = eng.Close() }()
	got := received()
	var prepare, verify bool
	for _, line := range got {
		prepare = prepare || strings.HasPrefix(line, "STATUS=Preparing the store since ")
		verify = verify || strings.HasPrefix(line, "STATUS=Verifying the prepared store since ")
	}
	if !prepare || !verify {
		t.Fatalf("status lines %q: want the store's preparation and its verification named", got)
	}
}
