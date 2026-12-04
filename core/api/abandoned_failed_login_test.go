// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/auth/authtest"
	"github.com/olivaresai/olivares/core/store"
)

// signInFrom serves one sign-in from its own address, so the address's lockout counts
// only the attempts the test sends from it.
func (h *harness) signInFrom(ctx context.Context, addr, email, password string) resp {
	h.t.Helper()
	b, _ := json.Marshal(map[string]any{"email": email, "password": password})
	req := httptest.NewRequest("POST", "/v1/auth/login", bytes.NewReader(b)).WithContext(ctx)
	req.RemoteAddr = addr + ":1234"
	rec := httptest.NewRecorder()
	h.srv.Handler().ServeHTTP(rec, req)
	return resp{code: rec.Code, raw: rec.Body.String(), hdr: rec.Header()}
}

func failedSignIns(t *testing.T, h *harness, admin string) int {
	t.Helper()
	events := h.do("GET", "/v1/audit/system?limit=500", admin, nil, nil)
	if events.code != http.StatusOK {
		t.Fatalf("system audit = %d %s", events.code, events.raw)
	}
	return strings.Count(events.raw, `"auth.login.failed"`)
}

// . A password that did not match is a decision that was made: its ledger line is
// written whether or not the caller waits for the answer. The caller leaves at every read
// of the request's context; each attempt that reached the password check (answered 401,
// as made) leaves one auth.login.failed, the others are answered 408, and nothing is
// logged above INFO. The lockout still counts such an attempt.
func TestFailedSignInIsRecordedWhenItsCallerLeaves(t *testing.T) {
	h, logs := abandonHarness(t, nil)
	admin := h.adminLogin()
	before := failedSignIns(t, h, admin)
	logs.take()

	stays := authtest.Staying(context.Background())
	whole := h.signInFrom(stays, "10.9.0.1", "nobody-whole@x.io", "wrong-password-1")
	stays.Close()
	if whole.code != http.StatusUnauthorized {
		t.Fatalf("a wrong password = %d %s, want 401", whole.code, whole.raw)
	}
	if got := logs.take(); len(got) > 0 {
		t.Fatalf("a wrong password logged above INFO: %s", strings.Join(got, " | "))
	}
	decided, firstDecided := 1, int64(-1) // the whole request's
	for limit := int64(0); limit < stays.Reads(); limit++ {
		leaves := authtest.NewLeaving(context.Background(), limit)
		r := h.signInFrom(leaves, fmt.Sprintf("10.9.%d.%d", 1+limit/200, 2+limit%200), fmt.Sprintf("nobody-%d@x.io", limit), "wrong-password-1")
		leaves.Close()
		switch {
		case r.code == http.StatusUnauthorized:
			decided++
			if firstDecided < 0 {
				firstDecided = limit
			}
		case r.code == http.StatusRequestTimeout && strings.Contains(r.raw, `"request_abandoned"`):
		default:
			t.Errorf("caller left after %d reads: %d %s, want 401 (decided) or 408 request_abandoned", limit, r.code, strings.TrimSpace(r.raw))
		}
		if got := logs.take(); len(got) > 0 {
			t.Errorf("caller left after %d reads (answer %d): logged above INFO: %s", limit, r.code, strings.Join(got, " | "))
		}
	}
	if firstDecided < 0 || firstDecided == stays.Reads()-1 {
		t.Fatalf("no point of %d left between the password check and the end (first decided at %d)", stays.Reads(), firstDecided)
	}
	if got := failedSignIns(t, h, admin) - before; got != decided {
		t.Errorf("auth.login.failed lines = %d, want %d: one for each wrong password that was checked, whether or not its caller stayed", got, decided)
	}

	// The lockout counts a checked wrong password whose caller left just after the check:
	// five of them lock the account, even for the right password from another address.
	// root's account is found where nobody's is not, so its check may come after more reads
	// than firstDecided: each attempt leaves at the first point that comes after root's
	// check. An attempt answered 408 before it reached the check is abandoned, and the
	// lockout counts it against neither key, so the search adds nothing to the five.
	at, last := firstDecided, firstDecided+4*stays.Reads()+64
	for i := 0; i < 5; i++ {
		for ; ; at++ {
			if at > last {
				t.Fatalf("wrong password %d for root: no point up to %d reads where the check was made before the caller left", i+1, last)
			}
			leaves := authtest.NewLeaving(context.Background(), at)
			r := h.signInFrom(leaves, fmt.Sprintf("10.8.%d.%d", 1+i, 1+at%250), "root@x.io", "wrong-password-1")
			leaves.Close()
			if r.code == http.StatusUnauthorized {
				break
			}
			if r.code != http.StatusRequestTimeout || !strings.Contains(r.raw, `"request_abandoned"`) {
				t.Fatalf("wrong password %d for root, caller left after %d reads = %d %s, want 401 (checked) or 408 request_abandoned (before the check)", i+1, at, r.code, r.raw)
			}
		}
	}
	if r := h.signInFrom(context.Background(), "10.8.1.1", "root@x.io", "supersecret1"); r.code == http.StatusOK {
		t.Errorf("after five checked wrong passwords whose callers left, the account is not locked: %d %s", r.code, r.raw)
	}
	logs.take()
}

// failingAuthWrite fails the auth store's writes while fail is set: the server's own fault.
type failingAuthWrite struct {
	store.Store
	fail atomic.Bool
}

func (s *failingAuthWrite) AuthMutate(ctx context.Context, fn func(store.AuthScope) error) error {
	if s.fail.Load() {
		return fmt.Errorf("%w: disk full", store.ErrStoreUnavailable)
	}
	return s.Store.AuthMutate(ctx, fn)
}

// . A failed sign-in whose line the store could not write, under a caller who stayed,
// is the server's fault: the ERROR stays, and the answer is still the decision's 401.
func TestFailedSignInTheStoreCouldNotRecordIsLogged(t *testing.T) {
	failing := new(failingAuthWrite)
	h, logs := abandonHarness(t, func(o *api.Options) {
		failing.Store = o.Store
		o.Store = failing
		o.Authenticator = auth.NewAuthenticator(failing, nil)
	})
	_ = h.adminLogin()
	logs.take()
	failing.fail.Store(true)
	r := h.signInFrom(context.Background(), "10.7.0.1", "nobody@x.io", "wrong-password-1")
	failing.fail.Store(false)
	if r.code != http.StatusUnauthorized {
		t.Errorf("a wrong password the store could not record = %d %s, want 401", r.code, r.raw)
	}
	got := logs.take()
	if len(got) != 1 || !strings.Contains(got[0], "auth: recording failed login") {
		t.Errorf("a failed sign-in the store could not record logged %q, want the one ERROR line", got)
	}
}
