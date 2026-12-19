// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package serverhandover

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

const tcpTableHeader = "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"

func writeTCPTables(t *testing.T, dir, tcp, tcp6 string) {
	t.Helper()
	if tcp != "" {
		if err := os.WriteFile(filepath.Join(dir, "tcp"), []byte(tcp), 0o600); err != nil {
			t.Fatalf("write tcp: %v", err)
		}
	}
	if tcp6 != "" {
		if err := os.WriteFile(filepath.Join(dir, "tcp6"), []byte(tcp6), 0o600); err != nil {
			t.Fatalf("write tcp6: %v", err)
		}
	}
}

func TestCheckImageConsolePortBoundsAndReservedCoverage(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name     string
		port     int
		wantErr  error
		wantText string
	}{
		{"negative port", -1, nil, "outside 1 to 65535"},
		{"zero port", 0, nil, "outside 1 to 65535"},
		{"above max port", 65536, nil, "outside 1 to 65535"},
		{"reserved ssh", 22, syscall.EACCES, "SSH"},
		{"reserved grpc", 8444, syscall.EACCES, "gRPC"},
		{"reserved cockpit", 9090, syscall.EACCES, "Cockpit"},
		{"privileged port 1", 1, syscall.EACCES, "below 1024"},
		{"privileged port 443", 443, syscall.EACCES, "below 1024"},
		{"privileged port 1023", 1023, syscall.EACCES, "below 1024"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckImageConsolePort(dir, tc.port)
			if err == nil {
				t.Fatalf("CheckImageConsolePort(%d) succeeded, want error", tc.port)
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Errorf("error = %v, want errors.Is(_, %v)", err, tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantText) {
				t.Errorf("error = %q, want substring %q", err.Error(), tc.wantText)
			}
		})
	}
}

func TestCheckImageConsolePortTablesCoverage(t *testing.T) {
	t.Run("free port ignores non-listening states", func(t *testing.T) {
		dir := t.TempDir()
		// 0x20FB == 8443; states 01 (ESTABLISHED) and 06 (TIME_WAIT) are not TCP_LISTEN (0A).
		tcp := tcpTableHeader +
			"   0: 0100007F:20FB 0100007F:C350 01 00000000:00000000 00:00000000 00000000 0 0 100\n" +
			"   1: 0100007F:20FB 0100007F:C351 06 00000000:00000000 00:00000000 00000000 0 0 101\n"
		tcp6 := tcpTableHeader +
			"   0: 00000000000000000000000000000000:2554 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000 0 0 102\n"
		writeTCPTables(t, dir, tcp, tcp6)

		if err := CheckImageConsolePort(dir, 8443); err != nil {
			t.Fatalf("CheckImageConsolePort(8443) = %v, want nil", err)
		}
	})

	t.Run("listening on ipv4 tcp returns EADDRINUSE", func(t *testing.T) {
		dir := t.TempDir()
		// 0x20FB == 8443
		tcp := tcpTableHeader +
			"   0: 00000000:20FB 00000000:0000 0A 00000000:00000000 00:00000000 00000000 0 0 100\n"
		writeTCPTables(t, dir, tcp, tcpTableHeader)

		err := CheckImageConsolePort(dir, 8443)
		if !errors.Is(err, syscall.EADDRINUSE) {
			t.Fatalf("CheckImageConsolePort(8443) = %v, want EADDRINUSE", err)
		}
	})

	t.Run("listening on ipv6 tcp6 returns EADDRINUSE", func(t *testing.T) {
		dir := t.TempDir()
		// 0x2554 == 9556
		tcp6 := tcpTableHeader +
			"   0: 00000000000000000000000000000000:2554 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000 0 0 102\n"
		writeTCPTables(t, dir, tcpTableHeader, tcp6)

		err := CheckImageConsolePort(dir, 9556)
		if !errors.Is(err, syscall.EADDRINUSE) {
			t.Fatalf("CheckImageConsolePort(9556) = %v, want EADDRINUSE", err)
		}
	})

	malformed := []struct {
		name     string
		tcp      string
		tcp6     string
		wantText string
	}{
		{
			name:     "missing tcp file",
			tcp:      "",
			tcp6:     tcpTableHeader,
			wantText: "cannot check whether port",
		},
		{
			name:     "missing tcp6 file",
			tcp:      tcpTableHeader,
			tcp6:     "",
			wantText: "cannot check whether port",
		},
		{
			name:     "missing local_address header",
			tcp:      "unexpected header line\n",
			tcp6:     tcpTableHeader,
			wantText: "missing local_address",
		},
		{
			name:     "incomplete row",
			tcp:      tcpTableHeader + "   0: 00000000:20FB 00000000:0000\n",
			tcp6:     tcpTableHeader,
			wantText: "incomplete TCP socket row",
		},
		{
			name:     "missing colon in local_address",
			tcp:      tcpTableHeader + "   0: 0000000020FB 00000000:0000 0A\n",
			tcp6:     tcpTableHeader,
			wantText: "invalid local port",
		},
		{
			name:     "non-hex port",
			tcp:      tcpTableHeader + "   0: 00000000:ZZZZ 00000000:0000 0A\n",
			tcp6:     tcpTableHeader,
			wantText: "invalid local port",
		},
	}
	for _, tc := range malformed {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTCPTables(t, dir, tc.tcp, tc.tcp6)
			err := CheckImageConsolePort(dir, 8443)
			if err == nil {
				t.Fatalf("CheckImageConsolePort succeeded, want error containing %q", tc.wantText)
			}
			if !strings.Contains(err.Error(), tc.wantText) {
				t.Errorf("error = %q, want substring %q", err.Error(), tc.wantText)
			}
		})
	}
}

func TestEffectivePortVerdictEdgeCasesCoverage(t *testing.T) {
	const op = "1123456789abcdef0123456789abcdef"
	reasonEncoded := base64.RawStdEncoding.EncodeToString([]byte("selinux port label failed"))

	cases := []struct {
		name     string
		status   string
		target   int
		previous int
		wantFin  bool
		wantErr  string
	}{
		{"empty status", "", 9556, 8443, false, ""},
		{"two fields", op + " 9556", 9556, 8443, false, ""},
		{"non-numeric port", op + " nope committed", 9556, 8443, false, ""},
		{"committed target", op + " 9556 committed", 9556, 8443, true, ""},
		{"committed previous rollback", op + " 8443 committed", 9556, 8443, true, "kept port 8443"},
		{"refused with decoded reason", op + " 8443 refused " + reasonEncoded, 9556, 8443, true, "selinux port label failed"},
		{"refused with invalid base64", op + " 8443 refused !!!not-base64!!!", 9556, 8443, true, "refused the console port change"},
		{"refused missing reason field", op + " 8443 refused", 9556, 8443, false, ""},
		{"refused extra field", op + " 8443 refused " + reasonEncoded + " extra", 9556, 8443, false, ""},
		{"unknown state verb", op + " 9556 staging", 9556, 8443, false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fin, err := effectivePortVerdict(tc.status, tc.target, tc.previous)
			if fin != tc.wantFin {
				t.Fatalf("final = %t, want %t (err=%v)", fin, tc.wantFin, err)
			}
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestListenInvalidAddrCoverage(t *testing.T) {
	lis, err := Listen(context.Background(), "tcp", "127.0.0.1:not-a-port")
	if lis != nil {
		_ = lis.Close()
	}
	if err == nil {
		t.Fatal("Listen with invalid port succeeded, want error")
	}
}
