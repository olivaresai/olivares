// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"google.golang.org/grpc"

	"github.com/olivaresai/olivares/core/auth"
)

// streamUnder is a server stream with nothing but its context.
type streamUnder struct {
	grpc.ServerStream
	ctx context.Context
}

func (s streamUnder) Context() context.Context { return s.ctx }

// A request that was answered has no caller left to go away. net/http ends a request's
// context as a plain cancellation when its handler returns, and gRPC does the same for a
// call; work that outlives the request under a context that still carries its values
// would otherwise read every later cancellation of its own, the server's, as "the caller
// left". Each transport says when its request ended, and the question answers no from
// then on.
func TestARequestThatWasAnsweredHasNoCallerToLeave(t *testing.T) {
	s := &Server{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	for name, serve := range map[string]func(own context.Context, keep func(context.Context)){
		"REST": func(own context.Context, keep func(context.Context)) {
			h := s.abandonedRequests(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { keep(r.Context()) }))
			h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil).WithContext(own))
		},
		"gRPC unary": func(own context.Context, keep func(context.Context)) {
			_, _ = s.grpcAbandonedUnaryInterceptor(own, nil, nil, func(ctx context.Context, _ any) (any, error) {
				keep(ctx)
				return nil, nil
			})
		},
		"gRPC stream": func(own context.Context, keep func(context.Context)) {
			_ = s.grpcAbandonedStreamInterceptor(nil, streamUnder{ctx: own}, nil, func(_ any, ss grpc.ServerStream) error {
				keep(ss.Context())
				return nil
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			own, end := context.WithCancel(context.Background())
			var work context.Context
			var stop context.CancelFunc
			serve(own, func(ctx context.Context) {
				// Work the handler starts and does not wait for keeps the request's values.
				work, stop = context.WithCancel(context.WithoutCancel(ctx))
			})
			if work == nil {
				t.Fatal("the handler did not run")
			}
			end()  // the transport ends the request's own context once it is answered
			stop() // and later the server cancels the work itself
			if auth.CallerLeft(work) || auth.CanceledByCaller(work, context.Canceled) {
				t.Fatal("a cancellation of the server's, after the request was answered, was read as its caller leaving")
			}
			auth.DecisionNotMade(work)
			if auth.DecisionAbandoned(work) {
				t.Fatal("a decision that failed after the request was answered was filed as abandoned by its caller")
			}
		})
	}
}
