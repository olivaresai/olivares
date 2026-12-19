// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/olivaresai/olivares/core/auth"
)

func TestNewManagedStdioFailureAndProbeCoverage(t *testing.T) {
	tests := []struct {
		name       string
		reason     string
		err        error
		patterns   []string
		wantReason string
		wantDetail string
	}{
		{
			name:       "nil error uses default message",
			reason:     "early_exit",
			err:        nil,
			wantReason: "early_exit",
			wantDetail: "MCP server exited before replying",
		},
		{
			name:       "non-nil error preserves message",
			reason:     "spawn_failed",
			err:        errors.New("exec: binary not found"),
			wantReason: "spawn_failed",
			wantDetail: "exec: binary not found",
		},
		{
			name:       "redacts explicit pattern from error",
			reason:     "handshake",
			err:        errors.New("auth failed using my-secret-token-value here"),
			patterns:   []string{"my-secret-token-value"},
			wantReason: "handshake",
			wantDetail: "auth failed using [redacted] here",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			failure := newManagedStdioFailure(tc.reason, tc.err, tc.patterns)
			if failure == nil {
				t.Fatal("newManagedStdioFailure returned nil")
			}
			if !errors.Is(failure, auth.ErrMCPGatewayUnavailable) {
				t.Fatalf("errors.Is(failure, ErrMCPGatewayUnavailable) = false, want true")
			}
			if failure.Error() != tc.wantDetail {
				t.Fatalf("Error() = %q, want %q", failure.Error(), tc.wantDetail)
			}

			gotReason, gotDetail := stdioProbeFailure(failure)
			if gotReason != tc.wantReason || gotDetail != tc.wantDetail {
				t.Fatalf("stdioProbeFailure = (%q, %q), want (%q, %q)", gotReason, gotDetail, tc.wantReason, tc.wantDetail)
			}

			wrapped := fmt.Errorf("outer context: %w", failure)
			wReason, wDetail := stdioProbeFailure(wrapped)
			if wReason != tc.wantReason || wDetail != tc.wantDetail {
				t.Fatalf("stdioProbeFailure(wrapped) = (%q, %q), want (%q, %q)", wReason, wDetail, tc.wantReason, tc.wantDetail)
			}
		})
	}

	t.Run("non-failure and nil errors return empty probe strings", func(t *testing.T) {
		for _, err := range []error{nil, errors.New("plain error")} {
			reason, detail := stdioProbeFailure(err)
			if reason != "" || detail != "" {
				t.Fatalf("stdioProbeFailure(%v) = (%q, %q), want empty strings", err, reason, detail)
			}
		}
	})
}

func TestSafeStdioDiagnosticCoverage(t *testing.T) {
	tests := []struct {
		name     string
		raw      string
		patterns []string
		check    func(t *testing.T, got string)
	}{
		{
			name: "strips control characters and collapses whitespace",
			raw:  "line1\n\t\r  line2\x00\x1bline3   ",
			check: func(t *testing.T, got string) {
				if got != "line1 line2 line3" {
					t.Fatalf("got %q, want %q", got, "line1 line2 line3")
				}
			},
		},
		{
			name:     "redacts multiple patterns",
			raw:      "first=alpha-secret second=beta-secret",
			patterns: []string{"alpha-secret", "beta-secret"},
			check: func(t *testing.T, got string) {
				if got != "first=[redacted] second=[redacted]" {
					t.Fatalf("got %q, want %q", got, "first=[redacted] second=[redacted]")
				}
			},
		},
		{
			name: "exact 512 byte message is not truncated",
			raw:  strings.Repeat("a", 512),
			check: func(t *testing.T, got string) {
				if len(got) != 512 || strings.HasSuffix(got, "...") {
					t.Fatalf("len=%d hasEllipsis=%v, want 512 without ellipsis", len(got), strings.HasSuffix(got, "..."))
				}
			},
		},
		{
			name: "over 512 bytes truncated with ellipsis",
			raw:  strings.Repeat("b", 600),
			check: func(t *testing.T, got string) {
				if len(got) != 512 || !strings.HasSuffix(got, "...") {
					t.Fatalf("len=%d hasEllipsis=%v, want 512 with ellipsis", len(got), strings.HasSuffix(got, "..."))
				}
			},
		},
		{
			name: "multibyte UTF-8 truncation preserves valid UTF-8",
			raw:  strings.Repeat("\u00e9", 300),
			check: func(t *testing.T, got string) {
				if !utf8.ValidString(got) {
					t.Fatalf("truncated string is not valid UTF-8: %q", got)
				}
				if !strings.HasSuffix(got, "...") {
					t.Fatalf("expected ellipsis suffix, got %q", got)
				}
				if len(got) > 512 {
					t.Fatalf("len(got) = %d, want <= 512", len(got))
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := safeStdioDiagnostic(tc.raw, tc.patterns)
			tc.check(t, got)
		})
	}
}

func TestWarnStdioFailureCoverage(t *testing.T) {
	t.Run("nil engine and nil logger are no-ops", func(t *testing.T) {
		failure := newManagedStdioFailure("closed", errors.New("eof"), nil)
		(&mcpManagement{}).warnStdioFailure("srv-1", failure)
		(&mcpManagement{eng: &engine{}}).warnStdioFailure("srv-1", failure)
	})

	t.Run("logs structured warning for managedStdioFailure", func(t *testing.T) {
		var buf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn}))
		m := &mcpManagement{eng: &engine{log: logger}}

		m.warnStdioFailure("srv-1", errors.New("not a stdio failure"))
		if buf.Len() != 0 {
			t.Fatalf("unexpected log for plain error: %q", buf.String())
		}

		failure := newManagedStdioFailure("exit", errors.New("process exited"), nil)
		m.warnStdioFailure("srv-2", failure)
		out := buf.String()
		for _, want := range []string{"mcp-gateway: stdio server unavailable", "srv-2", "exit", "process exited"} {
			if !strings.Contains(out, want) {
				t.Fatalf("log output %q missing %q", out, want)
			}
		}
	})
}
