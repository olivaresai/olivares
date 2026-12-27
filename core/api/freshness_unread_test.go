// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

// Rights data whose age nobody could read answers 503 with its reason to a caller who waits
// and 408 to one who left, never 403 rights_data_stale: at the sign-in and at an
// administrative action. Data past its instant keeps the 403.
func TestUnreadRightsDataIsNotAnsweredAsStale(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		admin := h.adminLogin()
		for _, act := range []struct {
			name, path, token string
			body              map[string]any
		}{
			{"sign-in", "/v1/auth/login", "", map[string]any{"email": "root@x.io", "password": "supersecret1"}},
			{"administrative action", "/v1/users", admin, map[string]any{"email": "new@x.io", "password": "supersecret2"}},
		} {
			for _, port := range []struct {
				name   string
				answer func(ctx context.Context, leave func()) (time.Time, error)
				status int
				code   string
			}{
				{"past", func(context.Context, func()) (time.Time, error) { return time.Now().Add(-time.Second), nil },
					http.StatusForbidden, "rights_data_stale"},
				{"unread", func(context.Context, func()) (time.Time, error) {
					return time.Time{}, errors.New("directory cache unreadable")
				},
					http.StatusServiceUnavailable, "rights_data_unavailable"},
				{"left", func(ctx context.Context, leave func()) (time.Time, error) { leave(); return time.Time{}, ctx.Err() },
					http.StatusRequestTimeout, "request_abandoned"},
			} {
				t.Run(act.name+"/"+port.name, func(t *testing.T) {
					ctx, leave := context.WithCancel(context.Background())
					defer leave()
					h.authr.WithFreshnessSource(func(ctx context.Context, _ model.ID) (time.Time, error) { return port.answer(ctx, leave) })
					defer h.authr.WithFreshnessSource(nil)
					r := h.serveWithin(ctx, http.MethodPost, act.path, act.token, act.body, nil)
					refusal, _ := r.body["error"].(map[string]any)
					if code, _ := refusal["code"].(string); r.code != port.status || code != port.code {
						t.Errorf("= %d %s, want %d %s", r.code, r.raw, port.status, port.code)
					}
					if got := r.hdr.Get("Retry-After") != ""; got != (port.status == http.StatusServiceUnavailable) {
						t.Errorf("Retry-After = %q on a %d", r.hdr.Get("Retry-After"), r.code)
					}
				})
			}
		}
	})
}
