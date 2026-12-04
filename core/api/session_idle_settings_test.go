// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
)

func TestSessionIdleSettingsRequiresSystemAdminAndCurrentStepUp(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "session-idle")
	r := h.do("POST", "/v1/users", admin, map[string]any{"email": "owner@session-idle.test", "password": "tenantowner1", "tenant": tenant.String(), "role": auth.RoleOwner}, nil)
	if r.code != http.StatusCreated {
		t.Fatalf("owner = %d %s", r.code, r.raw)
	}
	r = h.do("POST", "/v1/auth/login", "", map[string]any{"email": "owner@session-idle.test", "password": "tenantowner1"}, nil)
	if r.code != http.StatusOK {
		t.Fatalf("login = %d %s", r.code, r.raw)
	}
	owner := r.body["token"].(string)
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		for _, tc := range []struct {
			token  string
			status int
		}{{"", 401}, {owner, 403}, {admin, 503}} {
			r = h.do(method, "/v1/system/session-idle", tc.token, api.SessionIdleSettings{IdleStopMinutes: 6}, nil)
			if r.code != tc.status {
				t.Fatalf("%s expected %d, got %d %s", method, tc.status, r.code, r.raw)
			}
		}
	}
	h.requirePasskeyStepUp()
	r = h.do(http.MethodPut, "/v1/system/session-idle", admin, api.SessionIdleSettings{IdleStopMinutes: 6}, nil)
	if r.code != http.StatusForbidden || errorCode(r) != "step_up_required" {
		t.Fatalf("write without step-up = %d %s", r.code, r.raw)
	}
	h.elevate(admin)
	r = h.do(http.MethodPut, "/v1/system/session-idle", admin, api.SessionIdleSettings{IdleStopMinutes: 6}, nil)
	if r.code != http.StatusServiceUnavailable {
		t.Fatalf("unwired service = %d %s", r.code, r.raw)
	}
}

func TestSessionIdleSettingsValidateBounds(t *testing.T) {
	for minutes, valid := range map[int]bool{-1: false, 0: true, 1: false, 5: false, 6: true, 10080: true, 10081: false} {
		if err := (api.SessionIdleSettings{IdleStopMinutes: minutes}).Validate(); (err == nil) != valid {
			t.Fatalf("%d minutes: valid=%v, err=%v", minutes, valid, err)
		}
	}
}

type idleSettingsFake struct{ saved api.SessionIdleSettings }

func (f *idleSettingsFake) SessionIdleSettings(context.Context) (api.SessionIdleSettings, error) {
	return f.saved, nil
}

func (f *idleSettingsFake) SaveSessionIdleSettings(_ context.Context, _ auth.Principal, s api.SessionIdleSettings) (api.SessionIdleSettings, error) {
	f.saved = s
	return s, nil
}

// The idle-stop read carries the last seven days: the sessions the policy stopped and
// how many of those were resumed. Without a stats reader the read is as before.
func TestSessionIdleSettingsReadCarriesTheLastSevenDays(t *testing.T) {
	var since time.Time
	h := newHarnessOpts(t, func(o *api.Options) {
		o.SessionIdleSettings = &idleSettingsFake{api.SessionIdleSettings{IdleStopMinutes: 30}}
		o.SessionIdleStats = func(_ context.Context, s time.Time) (api.SessionIdleStopStats, error) {
			since = s
			return api.SessionIdleStopStats{SessionsStopped: 4, SessionsResumed: 1}, nil
		}
	})
	admin := h.adminLogin()
	r := h.do(http.MethodGet, "/v1/system/session-idle", admin, nil, nil)
	week, _ := r.body["last_7_days"].(map[string]any)
	if r.code != http.StatusOK || r.body["idle_stop_minutes"] != float64(30) || week["sessions_stopped"] != float64(4) || week["sessions_resumed"] != float64(1) {
		t.Fatalf("read = %d %s", r.code, r.raw)
	}
	if ago := time.Since(since); ago < 7*24*time.Hour-time.Minute || ago > 7*24*time.Hour+time.Minute {
		t.Fatalf("the stats window starts %v ago, want seven days", ago)
	}

	plain := newHarnessOpts(t, func(o *api.Options) {
		o.SessionIdleSettings = &idleSettingsFake{api.SessionIdleSettings{IdleStopMinutes: 30}}
	})
	r = plain.do(http.MethodGet, "/v1/system/session-idle", plain.adminLogin(), nil, nil)
	if _, ok := r.body["last_7_days"]; r.code != http.StatusOK || ok {
		t.Fatalf("read without a stats reader = %d %s", r.code, r.raw)
	}
}
