// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

type journalStreamCoverageWrapper struct {
	inner io.Writer
}

func (w journalStreamCoverageWrapper) Write(p []byte) (int, error) { return w.inner.Write(p) }
func (w journalStreamCoverageWrapper) Unwrap() io.Writer           { return w.inner }

func TestJournalStreamLinuxCoverage_JournalStream(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "stream.log"))
	if err != nil {
		t.Fatalf("os.Create: %v", err)
	}
	t.Cleanup(func() { _ = f.Close() })

	var st syscall.Stat_t
	if err := syscall.Fstat(int(f.Fd()), &st); err != nil {
		t.Fatalf("Fstat: %v", err)
	}
	matchingEnv := fmt.Sprintf("%d:%d", st.Dev, st.Ino)

	closedFile, err := os.Create(filepath.Join(t.TempDir(), "closed.log"))
	if err != nil {
		t.Fatalf("os.Create closed: %v", err)
	}
	if err := closedFile.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	cases := []struct {
		name string
		env  string
		w    io.Writer
		want bool
	}{
		{
			name: "matching_file",
			env:  matchingEnv,
			w:    f,
			want: true,
		},
		{
			name: "single_wrapped_matching_file",
			env:  matchingEnv,
			w:    journalStreamCoverageWrapper{inner: f},
			want: true,
		},
		{
			name: "double_wrapped_matching_file",
			env:  matchingEnv,
			w:    journalStreamCoverageWrapper{inner: journalStreamCoverageWrapper{inner: f}},
			want: true,
		},
		{
			name: "mismatched_device",
			env:  fmt.Sprintf("%d:%d", st.Dev+1, st.Ino),
			w:    f,
			want: false,
		},
		{
			name: "mismatched_inode",
			env:  fmt.Sprintf("%d:%d", st.Dev, st.Ino+1),
			w:    f,
			want: false,
		},
		{
			name: "empty_env",
			env:  "",
			w:    f,
			want: false,
		},
		{
			name: "malformed_env_no_colon",
			env:  "12345",
			w:    f,
			want: false,
		},
		{
			name: "non_file_writer",
			env:  matchingEnv,
			w:    &bytes.Buffer{},
			want: false,
		},
		{
			name: "wrapped_non_file_writer",
			env:  matchingEnv,
			w:    journalStreamCoverageWrapper{inner: &bytes.Buffer{}},
			want: false,
		},
		{
			name: "closed_file_fstat_error",
			env:  matchingEnv,
			w:    closedFile,
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("JOURNAL_STREAM", tc.env)
			if got := journalStream(tc.w); got != tc.want {
				t.Fatalf("journalStream() = %v, want %v (env=%q)", got, tc.want, tc.env)
			}
		})
	}
}
