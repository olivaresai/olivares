// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Retention prunes whatever directory is the target when
// it runs, and the offsite GFS counts decide what the offsite prune keeps. A token
// could change either with no step-up, as it could shorten retain_days before.
// Both now ask the step-up a delete asks (no token meets it) and are recorded in the
// one schedule entry, with the old and new values.

func stepUpRefused(r resp) bool {
	return r.code == http.StatusForbidden && strings.Contains(r.raw, "step_up_required")
}

// A schedule that keeps retainDays days of bundles (0: retention off) on a managed backup
// disk. A PUT cannot name a disk that is not mounted here, so the disk is stored the way a
// restart reads it.
func drHarnessWithBackupDisk(t *testing.T, target string, retainDays int) (*harness, string) {
	t.Helper()
	dir := t.TempDir()
	st := openDRStore(t, dir)
	err := st.Mutate(context.Background(), model.SystemTenantID, func(sc store.Scope) error {
		org, err := sc.Org(context.Background())
		if err != nil {
			return err
		}
		if org.Settings == nil {
			org.Settings = map[string]any{}
		}
		org.Settings["dr.schedule"] = `{"enabled":true,"cron":"0 2 * * *","retain_days":` + strconv.Itoa(retainDays) +
			`,"local_target":"` + target + `"}`
		_, err = sc.SetOrgSettings(context.Background(), org.Settings)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return newDRHarness(t, dir, st, ""), dir
}

func TestDRScheduleLocalTargetChangeWhileRetentionIsOnNeedsTheStepUpAndIsRecorded(t *testing.T) {
	const target = "/mnt/olivares-backups/617359a8-818f-4d2d-a901-cc4b7b2911a1"
	h, _ := drHarnessWithBackupDisk(t, target, 7)
	admin := h.adminLogin()
	token := superadminToken(t, h, admin)
	put := func(who string, body map[string]any) resp {
		return h.do("PUT", "/v1/console/dr/schedule", who, body, nil)
	}
	base := func() map[string]any {
		return map[string]any{"enabled": true, "cron": "0 2 * * *", "retain_days": 7}
	}

	// The issue's reproducer: back to the default directory, retention kept.
	to := base()
	to["local_target"] = ""
	if r := put(token, to); !stepUpRefused(r) {
		t.Fatalf("a token changing local_target with retention on = %d %s, want 403 step_up_required", r.code, r.raw)
	}
	if got := h.do("GET", "/v1/console/dr/schedule", admin, nil, nil); got.body["local_target"] != target {
		t.Fatalf("a refused PUT changed local_target: %s", got.raw)
	}
	if got := drSystemLedger(t, h, "dr.schedule."); len(got) != 0 {
		t.Fatalf("a refused PUT left ledger entries: %+v", got)
	}

	// A PUT that names a disk is first checked for a mounted, writable disk, which this
	// host does not have, so naming the current disk is answered by that check (400)
	// before any step-up decision: here it can only show that such a PUT changes
	// nothing. That an unchanged disk asks no step-up is shown by the PUT below that
	// omits local_target.
	same := base()
	same["local_target"] = target
	if r := put(token, same); r.code != http.StatusOK && !strings.Contains(r.raw, "must be mounted and writable") {
		t.Fatalf("a token naming the current local_target = %d %s, want 200 or the disk check's 400", r.code, r.raw)
	}
	if got := h.do("GET", "/v1/console/dr/schedule", admin, nil, nil); got.body["local_target"] != target {
		t.Fatalf("a PUT naming the current local_target changed it: %s", got.raw)
	}
	if r := put(token, base()); r.code != http.StatusOK {
		t.Fatalf("a token omitting local_target = %d %s, want 200", r.code, r.raw)
	}
	if got := drSystemLedger(t, h, "dr.schedule."); len(got) != 0 {
		t.Fatalf("an unchanged PUT left ledger entries: %+v", got)
	}

	// A session that meets the step-up changes it, and the old and new disk are recorded.
	if r := put(admin, to); r.code != http.StatusOK || r.body["local_target"] != nil && r.body["local_target"] != "" {
		t.Fatalf("a session changing local_target = %d %s, want 200 with the default directory", r.code, r.raw)
	}
	got := drSystemLedger(t, h, "dr.schedule.")
	if len(got) != 1 || got[0].action != "dr.schedule.changed" || got[0].actor != h.principalOf(admin).Actor() ||
		got[0].meta["local_target_from"] != target || got[0].meta["local_target_to"] != "" {
		t.Fatalf("ledger entries = %+v, want one dr.schedule.changed by the session from %q to the default", got, target)
	}
}

// The product's rule for step-up and audit on its data: every
// registration or change of the backup disk asks for the step-up, whether retention is
// on or off, since the disk is where the product's data goes. With retention off the
// change was let through for a token and a session short of the step-up.
func TestDRScheduleLocalTargetChangeWithRetentionOffNeedsTheStepUpAndIsRecorded(t *testing.T) {
	const target = "/mnt/olivares-backups/617359a8-818f-4d2d-a901-cc4b7b2911a1"
	gfs := map[string]any{"daily": 7, "weekly": 4, "monthly": 12, "yearly": 0, "keep_last": 1}
	for _, shape := range []struct {
		name string
		body map[string]any
	}{
		// `olivares dr target --default` sends back the three fields it read, retention
		// off, and the new target.
		{"cli", map[string]any{"enabled": true, "cron": "0 2 * * *", "retain_days": 0, "local_target": ""}},
		// The console's Save with retention off: its form's fields, offsite left empty,
		// and the changed target.
		{"console", map[string]any{
			"enabled": true, "cron": "0 2 * * *", "retain_days": 0, "require_dual_control_restore": false,
			"offsite":     map[string]any{"endpoint": "", "bucket": "", "region": "", "prefix": "", "credential_ref": "", "gfs": gfs},
			"verify_cron": "", "local_target": "",
		}},
	} {
		t.Run(shape.name, func(t *testing.T) {
			h, _ := drHarnessWithBackupDisk(t, target, 0)
			admin := h.adminLogin()
			token := superadminToken(t, h, admin)
			unchanged := func(after string) {
				t.Helper()
				got := h.do("GET", "/v1/console/dr/schedule", admin, nil, nil)
				if got.body["local_target"] != target {
					t.Fatalf("%s changed local_target: %s", after, got.raw)
				}
				if entries := drSystemLedger(t, h, "dr.schedule."); len(entries) != 0 {
					t.Fatalf("%s left ledger entries: %+v", after, entries)
				}
			}

			h.requireStepUp(auth.StepUpTOTP)
			if r := h.do("PUT", "/v1/console/dr/schedule", admin, shape.body, nil); !stepUpRefused(r) {
				t.Fatalf("a session short of the step-up changing the disk with retention off = %d %s, want 403 step_up_required", r.code, r.raw)
			}
			unchanged("a refused session")
			if r := h.do("PUT", "/v1/console/dr/schedule", token, shape.body, nil); !stepUpRefused(r) {
				t.Fatalf("a token changing the disk with retention off = %d %s, want 403 step_up_required", r.code, r.raw)
			}
			unchanged("a refused token")

			// The session past the step-up changes it; retention stays off, and the one
			// entry names that session and the old and new disk.
			h.elevate(admin)
			r := h.do("PUT", "/v1/console/dr/schedule", admin, shape.body, nil)
			if r.code != http.StatusOK {
				t.Fatalf("the session past the step-up changing the disk = %d %s, want 200", r.code, r.raw)
			}
			if lt, _ := r.body["local_target"].(string); lt != "" || r.body["retain_days"] != nil && r.body["retain_days"] != float64(0) {
				t.Fatalf("the change = %s, want the default directory with retention off", r.raw)
			}
			got := drSystemLedger(t, h, "dr.schedule.")
			if len(got) != 1 || got[0].action != "dr.schedule.changed" || got[0].actor != h.principalOf(admin).Actor() ||
				got[0].meta["local_target_from"] != target || got[0].meta["local_target_to"] != "" {
				t.Fatalf("ledger entries = %+v, want one dr.schedule.changed by the session from %q to the default", got, target)
			}
		})
	}
}

func TestDRScheduleOffsiteGFSShorteningNeedsTheStepUpAndIsRecorded(t *testing.T) {
	dir := t.TempDir()
	h := newDRHarness(t, dir, openDRStore(t, dir), "")
	admin := h.adminLogin()
	token := superadminToken(t, h, admin)
	offsite := func(daily, weekly, monthly, yearly, keepLast int) map[string]any {
		return map[string]any{
			"enabled": false, "cron": "", "retain_days": 0,
			"offsite": map[string]any{
				"bucket": "recovery", "credential_ref": "store:dr-offsite",
				"gfs": map[string]any{"daily": daily, "weekly": weekly, "monthly": monthly, "yearly": yearly, "keep_last": keepLast},
			},
		}
	}
	put := func(who string, body map[string]any) resp {
		return h.do("PUT", "/v1/console/dr/schedule", who, body, nil)
	}

	// Counts that prune where none did (all zero keeps every copy) ask for it, as turning
	// retention on does.
	if r := put(token, offsite(7, 4, 12, 2, 3)); !stepUpRefused(r) {
		t.Fatalf("a token turning offsite pruning on = %d %s, want 403 step_up_required", r.code, r.raw)
	}
	if r := put(admin, offsite(7, 4, 12, 2, 3)); r.code != http.StatusOK {
		t.Fatalf("a session turning offsite pruning on = %d %s, want 200", r.code, r.raw)
	}
	before := len(drSystemLedger(t, h, "dr.schedule."))

	// Each count asks for it when it shortens.
	for name, shorter := range map[string]map[string]any{
		"daily":     offsite(6, 4, 12, 2, 3),
		"weekly":    offsite(7, 3, 12, 2, 3),
		"monthly":   offsite(7, 4, 11, 2, 3),
		"yearly":    offsite(7, 4, 12, 1, 3),
		"keep_last": offsite(7, 4, 12, 2, 2),
		"dropped":   offsite(7, 4, 12, 2, 0), // a tier no longer kept
	} {
		if r := put(token, shorter); !stepUpRefused(r) {
			t.Errorf("a token shortening gfs.%s = %d %s, want 403 step_up_required", name, r.code, r.raw)
		}
	}
	if n := len(drSystemLedger(t, h, "dr.schedule.")); n != before {
		t.Fatalf("refused PUTs left %d ledger entries", n-before)
	}

	// The same counts, longer counts, an added tier and an offsite that keeps every copy
	// take nothing away: no step-up.
	for _, step := range []struct {
		name string
		body map[string]any
	}{
		{"same", offsite(7, 4, 12, 2, 3)},
		{"longer", offsite(8, 5, 13, 3, 4)},
		{"keep-all", offsite(0, 0, 0, 0, 0)},
	} {
		if r := put(token, step.body); r.code != http.StatusOK {
			t.Errorf("a token with %s counts = %d %s, want 200", step.name, r.code, r.raw)
		}
	}

	// Back at 7/4/12/2/3 (a session), then a session shortens one count: recorded with
	// the old and new counts in the schedule's one entry.
	if r := put(admin, offsite(7, 4, 12, 2, 3)); r.code != http.StatusOK {
		t.Fatalf("a session restoring the counts = %d %s, want 200", r.code, r.raw)
	}
	mark := len(drSystemLedger(t, h, "dr.schedule."))
	if r := put(admin, offsite(7, 4, 12, 1, 3)); r.code != http.StatusOK {
		t.Fatalf("a session shortening gfs.yearly = %d %s, want 200", r.code, r.raw)
	}
	got := drSystemLedger(t, h, "dr.schedule.")
	if len(got) != mark+1 {
		t.Fatalf("ledger entries = %+v, want one more", got)
	}
	last := got[len(got)-1]
	from, _ := last.meta["offsite_from"].(string)
	to, _ := last.meta["offsite_to"].(string)
	if last.action != "dr.schedule.changed" || last.actor != h.principalOf(admin).Actor() ||
		!strings.Contains(from, "yearly:2") || !strings.Contains(to, "yearly:1") {
		t.Fatalf("last ledger entry = %+v, want dr.schedule.changed by the session from yearly:2 to yearly:1", last)
	}
}
