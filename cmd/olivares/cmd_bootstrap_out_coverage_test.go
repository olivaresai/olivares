// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestCommentaryOut(t *testing.T) {
	cases := []struct {
		name       string
		setup      func(cmd *cobra.Command) error
		wantStderr bool
		wantErr    bool
	}{
		{
			name:       "default without output flag routes commentary to stdout",
			setup:      func(*cobra.Command) error { return nil },
			wantStderr: false,
		},
		{
			name: "explicit text output flag routes commentary to stdout",
			setup: func(cmd *cobra.Command) error {
				cmd.Flags().StringP("output", "o", "text", "output format")
				return cmd.Flags().Set("output", "text")
			},
			wantStderr: false,
		},
		{
			name: "explicit json output flag routes commentary to stderr",
			setup: func(cmd *cobra.Command) error {
				cmd.Flags().StringP("output", "o", "text", "output format")
				return cmd.Flags().Set("output", "json")
			},
			wantStderr: true,
		},
		{
			name: "deprecated format json alias routes commentary to stderr",
			setup: func(cmd *cobra.Command) error {
				cmd.Flags().String("format", "text", "legacy format")
				return cmd.Flags().Set("format", "json")
			},
			wantStderr: true,
		},
		{
			name: "deprecated json bool alias routes commentary to stderr",
			setup: func(cmd *cobra.Command) error {
				cmd.Flags().Bool("json", false, "legacy json")
				return cmd.Flags().Set("json", "true")
			},
			wantStderr: true,
		},
		{
			name: "non-string output flag returns read error",
			setup: func(cmd *cobra.Command) error {
				cmd.Flags().Int("output", 1, "mis-typed flag")
				return nil
			},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var outBuf, errBuf bytes.Buffer
			cmd := &cobra.Command{Use: "test"}
			cmd.SetOut(&outBuf)
			cmd.SetErr(&errBuf)
			if err := tc.setup(cmd); err != nil {
				t.Fatalf("setup flags: %v", err)
			}

			w, err := commentaryOut(cmd)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				if w != nil {
					t.Fatalf("expected nil writer on error, got %#v", w)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if _, err := w.Write([]byte("note\n")); err != nil {
				t.Fatalf("write commentary: %v", err)
			}
			if tc.wantStderr {
				if outBuf.Len() != 0 {
					t.Fatalf("expected empty stdout in json mode, got %q", outBuf.String())
				}
				if errBuf.String() != "note\n" {
					t.Fatalf("stderr = %q, want %q", errBuf.String(), "note\n")
				}
			} else {
				if errBuf.Len() != 0 {
					t.Fatalf("expected empty stderr in text mode, got %q", errBuf.String())
				}
				if outBuf.String() != "note\n" {
					t.Fatalf("stdout = %q, want %q", outBuf.String(), "note\n")
				}
			}
		})
	}
}

func TestRenderJSONOnly(t *testing.T) {
	type sampleDTO struct {
		Status string `json:"status"`
		Count  int    `json:"count"`
	}

	cases := []struct {
		name     string
		setup    func(cmd *cobra.Command) error
		value    any
		wantJSON bool
		wantErr  bool
	}{
		{
			name:     "default text mode emits nothing",
			setup:    func(*cobra.Command) error { return nil },
			value:    sampleDTO{Status: "ok", Count: 3},
			wantJSON: false,
		},
		{
			name: "explicit text mode ignores unmarshalable payload",
			setup: func(cmd *cobra.Command) error {
				cmd.Flags().StringP("output", "o", "text", "output format")
				return cmd.Flags().Set("output", "text")
			},
			value:    make(chan int),
			wantJSON: false,
		},
		{
			name: "json mode emits indented JSON document with trailing newline",
			setup: func(cmd *cobra.Command) error {
				cmd.Flags().StringP("output", "o", "text", "output format")
				return cmd.Flags().Set("output", "json")
			},
			value:    sampleDTO{Status: "ok", Count: 3},
			wantJSON: true,
		},
		{
			name: "json mode returns error on unmarshalable value",
			setup: func(cmd *cobra.Command) error {
				cmd.Flags().StringP("output", "o", "text", "output format")
				return cmd.Flags().Set("output", "json")
			},
			value:   make(chan int),
			wantErr: true,
		},
		{
			name: "mis-typed output flag returns error",
			setup: func(cmd *cobra.Command) error {
				cmd.Flags().Int("output", 1, "mis-typed flag")
				return nil
			},
			value:   sampleDTO{Status: "ok", Count: 1},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var outBuf, errBuf bytes.Buffer
			cmd := &cobra.Command{Use: "test"}
			cmd.SetOut(&outBuf)
			cmd.SetErr(&errBuf)
			if err := tc.setup(cmd); err != nil {
				t.Fatalf("setup flags: %v", err)
			}

			err := renderJSONOnly(cmd, tc.value)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if errBuf.Len() != 0 {
				t.Fatalf("expected empty stderr, got %q", errBuf.String())
			}
			if !tc.wantJSON {
				if outBuf.Len() != 0 {
					t.Fatalf("expected empty stdout in text mode, got %q", outBuf.String())
				}
				return
			}
			raw := outBuf.String()
			if !strings.HasSuffix(raw, "\n") {
				t.Fatalf("expected trailing newline in JSON output: %q", raw)
			}
			if !strings.Contains(raw, "\n  \"status\": \"ok\"") {
				t.Fatalf("expected 2-space indented JSON, got:\n%s", raw)
			}
			var decoded sampleDTO
			if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
				t.Fatalf("unmarshal output JSON: %v", err)
			}
			if decoded != (sampleDTO{Status: "ok", Count: 3}) {
				t.Fatalf("decoded = %+v, want {Status:ok Count:3}", decoded)
			}
		})
	}
}
