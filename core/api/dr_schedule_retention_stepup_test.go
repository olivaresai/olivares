// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
)

// Review of: a token refused on DELETE could still have backups removed
// through the schedule. PUT /v1/console/dr/schedule with retain_days 1 and a
// one-minute cron makes the next scheduled run prune every bundle older than a day,
// with no step-up and no ledger entry. Turning retention on or shortening it now
// asks for the step-up a delete asks for and is recorded; a PUT that keeps
// retain_days (the appliance portal's storage target) is untouched.
func TestDRScheduleRetentionThatRemovesMoreNeedsTheStepUpAndIsRecorded(t *testing.T) {
	h, _ := drHarness(t)
	admin := h.adminLogin()
	token := superadminToken(t, h, admin)
	cur := h.do("GET", "/v1/console/dr/schedule", admin, nil, nil)
	if cur.code != http.StatusOK {
		t.Fatalf("read schedule = %d %s", cur.code, cur.raw)
	}
	retain, _ := cur.body["retain_days"].(float64)

	// A PUT that keeps the whole schedule changes nothing and records nothing.
	keep := map[string]any{"enabled": cur.body["enabled"], "cron": cur.body["cron"], "retain_days": retain}
	if r := h.do("PUT", "/v1/console/dr/schedule", token, keep, nil); r.code != http.StatusOK {
		t.Fatalf("a PUT that keeps retain_days with a token = %d %s, want 200 (untouched)", r.code, r.raw)
	}
	prune := map[string]any{"enabled": true, "cron": "* * * * *", "retain_days": 1}
	r := h.do("PUT", "/v1/console/dr/schedule", token, prune, nil)
	if r.code != http.StatusForbidden || !strings.Contains(r.raw, "step_up_required") {
		t.Fatalf("a token shortening retention to one day = %d %s, want 403 step_up_required", r.code, r.raw)
	}
	if after := h.do("GET", "/v1/console/dr/schedule", admin, nil, nil); after.body["retain_days"] != retain {
		t.Fatalf("a refused PUT changed retain_days: %s", after.raw)
	}
	if got := drSystemLedger(t, h, "dr.schedule."); len(got) != 0 {
		t.Fatalf("a refused or retention-keeping PUT left ledger entries: %+v", got)
	}

	shorten := map[string]any{"enabled": false, "cron": "", "retain_days": 1}
	if r := h.do("PUT", "/v1/console/dr/schedule", admin, shorten, nil); r.code != http.StatusOK {
		t.Fatalf("a session shortening retention = %d %s, want 200", r.code, r.raw)
	}
	got := drSystemLedger(t, h, "dr.schedule.")
	if len(got) != 1 || got[0].action != "dr.schedule.retention_shortened" || got[0].actor != h.principalOf(admin).Actor() ||
		got[0].meta["retain_days_from"] != retain || got[0].meta["retain_days_to"] != float64(1) {
		t.Fatalf("ledger entries = %+v, want one dr.schedule.retention_shortened by the session from %v to 1 day", got, retain)
	}

	// Lengthening asks for nothing more and is recorded as a change;
	// shortening N days to fewer asks for the step-up, as turning retention on does.
	if r := h.do("PUT", "/v1/console/dr/schedule", token, map[string]any{"enabled": false, "cron": "", "retain_days": 7}, nil); r.code != http.StatusOK {
		t.Fatalf("a token lengthening retention to 7 days = %d %s, want 200", r.code, r.raw)
	}
	r = h.do("PUT", "/v1/console/dr/schedule", token, map[string]any{"enabled": false, "cron": "", "retain_days": 3}, nil)
	if r.code != http.StatusForbidden || !strings.Contains(r.raw, "step_up_required") {
		t.Fatalf("a token shortening retention from 7 to 3 days = %d %s, want 403 step_up_required", r.code, r.raw)
	}
	if r := h.do("PUT", "/v1/console/dr/schedule", admin, map[string]any{"enabled": false, "cron": "", "retain_days": 3}, nil); r.code != http.StatusOK {
		t.Fatalf("a session shortening retention from 7 to 3 days = %d %s, want 200", r.code, r.raw)
	}
	got = drSystemLedger(t, h, "dr.schedule.")
	if len(got) != 3 || got[1].action != "dr.schedule.changed" || got[1].actor != h.principalOf(token).Actor() ||
		got[1].meta["retain_days_from"] != float64(1) || got[1].meta["retain_days_to"] != float64(7) {
		t.Fatalf("ledger entries = %+v, want the token's lengthening from 1 to 7 days recorded as dr.schedule.changed", got)
	}
	if got[2].action != "dr.schedule.retention_shortened" || got[2].meta["retain_days_from"] != float64(7) || got[2].meta["retain_days_to"] != float64(3) {
		t.Fatalf("ledger entries = %+v, want a dr.schedule.retention_shortened from 7 to 3 days", got)
	}
}

// A stop between moving a bundle aside and recording its delete must not hide it:
// at start the bundle goes back where the list, retention and restore see it.
func TestDRStartPutsBackABundleAStoppedDeleteMovedAside(t *testing.T) {
	dataDir := t.TempDir()
	backups := filepath.Join(dataDir, "backups")
	if err := os.MkdirAll(backups, 0o700); err != nil {
		t.Fatal(err)
	}
	aside := filepath.Join(backups, "."+drTestBundle+".deleting")
	if err := os.WriteFile(aside, []byte("bundle"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := newHarnessOpts(t, func(o *api.Options) {
		o.Version = "1.9.0"
		o.DR = &api.DRConfig{DataDir: dataDir, EngineKind: "sqlite"}
	})
	admin := h.adminLogin()
	r := h.do("GET", "/v1/console/dr/backups", admin, nil, nil)
	if items, _ := r.body["items"].([]any); len(items) != 1 || items[0].(map[string]any)["id"] != drTestBundle {
		t.Fatalf("the bundle a stopped delete moved aside is not listed after a start: %s", r.raw)
	}
	if _, err := os.Stat(aside); !os.IsNotExist(err) {
		t.Fatalf("the aside copy is still there: %v", err)
	}
}
