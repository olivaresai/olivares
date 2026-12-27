// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/internal/kdf"
)

// TestPasswordChecksWithNoRoomAnswer503: a server already checking as many passwords as it does at
// once says so, with when to come back. The answer is the same for an account that exists and one
// that does not, and the same sign-in works as soon as there is room.
func TestPasswordChecksWithNoRoomAnswer503(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()

	// Take every slot, as checks in progress would.
	ended, cancel := context.WithCancel(context.Background())
	cancel() // Acquire then takes a free slot or says there is none, and never waits
	var held []func()
	for {
		free, err := kdf.Acquire(ended)
		if err != nil {
			break
		}
		held = append(held, free)
	}
	release := sync.OnceFunc(func() {
		for _, free := range held {
			free()
		}
	})
	t.Cleanup(release)

	requests := []struct {
		name, path, token string
		body              map[string]any
	}{
		{"sign-in, an account that exists", "/v1/auth/login", "", map[string]any{"email": "root@x.io", "password": "supersecret1"}},
		{"sign-in, an account that does not", "/v1/auth/login", "", map[string]any{"email": "nobody@x.io", "password": "supersecret1"}},
		{"confirm the password", "/v1/auth/confirm-password", admin, map[string]any{"password": "supersecret1"}},
		{"change the password", "/v1/account/password", admin, map[string]any{"current_password": "supersecret1", "new_password": "supersecret2"}},
	}
	answers := make([]resp, len(requests))
	var wg sync.WaitGroup
	for i, r := range requests { // together: each one waits the whole time a check may wait
		wg.Go(func() { answers[i] = h.do("POST", r.path, r.token, r.body, nil) })
	}
	wg.Wait()
	const want = `{"error":{"code":"auth_busy","message":"This server is already checking as many passwords as it can at once. Try again in a moment.","remedy":"Wait a moment, then try again.","remedy_key":"rate_limited"}}`
	for i, got := range answers {
		if got.code != http.StatusServiceUnavailable || strings.TrimSpace(got.raw) != want ||
			got.hdr.Get("Retry-After") != "2" || got.hdr.Get("Cache-Control") != "no-store" {
			t.Errorf("%s with no room = %d, Retry-After %q, Cache-Control %q, %s\nwant 503, \"2\", \"no-store\", %s", requests[i].name,
				got.code, got.hdr.Get("Retry-After"), got.hdr.Get("Cache-Control"), got.raw, want)
		}
	}

	release()
	if got := h.do("POST", "/v1/auth/login", "", requests[0].body, nil); got.code != http.StatusOK {
		t.Errorf("the same sign-in once there is room = %d %s, want 200", got.code, got.raw)
	}
	metrics := h.do("GET", "/metrics", "", nil, nil).raw
	for _, line := range []string{
		`olivares_auth_login_attempts_total{outcome="busy"} 2`,
		`olivares_auth_login_attempts_total{outcome="failed"} 0`,
	} {
		if !strings.Contains(metrics, line+"\n") {
			t.Errorf("/metrics has no line %q", line)
		}
	}
}
