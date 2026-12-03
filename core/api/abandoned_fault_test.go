// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/store"
)

// logLines keeps every record a handler logs above DEBUG, with its level and attributes.
type logLines struct {
	mu    sync.Mutex
	lines []string
}

func (l *logLines) Enabled(context.Context, slog.Level) bool { return true }
func (l *logLines) WithAttrs([]slog.Attr) slog.Handler       { return l }
func (l *logLines) WithGroup(string) slog.Handler            { return l }
func (l *logLines) Handle(_ context.Context, r slog.Record) error {
	line := r.Level.String() + " " + r.Message
	r.Attrs(func(a slog.Attr) bool { line += " " + a.String(); return true })
	l.mu.Lock()
	l.lines = append(l.lines, line)
	l.mu.Unlock()
	return nil
}

func (l *logLines) take() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.lines
	l.lines = nil
	return out
}

// answerTo serves err through writeError to a request whose caller has left (left) or is
// still there, and returns the answer and what was logged.
func answerTo(t *testing.T, left bool, err error) (int, string, []string) {
	t.Helper()
	logs := new(logLines)
	s := &Server{log: slog.New(logs)}
	own, leave := context.WithCancel(context.Background())
	defer leave()
	ctx := auth.WithRequest(own)
	if left {
		leave()
	}
	rec := httptest.NewRecorder()
	s.writeError(rec, httptest.NewRequest(http.MethodPost, "/v1/auth/login", nil).WithContext(ctx), err)
	return rec.Code, rec.Body.String(), logs.take()
}

// A transaction that database/sql ended under a caller who left is that caller's, and
// answers 408 with nothing logged. A real fault joined with it is not: the caller left, but
// the server met a custody or binding failure it has to hear about, so it is logged at WARN
// with the cause and without the ended transaction, and the answer is the same 408.
func TestAbandonedRequestLogsTheRealFaultJoinedWithAnEndedTransaction(t *testing.T) {
	ended := fmt.Errorf("restore directory writer tenant presentation: %w", sql.ErrTxDone)
	withCancel := func(err error) error { return fmt.Errorf("%w: %w", err, context.Canceled) }
	fault := errors.New("custody: the directory key could not be opened")

	t.Run("only the ended transaction: 408 and nothing logged", func(t *testing.T) {
		code, body, logs := answerTo(t, true, withCancel(ended))
		if code != http.StatusRequestTimeout || !strings.Contains(body, `"request_abandoned"`) {
			t.Fatalf("answer = %d %s, want 408 request_abandoned", code, body)
		}
		if len(logs) != 0 {
			t.Fatalf("logged %v, want nothing for a caller who left", logs)
		}
	})
	t.Run("a real fault joined with it: 408 and the fault logged at WARN", func(t *testing.T) {
		code, body, logs := answerTo(t, true, withCancel(errors.Join(fault, ended)))
		if code != http.StatusRequestTimeout || !strings.Contains(body, `"request_abandoned"`) {
			t.Fatalf("answer = %d %s, want 408 request_abandoned", code, body)
		}
		if len(logs) != 1 || !strings.HasPrefix(logs[0], "WARN ") || !strings.Contains(logs[0], fault.Error()) {
			t.Fatalf("logged %v, want one WARN line carrying %q", logs, fault.Error())
		}
		if strings.Contains(logs[0], sql.ErrTxDone.Error()) || strings.Contains(logs[0], "context canceled") {
			t.Errorf("the WARN line carries the ended transaction or the cancellation, which are the caller's: %s", logs[0])
		}
		if strings.Contains(body, fault.Error()) {
			t.Errorf("the answer to the client carries the cause: %s", body)
		}
	})
	t.Run("the fault wrapped before it was joined is still found", func(t *testing.T) {
		wrapped := fmt.Errorf("sign-in: %w", errors.Join(fault, ended))
		_, _, logs := answerTo(t, true, withCancel(wrapped))
		if len(logs) != 1 || !strings.HasPrefix(logs[0], "WARN ") || !strings.Contains(logs[0], fault.Error()) {
			t.Fatalf("logged %v, want one WARN line carrying %q", logs, fault.Error())
		}
	})
	// The store names a cancellation by the sentinel of what it could not do, in front of
	// the cancellation itself ("%w: %w"): store backend unavailable, commit outcome unknown,
	// directory evidence unavailable. That label describes the caller's part and is not a
	// fault beside it, so an abandoned read logs nothing for it (batch 42: every abandoned
	// read of core/api logged «WARN api: abandoned request met a fault err=store backend
	// unavailable»).
	for name, err := range map[string]error{
		"store backend unavailable": fmt.Errorf("%w: %w", store.ErrStoreUnavailable, context.Canceled),
		"commit outcome unknown": fmt.Errorf("%w: %w", store.ErrCommitOutcomeUnknown,
			fmt.Errorf("%w: %w", store.ErrStoreUnavailable, withCancel(ended))),
		"directory evidence unavailable": fmt.Errorf("%w: %s: %w", store.ErrDirectoryUnavailable, "read the epoch", context.Canceled),
	} {
		t.Run("the store's label of the cancellation alone: 408 and nothing logged ("+name+")", func(t *testing.T) {
			code, body, logs := answerTo(t, true, err)
			if code != http.StatusRequestTimeout || !strings.Contains(body, `"request_abandoned"`) {
				t.Fatalf("answer = %d %s, want 408 request_abandoned", code, body)
			}
			if len(logs) != 0 {
				t.Fatalf("logged %v, want nothing: the label names the caller's part, not a fault", logs)
			}
		})
	}
	t.Run("a fault joined under the store's label is still logged", func(t *testing.T) {
		// Mutate's custody arm: wrapUnavailableErr(errors.Join(callbackErr, fault)).
		labeled := fmt.Errorf("%w: %w", store.ErrStoreUnavailable, errors.Join(withCancel(ended), fault))
		code, body, logs := answerTo(t, true, labeled)
		if code != http.StatusRequestTimeout || strings.Contains(body, fault.Error()) {
			t.Fatalf("answer = %d %s, want 408 without the cause", code, body)
		}
		if len(logs) != 1 || !strings.HasPrefix(logs[0], "WARN ") || !strings.Contains(logs[0], fault.Error()) {
			t.Fatalf("logged %v, want one WARN line carrying %q", logs, fault.Error())
		}
		if strings.Contains(logs[0], sql.ErrTxDone.Error()) || strings.Contains(logs[0], "context canceled") {
			t.Errorf("the WARN line carries the ended transaction or the cancellation, which are the caller's: %s", logs[0])
		}
	})
	t.Run("under a caller who is still there it stays a 500 with its ERROR line", func(t *testing.T) {
		code, _, logs := answerTo(t, false, withCancel(errors.Join(fault, ended)))
		if code != http.StatusInternalServerError {
			t.Fatalf("answer = %d, want 500", code)
		}
		if len(logs) != 1 || !strings.HasPrefix(logs[0], "ERROR ") {
			t.Fatalf("logged %v, want one ERROR line", logs)
		}
	})
}
