// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestSessionLimitsOptionCoverage(t *testing.T) {
	tests := []struct {
		name           string
		env            map[string]string
		nilLog         bool
		wantLogSubstrs []string
		wantNoError    bool
	}{
		{
			name: "defaults when env empty",
			env:  map[string]string{},
			wantLogSubstrs: []string{
				"max_per_user=0",
				"memory_max=" + defaultSessionMemoryMax,
				"tasks_max=" + defaultSessionTasksMax,
			},
			wantNoError: true,
		},
		{
			name: "custom limits with surrounding spaces",
			env: map[string]string{
				envSessionMaxPerUser: " 4 ",
				envSessionMemoryMax:  " 8G ",
				envSessionTasksMax:   " 4096 ",
			},
			wantLogSubstrs: []string{
				"max_per_user=4",
				"memory_max=8G",
				"tasks_max=4096",
			},
			wantNoError: true,
		},
		{
			name: "negative per-user cap rejected and zero kept",
			env: map[string]string{
				envSessionMaxPerUser: "-2",
			},
			wantLogSubstrs: []string{
				"the per-person session cap is not applied",
				"a cap is zero or more",
				"max_per_user=0",
			},
		},
		{
			name: "non-numeric per-user cap rejected and zero kept",
			env: map[string]string{
				envSessionMaxPerUser: "many",
			},
			wantLogSubstrs: []string{
				"the per-person session cap is not applied",
				"max_per_user=0",
			},
		},
		{
			name: "nil logger tolerated on invalid input",
			env: map[string]string{
				envSessionMaxPerUser: "-1",
			},
			nilLog: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			var log *slog.Logger
			if !tc.nilLog {
				log = slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
			}
			opt := sessionLimitsOption(func(k string) string { return tc.env[k] }, log)
			if opt == nil {
				t.Fatal("sessionLimitsOption() returned nil Option")
			}
			if tc.nilLog {
				return
			}
			logged := buf.String()
			for _, sub := range tc.wantLogSubstrs {
				if !strings.Contains(logged, sub) {
					t.Fatalf("log output %q missing %q", logged, sub)
				}
			}
			if tc.wantNoError && strings.Contains(logged, "level=ERROR") {
				t.Fatalf("unexpected ERROR log: %q", logged)
			}
		})
	}
}

func TestSessionStartsOptionCoverage(t *testing.T) {
	tests := []struct {
		name          string
		raw           string
		nilLog        bool
		wantErrSubstr string
	}{
		{name: "unset", raw: ""},
		{name: "zero host decides", raw: "0"},
		{name: "positive width", raw: "6"},
		{name: "negative width rejected", raw: "-3", wantErrSubstr: "a width is zero (the host decides) or more"},
		{name: "non-numeric width rejected", raw: "fast", wantErrSubstr: "session start width is not applied"},
		{name: "nil logger on invalid width", raw: "-5", nilLog: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			var log *slog.Logger
			if !tc.nilLog {
				log = slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
			}
			opt := sessionStartsOption(func(k string) string {
				if k == envSessionStartsAtOnce {
					return tc.raw
				}
				return ""
			}, log)
			if opt == nil {
				t.Fatal("sessionStartsOption() returned nil Option")
			}
			if tc.nilLog {
				return
			}
			logged := buf.String()
			if tc.wantErrSubstr != "" {
				if !strings.Contains(logged, tc.wantErrSubstr) {
					t.Fatalf("log output %q missing %q", logged, tc.wantErrSubstr)
				}
				return
			}
			if strings.Contains(logged, "level=ERROR") {
				t.Fatalf("unexpected ERROR log: %q", logged)
			}
		})
	}
}
