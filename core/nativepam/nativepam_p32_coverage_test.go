// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package nativepam

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidRequestBoundariesP32(t *testing.T) {
	t.Parallel()

	if !ValidRequest("alice", []byte("correct-horse")) {
		t.Fatal("ValidRequest rejected normal login/password")
	}
	if !ValidRequest(strings.Repeat("a", MaxLogin), bytes.Repeat([]byte("p"), MaxPassword)) {
		t.Fatal("ValidRequest rejected exact max-length login and password")
	}

	invalid := []struct {
		name  string
		login string
		pass  []byte
	}{
		{"empty-login", "", []byte("pw")},
		{"over-max-login", strings.Repeat("a", MaxLogin+1), []byte("pw")},
		{"nul-login", "al\x00ice", []byte("pw")},
		{"cr-login", "al\rice", []byte("pw")},
		{"lf-login", "al\nice", []byte("pw")},
		{"empty-pass", "alice", nil},
		{"over-max-pass", "alice", bytes.Repeat([]byte("p"), MaxPassword+1)},
		{"nul-pass", "alice", []byte("a\x00b")},
		{"cr-pass", "alice", []byte("a\rb")},
		{"lf-pass", "alice", []byte("a\nb")},
	}
	for _, tc := range invalid {
		if ValidRequest(tc.login, tc.pass) {
			t.Fatalf("%s: ValidRequest unexpectedly returned true", tc.name)
		}
	}
}

func TestCheckAccountRefusalAndPasswordClearP32(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	pw := []byte("super-secret-password")
	res, err := CheckAccount(ctx, "alice", pw)
	if !errors.Is(err, ErrRefused) {
		t.Fatalf("CheckAccount(canceled) err = %v, want ErrRefused", err)
	}
	if res != (Result{}) {
		t.Fatalf("CheckAccount(canceled) result = %+v, want zero", res)
	}
	for i, b := range pw {
		if b != 0 {
			t.Fatalf("CheckAccount did not zero password byte %d: got %d", i, b)
		}
	}

	badPW := []byte("line\nbreak")
	if _, err := CheckAccount(context.Background(), "alice", badPW); !errors.Is(err, ErrRefused) {
		t.Fatalf("CheckAccount(invalid password) err = %v, want ErrRefused", err)
	}
	for i, b := range badPW {
		if b != 0 {
			t.Fatalf("CheckAccount did not zero invalid password byte %d", i)
		}
	}
}

func TestLocalAccountAndReadablePolicyP32(t *testing.T) {
	t.Parallel()

	if _, err := LocalAccount("nonexistent-olivares-p32-account-999999"); !errors.Is(err, ErrRefused) {
		t.Fatalf("LocalAccount(nonexistent) = %v, want ErrRefused", err)
	}
	if readablePolicy("nonexistent-olivares-p32-pam-service") {
		t.Fatal("readablePolicy returned true for nonexistent PAM service")
	}
}

func TestTrustedFileSocketAndServeWorkerGuardsP32(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	missing := filepath.Join(dir, "missing")
	if trustedFile(missing, false) {
		t.Fatal("trustedFile returned true for missing path")
	}
	if trustedFile(dir, false) {
		t.Fatal("trustedFile returned true for directory")
	}

	worldWritable := filepath.Join(dir, "world")
	if err := os.WriteFile(worldWritable, []byte("x"), 0o600); err != nil {
		t.Fatalf("write world file: %v", err)
	}
	if err := os.Chmod(worldWritable, 0o666); err != nil {
		t.Fatalf("chmod world file: %v", err)
	}
	if trustedFile(worldWritable, false) {
		t.Fatal("trustedFile returned true for world-writable file")
	}

	linkPath := filepath.Join(dir, "link")
	if err := os.Symlink(worldWritable, linkPath); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if trustedFile(linkPath, false) {
		t.Fatal("trustedFile returned true for symlink")
	}

	if trustedSocket(missing) || trustedSocket(worldWritable) {
		t.Fatal("trustedSocket returned true for missing/regular file")
	}

	// ServeWorker with canceled context or nil cancel must refuse immediately.
	sockDir, err := os.MkdirTemp("/tmp", "npam-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sockPath := filepath.Join(sockDir, "worker.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	defer ln.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		if c, acceptErr := ln.Accept(); acceptErr == nil {
			_ = c.Close()
		}
	}()

	conn, err := net.Dial("unix", sockPath)
	if err != nil {
		t.Fatalf("dial unix: %v", err)
	}
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		_ = conn.Close()
		t.Fatal("expected *net.UnixConn")
	}

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := ServeWorker(canceledCtx, unixConn, cancel); !errors.Is(err, ErrRefused) {
		t.Fatalf("ServeWorker(canceled) = %v, want ErrRefused", err)
	}
	<-done
}
