// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package stepup

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPolicyUnavailableCoverage(t *testing.T) {
	cases := []struct {
		name string
		body string
		want bool
	}{
		{name: "matching policy_unavailable code", body: `{"error":{"code":"policy_unavailable","message":"retry"}}`, want: true},
		{name: "different error code", body: `{"error":{"code":"engine_unavailable"}}`, want: false},
		{name: "missing error object", body: `{"code":"policy_unavailable"}`, want: false},
		{name: "empty json object", body: `{}`, want: false},
		{name: "malformed json", body: `{"error":{"code":"policy_unavailable"`, want: false},
		{name: "empty body", body: "", want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := policyUnavailable([]byte(tc.body)); got != tc.want {
				t.Errorf("policyUnavailable(%q) = %v, want %v", tc.body, got, tc.want)
			}
		})
	}
}

func TestSendRetryAfterValidationAndBodyReplayErrors(t *testing.T) {
	const unavailable = `{"error":{"code":"policy_unavailable","message":"retry"}}`

	t.Run("invalid Retry-After values fail immediately", func(t *testing.T) {
		cases := []struct {
			name       string
			retryAfter string
		}{
			{name: "negative seconds", retryAfter: "-1"},
			{name: "above 60 seconds cap", retryAfter: "61"},
			{name: "non-numeric header", retryAfter: "soon"},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Retry-After", tc.retryAfter)
					w.WriteHeader(http.StatusServiceUnavailable)
					_, _ = io.WriteString(w, unavailable)
				}))
				defer srv.Close()

				req, err := http.NewRequest(http.MethodPost, srv.URL+"/v1/admin", strings.NewReader(`{}`))
				if err != nil {
					t.Fatal(err)
				}
				rec := &recorder{TB: t}
				done := make(chan struct{})
				go func() {
					defer close(done)
					_, _ = Send(rec, srv.Client(), req)
				}()
				<-done

				want := `want whole seconds up to 60`
				if !strings.Contains(rec.fatal, want) {
					t.Errorf("fatal = %q, want substring %q", rec.fatal, want)
				}
			})
		}
	})

	t.Run("non-replayable request body fails on 503 policy_unavailable", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, unavailable)
		}))
		defer srv.Close()

		req, err := http.NewRequest(http.MethodPost, srv.URL+"/v1/admin", io.NopCloser(strings.NewReader(`{}`)))
		if err != nil {
			t.Fatal(err)
		}
		req.GetBody = nil

		rec := &recorder{TB: t}
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, _ = Send(rec, srv.Client(), req)
		}()
		<-done

		want := "and its body cannot be sent again"
		if !strings.Contains(rec.fatal, want) {
			t.Errorf("fatal = %q, want substring %q", rec.fatal, want)
		}
	})

	t.Run("GetBody error fails retry", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, unavailable)
		}))
		defer srv.Close()

		req, err := http.NewRequest(http.MethodPost, srv.URL+"/v1/admin", strings.NewReader(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		req.GetBody = func() (io.ReadCloser, error) {
			return nil, errors.New("rewind failed")
		}

		rec := &recorder{TB: t}
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, _ = Send(rec, srv.Client(), req)
		}()
		<-done

		want := "its body cannot be sent again: rewind failed"
		if !strings.Contains(rec.fatal, want) {
			t.Errorf("fatal = %q, want substring %q", rec.fatal, want)
		}
	})

	t.Run("non-503 status codes return immediately without retry", func(t *testing.T) {
		for _, status := range []int{http.StatusCreated, http.StatusForbidden, http.StatusInternalServerError} {
			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls++
				w.WriteHeader(status)
				_, _ = io.WriteString(w, unavailable)
			}))
			req, err := http.NewRequest(http.MethodPost, srv.URL+"/v1/admin", strings.NewReader(`{}`))
			if err != nil {
				srv.Close()
				t.Fatal(err)
			}
			rec := &recorder{TB: t}
			gotCode, gotBody := Send(rec, srv.Client(), req)
			srv.Close()

			if rec.fatal != "" {
				t.Errorf("status %d unexpected fatal: %s", status, rec.fatal)
			}
			if gotCode != status || calls != 1 || string(gotBody) != unavailable {
				t.Errorf("status %d: got code=%d calls=%d body=%q", status, gotCode, calls, gotBody)
			}
		}
	})
}
