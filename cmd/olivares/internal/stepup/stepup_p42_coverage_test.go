// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package stepup

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
)

type p42Recorder struct {
	testing.TB
	mu     sync.Mutex
	fatal  string
	logged []string
}

func (r *p42Recorder) Helper() {}

func (r *p42Recorder) Logf(format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.logged = append(r.logged, fmt.Sprintf(format, args...))
}

func (r *p42Recorder) Fatalf(format string, args ...any) {
	r.mu.Lock()
	r.fatal = fmt.Sprintf(format, args...)
	r.mu.Unlock()
	runtime.Goexit()
}

func p42RunSend(t *testing.T, client *http.Client, req *http.Request) (int, []byte, *p42Recorder) {
	t.Helper()
	rec := &p42Recorder{TB: t}
	var code int
	var body []byte
	done := make(chan struct{})
	go func() {
		defer close(done)
		code, body = Send(rec, client, req)
	}()
	<-done
	return code, body, rec
}

func TestPolicyUnavailableParsingP42(t *testing.T) {
	cases := []struct {
		name string
		body string
		want bool
	}{
		{
			name: "exact match",
			body: `{"error":{"code":"policy_unavailable"}}`,
			want: true,
		},
		{
			name: "extra fields ignored",
			body: `{"error":{"code":"policy_unavailable","message":"retry shortly"},"request_id":"req-1"}`,
			want: true,
		},
		{
			name: "different error code",
			body: `{"error":{"code":"rate_limited"}}`,
			want: false,
		},
		{
			name: "empty body",
			body: "",
			want: false,
		},
		{
			name: "malformed json",
			body: `{"error":{"code":"policy_unavailable"`,
			want: false,
		},
		{
			name: "null error object",
			body: `{"error":null}`,
			want: false,
		},
		{
			name: "wrong type for code",
			body: `{"error":{"code":503}}`,
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := policyUnavailable([]byte(tc.body)); got != tc.want {
				t.Fatalf("policyUnavailable(%q) = %v, want %v", tc.body, got, tc.want)
			}
		})
	}
}

func TestSendRetryAfterBoundaryValidationP42(t *testing.T) {
	const unavailable = `{"error":{"code":"policy_unavailable"}}`
	invalidValues := []string{"-1", "61", "120", "abc", "Wed, 21 Oct 2026 07:28:00 GMT"}

	for _, headerVal := range invalidValues {
		t.Run("reject_"+headerVal, func(t *testing.T) {
			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls++
				w.Header().Set("Retry-After", headerVal)
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = io.WriteString(w, unavailable)
			}))
			defer srv.Close()

			req, err := http.NewRequest(http.MethodPost, srv.URL+"/v1/admin/policy", strings.NewReader(`{}`))
			if err != nil {
				t.Fatal(err)
			}
			_, _, rec := p42RunSend(t, srv.Client(), req)
			if !strings.Contains(rec.fatal, "want whole seconds up to 60") {
				t.Fatalf("Retry-After=%q fatal = %q, want Retry-After validation failure", headerVal, rec.fatal)
			}
			if calls != 1 {
				t.Fatalf("server received %d calls, want 1", calls)
			}
		})
	}
}

func TestSendNonReplayableBodyFailsClosedP42(t *testing.T) {
	const unavailable = `{"error":{"code":"policy_unavailable"}}`
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, unavailable)
	}))
	defer srv.Close()

	// io.NopCloser around a non-resettable reader leaves req.GetBody == nil.
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/v1/admin/write", io.NopCloser(strings.NewReader(`{"x":1}`)))
	if err != nil {
		t.Fatal(err)
	}
	req.GetBody = nil

	_, _, rec := p42RunSend(t, srv.Client(), req)
	if !strings.Contains(rec.fatal, "its body cannot be sent again") {
		t.Fatalf("fatal = %q, want non-replayable body refusal", rec.fatal)
	}
	if calls != 1 {
		t.Fatalf("server received %d calls, want 1", calls)
	}
}

func TestSendGetBodyErrorFailsClosedP42(t *testing.T) {
	const unavailable = `{"error":{"code":"policy_unavailable"}}`
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, unavailable)
	}))
	defer srv.Close()

	req, err := http.NewRequest(http.MethodPut, srv.URL+"/v1/admin/rotate", strings.NewReader(`{"rotate":true}`))
	if err != nil {
		t.Fatal(err)
	}
	req.GetBody = func() (io.ReadCloser, error) {
		return nil, errors.New("rewind failed")
	}

	_, _, rec := p42RunSend(t, srv.Client(), req)
	if !strings.Contains(rec.fatal, "rewind failed") {
		t.Fatalf("fatal = %q, want GetBody error", rec.fatal)
	}
	if calls != 1 {
		t.Fatalf("server received %d calls, want 1", calls)
	}
}

func TestSendPreservesHeadersAndReturnsBodyOnSuccessP42(t *testing.T) {
	const unavailable = `{"error":{"code":"policy_unavailable"}}`
	const okBody = `{"status":"applied","version":42}`

	var mu sync.Mutex
	var seenTokens []string
	var seenQueries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		attempt := len(seenTokens) + 1
		seenTokens = append(seenTokens, r.Header.Get("X-Stepup-Token"))
		seenQueries = append(seenQueries, r.URL.RawQuery)
		mu.Unlock()

		if attempt == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, unavailable)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, okBody)
	}))
	defer srv.Close()

	req, err := http.NewRequest(http.MethodDelete, srv.URL+"/v1/admin/keys?force=true", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Stepup-Token", "tok-p42")

	code, body, rec := p42RunSend(t, srv.Client(), req)
	if rec.fatal != "" {
		t.Fatalf("unexpected fatal: %s", rec.fatal)
	}
	if code != http.StatusCreated {
		t.Fatalf("status = %d, want %d", code, http.StatusCreated)
	}
	if string(body) != okBody {
		t.Fatalf("body = %q, want %q", string(body), okBody)
	}
	if len(seenTokens) != 2 || seenTokens[0] != "tok-p42" || seenTokens[1] != "tok-p42" {
		t.Fatalf("seen headers = %v, want tok-p42 on both attempts", seenTokens)
	}
	if len(seenQueries) != 2 || seenQueries[0] != "force=true" || seenQueries[1] != "force=true" {
		t.Fatalf("seen queries = %v, want force=true on both attempts", seenQueries)
	}
	if len(rec.logged) != 1 || !strings.HasPrefix(rec.logged[0], AskedAgain) {
		t.Fatalf("logged = %v, want 1 retry log line", rec.logged)
	}
}
