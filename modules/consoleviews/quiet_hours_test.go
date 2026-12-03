// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package consoleviews_test

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/engine/enginetest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/consoleviews"
)

func quiet(enabled bool, start, end, zone string, days ...int) map[string]any {
	return map[string]any{"enabled": enabled, "start": start, "end": end, "time_zone": zone, "days": days}
}

var everyDay = []int{0, 1, 2, 3, 4, 5, 6}

// TestUIStateQuietHours: quiet hours are the caller's own preference on their interface-state
// row. A save of another setting keeps them, turning them off keeps the hours for next time,
// and neither another person nor another tenant sees them.
func TestUIStateQuietHours(t *testing.T) {
	h := newHarness(t)
	root := h.rootLogin()
	ten := h.createOrg(root, "quiet")
	alice := h.roleToken(root, ten, "alice@quiet.io", "viewer")
	bob := h.roleToken(root, ten, "bob@quiet.io", "viewer")
	path := "/v1/m/consoleviews/ui-state"
	night := quiet(true, "22:00", "07:00", "Europe/Madrid", 1, 2, 3, 4, 5)

	if r := h.do("GET", path, alice, nil, ten); r.code != http.StatusOK || r.body["quiet_hours"] != nil {
		t.Fatalf("first read = %d %s, want no quiet hours", r.code, r.raw)
	}
	if r := h.do("PUT", path, alice, map[string]any{"quiet_hours": night}, ten); r.code != http.StatusOK {
		t.Fatalf("save quiet hours = %d %s, want 200", r.code, r.raw)
	}
	got := func(token string, tenant model.TenantID) map[string]any {
		t.Helper()
		r := h.do("GET", path, token, nil, tenant)
		if r.code != http.StatusOK {
			t.Fatalf("read = %d %s", r.code, r.raw)
		}
		q, _ := r.body["quiet_hours"].(map[string]any)
		return q
	}
	q := got(alice, ten)
	if q["enabled"] != true || q["start"] != "22:00" || q["end"] != "07:00" || q["time_zone"] != "Europe/Madrid" {
		t.Fatalf("read back = %v, want the saved quiet hours", q)
	}
	if days, _ := json.Marshal(q["days"]); string(days) != "[1,2,3,4,5]" {
		t.Fatalf("days = %s, want [1,2,3,4,5]", days)
	}
	// A client that saves only the sidebar never erases them.
	if r := h.do("PUT", path, alice, map[string]any{"sidebar": "rail"}, ten); r.code != http.StatusOK {
		t.Fatalf("sidebar save = %d %s", r.code, r.raw)
	}
	if q := got(alice, ten); q["start"] != "22:00" {
		t.Fatalf("after a sidebar save = %v, want the quiet hours kept", q)
	}
	// Off keeps the hours, so turning them on again needs no retyping.
	if r := h.do("PUT", path, alice, map[string]any{"quiet_hours": quiet(false, "22:00", "07:00", "Europe/Madrid", 1, 2, 3, 4, 5)}, ten); r.code != http.StatusOK {
		t.Fatalf("turn off = %d %s", r.code, r.raw)
	}
	if q := got(alice, ten); q["enabled"] != false || q["start"] != "22:00" {
		t.Fatalf("after off = %v, want off with the hours kept", q)
	}
	// A person sets only their own: the route has no owner to name, and Bob's row is untouched.
	if q := got(bob, ten); q != nil {
		t.Fatalf("bob sees %v, want none", q)
	}
	if r := h.do("PUT", path, bob, map[string]any{"quiet_hours": quiet(true, "01:00", "02:00", "UTC", 0)}, ten); r.code != http.StatusOK {
		t.Fatalf("bob save = %d %s", r.code, r.raw)
	}
	if q := got(alice, ten); q["start"] != "22:00" {
		t.Fatalf("alice after bob's save = %v, want hers", q)
	}
	// Another tenant: the same root person keeps no quiet hours there.
	if r := h.do("PUT", path, root, map[string]any{"quiet_hours": night}, ten); r.code != http.StatusOK {
		t.Fatalf("root save = %d %s", r.code, r.raw)
	}
	other := h.createOrg(root, "quiet-other")
	if q := got(root, other); q != nil {
		t.Fatalf("other tenant = %v, want none", q)
	}
}

func TestUIStateQuietHoursValidation(t *testing.T) {
	h := newHarness(t)
	root := h.rootLogin()
	ten := h.createOrg(root, "quiet-bad")
	alice := h.roleToken(root, ten, "alice@quiet-bad.io", "viewer")
	for name, q := range map[string]any{
		"hour past 23":        quiet(true, "24:00", "07:00", "UTC", everyDay...),
		"minute past 59":      quiet(true, "22:00", "07:60", "UTC", everyDay...),
		"not a clock":         quiet(true, "10pm", "07:00", "UTC", everyDay...),
		"unknown time zone":   quiet(true, "22:00", "07:00", "Mars/Olympus", everyDay...),
		"server's local zone": quiet(true, "22:00", "07:00", "Local", everyDay...),
		"no time zone":        quiet(true, "22:00", "07:00", "", everyDay...),
		"no day":              quiet(true, "22:00", "07:00", "UTC"),
		"day past Saturday":   quiet(true, "22:00", "07:00", "UTC", 7),
		"negative day":        quiet(true, "22:00", "07:00", "UTC", -1),
		"a day twice":         quiet(true, "22:00", "07:00", "UTC", 1, 1),
		"unknown field":       map[string]any{"enabled": true, "start": "22:00", "end": "07:00", "time_zone": "UTC", "days": everyDay, "email": true},
		"not an object":       "22:00-07:00",
	} {
		if r := h.do("PUT", "/v1/m/consoleviews/ui-state", alice, map[string]any{"quiet_hours": q}, ten); r.code != http.StatusBadRequest {
			t.Errorf("%s: %d %s, want 400", name, r.code, r.raw)
		}
	}
	if r := h.do("GET", "/v1/m/consoleviews/ui-state", alice, nil, ten); r.body["stored"] != false {
		t.Fatalf("a refused save stored %s", r.raw)
	}
}

// TestQuietHoursHoldBrowserNotifications: during the launcher's quiet hours the engine sends
// no browser notification (the in-app notice is the console's own). The window is read in
// the person's time zone, belongs to the day it starts on, and ends before its end minute.
// It runs on SQLite and, when configured, on PostgreSQL, where row-level security keeps one
// tenant's quiet hours out of another's reads.
func TestQuietHoursHoldBrowserNotifications(t *testing.T) {
	for _, kind := range []store.Engine{store.EngineSQLite, store.EnginePostgres} {
		t.Run(string(kind), func(t *testing.T) {
			cfg := store.Config{Engine: kind, DSN: filepath.Join(t.TempDir(), "quiet.db"), Debug: true}
			if kind == store.EnginePostgres {
				pg := enginetest.IsolatedPostgres(t)
				cfg = store.Config{Engine: kind, DSN: pg.App, Debug: true}
			}
			ctx := context.Background()
			st, err := engine.Open(ctx, cfg, consoleviews.New().RegisterSchema)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = st.Close() })
			var ten, other model.TenantID
			if err := st.System(ctx, func(sys store.SystemScope) error {
				if _, err := sys.EnsureSystemTenant(ctx); err != nil {
					return err
				}
				for slug, id := range map[string]*model.TenantID{"quiet-a": &ten, "quiet-b": &other} {
					org, err := sys.CreateOrg(ctx, model.Org{Name: slug, Slug: slug, Status: model.StatusActive})
					if err != nil {
						return err
					}
					*id = org.TenantID
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			seed := func(tenant model.TenantID, owner string, state map[string]any) {
				t.Helper()
				params, _ := json.Marshal(state)
				if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
					repo, err := sc.Ext(consoleviews.SavedViewKind)
					if err != nil {
						return err
					}
					_, err = repo.Create(ctx, model.Record{"owner": "user:" + owner, "feature_id": "ui-state", "name": "ui-state", "params": string(params), "shared": false})
					return err
				}); err != nil {
					t.Fatal(err)
				}
			}
			fridayNight, sameDay, weekend, off, newYork, finishedOff, nobody, changeover :=
				model.NewID().String(), model.NewID().String(), model.NewID().String(), model.NewID().String(),
				model.NewID().String(), model.NewID().String(), model.NewID().String(), model.NewID().String()
			seed(ten, fridayNight, map[string]any{"quiet_hours": quiet(true, "22:00", "07:00", "Europe/Madrid", 5)})
			seed(ten, sameDay, map[string]any{"quiet_hours": quiet(true, "13:00", "14:00", "Europe/Madrid", everyDay...)})
			seed(ten, weekend, map[string]any{"quiet_hours": quiet(true, "00:00", "00:00", "Europe/Madrid", 0, 6)})
			seed(ten, off, map[string]any{"quiet_hours": quiet(false, "00:00", "00:00", "Europe/Madrid", everyDay...)})
			seed(ten, newYork, map[string]any{"quiet_hours": quiet(true, "22:00", "07:00", "America/New_York", everyDay...)})
			// Madrid skips 02:00-03:00 on 2026-03-29 and repeats 02:00-03:00 on 2026-10-25.
			seed(ten, changeover, map[string]any{"quiet_hours": quiet(true, "01:30", "02:30", "Europe/Madrid", everyDay...)})
			settings, _ := json.Marshal(map[string]any{"state": map[string]any{"notificationEvents": map[string]bool{"finished": false}}})
			seed(ten, finishedOff, map[string]any{"preferences": map[string]string{"olivares.settings": string(settings)}})
			// The other tenant holds everything all week for the Friday person: it must not leak.
			seed(other, nobody, map[string]any{"quiet_hours": quiet(true, "00:00", "00:00", "UTC", everyDay...)})

			madrid, err := time.LoadLocation("Europe/Madrid")
			if err != nil {
				t.Fatal(err)
			}
			at := func(day, hour, minute int) time.Time { return time.Date(2026, 11, day, hour, minute, 0, 0, madrid) }
			utc := func(month time.Month, day, hour, minute int) time.Time {
				return time.Date(2026, month, day, hour, minute, 0, 0, time.UTC)
			}
			// 2026-11-13 is a Friday.
			for _, tc := range []struct {
				name   string
				tenant model.TenantID
				owner  string
				kind   string
				now    time.Time
				want   bool
			}{
				{"Friday before the window", ten, fridayNight, "approval", at(13, 21, 59), true},
				{"Friday at the start", ten, fridayNight, "approval", at(13, 22, 0), false},
				{"Friday night", ten, fridayNight, "finished", at(13, 23, 30), false},
				{"Saturday early, the window of Friday", ten, fridayNight, "failed", at(14, 3, 0), false},
				{"Saturday at the end minute", ten, fridayNight, "approval", at(14, 7, 0), true},
				{"Saturday night, a day not chosen", ten, fridayNight, "approval", at(14, 23, 30), true},
				{"Sunday early, after a day not chosen", ten, fridayNight, "approval", at(15, 3, 0), true},
				{"inside a same-day window", ten, sameDay, "approval", at(16, 13, 30), false},
				{"after a same-day window", ten, sameDay, "approval", at(16, 14, 0), true},
				{"a whole Sunday", ten, weekend, "approval", at(15, 12, 0), false},
				{"a Monday after a whole Sunday", ten, weekend, "approval", at(16, 0, 0), true},
				{"turned off", ten, off, "approval", at(13, 23, 30), true},
				{"read in the person's own time zone", ten, newYork, "approval", at(13, 23, 30), true},
				{"New York night", ten, newYork, "approval", at(14, 5, 0), false},
				{"event choices still apply", ten, finishedOff, "finished", at(16, 12, 0), false},
				{"no quiet hours", ten, finishedOff, "approval", at(13, 23, 30), true},
				{"another person", ten, model.NewID().String(), "approval", at(13, 23, 30), true},
				{"the same person in another tenant", other, fridayNight, "approval", at(13, 23, 30), true},
				{"another tenant's row stays there", ten, nobody, "approval", at(13, 23, 30), true},
				// The window is read on the wall clock: a skipped hour is never quiet, a repeated one is quiet twice.
				{"spring changeover, 01:45 CET", ten, changeover, "approval", utc(time.March, 29, 0, 45), false},
				{"spring changeover, 03:15 CEST, the hour after the skipped one", ten, changeover, "approval", utc(time.March, 29, 1, 15), true},
				{"autumn changeover, the first 02:15 (CEST)", ten, changeover, "approval", utc(time.October, 25, 0, 15), false},
				{"autumn changeover, the second 02:15 (CET)", ten, changeover, "approval", utc(time.October, 25, 1, 15), false},
				{"autumn changeover, 02:45 CET", ten, changeover, "approval", utc(time.October, 25, 1, 45), true},
			} {
				err := st.View(ctx, tc.tenant, func(sc store.Scope) error {
					allowed, err := consoleviews.SessionNotificationAllowed(ctx, sc, tc.owner, tc.kind, tc.now)
					if err == nil && allowed != tc.want {
						t.Errorf("%s: allowed=%v want=%v", tc.name, allowed, tc.want)
					}
					return err
				})
				if err != nil {
					t.Fatalf("%s: %v", tc.name, err)
				}
			}
		})
	}
}
