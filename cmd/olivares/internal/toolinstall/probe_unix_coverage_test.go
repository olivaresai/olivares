// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

//go:build unix

package toolinstall

import (
	"context"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestSignalLabelCoverage(t *testing.T) {
	cases := []struct {
		name    string
		sig     syscall.Signal
		wantSub string
	}{
		{name: "sigkill", sig: syscall.SIGKILL, wantSub: "SIGKILL"},
		{name: "sigterm", sig: syscall.SIGTERM, wantSub: "SIGTERM"},
		{name: "sigsegv", sig: syscall.SIGSEGV, wantSub: "SIGSEGV"},
		{name: "sigsys", sig: syscall.SIGSYS, wantSub: "SIGSYS"},
		{name: "sigint", sig: syscall.SIGINT, wantSub: "SIGINT"},
		{name: "unknown_high_signal", sig: syscall.Signal(9999), wantSub: "9999"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := signalLabel(tc.sig)
			if !strings.Contains(got, tc.wantSub) {
				t.Fatalf("signalLabel(%d) = %q, want substring %q", int(tc.sig), got, tc.wantSub)
			}
		})
	}
}

func TestRunProbeUnixCoverage(t *testing.T) {
	t.Run("success_captures_output_argv_and_sorted_env_names", func(t *testing.T) {
		rep, err := runProbe(context.Background(), probeSpec{
			Exe:    "/bin/sh",
			Args:   []string{"-c", "printf 'tool 1.2.3\\n'"},
			Env:    []string{"Z_VAR=1", "PATH=/usr/bin:/bin", "A_VAR=2"},
			Budget: 5 * time.Second,
			Grace:  time.Second,
		})
		if err != nil {
			t.Fatalf("runProbe() unexpected error: %v", err)
		}
		if rep.Output != "tool 1.2.3\n" {
			t.Fatalf("Output = %q, want %q", rep.Output, "tool 1.2.3\n")
		}
		if len(rep.Argv) != 3 || rep.Argv[0] != "/bin/sh" {
			t.Fatalf("Argv = %v, want [/bin/sh -c ...]", rep.Argv)
		}
		wantEnv := []string{"A_VAR", "PATH", "Z_VAR"}
		if strings.Join(rep.EnvNames, ",") != strings.Join(wantEnv, ",") {
			t.Fatalf("EnvNames = %v, want %v", rep.EnvNames, wantEnv)
		}
	})

	cases := []struct {
		name       string
		ctxFunc    func() (context.Context, context.CancelFunc)
		spec       probeSpec
		wantErrSub string
	}{
		{
			name: "missing_executable_refused",
			ctxFunc: func() (context.Context, context.CancelFunc) {
				return context.Background(), func() {}
			},
			spec: probeSpec{
				Exe:    "/nonexistent/path/to/olivares-probe-bin",
				Env:    []string{"PATH=/usr/bin:/bin"},
				Budget: 2 * time.Second,
				Grace:  time.Second,
			},
			wantErrSub: "start /nonexistent/path/to/olivares-probe-bin",
		},
		{
			name: "nonzero_exit_includes_output_excerpt",
			ctxFunc: func() (context.Context, context.CancelFunc) {
				return context.Background(), func() {}
			},
			spec: probeSpec{
				Exe:    "/bin/sh",
				Args:   []string{"-c", "printf 'boom-detail'; exit 7"},
				Env:    []string{"PATH=/usr/bin:/bin"},
				Budget: 5 * time.Second,
				Grace:  time.Second,
			},
			wantErrSub: "boom-detail",
		},
		{
			name: "budget_timeout_terminates_process_group",
			ctxFunc: func() (context.Context, context.CancelFunc) {
				return context.Background(), func() {}
			},
			spec: probeSpec{
				Exe:    "/bin/sh",
				Args:   []string{"-c", "sleep 30"},
				Env:    []string{"PATH=/usr/bin:/bin"},
				Budget: 50 * time.Millisecond,
				Grace:  100 * time.Millisecond,
			},
			wantErrSub: "did not exit within its",
		},
		{
			name: "canceled_context_reports_canceled",
			ctxFunc: func() (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				return ctx, cancel
			},
			spec: probeSpec{
				Exe:    "/bin/sh",
				Args:   []string{"-c", "sleep 30"},
				Env:    []string{"PATH=/usr/bin:/bin"},
				Budget: 5 * time.Second,
				Grace:  100 * time.Millisecond,
			},
			wantErrSub: "canceled",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := tc.ctxFunc()
			defer cancel()
			_, err := runProbe(ctx, tc.spec)
			if err == nil {
				t.Fatal("expected refusal error, got nil")
			}
			if gotKind := KindOf(err); gotKind != KindProbeFailed {
				t.Fatalf("KindOf(err) = %q, want %q (err=%v)", gotKind, KindProbeFailed, err)
			}
			if !strings.Contains(err.Error(), tc.wantErrSub) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantErrSub)
			}
		})
	}
}
