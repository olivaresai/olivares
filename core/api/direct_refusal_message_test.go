// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/cron"
)

func debugServer() (*Server, *bytes.Buffer) {
	var logs bytes.Buffer
	return &Server{log: slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))}, &logs
}

// A handler's own refusal sends a public detail when the error is public by construction,
// and its chosen sentence otherwise; the cause goes to the log at DEBUG and nowhere else.
func TestRefusalTextSendsThePublicDetailOrTheChosenSentence(t *testing.T) {
	r := httptest.NewRequest(http.MethodPut, "/v1/console/dr/schedule", nil)

	s, logs := debugServer()
	public := fmt.Errorf("validate: %w", publicError("rpo_hours must be between 1 and 8760"))
	if got := s.refusalText(r, public, "invalid protection settings"); got != "rpo_hours must be between 1 and 8760" {
		t.Errorf("public detail: got %q", got)
	}
	if logs.Len() != 0 {
		t.Errorf("a public detail logged a withheld cause: %q", logs.String())
	}

	s, logs = debugServer()
	internal := fmt.Errorf("copy upload: %w", errInternalCustodyCause)
	got := s.refusalText(r, internal, "upload failed")
	if got != "upload failed" {
		t.Errorf("internal cause: got %q, want the chosen sentence", got)
	}
	if !strings.Contains(logs.String(), "level=DEBUG") || !strings.Contains(logs.String(), "directory key") {
		t.Errorf("the cause is not in the log at DEBUG: %q", logs.String())
	}
}

func TestSentinelTextSendsTheSentinelNotWhatItWraps(t *testing.T) {
	r := httptest.NewRequest(http.MethodDelete, "/v1/auth/sessions/x", nil)

	s, logs := debugServer()
	if got := s.sentinelText(r, auth.ErrCurrentSession, auth.ErrCurrentSession); got != auth.ErrCurrentSession.Error() || logs.Len() != 0 {
		t.Errorf("bare sentinel: got %q, logged %q", got, logs.String())
	}

	s, logs = debugServer()
	wrapped := fmt.Errorf("%w: %w", auth.ErrCurrentSession, errInternalStoreCause)
	got := s.sentinelText(r, wrapped, auth.ErrPairingName, auth.ErrCurrentSession)
	if got != auth.ErrCurrentSession.Error() {
		t.Errorf("wrapped sentinel: got %q, want %q", got, auth.ErrCurrentSession.Error())
	}
	if mark, leaked := internalCauseIn(got); leaked {
		t.Errorf("message carries the internal cause (%q)", mark)
	}
	if !strings.Contains(logs.String(), "UNIQUE constraint") {
		t.Errorf("the cause is not in the log: %q", logs.String())
	}

	s, _ = debugServer()
	detail := auth.ClientErrorf(auth.ErrInvalidExchange, "audience must be non-empty")
	if got := s.sentinelText(r, detail, auth.ErrInvalidExchange); got != detail.Error() {
		t.Errorf("ClientError detail: got %q, want %q", got, detail.Error())
	}
}

// The DR schedule's validation keeps its sentences, the cron one included, and they are
// public by construction.
func TestDRProtectionRefusalsArePublic(t *testing.T) {
	bad := "99 * * * *"
	err := validateDRProtection(drScheduleRequest{VerifyCron: &bad})
	var public interface{ ClientMessage() string }
	if !errors.As(err, &public) {
		t.Fatalf("%v is not public by construction", err)
	}
	if want := `invalid verify_cron: minute: value "99" out of range [0, 59]`; public.ClientMessage() != want {
		t.Errorf("message = %q, want %q", public.ClientMessage(), want)
	}
	if _, perr := cron.Parse(bad); !errors.As(perr, new(cron.SyntaxError)) {
		t.Errorf("cron.Parse(%q) = %v, want a cron.SyntaxError", bad, perr)
	}
}

// TestAuditFilterRangeRefusalIsPublic: a range whose until comes before its since is refused
// with that sentence, public by construction, so refusalText sends it and not «invalid audit filter».
func TestAuditFilterRangeRefusalIsPublic(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/v1/audit?since=2026-11-16T02:00:00Z&until=2026-11-16T01:00:00Z", nil)
	_, _, err := parseAuditFilters(r)
	var public interface{ ClientMessage() string }
	if !errors.As(err, &public) {
		t.Fatalf("%v is not public by construction", err)
	}
	if want := "until must not be before since"; public.ClientMessage() != want {
		t.Errorf("message = %q, want %q", public.ClientMessage(), want)
	}
}
