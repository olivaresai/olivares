// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
)

// abandonAfter is a request context that ends at its limit-th use, the way a browser
// that leaves the page ends a request at whatever point the engine had reached.
// Sweeping the limit from 0 to a request's whole count of uses cancels it at every
// point of its path, with no timing involved. A context still in use 400 ms after
// it was made ends then: an attach streams until its caller goes.
type abandonAfter struct {
	context.Context
	uses  atomic.Int64
	limit int64
	done  chan struct{}
	once  sync.Once
}

func newAbandonAfter(limit int64) *abandonAfter {
	c := &abandonAfter{Context: context.Background(), limit: limit, done: make(chan struct{})}
	time.AfterFunc(400*time.Millisecond, c.end)
	return c
}

func (c *abandonAfter) end() { c.once.Do(func() { close(c.done) }) }

func (c *abandonAfter) use() {
	if c.uses.Add(1) > c.limit {
		c.end()
	}
}

func (c *abandonAfter) Done() <-chan struct{} { c.use(); return c.done }

func (c *abandonAfter) Err() error {
	c.use()
	select {
	case <-c.done:
		return context.Canceled
	default:
		return nil
	}
}

func (c *abandonAfter) Value(key any) any { c.use(); return c.Context.Value(key) }

func serveWithin(h *harness, ctx context.Context, path, token string, hdr map[string]string) (int, string) {
	req := httptest.NewRequest(http.MethodGet, path, bytes.NewReader(nil)).WithContext(ctx)
	req.RemoteAddr = "10.0.0.1:1234"
	req.Header.Set("Authorization", "Bearer "+token)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.srv.Handler().ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

// . A console page that is left abandons the reads it had open: the session's
// attach and queue, the list, the run. The engine answered those 500 "internal error"
// whenever the store saw the cancellation (first-hour proof run 43322668428), which
// blames the server for a client that left, logs it as a fault and counts it against
// the engine's availability. What a caller that hung up is answered is core's 408
// request_abandoned, on the module routes as on core's, and it is asked of the request
// (auth.CanceledByCaller through api.StoreErrorBodyForRequest), never of the error alone:
// TestStoreErrorForRequestAnswersOnlyACallerWhoLeft holds the live-caller, server-child,
// deadline and shutdown controls.
func TestAbandonedSessionReadIsNeverAnInternalError(t *testing.T) {
	h, fr, admin, tenant := attachHTTPHarness(t)
	fr.initSID = "abandoned-read"
	ref := launchHTTPRun(t, h, admin, tenant, map[string]any{"transport": "stream-json"})
	hdr := tenantHdr(tenant)
	for _, path := range []string{
		"/v1/m/sessions/runs",
		"/v1/m/sessions/runs/" + ref,
		"/v1/m/sessions/runs/" + ref + "/queue",
		"/v1/m/sessions/runs/" + ref + "/attach?tail=200",
	} {
		t.Run(path, func(t *testing.T) {
			whole := newAbandonAfter(1 << 40)
			if code, body := serveWithin(h, whole, path, admin, hdr); code != http.StatusOK {
				t.Fatalf("not abandoned: %d %s", code, body)
			}
			total := whole.uses.Load()
			step := max(total/150, 1)
			abandoned := 0
			for limit := int64(0); limit < total; limit += step {
				code, body := serveWithin(h, newAbandonAfter(limit), path, admin, hdr)
				if code == http.StatusInternalServerError {
					t.Fatalf("abandoned at use %d of %d: 500 %s, want 408 request_abandoned", limit, total, body)
				}
				if code == http.StatusRequestTimeout {
					abandoned++
				}
			}
			// The sweep reached the route's own reads, not only the sign-in before them.
			if abandoned == 0 {
				t.Fatalf("no cancellation point of %d reached the route's store reads (no 408)", total)
			}
		})
	}
}

// stayingRequest is a request its transport marked whose caller is still there.
func stayingRequest() *http.Request {
	return httptest.NewRequest(http.MethodGet, "/", nil).WithContext(auth.WithRequest(context.Background()))
}

// leavingRequest is a request whose own caller went away, as net/http ends it when the
// client disconnects.
func leavingRequest() *http.Request {
	own, leave := context.WithCancel(context.Background())
	ctx := auth.WithRequest(own)
	leave()
	return httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx)
}

// The module's writers ask the request whether its caller left, never the error alone
// (, and the rule made for core). A store read that returns a cancellation
// while the caller is still there (a dependency's, or a child context the server
// canceled) keeps the 500 an operator has to hear about; so does a deadline, the
// server's own budget. Only the request's own caller leaving is answered 408.
func TestModuleWritersAskTheRequestWhetherItsCallerLeft(t *testing.T) {
	canceled := fmt.Errorf("list runs: %w", context.Canceled)
	deadline := fmt.Errorf("list runs: %w", context.DeadlineExceeded)
	serverChild := func() *http.Request {
		r := stayingRequest()
		child, cancel := context.WithCancel(r.Context())
		cancel()
		return r.WithContext(child)
	}
	writers := map[string]func(http.ResponseWriter, *http.Request, error){
		"writeStoreError": writeStoreError,
		"writeRunErr":     writeRunErr,
		"writeWorkError":  writeWorkError,
	}
	for name, write := range writers {
		for _, tc := range []struct {
			caller string
			req    *http.Request
			err    error
			want   int
		}{
			{"the caller left", leavingRequest(), canceled, http.StatusRequestTimeout},
			{"the caller still there", stayingRequest(), canceled, http.StatusInternalServerError},
			{"a child the server canceled", serverChild(), canceled, http.StatusInternalServerError},
			{"a deadline, the caller still there", stayingRequest(), deadline, http.StatusInternalServerError},
			{"a deadline, the caller left", leavingRequest(), deadline, http.StatusInternalServerError},
		} {
			t.Run(name+"/"+tc.caller, func(t *testing.T) {
				rec := httptest.NewRecorder()
				write(rec, tc.req, tc.err)
				if rec.Code != tc.want {
					t.Fatalf("%s(%v) = %d %s, want %d", name, tc.err, rec.Code, rec.Body.String(), tc.want)
				}
			})
		}
	}
}
