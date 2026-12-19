// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/spf13/pflag"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

func TestHideAndShowConnectionFlagsCoverage(t *testing.T) {
	fs := pflag.NewFlagSet("client", pflag.ContinueOnError)
	for _, name := range connectionFlags {
		fs.String(name, "", "")
	}
	fs.String("output", "table", "")

	hideConnectionFlags(fs)
	for _, name := range connectionFlags {
		f := fs.Lookup(name)
		if f == nil || !f.Hidden {
			t.Errorf("flag %q should be hidden after hideConnectionFlags", name)
		}
	}
	if fs.Lookup("output").Hidden {
		t.Error("unrelated flag output must remain visible")
	}

	showConnectionFlags(fs)
	for _, name := range connectionFlags {
		f := fs.Lookup(name)
		wantHidden := name == "token"
		if f.Hidden != wantHidden {
			t.Errorf("flag %q Hidden = %v after showConnectionFlags, want %v", name, f.Hidden, wantHidden)
		}
	}

	// Partial flag sets without all connection flags must not panic.
	partial := pflag.NewFlagSet("partial", pflag.ContinueOnError)
	partial.String("server", "", "")
	hideConnectionFlags(partial)
	if !partial.Lookup("server").Hidden {
		t.Error("partial server flag should be hidden")
	}
	showConnectionFlags(partial)
	if partial.Lookup("server").Hidden {
		t.Error("partial server flag should be shown")
	}
}

func TestSelfRestartCoverage(t *testing.T) {
	t.Run("selfRestartError formatting and errors.Is", func(t *testing.T) {
		err := &selfRestartError{reason: "tls rotated", env: []string{"A=1"}}
		if got := err.Error(); got != "engine restart requested: tls rotated" {
			t.Errorf("Error() = %q", got)
		}
		if !errors.Is(err, errSelfRestart) {
			t.Error("errors.Is(err, errSelfRestart) = false, want true")
		}
		if errors.Is(err, errors.New("other")) {
			t.Error("errors.Is matched unrelated error")
		}
	})

	t.Run("nil receiver and nil cancel refuse", func(t *testing.T) {
		var nilR *selfRestart
		if err := nilR.Request("reason"); err == nil {
			t.Error("nil selfRestart.Request should return error")
		}
		if got := nilR.requested(); got != "" {
			t.Errorf("nil requested() = %q, want empty", got)
		}
		if fn := restartRequester(nilR); fn != nil {
			t.Error("restartRequester(nil) should return nil")
		}

		noCancel := &selfRestart{}
		if err := noCancel.Request("reason"); err == nil {
			t.Error("selfRestart without cancel should return error")
		}
	})

	t.Run("request records first reason and cancels context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		r := &selfRestart{
			cancel: cancel,
			log:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		}
		fn := restartRequester(r)
		if fn == nil {
			t.Fatal("restartRequester returned nil for non-nil selfRestart")
		}

		err := fn("config changed")
		if canReexec {
			if err != nil {
				t.Fatalf("first Request error: %v", err)
			}
			if ctx.Err() == nil {
				t.Error("context should be canceled after Request")
			}
			if got := r.requested(); got != "config changed" {
				t.Errorf("requested() = %q, want config changed", got)
			}
			// Second request preserves the first reason.
			if err := r.Request("second reason"); err != nil {
				t.Fatalf("second Request error: %v", err)
			}
			if got := r.requested(); got != "config changed" {
				t.Errorf("requested() after second call = %q, want config changed", got)
			}
		} else {
			if err == nil {
				t.Error("expected error when canReexec is false")
			}
		}
	})
}

func TestCLIResponseHelpersCoverage(t *testing.T) {
	t.Run("cliStatusAccepted", func(t *testing.T) {
		cases := []struct {
			name     string
			status   int
			accepted []int
			want     bool
		}{
			{name: "default accepts 200", status: http.StatusOK, want: true},
			{name: "default rejects 201", status: http.StatusCreated, want: false},
			{name: "explicit list matches", status: http.StatusNoContent, accepted: []int{http.StatusOK, http.StatusNoContent}, want: true},
			{name: "explicit list rejects", status: http.StatusAccepted, accepted: []int{http.StatusOK, http.StatusCreated}, want: false},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if got := cliStatusAccepted(tc.status, tc.accepted...); got != tc.want {
					t.Errorf("cliStatusAccepted(%d, %v) = %v, want %v", tc.status, tc.accepted, got, tc.want)
				}
			})
		}
	})

	t.Run("wrapCLIResponseReadError preserves refusal and wraps plain error", func(t *testing.T) {
		refusal := guardCLIRefusalError(errors.New("denied"), http.StatusForbidden, []string{"sec"})
		if got := wrapCLIResponseReadError(refusal, "read failed"); got != refusal {
			t.Errorf("wrapCLIResponseReadError should return refusal unchanged, got %v", got)
		}

		plain := errors.New("eof")
		wrapped := wrapCLIResponseReadError(plain, "read failed")
		if !errors.Is(wrapped, plain) || !strings.Contains(wrapped.Error(), "read failed: eof") {
			t.Errorf("wrapped = %v, want read failed: eof", wrapped)
		}
		if code := exitcode.From(wrapped); code != exitcode.Server {
			t.Errorf("exitcode.From(wrapped) = %d, want %d", code, exitcode.Server)
		}
	})

	t.Run("cliErrorJSON formats plain error and apiRefusal", func(t *testing.T) {
		plainJSON := cliErrorJSON("something broke", errors.New("something broke"))
		var doc struct {
			Error map[string]any `json:"error"`
		}
		if err := json.Unmarshal(plainJSON, &doc); err != nil {
			t.Fatalf("unmarshal plain error json: %v", err)
		}
		if doc.Error["message"] != "something broke" {
			t.Errorf("plain message = %v", doc.Error["message"])
		}
		if _, hasStatus := doc.Error["status"]; hasStatus {
			t.Errorf("plain error should not have status field: %v", doc.Error)
		}

		refusalErr := &apiRefusal{
			status: http.StatusForbidden,
			code:   "edition_required",
			remedy: "upgrade license",
		}
		refusalJSON := cliErrorJSON("forbidden\nupgrade license", refusalErr)
		doc.Error = nil
		if err := json.Unmarshal(refusalJSON, &doc); err != nil {
			t.Fatalf("unmarshal refusal json: %v", err)
		}
		if doc.Error["message"] != "forbidden" {
			t.Errorf("refusal message = %q, want forbidden (remedy trimmed)", doc.Error["message"])
		}
		if doc.Error["status"] != float64(http.StatusForbidden) {
			t.Errorf("refusal status = %v, want 403", doc.Error["status"])
		}
		if doc.Error["code"] != "edition_required" || doc.Error["remedy"] != "upgrade license" {
			t.Errorf("refusal fields = %v", doc.Error)
		}
	})
}
