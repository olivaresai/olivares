// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux || darwin

package main

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHiddenInputUnixCoverage_WaitReadable(t *testing.T) {
	cases := []struct {
		name      string
		prepare   func(t *testing.T, w *os.File)
		timeout   time.Duration
		wantReady bool
	}{
		{
			name:      "empty_pipe_times_out",
			prepare:   func(_ *testing.T, _ *os.File) {},
			timeout:   5 * time.Millisecond,
			wantReady: false,
		},
		{
			name: "pipe_with_buffered_byte_is_readable",
			prepare: func(t *testing.T, w *os.File) {
				if _, err := w.Write([]byte("x")); err != nil {
					t.Fatalf("Write: %v", err)
				}
			},
			timeout:   50 * time.Millisecond,
			wantReady: true,
		},
		{
			name: "closed_writer_signals_ready",
			prepare: func(t *testing.T, w *os.File) {
				if err := w.Close(); err != nil {
					t.Fatalf("Close writer: %v", err)
				}
			},
			timeout:   50 * time.Millisecond,
			wantReady: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatalf("os.Pipe: %v", err)
			}
			t.Cleanup(func() {
				_ = r.Close()
				_ = w.Close()
			})

			tc.prepare(t, w)
			ready, err := waitReadable(r, tc.timeout)
			if err != nil {
				t.Fatalf("waitReadable: %v", err)
			}
			if ready != tc.wantReady {
				t.Fatalf("waitReadable() = %v, want %v", ready, tc.wantReady)
			}
		})
	}
}

func TestHiddenInputUnixCoverage_NonTTYErrors(t *testing.T) {
	reg, err := os.Create(filepath.Join(t.TempDir(), "not-a-tty.txt"))
	if err != nil {
		t.Fatalf("os.Create: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })

	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	t.Cleanup(func() {
		_ = pr.Close()
		_ = pw.Close()
	})

	cases := []struct {
		name string
		f    *os.File
	}{
		{name: "regular_file", f: reg},
		{name: "pipe_reader", f: pr},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := discardTypedAhead(tc.f); err == nil {
				t.Fatal("discardTypedAhead on non-TTY succeeded, want error")
			}

			restore, err := hideEcho(tc.f)
			if err == nil {
				if restore != nil {
					restore()
				}
				t.Fatal("hideEcho on non-TTY succeeded, want error")
			}
			if restore != nil {
				t.Fatal("hideEcho returned non-nil restore function on error")
			}

			line, err := readHiddenLine(tc.f, bufio.NewReader(strings.NewReader("secret\n")))
			if err == nil {
				t.Fatal("readHiddenLine on non-TTY succeeded, want error")
			}
			if line != "" {
				t.Fatalf("readHiddenLine on error returned %q, want empty string", line)
			}
		})
	}
}
