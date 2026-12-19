// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
)

func TestSelfRestartErrorFormattingAndIs(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		err      *selfRestartError
		target   error
		wantText string
		wantIs   bool
	}{
		{
			name:     "matches errSelfRestart",
			err:      &selfRestartError{reason: "license updated"},
			target:   errSelfRestart,
			wantText: "engine restart requested: license updated",
			wantIs:   true,
		},
		{
			name:     "does not match unrelated error",
			err:      &selfRestartError{reason: "tls rotated"},
			target:   context.Canceled,
			wantText: "engine restart requested: tls rotated",
			wantIs:   false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.err.Error(); got != tc.wantText {
				t.Fatalf("Error() = %q, want %q", got, tc.wantText)
			}
			if got := errors.Is(tc.err, tc.target); got != tc.wantIs {
				t.Fatalf("errors.Is = %v, want %v", got, tc.wantIs)
			}
		})
	}
}

func TestSelfRestartRequestAndRequested(t *testing.T) {
	t.Parallel()

	t.Run("nil receiver refuses and reports empty reason", func(t *testing.T) {
		t.Parallel()
		var r *selfRestart
		if err := r.Request("upgrade"); err == nil {
			t.Fatal("expected error for nil receiver")
		}
		if got := r.requested(); got != "" {
			t.Fatalf("requested() = %q, want empty", got)
		}
		if fn := restartRequester(r); fn != nil {
			t.Fatal("restartRequester(nil) = non-nil, want nil")
		}
	})

	t.Run("nil cancel refuses request", func(t *testing.T) {
		t.Parallel()
		r := &selfRestart{}
		if err := r.Request("upgrade"); err == nil {
			t.Fatal("expected error when cancel is nil")
		}
		if got := r.requested(); got != "" {
			t.Fatalf("requested() = %q, want empty", got)
		}
	})

	t.Run("active server records first reason and cancels context", func(t *testing.T) {
		t.Parallel()
		if !canReexec {
			t.Skip("platform does not support re-exec")
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		r := &selfRestart{
			cancel: cancel,
			log:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		}
		reqFn := restartRequester(r)
		if reqFn == nil {
			t.Fatal("restartRequester returned nil for non-nil selfRestart")
		}
		if err := reqFn("first reason"); err != nil {
			t.Fatalf("first Request: %v", err)
		}
		if ctx.Err() == nil {
			t.Fatal("expected context to be canceled after Request")
		}
		if err := r.Request("second reason"); err != nil {
			t.Fatalf("second Request: %v", err)
		}
		if got := r.requested(); got != "first reason" {
			t.Fatalf("requested() = %q, want %q", got, "first reason")
		}
	})

	t.Run("nil logger is tolerated", func(t *testing.T) {
		t.Parallel()
		if !canReexec {
			t.Skip("platform does not support re-exec")
		}
		canceled := false
		r := &selfRestart{
			cancel: func() { canceled = true },
		}
		if err := r.Request("silent restart"); err != nil {
			t.Fatalf("Request: %v", err)
		}
		if !canceled {
			t.Fatal("expected cancel callback to run")
		}
		if got := r.requested(); got != "silent restart" {
			t.Fatalf("requested() = %q, want %q", got, "silent restart")
		}
	})
}
