// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
)

// A request the server's own Shutdown ended was not abandoned by its caller. Every request
// context derives from the base context NewHTTPServer hands net/http; Shutdown ends it
// with a cause, which is how the rule (core/auth/abandoned.go) tells this end from a
// client's, and why a decision in flight at Shutdown keeps its closed answer.
func TestShutdownIsNotACallerGoingAway(t *testing.T) {
	s := &Server{handler: http.NotFoundHandler(), log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	srv := s.NewHTTPServer("127.0.0.1:0")
	request := auth.WithRequest(srv.BaseContext(nil))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown = %v", err)
	}
	select {
	case <-request.Done():
	case <-ctx.Done():
		t.Fatal("Shutdown did not end the base context of the requests")
	}
	if cause := context.Cause(request); cause != errServerShutdown {
		t.Fatalf("the request's context ended with cause %v, want the server's shutdown", cause)
	}
	auth.DecisionNotMade(request)
	if auth.CallerLeft(request) || auth.CanceledByCaller(request, context.Canceled) || auth.DecisionAbandoned(request) {
		t.Fatal("a request the server's Shutdown ended was treated as abandoned by its caller")
	}
}
