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

type p40CtxKey struct{}

func TestNewRecorderDefaultsAndHeaderMutationP40(t *testing.T) {
	t.Parallel()

	rec := NewRecorder()
	if rec.Status != http.StatusOK {
		t.Fatalf("default Status = %d, want %d", rec.Status, http.StatusOK)
	}
	if rec.Header() == nil {
		t.Fatal("Header() returned nil map")
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("default Body len = %d, want 0", rec.Body.Len())
	}

	rec.Header().Set("Content-Type", "application/json")
	rec.Header().Add("X-Trace", "a")
	rec.Header().Add("X-Trace", "b")
	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", got)
	}
	if got := rec.Header().Values("X-Trace"); len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("X-Trace values = %v, want [a b]", got)
	}
}

func TestRecorderWriteHeaderIdempotentAndAfterWriteP40(t *testing.T) {
	t.Parallel()

	// First WriteHeader wins; subsequent calls are ignored.
	rec1 := NewRecorder()
	rec1.WriteHeader(http.StatusCreated)
	rec1.WriteHeader(http.StatusBadRequest)
	if rec1.Status != http.StatusCreated {
		t.Fatalf("Status after double WriteHeader = %d, want %d", rec1.Status, http.StatusCreated)
	}

	// Write marks headers written, so a later WriteHeader cannot overwrite Status 200.
	rec2 := NewRecorder()
	n1, err := rec2.Write([]byte("hello "))
	if err != nil || n1 != 6 {
		t.Fatalf("first Write = (%d, %v), want (6, nil)", n1, err)
	}
	rec2.WriteHeader(http.StatusAccepted)
	n2, err := rec2.Write([]byte("world"))
	if err != nil || n2 != 5 {
		t.Fatalf("second Write = (%d, %v), want (5, nil)", n2, err)
	}
	if rec2.Status != http.StatusOK {
		t.Fatalf("Status after Write then WriteHeader = %d, want %d", rec2.Status, http.StatusOK)
	}
	if got := rec2.Body.String(); got != "hello world" {
		t.Fatalf("Body = %q, want %q", got, "hello world")
	}
}

func TestContextStripsChiRouteCtxAndPreservesValuesAndCancelP40(t *testing.T) {
	t.Parallel()

	deadline := time.Now().Add(5 * time.Minute)
	parent, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()

	withVal := context.WithValue(parent, p40CtxKey{}, "trace-value")
	rctx := chi.NewRouteContext()
	rctx.RoutePath = "/outer/consumed"
	withChi := context.WithValue(withVal, chi.RouteCtxKey, rctx)

	detached := Context(withChi)
	if detached.Value(chi.RouteCtxKey) != nil {
		t.Fatalf("chi.RouteCtxKey was not stripped: %#v", detached.Value(chi.RouteCtxKey))
	}
	if got := detached.Value(p40CtxKey{}); got != "trace-value" {
		t.Fatalf("custom context value = %#v, want %q", got, "trace-value")
	}
	gotDeadline, ok := detached.Deadline()
	if !ok || !gotDeadline.Equal(deadline) {
		t.Fatalf("Deadline = (%v, %v), want (%v, true)", gotDeadline, ok, deadline)
	}

	cancel()
	select {
	case <-detached.Done():
	default:
		t.Fatal("detached context was not canceled when parent was canceled")
	}
}

func TestContextWithoutChiRouteCtxPreservesCustomValueP40(t *testing.T) {
	t.Parallel()

	base := context.WithValue(context.Background(), p40CtxKey{}, 42)
	got := Context(base)
	if got.Value(chi.RouteCtxKey) != nil {
		t.Fatalf("expected nil chi.RouteCtxKey, got %#v", got.Value(chi.RouteCtxKey))
	}
	if val := got.Value(p40CtxKey{}); val != 42 {
		t.Fatalf("custom value = %#v, want 42", val)
	}
}

func TestLoopbackFreshRoutingInsideOuterChiHandlerP40(t *testing.T) {
	t.Parallel()

	inner := chi.NewRouter()
	inner.Get("/inner/ping", func(w http.ResponseWriter, r *http.Request) {
		if r.Context().Value(p40CtxKey{}) != "outer-marker" {
			http.Error(w, "missing marker", http.StatusInternalServerError)
			return
		}
		w.Header().Set("X-Loopback", "ok")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("pong"))
	})

	outer := chi.NewRouter()
	outer.Get("/outer/{id}", func(w http.ResponseWriter, r *http.Request) {
		subReq, err := http.NewRequestWithContext(Context(r.Context()), http.MethodGet, "/inner/ping", nil)
		if err != nil {
			t.Errorf("NewRequestWithContext: %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		subRec := NewRecorder()
		inner.ServeHTTP(subRec, subReq)
		w.Header().Set("X-Loopback", subRec.Header().Get("X-Loopback"))
		w.WriteHeader(subRec.Status)
		_, _ = w.Write(subRec.Body.Bytes())
	})

	req, err := http.NewRequestWithContext(
		context.WithValue(context.Background(), p40CtxKey{}, "outer-marker"),
		http.MethodGet,
		"/outer/123",
		nil,
	)
	if err != nil {
		t.Fatalf("NewRequestWithContext: %v", err)
	}
	rec := NewRecorder()
	outer.ServeHTTP(rec, req)

	if rec.Status != http.StatusCreated {
		t.Fatalf("outer Status = %d, want %d (body=%q)", rec.Status, http.StatusCreated, rec.Body.String())
	}
	if rec.Header().Get("X-Loopback") != "ok" {
		t.Fatalf("X-Loopback = %q, want %q", rec.Header().Get("X-Loopback"), "ok")
	}
	if rec.Body.String() != "pong" {
		t.Fatalf("Body = %q, want %q", rec.Body.String(), "pong")
	}
}
