// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/store"
)

// countingAuthStore answers every auth-partition read with err and counts them,
// so a case can say whether the store was consulted at all.
type countingAuthStore struct {
	store.Store
	err   error
	reads *int
}

func (s countingAuthStore) AuthView(context.Context, func(store.AuthScope) error) error {
	*s.reads++
	return s.err
}

// TestAuthenticateDistinguishesABusyStoreFromAnInvalidCredential is the regression
// test. A valid session whose lookup meets a SQLite
// writer holding the database used to answer 401: the driver's busy error is not
// store.ErrStoreUnavailable, and the middleware turned every error that was not
// that sentinel into "unauthenticated", which signs the console out. A store that
// cannot answer says nothing about the credential, so it is a retryable 503
// (store_unavailable), never 401 and never a pass.
//
// The store is faked at AuthView with the errors a busy writer produces, raw as the
// driver returns them. The sqlstore test of the same issue holds a real writer.
func TestAuthenticateDistinguishesABusyStoreFromAnInvalidCredential(t *testing.T) {
	// Well formed, so it reaches the store.
	validSession := "Bearer " + auth.PrefixSession + "_selector_secret"

	run := func(t *testing.T, storeErr error, bearer string) (rest *httptest.ResponseRecorder, reached bool, reads int) {
		t.Helper()
		s := &Server{
			authr: auth.NewAuthenticator(countingAuthStore{err: storeErr, reads: &reads}, nil),
			log:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		}
		h := s.authenticate(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
		r := httptest.NewRequest(http.MethodGet, "/v1/workspaces", nil)
		r.Header.Set("Authorization", bearer)
		rest = httptest.NewRecorder()
		h.ServeHTTP(rest, r)
		return rest, reached, reads
	}

	// What a busy writer produces, unclassified: the driver's own error text, a
	// caller's or budget's deadline, and a store error this code has no name for.
	busy := map[string]error{
		"sqlite busy, raw driver error": errors.New("database is locked (5) (SQLITE_BUSY)"),
		"sqlite busy, wrapped":          fmt.Errorf("bind tenant: %w", errors.New("database is locked (5) (SQLITE_BUSY)")),
		"deadline under contention":     fmt.Errorf("begin: %w", context.DeadlineExceeded),
		"unclassified store error":      errors.New("something the store did not explain"),
		// A child context the server canceled under a caller who is still there:
		// no caller left, so not 408, and no fault of the credential, so not 401.
		"cancellation the server made": fmt.Errorf("begin: %w", context.Canceled),
	}
	for name, storeErr := range busy {
		t.Run("valid session, store cannot answer: "+name, func(t *testing.T) {
			w, reached, reads := run(t, storeErr, validSession)
			if w.Code != http.StatusServiceUnavailable {
				t.Fatalf("status = %d, want 503 (body %q)", w.Code, w.Body.String())
			}
			if !strings.Contains(w.Body.String(), `"store_unavailable"`) {
				t.Fatalf("body %q does not carry the store_unavailable code", w.Body.String())
			}
			if reads != 1 {
				t.Fatalf("auth reads = %d, want 1", reads)
			}
			if reached {
				t.Fatal("the handler ran for a credential that could not be checked: must fail closed")
			}
			if got := w.Header().Values("Set-Cookie"); len(got) != 0 {
				t.Fatalf("Set-Cookie = %q, a busy store must not clear the client's session cookie", got)
			}
			if strings.Contains(w.Body.String(), "SQLITE_BUSY") || strings.Contains(w.Body.String(), "locked") {
				t.Fatalf("body %q leaks the driver's cause", w.Body.String())
			}
		})
	}

	// Controls: authentication is not weakened. What the store (or the token's
	// own shape) can decide is still 401, busy store or not.
	t.Run("control: a credential the store says is invalid stays 401", func(t *testing.T) {
		w, reached, _ := run(t, auth.ErrUnauthenticated, validSession)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401 (body %q)", w.Code, w.Body.String())
		}
		if reached {
			t.Fatal("the handler ran for an invalid credential")
		}
	})
	t.Run("control: a malformed token is 401 without asking the store, even while it is busy", func(t *testing.T) {
		w, reached, reads := run(t, errors.New("database is locked (5) (SQLITE_BUSY)"), "Bearer not-a-token")
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401 (body %q)", w.Code, w.Body.String())
		}
		if reads != 0 {
			t.Fatalf("auth reads = %d: a token that fails ParseToken must be refused without the store", reads)
		}
		if reached {
			t.Fatal("the handler ran for a malformed token")
		}
	})
	t.Run("control: a caller who left is still answered 408", func(t *testing.T) {
		var reads int
		s := &Server{
			authr: auth.NewAuthenticator(countingAuthStore{err: context.Canceled, reads: &reads}, nil),
			log:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		}
		var reached bool
		h := s.authenticate(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
		left, leave := context.WithCancel(t.Context())
		r := httptest.NewRequest(http.MethodGet, "/v1/workspaces", nil).WithContext(auth.WithRequest(left))
		leave()
		r.Header.Set("Authorization", validSession)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusRequestTimeout {
			t.Fatalf("status = %d, want 408 (body %q)", w.Code, w.Body.String())
		}
		if reached {
			t.Fatal("the handler ran for a credential that could not be checked")
		}
	})
	// A well-formed token that is merely wrong cannot be told from a valid one
	// without the store: while the store is busy the answer is the same 503 for
	// both, so a busy store neither admits nor reveals anything (covered by the
	// "valid session" cases above, whose token is indistinguishable by shape).

	t.Run("gRPC answers Unavailable, not Unauthenticated", func(t *testing.T) {
		var reads int
		s := &Server{
			authr: auth.NewAuthenticator(countingAuthStore{err: errors.New("database is locked (5) (SQLITE_BUSY)"), reads: &reads}, nil),
			log:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		}
		ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("authorization", validSession))
		_, _, err := s.grpcAuthenticate(ctx)
		if status.Code(err) != codes.Unavailable {
			t.Fatalf("code = %v (%v), want Unavailable", status.Code(err), err)
		}
		if strings.Contains(err.Error(), "SQLITE_BUSY") {
			t.Fatalf("error %q leaks the driver's cause", err)
		}
	})
	t.Run("gRPC control: an invalid credential stays Unauthenticated", func(t *testing.T) {
		var reads int
		s := &Server{
			authr: auth.NewAuthenticator(countingAuthStore{err: auth.ErrUnauthenticated, reads: &reads}, nil),
			log:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		}
		ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("authorization", validSession))
		_, _, err := s.grpcAuthenticate(ctx)
		if status.Code(err) != codes.Unauthenticated {
			t.Fatalf("code = %v (%v), want Unauthenticated", status.Code(err), err)
		}
	})
}
