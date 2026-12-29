// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"google.golang.org/grpc"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// AuthorizationDecisionRecorder is the existing evidence store's writer at the
// request boundary. A recorded PDP answer asserts no execution or capability.
type AuthorizationDecisionRecorder interface {
	RecordAuthorization(context.Context, auth.AuthorizationRecord) error
}

func (s *Server) recordAuthorizationDecisions(next http.Handler) http.Handler {
	if s.authorizationRecorder == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, flush := s.beginAuthorizationRecording(r.Context())
		// Flush after store callbacks return; no detached recording work.
		defer flush()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

type authorizationRecordingKey struct{}

// afterAnswerDelay is how long records kept after the answer (RecordAfterAnswer) wait
// before they are kept: long enough for the answer to have been written.
const afterAnswerDelay = 20 * time.Millisecond

// authorizationRecording is the request's recording, as its owner left it in the context:
// flush keeps what the request decided so far; later takes records to keep once the
// request has been answered (RecordAfterAnswer).
type authorizationRecording struct {
	flush func()
	later func([]auth.AuthorizationRecord)
}

// maxRecordedDecisions is how many decisions of one operation are kept, before its answer
// and, apart, after it.
const maxRecordedDecisions = 128

// authorizationLoss counts the decisions of one operation that were not kept, by why.
type authorizationLoss struct {
	overLimit, tooLarge, failed int
	err                         error // the first write that failed
}

func (l authorizationLoss) total() int { return l.overLimit + l.tooLarge + l.failed }

// add counts one decision that err kept from being written.
func (l *authorizationLoss) add(err error) {
	if errors.Is(err, errDecisionTooLarge) {
		l.tooLarge++
		return
	}
	l.failed++
	if l.err == nil {
		l.err = err
	}
}

var errDecisionTooLarge = errors.New("api: the decision does not fit the authorization history")

// beginAuthorizationRecording owns one bounded buffer until its operation's
// store callbacks have returned. Nested operations share the buffer and leave
// its flush to the outer owner; a streaming authorization owns just its question.
func (s *Server) beginAuthorizationRecording(ctx context.Context) (context.Context, func()) {
	if s.authorizationRecorder == nil || ctx.Value(authorizationRecordingKey{}) != nil {
		return ctx, func() {}
	}
	parent := ctx
	var mu sync.Mutex
	var records, later []auth.AuthorizationRecord
	var bytes int
	var lost, laterLost authorizationLoss
	// shape attributes record to the requester and fits it in budget bytes: it returns the
	// record as it is kept and its size, or why it cannot be kept.
	shape := func(record auth.AuthorizationRecord, budget int) (auth.AuthorizationRecord, int, error) {
		// The requester caused this audit event; the evaluated subject remains in
		// the retained question, including cross-subject PDP and review requests.
		if requester, ok := principalFrom(parent); ok {
			actor, err := requester.AttributableActor()
			if err != nil {
				return record, 0, err
			}
			record.Actor, record.ActorKind = actor, requester.ActorKind()
		}
		budget = min(model.MaxPolicyArtifactBytes, budget)
		b, err := json.Marshal(record.Snapshot)
		if err != nil || len(b) > budget {
			// Retain the exact question and observed answer without claiming a
			// shortened policy artifact could reconstruct it.
			snapshot := record.Snapshot
			record.Snapshot = auth.RetainedAuthorization{
				Version: snapshot.Version, Tenant: snapshot.Tenant,
				Kind: snapshot.Kind, UserID: snapshot.UserID, CredID: snapshot.CredID,
				Permission: snapshot.Permission, Precondition: snapshot.Precondition,
				Resource: auth.ResourceAttrs{Kind: snapshot.Resource.Kind, ID: snapshot.Resource.ID},
			}
			b, err = json.Marshal(record.Snapshot)
		}
		if err != nil {
			return record, 0, err
		}
		if len(b) > budget {
			return record, 0, errDecisionTooLarge
		}
		return record, len(b), nil
	}
	ctx = auth.WithAuthorizationRecording(ctx, func(record auth.AuthorizationRecord) {
		mu.Lock()
		defer mu.Unlock()
		if len(records) >= maxRecordedDecisions {
			lost.overLimit++
			return
		}
		kept, size, err := shape(record, (2<<20)-bytes)
		if err != nil {
			lost.add(err)
			return
		}
		bytes += size
		records = append(records, kept)
	})
	persist := func(ctx context.Context, pending []auth.AuthorizationRecord, lost authorizationLoss) {
		kept := 0
		for i, record := range pending {
			err := s.authorizationRecorder.RecordAuthorization(ctx, record)
			if err == nil {
				kept++
				continue
			}
			lost.add(err) // the next one may still be kept
			if ctx.Err() != nil {
				lost.failed += len(pending) - i - 1 // unless no time is left for the rest
				break
			}
		}
		if lost.total() == 0 || s.log == nil {
			return
		}
		attrs := []any{
			"reason", "authorization_history_unavailable",
			"lost", lost.total(), "kept", kept,
			"over_the_limit", lost.overLimit, "limit", maxRecordedDecisions,
			"too_large", lost.tooLarge, "write_failed", lost.failed,
		}
		if lost.err != nil {
			attrs = append(attrs, "err", lost.err)
		}
		if id := requestID(parent); id != "" {
			attrs = append(attrs, "request_id", id)
		}
		s.log.Warn("authorization history could not be retained", attrs...)
	}
	flush := func() {
		mu.Lock()
		pending, after := records, later
		records, later = nil, nil
		bytes = 0
		missed, afterMissed := lost, laterLost
		lost, laterLost = authorizationLoss{}, authorizationLoss{}
		mu.Unlock()
		if len(pending) != 0 || missed.total() != 0 {
			flushCtx, cancel := context.WithTimeout(context.WithoutCancel(parent), 2*time.Second)
			persist(flushCtx, pending, missed)
			cancel()
		}
		if len(after) == 0 && afterMissed.total() == 0 {
			return
		}
		// Kept apart from the request, after it was answered: how long the answer takes
		// depends neither on keeping them nor on shaping them (RecordAfterAnswer). The answer
		// waits for the request's own records, above, so these start only behind them: beside
		// them they would wait for the same store, and the answer with them. The server writes
		// the answer once the handler has returned, so they also wait afterAnswerDelay, not to
		// compete with that write for the processor.
		s.recordedLater.Add(1)
		go func() {
			defer s.recordedLater.Done()
			time.Sleep(afterAnswerDelay)
			var shaped []auth.AuthorizationRecord
			budget := 2 << 20
			for _, record := range after {
				kept, size, err := shape(record, budget)
				if err != nil {
					afterMissed.add(err)
					continue
				}
				budget -= size
				shaped = append(shaped, kept)
			}
			afterCtx, cancel := context.WithTimeout(context.WithoutCancel(parent), 2*time.Second)
			defer cancel()
			persist(afterCtx, shaped, afterMissed)
		}()
	}
	return context.WithValue(ctx, authorizationRecordingKey{}, authorizationRecording{
		flush: flush,
		later: func(rs []auth.AuthorizationRecord) {
			mu.Lock()
			defer mu.Unlock()
			for _, record := range rs {
				if len(later) >= maxRecordedDecisions {
					laterLost.overLimit++
					continue
				}
				later = append(later, record)
			}
		},
	}), flush
}

// RecordAfterAnswer keeps records, of decisions the request made with their recording
// captured (auth.WithAuthorizationRecording), once the request has been answered and apart
// from it: whether they are kept does not change how long the answer takes. It is for a
// refusal the caller must not be able to tell from another answer by its time, such as an
// attempt on a row a module hides from the caller (EntityRef.HiddenFrom), which is answered
// as an absent row is while the attempt stays in the authorization history. Without a
// recorder, or outside a request, it keeps nothing.
func RecordAfterAnswer(ctx context.Context, records []auth.AuthorizationRecord) {
	if len(records) == 0 {
		return
	}
	if recording, ok := ctx.Value(authorizationRecordingKey{}).(authorizationRecording); ok {
		recording.later(records)
	}
}

// WaitRecordedAfterAnswer waits, until ctx ends, for the records RecordAfterAnswer took to
// be kept: a shutdown calls it after the server stopped answering, before the store closes.
func (s *Server) WaitRecordedAfterAnswer(ctx context.Context) {
	done := make(chan struct{})
	go func() {
		s.recordedLater.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

func (s *Server) grpcAuthorizationRecordingInterceptor(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	ctx, flush := s.beginAuthorizationRecording(ctx)
	defer flush()
	return handler(ctx, req)
}
