// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/seed"
)

// This file proves the seams through the PRODUCTION wiring of the licensed build
// (buildModules → sessionsSampleAdapter → the sessions module's read surface; the replay half, through
// sessionsHistoryAdapter, is licensed-only, in sandbox_enterprise_e2e_test.go), over the estate the seed source emitted through the real bus. It is
// also the regression guard for the monitor's sample-OUTSIDE-tx property: the e2e
// store is single-connection SQLite (SetMaxOpenConns(1)), so a re-nested
// SessionSource.Sample inside the monitor's write transaction would block forever
// on pool acquisition — the bounded request context below turns that hang into a
// fast, explicit failure.

// TestE2E_S161_MonitorSamplesRealSessions drives POST /v1/m/evals/monitor through
// the production adapter and asserts the module-II signals score honestly:
// the live session is in flight (never a clean pass) and the silent-evasion
// session always fails.
func TestE2E_S161_MonitorSamplesRealSessions(t *testing.T) {
	h := newHarness(t)

	// A bounded context: a sample-inside-tx regression deadlocks on the single
	// SQLite connection; this fails the request in 30s instead of hanging go test.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	body, _ := json.Marshal(map[string]any{"suite": "e2e-live"})
	r := httptest.NewRequest("POST", "/v1/m/evals/monitor", bytes.NewReader(body)).WithContext(ctx)
	r.RemoteAddr = "10.0.0.1:4321"
	r.Header.Set("Authorization", "Bearer "+h.adminToken)
	r.Header.Set("X-Olivares-Tenant", h.tenantA)
	r.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.h.ServeHTTP(rec, r)
	// A Community binary does not carry the evals module (EDITIONS R16): the
	// monitor door samples no session there.
	if !carriesWithheldModules() {
		if rec.Code < http.StatusBadRequest || bytes.Contains(rec.Body.Bytes(), []byte(seed.SessionLive)) {
			t.Fatalf("monitor in Community = %d: %s; want no door into the seeded sessions", rec.Code, rec.Body.String())
		}
		return
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("monitor = %d: %s", rec.Code, rec.Body.String())
	}

	var mon struct {
		Total   int `json:"total"`
		Samples []struct {
			SessionRef string  `json:"session_ref"`
			State      string  `json:"state"`
			Score      float64 `json:"score"`
			Passed     bool    `json:"passed"`
		} `json:"samples"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &mon); err != nil {
		t.Fatalf("decode monitor: %v", err)
	}
	if mon.Total < 2 {
		t.Fatalf("monitor total = %d, want >=2 (the seeded live + evade sessions)", mon.Total)
	}
	found := map[string]bool{}
	for _, s := range mon.Samples {
		switch s.SessionRef {
		case seed.SessionLive:
			found[s.SessionRef] = true
			// In flight (active/idle): never judged a clean pass.
			if s.State != "active" && s.State != "idle" {
				t.Errorf("live session state = %q, want active|idle", s.State)
			}
			if s.Passed {
				t.Errorf("live (in-flight) session scored as a pass")
			}
		case seed.SessionEvade:
			found[s.SessionRef] = true
			if s.State != "silent_evasion" {
				t.Errorf("evade session state = %q, want silent_evasion", s.State)
			}
			if s.Passed || s.Score != 0 {
				t.Errorf("silent_evasion scored %v/passed=%v, want 0.0/false (never a pass)", s.Score, s.Passed)
			}
		}
	}
	if !found[seed.SessionLive] || !found[seed.SessionEvade] {
		t.Fatalf("monitor missed seeded sessions (found %v of %d samples)", found, len(mon.Samples))
	}
}
