// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
)

// heldRecorder keeps nothing until it is released.
type heldRecorder struct {
	release chan struct{}
	mu      sync.Mutex
	kept    []auth.AuthorizationRecord
}

func (r *heldRecorder) RecordAuthorization(ctx context.Context, record auth.AuthorizationRecord) error {
	select {
	case <-r.release:
	case <-ctx.Done():
		return ctx.Err()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.kept = append(r.kept, record)
	return nil
}

func (r *heldRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.kept)
}

// A record a request leaves to keep after its answer (RecordAfterAnswer) does not hold the
// answer: the request's recording ends while the recorder has not kept it yet, and it is
// kept after, once the recorder can; a shutdown waits for it. What the request recorded
// as it went is kept before its answer, as always.
func TestARecordKeptAfterTheAnswerDoesNotHoldIt(t *testing.T) {
	recorder := &heldRecorder{release: make(chan struct{})}
	s := &Server{authorizationRecorder: recorder}
	ctx, flush := s.beginAuthorizationRecording(context.Background())
	RecordAfterAnswer(ctx, []auth.AuthorizationRecord{{Outcome: auth.EvidenceDeny, Snapshot: auth.RetainedAuthorization{Permission: "sessions:workspace:read"}}})
	answered := make(chan struct{})
	go func() {
		flush()
		close(answered)
	}()
	select {
	case <-answered:
	case <-time.After(time.Second):
		t.Fatal("the request's recording waited for a record left to keep after its answer")
	}
	if n := recorder.count(); n != 0 {
		t.Fatalf("%d records kept before the recorder was released", n)
	}
	close(recorder.release)
	wait, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s.WaitRecordedAfterAnswer(wait)
	if n := recorder.count(); n != 1 {
		t.Fatalf("%d records kept after the answer, want the one left to keep", n)
	}
	// Outside a request, or without a recorder, there is nothing to keep it with.
	RecordAfterAnswer(context.Background(), []auth.AuthorizationRecord{{Outcome: auth.EvidenceDeny}})
	none := &Server{}
	ctx, flush = none.beginAuthorizationRecording(context.Background())
	RecordAfterAnswer(ctx, []auth.AuthorizationRecord{{Outcome: auth.EvidenceDeny}})
	flush()
	none.WaitRecordedAfterAnswer(wait)
}

// choosyRecorder refuses the decisions about one permission.
type choosyRecorder struct {
	refuses auth.Permission
	kept    int
}

func (r *choosyRecorder) RecordAuthorization(_ context.Context, record auth.AuthorizationRecord) error {
	if record.Snapshot.Permission == r.refuses {
		return errors.New("the store has no such organization")
	}
	r.kept++
	return nil
}

// What the authorization history could not keep is counted and explained: over the limit of
// one operation, or a write that failed and why. One decision that cannot be written does
// not lose the ones after it.
func TestADecisionTheHistoryLostIsCountedAndExplained(t *testing.T) {
	recorder := &choosyRecorder{refuses: "sessions:run:read"}
	var out bytes.Buffer
	s := &Server{authorizationRecorder: recorder, log: slog.New(slog.NewTextHandler(&out, nil))}
	decide := func(permissions ...auth.Permission) {
		ctx, flush := s.beginAuthorizationRecording(context.Background())
		var records []auth.AuthorizationRecord
		for _, p := range permissions {
			records = append(records, auth.AuthorizationRecord{Outcome: auth.EvidenceDeny, Snapshot: auth.RetainedAuthorization{Permission: p}})
		}
		RecordAfterAnswer(ctx, records)
		flush()
		wait, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		s.WaitRecordedAfterAnswer(wait)
	}

	decide("sessions:run:read", "tenant:read")
	line := out.String()
	for _, want := range []string{"lost=1", "kept=1", "write_failed=1", "over_the_limit=0", "the store has no such organization"} {
		if !strings.Contains(line, want) {
			t.Errorf("a failed write lacks %s: %s", want, line)
		}
	}
	if recorder.kept != 1 {
		t.Errorf("%d decisions kept, want the one after the refused one", recorder.kept)
	}

	out.Reset()
	decide(slices.Repeat([]auth.Permission{"tenant:read"}, maxRecordedDecisions+3)...)
	line = out.String()
	for _, want := range []string{"lost=3", "kept=128", "write_failed=0", "over_the_limit=3", "limit=128"} {
		if !strings.Contains(line, want) {
			t.Errorf("an operation over the limit lacks %s: %s", want, line)
		}
	}

	out.Reset()
	decide("tenant:read")
	if out.Len() != 0 {
		t.Errorf("a history that kept everything warned: %s", out.String())
	}
}
