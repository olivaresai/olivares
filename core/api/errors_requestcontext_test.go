// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
)

// TestStatusFor_RequestContext separates the two context errors, which look alike
// and mean opposite things, and the cancellation that is the caller's from the one
// that is not.
//
// A request whose own caller hung up is abandoned: answering 5xx would log an error,
// page an operator and count a client's disconnect against the engine's own
// availability. That is asked of the request's context (auth.CanceledByCaller), never
// read from the error's type: the same error under a caller who is still there, or at
// a boundary that holds no request, is a dependency's or the server's own cancellation
// and keeps the 500. A DEADLINE is the engine's own budget expiring — every
// context.WithTimeout in this tree produces one — and this mapper is shared by REST,
// gRPC and module errors, so answering 4xx would move a server timeout out of the
// availability SLI and out of the 5xx alert (docs/17-PRODUCTION-READINESS-SLO.md §1).
// A server fault must stay a server fault, so the deadline keeps the 500 it has
// always had.
//
// Both are wrapped as well as bare, because a context error reaches this mapper
// through whatever the handler wrapped it in.
func TestStatusFor_RequestContext(t *testing.T) {
	left, leave := context.WithCancel(context.Background())
	left = auth.WithRequest(left)
	leave()
	stays := auth.WithRequest(context.Background())
	cases := []struct {
		name       string
		ctx        context.Context
		err        error
		wantStatus int
		wantCode   string
	}{
		{"canceled: the caller hung up", left, context.Canceled, http.StatusRequestTimeout, "request_abandoned"},
		{"canceled, wrapped, the caller hung up", left, fmt.Errorf("login: %w", context.Canceled), http.StatusRequestTimeout, "request_abandoned"},
		{"canceled, the caller still there", stays, fmt.Errorf("login: %w", context.Canceled), http.StatusInternalServerError, "internal"},
		{"canceled, no request at this boundary", context.Background(), context.Canceled, http.StatusInternalServerError, "internal"},
		{"an error that is no cancellation, the caller hung up", left, errors.New("disk full"), http.StatusInternalServerError, "internal"},
		{"deadline: the engine's own budget", stays, context.DeadlineExceeded, http.StatusInternalServerError, "internal"},
		{"deadline, wrapped, the caller hung up", left, fmt.Errorf("store read: %w", context.DeadlineExceeded), http.StatusInternalServerError, "internal"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, code := statusForRequest(tc.ctx, tc.err)
			if status != tc.wantStatus || code != tc.wantCode {
				t.Fatalf("statusForRequest(%v) = (%d, %q), want (%d, %q)", tc.err, status, code, tc.wantStatus, tc.wantCode)
			}
		})
	}
	// statusFor is the table without a request: nothing is abandoned there.
	if status, code := statusFor(fmt.Errorf("login: %w", context.Canceled)); status != http.StatusInternalServerError || code != "internal" {
		t.Fatalf("statusFor(a cancellation) = (%d, %q), want (500, internal): no request, no caller to leave", status, code)
	}
}
