// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A backup disk is prepared and mounted in Cockpit's Storage page. The console's DR
// settings and `olivares dr target` then register it by sending the schedule back with
// local_target changed. That change asks for the step-up, retention on or off (dev;
// the retention-off case is in dr_schedule_target_gfs_stepup_test.go), and these cases
// pin it for both requests as they are sent. They carry over what the
// appliance console's test pinned for its own registration PUT, which went away with
// that console: a session short of the step-up and an API token are both refused, and
// neither changes anything or leaves an entry; the administrator's own session that
// meets the step-up registers the disk; retention and the restore gate stay as they
// were; and the one ledger entry names that session and the old and new disk.

// drHarnessWithArmedBackupDisk stores a schedule that keeps 7 days on a managed backup
// disk with the restore gate armed, the way a restart reads it: a PUT cannot name a disk
// that is not mounted on this host.
func drHarnessWithArmedBackupDisk(t *testing.T, target string) *harness {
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
		org.Settings["dr.schedule"] = `{"enabled":true,"cron":"0 2 * * *","retain_days":7,` +
			`"require_dual_control_restore":true,"rpo_hours":24,"local_target":"` + target + `"}`
		_, err = sc.SetOrgSettings(context.Background(), org.Settings)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return newDRHarness(t, dir, st, "")
}

// drConsoleSave is the body the console's Save sends for the schedule above with the
// backup disk changed to localTarget: its form's fields, offsite left empty.
func drConsoleSave(localTarget string) map[string]any {
	gfs := map[string]any{"daily": 7, "weekly": 4, "monthly": 12, "yearly": 0, "keep_last": 1}
	offsite := map[string]any{"endpoint": "", "bucket": "", "region": "", "prefix": "", "credential_ref": "", "gfs": gfs}
	return map[string]any{
		"enabled": true, "cron": "0 2 * * *", "retain_days": 7, "require_dual_control_restore": true,
		"offsite": offsite, "verify_cron": "", "rpo_hours": 24, "rto_minutes": 0, "local_target": localTarget,
	}
}

func TestDRScheduleBackupDiskRegistrationAsTheConsoleAndTheCLISendItNeedsTheSessionsStepUp(t *testing.T) {
	const target = "/mnt/olivares-backups/617359a8-818f-4d2d-a901-cc4b7b2911a1"
	for _, shape := range []struct {
		name string
		body map[string]any
	}{
		// The console's Save sends every field of its form, as the form was seeded from
		// the schedule, and local_target because it changed. The empty target is the
		// engine's own directory: the only change this host can accept, as no disk is
		// mounted here.
		{"console", drConsoleSave("")},
		// `olivares dr target` sends back the three fields it read and the new target, and
		// omits the rest, which the engine then keeps.
		{"cli", map[string]any{"enabled": true, "cron": "0 2 * * *", "retain_days": 7, "local_target": ""}},
	} {
		t.Run(shape.name, func(t *testing.T) {
			h := drHarnessWithArmedBackupDisk(t, target)
			admin := h.adminLogin()
			token := superadminToken(t, h, admin)
			unchanged := func(after string) {
				t.Helper()
				got := h.do("GET", "/v1/console/dr/schedule", admin, nil, nil)
				if got.body["local_target"] != target || got.body["retain_days"] != float64(7) ||
					got.body["require_dual_control_restore"] != true {
					t.Fatalf("%s changed the schedule: %s", after, got.raw)
				}
				if entries := drSystemLedger(t, h, "dr.schedule."); len(entries) != 0 {
					t.Fatalf("%s left ledger entries: %+v", after, entries)
				}
			}

			// A deployment that asks for an authenticator code: a password-only session is
			// asked for the step-up, as the appliance console's own check asked.
			h.requireStepUp(auth.StepUpTOTP)
			if r := h.do("PUT", "/v1/console/dr/schedule", admin, shape.body, nil); !stepUpRefused(r) {
				t.Fatalf("a session short of the step-up registering a disk = %d %s, want 403 step_up_required", r.code, r.raw)
			}
			unchanged("a refused session")

			// A superadmin API token, such as <data>/operator.token, never meets it.
			if r := h.do("PUT", "/v1/console/dr/schedule", token, shape.body, nil); !stepUpRefused(r) {
				t.Fatalf("a token registering a disk = %d %s, want 403 step_up_required", r.code, r.raw)
			}
			unchanged("a refused token")

			// The administrator's own session, past the step-up, registers it; retention,
			// the restore gate and the run keep their values.
			h.elevate(admin)
			r := h.do("PUT", "/v1/console/dr/schedule", admin, shape.body, nil)
			if r.code != http.StatusOK {
				t.Fatalf("the session past the step-up registering a disk = %d %s, want 200", r.code, r.raw)
			}
			if lt, _ := r.body["local_target"].(string); lt != "" || r.body["retain_days"] != float64(7) ||
				r.body["require_dual_control_restore"] != true || r.body["enabled"] != true || r.body["cron"] != "0 2 * * *" {
				t.Fatalf("the registration changed more than the disk: %s", r.raw)
			}

			// One entry, by that session, with the old and new disk and nothing else: no
			// retention change and no restore-gate change.
			got := drSystemLedger(t, h, "dr.schedule.")
			if len(got) != 1 || got[0].action != "dr.schedule.changed" || got[0].actor != h.principalOf(admin).Actor() {
				t.Fatalf("ledger entries = %+v, want one dr.schedule.changed by the session", got)
			}
			keys := make([]string, 0, len(got[0].meta))
			for k := range got[0].meta {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			if strings.Join(keys, ",") != "local_target_from,local_target_to" ||
				got[0].meta["local_target_from"] != target || got[0].meta["local_target_to"] != "" {
				t.Fatalf("ledger entry metadata = %v, want only local_target_from %q and local_target_to \"\"", got[0].meta, target)
			}
		})
	}
}
