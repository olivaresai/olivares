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
	"github.com/olivaresai/olivares/core/model"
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

// slowRecorder takes longer over a record than those kept after the answer wait before they
// start, cannot keep the ones about the permission it refuses, and counts the ones it is given
// while it is still at another.
type slowRecorder struct {
	refuses      auth.Permission
	mu           sync.Mutex
	busy, beside int
	kept         []auth.Permission
}

func (r *slowRecorder) RecordAuthorization(_ context.Context, record auth.AuthorizationRecord) error {
	r.mu.Lock()
	if r.busy > 0 {
		r.beside++
	}
	r.busy++
	r.mu.Unlock()
	time.Sleep(5 * afterAnswerDelay)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.busy--
	if record.Snapshot.Permission == r.refuses {
		return errors.New("the store is unavailable")
	}
	r.kept = append(r.kept, record.Snapshot.Permission)
	return nil
}

// The answer waits for the request's own records, and those left to keep after it start only
// behind them: side by side they would hold each other up at the store, and a refusal that
// leaves something to keep would take longer than one that does not. They are kept as well when
// the caller has gone, and when the request's own could not be.
func TestARecordKeptAfterTheAnswerStartsBehindTheRequestsOwn(t *testing.T) {
	const own, later auth.Permission = "sessions:run:write", "sessions:workspace:read"
	for _, c := range []struct {
		name    string
		refuses auth.Permission
		want    []auth.Permission
	}{
		{"both are kept", "", []auth.Permission{own, later}},
		{"the request's own cannot be kept", own, []auth.Permission{later}},
	} {
		t.Run(c.name, func(t *testing.T) {
			recorder := &slowRecorder{refuses: c.refuses}
			s := &Server{authorizationRecorder: recorder}
			parent, leave := context.WithCancel(context.Background())
			ctx, flush := s.beginAuthorizationRecording(parent)
			auth.NewAuthorizer(auth.DenyNothing{}).RecordStepUpRefusal(ctx, auth.Request{
				Principal: auth.Principal{Kind: auth.KindUser, UserID: model.NewID()}, Permission: own,
			})
			RecordAfterAnswer(ctx, []auth.AuthorizationRecord{{Outcome: auth.EvidenceDeny, Snapshot: auth.RetainedAuthorization{Permission: later}}})
			leave()
			flush()
			wait, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			s.WaitRecordedAfterAnswer(wait)
			recorder.mu.Lock()
			defer recorder.mu.Unlock()
			if !slices.Equal(recorder.kept, c.want) || recorder.beside != 0 {
				t.Errorf("kept %v, %d of them beside another; want %v, one after the other", recorder.kept, recorder.beside, c.want)
			}
		})
	}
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
