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

var _ http.ResponseWriter = (*Recorder)(nil)

func TestContextStripsChiRouteAndPreservesValues(t *testing.T) {
	type ctxKey string
	const traceKey ctxKey = "trace-id"

	cases := []struct {
		name           string
		withChiRoute   bool
		withDeadline   bool
		cancelAfter    bool
		expectedTrace  string
		expectedCancel bool
	}{
		{
			name:          "strips existing chi route context and preserves custom values",
			withChiRoute:  true,
			expectedTrace: "trace-123",
		},
		{
			name:          "no chi route context preserves custom values",
			withChiRoute:  false,
			expectedTrace: "trace-456",
		},
		{
			name:          "preserves deadline when stripping chi route context",
			withChiRoute:  true,
			withDeadline:  true,
			expectedTrace: "trace-789",
		},
		{
			name:           "preserves cancellation from parent context",
			withChiRoute:   true,
			cancelAfter:    true,
			expectedTrace:  "trace-cancel",
			expectedCancel: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := context.WithValue(context.Background(), traceKey, tc.expectedTrace)
			var cancel context.CancelFunc
			var wantDeadline time.Time
			if tc.withDeadline {
				wantDeadline = time.Now().Add(30 * time.Second)
				base, cancel = context.WithDeadline(base, wantDeadline)
				defer cancel()
			} else if tc.cancelAfter {
				base, cancel = context.WithCancel(base)
				defer cancel()
			}
			if tc.withChiRoute {
				base = context.WithValue(base, chi.RouteCtxKey, chi.NewRouteContext())
			}

			got := Context(base)
			if got == nil {
				t.Fatal("Context returned nil")
			}
			if got.Value(chi.RouteCtxKey) != nil {
				t.Fatalf("expected chi.RouteCtxKey to be nil, got %#v", got.Value(chi.RouteCtxKey))
			}
			if v, _ := got.Value(traceKey).(string); v != tc.expectedTrace {
				t.Fatalf("trace value = %q, want %q", v, tc.expectedTrace)
			}
			if tc.withDeadline {
				dl, ok := got.Deadline()
				if !ok || !dl.Equal(wantDeadline) {
					t.Fatalf("deadline = (%v, %v), want (%v, true)", dl, ok, wantDeadline)
				}
			}
			if tc.cancelAfter {
				cancel()
				if got.Err() == nil && tc.expectedCancel {
					t.Fatal("expected derived context to reflect parent cancellation")
				}
			}
		})
	}
}

func TestContextRoutesFreshOnChiMuxB8(t *testing.T) {
	mux := chi.NewRouter()
	mux.Get("/inner", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Route", "inner")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("inner-ok"))
	})
	mux.Get("/outer", func(w http.ResponseWriter, r *http.Request) {
		innerReq, err := http.NewRequestWithContext(Context(r.Context()), http.MethodGet, "/inner", nil)
		if err != nil {
			t.Errorf("new inner request: %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		innerRec := NewRecorder()
		mux.ServeHTTP(innerRec, innerReq)

		w.Header().Set("X-Inner-Route", innerRec.Header().Get("X-Route"))
		w.WriteHeader(innerRec.Status)
		_, _ = w.Write(innerRec.Body.Bytes())
	})

	outerReq, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "/outer", nil)
	if err != nil {
		t.Fatalf("new outer request: %v", err)
	}
	outerRec := NewRecorder()
	mux.ServeHTTP(outerRec, outerReq)

	if outerRec.Status != http.StatusCreated {
		t.Fatalf("status = %d, want %d", outerRec.Status, http.StatusCreated)
	}
	if outerRec.Body.String() != "inner-ok" {
		t.Fatalf("body = %q, want %q", outerRec.Body.String(), "inner-ok")
	}
	if got := outerRec.Header().Get("X-Inner-Route"); got != "inner" {
		t.Fatalf("X-Inner-Route = %q, want %q", got, "inner")
	}
}

func TestRecorderResponses(t *testing.T) {
	cases := []struct {
		name       string
		drive      func(r *Recorder)
		wantStatus int
		wantBody   string
		wantHeader string
	}{
		{
			name:       "fresh recorder defaults to 200 OK and empty body",
			drive:      func(*Recorder) {},
			wantStatus: http.StatusOK,
			wantBody:   "",
		},
		{
			name: "explicit status and headers without body",
			drive: func(r *Recorder) {
				r.Header().Set("X-Test", "no-content")
				r.WriteHeader(http.StatusNoContent)
			},
			wantStatus: http.StatusNoContent,
			wantBody:   "",
			wantHeader: "no-content",
		},
		{
			name: "first WriteHeader wins when called twice",
			drive: func(r *Recorder) {
				r.WriteHeader(http.StatusAccepted)
				r.WriteHeader(http.StatusBadRequest)
			},
			wantStatus: http.StatusAccepted,
			wantBody:   "",
		},
		{
			name: "Write before WriteHeader locks status at 200",
			drive: func(r *Recorder) {
				_, _ = r.Write([]byte("hello"))
				r.WriteHeader(http.StatusTeapot)
			},
			wantStatus: http.StatusOK,
			wantBody:   "hello",
		},
		{
			name: "WriteHeader followed by multiple Writes concatenates body",
			drive: func(r *Recorder) {
				r.Header().Set("X-Test", "multi")
				r.WriteHeader(http.StatusForbidden)
				_, _ = r.Write([]byte("part1-"))
				_, _ = r.Write([]byte("part2"))
			},
			wantStatus: http.StatusForbidden,
			wantBody:   "part1-part2",
			wantHeader: "multi",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := NewRecorder()
			if rec.Header() == nil {
				t.Fatal("NewRecorder returned nil header map")
			}
			tc.drive(rec)
			if rec.Status != tc.wantStatus {
				t.Fatalf("Status = %d, want %d", rec.Status, tc.wantStatus)
			}
			if rec.Body.String() != tc.wantBody {
				t.Fatalf("Body = %q, want %q", rec.Body.String(), tc.wantBody)
			}
			if tc.wantHeader != "" && rec.Header().Get("X-Test") != tc.wantHeader {
				t.Fatalf("X-Test header = %q, want %q", rec.Header().Get("X-Test"), tc.wantHeader)
			}
		})
	}
}
