// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestReexecUnixCoverage_CanReexec(t *testing.T) {
	if !canReexec {
		t.Fatal("canReexec = false on unix, want true")
	}
}

func TestReexecUnixCoverage_ReexecBinary(t *testing.T) {
	dir := t.TempDir()
	execFile := filepath.Join(dir, "image-olivares")
	if err := os.WriteFile(execFile, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("WriteFile exec: %v", err)
	}
	nonExecFile := filepath.Join(dir, "non-exec")
	if err := os.WriteFile(nonExecFile, []byte("plain"), 0o644); err != nil {
		t.Fatalf("WriteFile non-exec: %v", err)
	}
	subDir := filepath.Join(dir, "subdir")
	if err := os.Mkdir(subDir, 0o755); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}

	wantExecResult := "/usr/bin/olivares"
	if holdsAppliedRelease() {
		wantExecResult = execFile
	}

	cases := []struct {
		name         string
		exe          string
		handedOver   string
		wantExpected string
	}{
		{
			name:         "strips_deleted_suffix",
			exe:          "/usr/bin/olivares (deleted)",
			handedOver:   "",
			wantExpected: "/usr/bin/olivares",
		},
		{
			name:         "ignores_relative_handed_over",
			exe:          "/usr/bin/olivares",
			handedOver:   "relative/olivares",
			wantExpected: "/usr/bin/olivares",
		},
		{
			name:         "ignores_same_path_handed_over",
			exe:          execFile,
			handedOver:   execFile,
			wantExpected: execFile,
		},
		{
			name:         "ignores_non_executable_handed_over",
			exe:          "/usr/bin/olivares",
			handedOver:   nonExecFile,
			wantExpected: "/usr/bin/olivares",
		},
		{
			name:         "ignores_directory_handed_over",
			exe:          "/usr/bin/olivares",
			handedOver:   subDir,
			wantExpected: "/usr/bin/olivares",
		},
		{
			name:         "ignores_missing_handed_over",
			exe:          "/usr/bin/olivares",
			handedOver:   filepath.Join(dir, "missing-bin"),
			wantExpected: "/usr/bin/olivares",
		},
		{
			name:         "valid_executable_honored_only_in_applied_release_env",
			exe:          "/usr/bin/olivares (deleted)",
			handedOver:   execFile,
			wantExpected: wantExecResult,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(envHandedOverFrom, tc.handedOver)
			if got := reexecBinary(tc.exe); got != tc.wantExpected {
				t.Fatalf("reexecBinary(%q) = %q, want %q", tc.exe, got, tc.wantExpected)
			}
		})
	}
}

func TestReexecUnixCoverage_OpenRegularAndMountedSecret(t *testing.T) {
	dir := t.TempDir()
	regPath := filepath.Join(dir, "secret.txt")
	if err := os.WriteFile(regPath, []byte("top-secret"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	linkPath := filepath.Join(dir, "secret-link")
	if err := os.Symlink(regPath, linkPath); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	fifoPath := filepath.Join(dir, "secret.fifo")
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatalf("Mkfifo: %v", err)
	}
	missingPath := filepath.Join(dir, "missing.txt")

	t.Run("openRegular_reads_regular_file", func(t *testing.T) {
		f, err := openRegular(regPath)
		if err != nil {
			t.Fatalf("openRegular: %v", err)
		}
		defer f.Close()
		raw, err := io.ReadAll(f)
		if err != nil {
			t.Fatalf("ReadAll: %v", err)
		}
		if string(raw) != "top-secret" {
			t.Fatalf("content = %q, want %q", string(raw), "top-secret")
		}
	})

	t.Run("openRegular_refuses_symlink", func(t *testing.T) {
		f, err := openRegular(linkPath)
		if f != nil {
			_ = f.Close()
		}
		if !errors.Is(err, syscall.ELOOP) && !errors.Is(err, syscall.EMLINK) {
			t.Fatalf("openRegular(symlink) err = %v, want ELOOP/EMLINK", err)
		}
	})

	t.Run("openRegular_missing_returns_error", func(t *testing.T) {
		f, err := openRegular(missingPath)
		if f != nil {
			_ = f.Close()
		}
		if err == nil {
			t.Fatal("openRegular(missing) succeeded, want error")
		}
	})

	t.Run("openRegular_fifo_nonblocking", func(t *testing.T) {
		f, err := openRegular(fifoPath)
		if err != nil {
			t.Fatalf("openRegular(fifo): %v", err)
		}
		defer f.Close()
		fi, err := f.Stat()
		if err != nil {
			t.Fatalf("Stat: %v", err)
		}
		if fi.Mode().IsRegular() {
			t.Fatalf("fifo Stat mode = %v, want non-regular", fi.Mode())
		}
	})

	t.Run("openMountedSecret_follows_symlink", func(t *testing.T) {
		f, err := openMountedSecret(linkPath)
		if err != nil {
			t.Fatalf("openMountedSecret(symlink): %v", err)
		}
		defer f.Close()
		raw, err := io.ReadAll(f)
		if err != nil {
			t.Fatalf("ReadAll: %v", err)
		}
		if string(raw) != "top-secret" {
			t.Fatalf("content = %q, want %q", string(raw), "top-secret")
		}
	})

	t.Run("openMountedSecret_missing_returns_error", func(t *testing.T) {
		f, err := openMountedSecret(missingPath)
		if f != nil {
			_ = f.Close()
		}
		if err == nil {
			t.Fatal("openMountedSecret(missing) succeeded, want error")
		}
	})

	t.Run("openMountedSecret_fifo_nonblocking", func(t *testing.T) {
		f, err := openMountedSecret(fifoPath)
		if err != nil {
			t.Fatalf("openMountedSecret(fifo): %v", err)
		}
		defer f.Close()
		fi, err := f.Stat()
		if err != nil {
			t.Fatalf("Stat: %v", err)
		}
		if fi.Mode().IsRegular() {
			t.Fatalf("fifo Stat mode = %v, want non-regular", fi.Mode())
		}
	})
}
