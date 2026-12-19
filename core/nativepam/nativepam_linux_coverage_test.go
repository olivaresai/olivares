// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package nativepam

import (
	"context"
	"errors"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestValidRequestBoundaryTable(t *testing.T) {
	cases := []struct {
		name     string
		login    string
		password []byte
		want     bool
	}{
		{name: "valid simple", login: "alice", password: []byte("secret"), want: true},
		{name: "exact max bounds", login: strings.Repeat("a", MaxLogin), password: make([]byte, MaxPassword), want: false}, // NUL bytes in zeroed slice
		{name: "exact max bounds printable", login: strings.Repeat("a", MaxLogin), password: []byte(strings.Repeat("x", MaxPassword)), want: true},
		{name: "empty login", login: "", password: []byte("secret"), want: false},
		{name: "login too long", login: strings.Repeat("a", MaxLogin+1), password: []byte("secret"), want: false},
		{name: "login contains NUL", login: "ali\x00ce", password: []byte("secret"), want: false},
		{name: "login contains CR", login: "ali\rce", password: []byte("secret"), want: false},
		{name: "login contains LF", login: "ali\nce", password: []byte("secret"), want: false},
		{name: "empty password", login: "alice", password: nil, want: false},
		{name: "password too long", login: "alice", password: []byte(strings.Repeat("x", MaxPassword+1)), want: false},
		{name: "password contains NUL", login: "alice", password: []byte("sec\x00ret"), want: false},
		{name: "password contains CR", login: "alice", password: []byte("sec\rret"), want: false},
		{name: "password contains LF", login: "alice", password: []byte("sec\nret"), want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ValidRequest(tc.login, tc.password); got != tc.want {
				t.Errorf("ValidRequest(%q, len=%d) = %v, want %v", tc.login, len(tc.password), got, tc.want)
			}
		})
	}
}

func TestLocalAccountLookupAndRefusal(t *testing.T) {
	t.Run("unknown login refused", func(t *testing.T) {
		if _, err := LocalAccount("nonexistent-olivares-user-999999"); !errors.Is(err, ErrRefused) {
			t.Errorf("LocalAccount unknown err = %v, want ErrRefused", err)
		}
	})

	t.Run("empty login refused", func(t *testing.T) {
		if _, err := LocalAccount(""); !errors.Is(err, ErrRefused) {
			t.Errorf("LocalAccount empty err = %v, want ErrRefused", err)
		}
	})

	t.Run("current user resolves to matching uid", func(t *testing.T) {
		cur, err := user.Current()
		if err != nil {
			t.Skipf("user.Current unavailable: %v", err)
		}
		wantUID, err := strconv.ParseUint(cur.Uid, 10, 32)
		if err != nil {
			t.Skipf("non-numeric uid %q: %v", cur.Uid, err)
		}
		got, err := LocalAccount(cur.Username)
		if err != nil {
			t.Fatalf("LocalAccount(%q) err = %v", cur.Username, err)
		}
		if got != uint32(wantUID) {
			t.Errorf("LocalAccount(%q) = %d, want %d", cur.Username, got, wantUID)
		}
	})
}

func TestCheckAccountClearsPasswordAndRefusesInvalidInputs(t *testing.T) {
	t.Run("canceled context refused and password cleared", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		pw := []byte("sensitive-password-bytes")
		if _, err := CheckAccount(ctx, "alice", pw); !errors.Is(err, ErrRefused) {
			t.Errorf("CheckAccount canceled err = %v, want ErrRefused", err)
		}
		for i, b := range pw {
			if b != 0 {
				t.Fatalf("password byte %d not cleared: got %d", i, b)
			}
		}
	})

	t.Run("invalid request refused and password cleared", func(t *testing.T) {
		pw := []byte("bad\npass")
		if _, err := CheckAccount(context.Background(), "alice", pw); !errors.Is(err, ErrRefused) {
			t.Errorf("CheckAccount invalid err = %v, want ErrRefused", err)
		}
		for i, b := range pw {
			if b != 0 {
				t.Fatalf("password byte %d not cleared: got %d", i, b)
			}
		}
	})
}

func TestTrustedFileAndTrustedSocketValidation(t *testing.T) {
	dir := t.TempDir()

	t.Run("trustedFile rejects nonexistent, directory, symlink, and writable files", func(t *testing.T) {
		if trustedFile(filepath.Join(dir, "missing"), false) {
			t.Error("trustedFile accepted missing path")
		}
		if trustedFile(dir, false) {
			t.Error("trustedFile accepted directory")
		}
		writable := filepath.Join(dir, "writable")
		if err := os.WriteFile(writable, []byte("x"), 0o666); err != nil {
			t.Fatalf("write: %v", err)
		}
		if trustedFile(writable, false) {
			t.Error("trustedFile accepted group/world-writable file")
		}
		link := filepath.Join(dir, "link")
		if err := os.Symlink("/etc/passwd", link); err != nil {
			t.Fatalf("symlink: %v", err)
		}
		if trustedFile(link, false) {
			t.Error("trustedFile accepted symlink")
		}
	})

	t.Run("trustedFile rejects non-executable when executable required", func(t *testing.T) {
		if trustedFile("/etc/passwd", true) {
			t.Error("trustedFile accepted non-executable /etc/passwd when executable=true")
		}
	})

	t.Run("trustedSocket rejects missing and regular file", func(t *testing.T) {
		if trustedSocket(filepath.Join(dir, "missing.sock")) {
			t.Error("trustedSocket accepted missing path")
		}
		reg := filepath.Join(dir, "regular")
		if err := os.WriteFile(reg, []byte("x"), 0o660); err != nil {
			t.Fatalf("write: %v", err)
		}
		if trustedSocket(reg) {
			t.Error("trustedSocket accepted regular file")
		}
	})
}

func TestUnitMainPIDAndServeWorkerGuards(t *testing.T) {
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	t.Run("unitMainPID refuses invalid contexts and unit names", func(t *testing.T) {
		cases := []struct {
			name string
			ctx  context.Context
			unit string
		}{
			{name: "nil context", ctx: nil, unit: "olivares.service"},
			{name: "canceled context", ctx: canceledCtx, unit: "olivares.service"},
			{name: "unit too long", ctx: context.Background(), unit: strings.Repeat("a", 256)},
			{name: "unit with newline", ctx: context.Background(), unit: "a\nb.service"},
			{name: "unit with CR", ctx: context.Background(), unit: "a\rb.service"},
			{name: "unit with NUL", ctx: context.Background(), unit: "a\x00b.service"},
			{name: "unit with slash", ctx: context.Background(), unit: "a/b.service"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := unitMainPID(tc.ctx, tc.unit); !errors.Is(err, ErrRefused) {
					t.Errorf("unitMainPID(%q) err = %v, want ErrRefused", tc.unit, err)
				}
			})
		}
	})

	t.Run("unitMainProcess refuses nil and canceled contexts", func(t *testing.T) {
		p := heldPeer{pidfd: -1}
		var nilCtx context.Context
		if unitMainProcess(nilCtx, p, "olivares.service") {
			t.Error("unitMainProcess accepted nil ctx")
		}
		if unitMainProcess(canceledCtx, p, "olivares.service") {
			t.Error("unitMainProcess accepted canceled ctx")
		}
	})

	t.Run("readablePolicy refuses nonexistent service", func(t *testing.T) {
		if readablePolicy("olivares-nonexistent-pam-service-999999") {
			t.Error("readablePolicy accepted nonexistent service")
		}
	})

	t.Run("ServeWorker refuses nil cancel or canceled context", func(t *testing.T) {
		sockDir, err := os.MkdirTemp("/tmp", "npam-*")
		if err != nil {
			t.Fatalf("MkdirTemp: %v", err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
		sock := filepath.Join(sockDir, "w.sock")
		ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
		if err != nil {
			t.Fatalf("ListenUnix: %v", err)
		}
		defer ln.Close()

		c, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: sock, Net: "unix"})
		if err != nil {
			t.Fatalf("DialUnix: %v", err)
		}
		if err := ServeWorker(canceledCtx, c, func() {}); !errors.Is(err, ErrRefused) {
			t.Errorf("ServeWorker canceled err = %v, want ErrRefused", err)
		}
	})
}
