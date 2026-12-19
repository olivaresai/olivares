// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package loopback

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
)

type testContextKey struct{}

func TestContextStripsChiRouteContextAndPreservesValuesAndCancellation(t *testing.T) {
	deadline := time.Now().Add(time.Minute)
	base, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()

	withVal := context.WithValue(base, testContextKey{}, "keep-me")
	rctx := chi.NewRouteContext()
	rctx.RoutePath = "/outer/consumed"
	outer := context.WithValue(withVal, chi.RouteCtxKey, rctx)

	got := Context(outer)

	if chi.RouteContext(got) != nil {
		t.Fatalf("chi.RouteContext(Context(outer)) = %v, want nil", chi.RouteContext(got))
	}
	if got.Value(chi.RouteCtxKey) != nil {
		t.Fatalf("Context(outer).Value(chi.RouteCtxKey) = %v, want nil", got.Value(chi.RouteCtxKey))
	}
	if chi.RouteContext(outer) != rctx {
		t.Fatalf("outer context lost its original RouteContext")
	}
	if v, _ := got.Value(testContextKey{}).(string); v != "keep-me" {
		t.Errorf("custom context value = %q, want %q", v, "keep-me")
	}
	gotDeadline, ok := got.Deadline()
	if !ok || !gotDeadline.Equal(deadline) {
		t.Errorf("deadline = (%v, %v), want (%v, true)", gotDeadline, ok, deadline)
	}

	cancel()
	if got.Err() != context.Canceled {
		t.Errorf("after parent cancel: got.Err() = %v, want %v", got.Err(), context.Canceled)
	}
}

func TestContextWithoutChiRouteContext(t *testing.T) {
	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	withVal := context.WithValue(base, testContextKey{}, "preserved")

	got := Context(withVal)
	if chi.RouteContext(got) != nil {
		t.Fatalf("chi.RouteContext(got) = %v, want nil", chi.RouteContext(got))
	}
	if v, _ := got.Value(testContextKey{}).(string); v != "preserved" {
		t.Errorf("custom context value = %q, want %q", v, "preserved")
	}
	cancel()
	if got.Err() != context.Canceled {
		t.Errorf("after cancel: got.Err() = %v, want %v", got.Err(), context.Canceled)
	}
}

func TestContextRoutesFreshOnChiMux(t *testing.T) {
	mux := chi.NewRouter()
	mux.Get("/inner/target", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Inner", "yes")
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte("inner-ok"))
	})
	mux.Route("/outer", func(r chi.Router) {
		r.Get("/{id}", func(w http.ResponseWriter, r *http.Request) {
			// Without Context(), reusing r.Context() carries the consumed outer route state
			// and fails to match /inner/target on the same chi router.
			staleReq, err := http.NewRequestWithContext(r.Context(), http.MethodGet, "/inner/target", nil)
			if err != nil {
				t.Errorf("new stale request: %v", err)
				return
			}
			staleRec := NewRecorder()
			mux.ServeHTTP(staleRec, staleReq)
			if staleRec.Status == http.StatusAccepted {
				t.Errorf("expected stale chi RouteContext not to match /inner/target, got status %d", staleRec.Status)
			}

			// With Context(), chi allocates a fresh RouteContext and matches /inner/target.
			freshReq, err := http.NewRequestWithContext(Context(r.Context()), http.MethodGet, "/inner/target", nil)
			if err != nil {
				t.Errorf("new fresh request: %v", err)
				return
			}
			freshRec := NewRecorder()
			mux.ServeHTTP(freshRec, freshReq)

			w.Header().Set("X-Inner-Status", freshRec.Header().Get("X-Inner"))
			w.WriteHeader(freshRec.Status)
			_, _ = w.Write(freshRec.Body.Bytes())
		})
	})

	outerReq, err := http.NewRequest(http.MethodGet, "/outer/123", nil)
	if err != nil {
		t.Fatalf("new outer request: %v", err)
	}
	outerRec := NewRecorder()
	mux.ServeHTTP(outerRec, outerReq)

	if outerRec.Status != http.StatusAccepted {
		t.Fatalf("outer status = %d, want %d (body: %q)", outerRec.Status, http.StatusAccepted, outerRec.Body.String())
	}
	if outerRec.Body.String() != "inner-ok" {
		t.Errorf("outer body = %q, want %q", outerRec.Body.String(), "inner-ok")
	}
	if outerRec.Header().Get("X-Inner-Status") != "yes" {
		t.Errorf("X-Inner-Status = %q, want %q", outerRec.Header().Get("X-Inner-Status"), "yes")
	}
}

func TestNewRecorderDefaults(t *testing.T) {
	rec := NewRecorder()
	var _ http.ResponseWriter = rec

	if rec.Status != http.StatusOK {
		t.Errorf("default Status = %d, want %d", rec.Status, http.StatusOK)
	}
	if rec.Header() == nil {
		t.Fatal("default Header() is nil, want non-nil map")
	}
	if rec.Body.Len() != 0 {
		t.Errorf("default Body.Len() = %d, want 0", rec.Body.Len())
	}
}

func TestRecorderWriteHeaderIdempotent(t *testing.T) {
	cases := []struct {
		name     string
		statuses []int
		want     int
	}{
		{name: "single 201", statuses: []int{http.StatusCreated}, want: http.StatusCreated},
		{name: "first wins over later calls", statuses: []int{http.StatusNoContent, http.StatusBadRequest, http.StatusInternalServerError}, want: http.StatusNoContent},
		{name: "first 404 wins", statuses: []int{http.StatusNotFound, http.StatusOK}, want: http.StatusNotFound},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := NewRecorder()
			for _, s := range tc.statuses {
				rec.WriteHeader(s)
			}
			if rec.Status != tc.want {
				t.Errorf("Status = %d, want %d", rec.Status, tc.want)
			}
		})
	}
}

func TestRecorderWriteImplicitStatusAndConcatenation(t *testing.T) {
	rec := NewRecorder()

	n1, err := rec.Write([]byte("hello "))
	if err != nil || n1 != 6 {
		t.Fatalf("first Write = (%d, %v), want (6, nil)", n1, err)
	}
	// A WriteHeader after Write must be ignored.
	rec.WriteHeader(http.StatusInternalServerError)

	n2, err := rec.Write([]byte("world"))
	if err != nil || n2 != 5 {
		t.Fatalf("second Write = (%d, %v), want (5, nil)", n2, err)
	}

	if rec.Status != http.StatusOK {
		t.Errorf("Status = %d, want %d", rec.Status, http.StatusOK)
	}
	if rec.Body.String() != "hello world" {
		t.Errorf("Body = %q, want %q", rec.Body.String(), "hello world")
	}
}

func TestRecorderHeadersAndWriteHeaderThenWrite(t *testing.T) {
	rec := NewRecorder()
	rec.Header().Set("Content-Type", "application/json")
	rec.Header().Add("X-Trace", "a")
	rec.Header().Add("X-Trace", "b")
	rec.WriteHeader(http.StatusCreated)
	if _, err := rec.Write([]byte(`{"ok":true}`)); err != nil {
		t.Fatalf("Write: %v", err)
	}

	if rec.Status != http.StatusCreated {
		t.Errorf("Status = %d, want %d", rec.Status, http.StatusCreated)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want %q", got, "application/json")
	}
	if got := rec.Header().Values("X-Trace"); len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Errorf("X-Trace = %v, want [a b]", got)
	}
	if rec.Body.String() != `{"ok":true}` {
		t.Errorf("Body = %q, want %q", rec.Body.String(), `{"ok":true}`)
	}
}
