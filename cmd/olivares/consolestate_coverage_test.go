// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/webaddr"
)

func TestNewConsoleStateCoverage(t *testing.T) {
	addr := consoleAddress{
		Browse:               webaddr.Address{Origin: "https://console.example.com:8443"},
		Declared:             true,
		AdviceAfterAddresses: "use the declared address",
		Reachable: []webaddr.Address{
			{Origin: "https://192.0.2.10:8443"},
			{Origin: "https://127.0.0.1:8443"},
		},
		Container: true,
	}

	state := newConsoleState(addr, ":8443", ":8444", true)
	if state.Version != consoleStateVersion {
		t.Errorf("Version = %d, want %d", state.Version, consoleStateVersion)
	}
	if state.BootedAt.IsZero() {
		t.Error("BootedAt is zero, want populated UTC timestamp")
	}
	if state.Browse != "https://console.example.com:8443" {
		t.Errorf("Browse = %q, want https://console.example.com:8443", state.Browse)
	}
	if !state.Declared || !state.Container || !state.Insecure {
		t.Errorf("booleans = (declared=%v container=%v insecure=%v), want all true", state.Declared, state.Container, state.Insecure)
	}
	if state.Listen != ":8443" || state.GRPCListen != ":8444" {
		t.Errorf("binds = (%q, %q), want (:8443, :8444)", state.Listen, state.GRPCListen)
	}
	if state.Advice != "use the declared address" {
		t.Errorf("Advice = %q, want %q", state.Advice, "use the declared address")
	}
	if len(state.Addresses) != 2 || state.Addresses[0] != "https://192.0.2.10:8443" || state.Addresses[1] != "https://127.0.0.1:8443" {
		t.Errorf("Addresses = %v, want both reachable origins in order", state.Addresses)
	}
}

func TestWriteAndReadConsoleStateCoverage(t *testing.T) {
	dir := t.TempDir()
	want := consoleState{
		Version:    consoleStateVersion,
		Browse:     "https://127.0.0.1:8443",
		Listen:     ":8443",
		GRPCListen: ":8444",
		Addresses:  []string{"https://127.0.0.1:8443"},
	}

	if err := writeConsoleState(dir, want); err != nil {
		t.Fatalf("writeConsoleState: %v", err)
	}
	info, err := os.Stat(filepath.Join(dir, consoleStateFile))
	if err != nil {
		t.Fatalf("os.Stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("private console.json mode = %#o, want 0600", perm)
	}

	got, err := readConsoleState(dir)
	if err != nil {
		t.Fatalf("readConsoleState: %v", err)
	}
	if got.Browse != want.Browse || got.Listen != want.Listen || got.GRPCListen != want.GRPCListen {
		t.Errorf("readConsoleState = %+v, want %+v", got, want)
	}

	t.Run("missing file returns os.ErrNotExist", func(t *testing.T) {
		_, err := readConsoleState(t.TempDir())
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("readConsoleState(empty) err = %v, want os.ErrNotExist", err)
		}
	})
}

func TestWritePublicConsoleStateCoverage(t *testing.T) {
	state := consoleState{
		Version: consoleStateVersion,
		Browse:  "https://127.0.0.1:8443",
		Listen:  ":8443",
	}

	t.Run("safe directory writes mode 0644", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "run")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatalf("os.Mkdir: %v", err)
		}
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatalf("os.Chmod: %v", err)
		}
		if err := writePublicConsoleState(dir, state); err != nil {
			t.Fatalf("writePublicConsoleState: %v", err)
		}
		info, err := os.Stat(filepath.Join(dir, consoleStateFile))
		if err != nil {
			t.Fatalf("os.Stat: %v", err)
		}
		if perm := info.Mode().Perm(); perm != 0o644 {
			t.Errorf("public console.json mode = %#o, want 0644", perm)
		}
	})

	t.Run("world-writable directory refused", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "unsafe")
		if err := os.Mkdir(dir, 0o777); err != nil {
			t.Fatalf("os.Mkdir: %v", err)
		}
		if err := os.Chmod(dir, 0o777); err != nil {
			t.Fatalf("os.Chmod: %v", err)
		}
		err := writePublicConsoleState(dir, state)
		if err == nil || !strings.Contains(err.Error(), "unsafe") {
			t.Fatalf("writePublicConsoleState(0777) err = %v, want unsafe error", err)
		}
	})

	t.Run("non-directory target refused", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "not-a-dir")
		if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
			t.Fatalf("os.WriteFile: %v", err)
		}
		err := writePublicConsoleState(file, state)
		if err == nil || !strings.Contains(err.Error(), "unsafe") {
			t.Fatalf("writePublicConsoleState(file) err = %v, want unsafe error", err)
		}
	})

	t.Run("missing directory refused", func(t *testing.T) {
		err := writePublicConsoleState(filepath.Join(t.TempDir(), "missing"), state)
		if err == nil || !strings.Contains(err.Error(), "stat runtime discovery directory") {
			t.Fatalf("writePublicConsoleState(missing) err = %v, want stat error", err)
		}
	})
}

func TestParseConsoleStateCoverage(t *testing.T) {
	cases := []struct {
		name        string
		body        string
		wantErrText string
	}{
		{
			name: "valid version 1",
			body: `{"version":1,"browse":"https://127.0.0.1:8443","listen":":8443"}`,
		},
		{
			name:        "corrupt JSON",
			body:        `{"version":`,
			wantErrText: "not readable JSON",
		},
		{
			name:        "wrong schema version",
			body:        `{"version":99,"browse":"https://127.0.0.1:8443"}`,
			wantErrText: "schema version 99",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseConsoleState("/var/lib/olivares", []byte(tc.body))
			if tc.wantErrText != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErrText) {
					t.Fatalf("parseConsoleState err = %v, want substring %q", err, tc.wantErrText)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseConsoleState unexpected error: %v", err)
			}
			if got.Version != consoleStateVersion || got.Browse != "https://127.0.0.1:8443" {
				t.Errorf("parseConsoleState = %+v", got)
			}
		})
	}
}
