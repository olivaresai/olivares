// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

const drTargetDisk = "/mnt/olivares-backups/617359a8-818f-4d2d-a901-cc4b7b2911a1"

// drScheduleFake answers GET and PUT /v1/console/dr/schedule from current, records
// each PUT body and the credential every request carried, and answers a PUT with
// refusePut when it is set.
type drScheduleFake struct {
	current   string
	refusePut string
	puts      []map[string]any
	auths     []string
}

func (f *drScheduleFake) start(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/console/dr/schedule" {
			http.NotFound(w, r)
			return
		}
		f.auths = append(f.auths, r.Header.Get("Authorization"))
		switch r.Method {
		case http.MethodGet:
			_, _ = io.WriteString(w, f.current)
		case http.MethodPut:
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode the PUT body: %v", err)
			}
			f.puts = append(f.puts, body)
			if f.refusePut != "" {
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, f.refusePut)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"enabled": true, "cron": "0 2 * * *", "retain_days": 7, "local_target": body["local_target"],
			})
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

const drTargetScheduleJSON = `{"enabled":true,"cron":"0 2 * * *","retain_days":7,"require_dual_control_restore":true,` +
	`"verify_cron":"0 3 * * 0","rpo_hours":24}`

// `olivares dr target` is the second surface of the console's backup-disk setting: it
// reads the schedule and sends it back with the disk Cockpit mounted as local_target.
// The PUT carries the caller's own credential and nothing that would change retention,
// the restore gate or the other settings: it repeats the three fields the engine reads
// on every PUT, as it read them, and omits the rest, which the engine keeps.
func TestDRTargetRegistersTheBackupDiskAndKeepsTheSchedule(t *testing.T) {
	f := &drScheduleFake{current: drTargetScheduleJSON}
	url := f.start(t)
	out, stderr, err := execRoot(t, "dr", "target", drTargetDisk, "--server", url, "--token", "session-secret")
	if err != nil {
		t.Fatalf("dr target: %v\n%s", err, stderr)
	}
	want := map[string]any{"enabled": true, "cron": "0 2 * * *", "retain_days": float64(7), "local_target": drTargetDisk}
	if len(f.puts) != 1 || !reflect.DeepEqual(f.puts[0], want) {
		t.Fatalf("PUT bodies = %v, want one: %v", f.puts, want)
	}
	for _, a := range f.auths {
		if a != "Bearer session-secret" {
			t.Errorf("a request carried %q, want the caller's own credential and only it", a)
		}
	}
	if !strings.Contains(out, drTargetDisk) {
		t.Errorf("output does not name the registered disk:\n%s", out)
	}

	// --default sends the empty target: the engine's own backup directory again.
	f = &drScheduleFake{current: `{"enabled":true,"cron":"0 2 * * *","retain_days":7,"local_target":"` + drTargetDisk + `"}`}
	url = f.start(t)
	if _, stderr, err = execRoot(t, "dr", "target", "--default", "--server", url, "--token", "session-secret"); err != nil {
		t.Fatalf("dr target --default: %v\n%s", err, stderr)
	}
	if len(f.puts) != 1 || f.puts[0]["local_target"] != "" || f.puts[0]["retain_days"] != float64(7) {
		t.Fatalf("--default PUT bodies = %v, want one with local_target \"\" and retention kept", f.puts)
	}

	// The disk the schedule already names is not sent again: nothing changes.
	f = &drScheduleFake{current: `{"enabled":true,"cron":"0 2 * * *","retain_days":7,"local_target":"` + drTargetDisk + `"}`}
	url = f.start(t)
	if out, stderr, err = execRoot(t, "dr", "target", drTargetDisk, "--server", url, "--token", "session-secret"); err != nil {
		t.Fatalf("dr target with the current disk: %v\n%s", err, stderr)
	}
	if len(f.puts) != 0 || !strings.Contains(out, drTargetDisk) {
		t.Fatalf("naming the current disk sent %v, printed %q; want no PUT and the disk named", f.puts, out)
	}

	// Neither a disk nor --default, or both: a usage refusal before any request.
	f = &drScheduleFake{current: drTargetScheduleJSON}
	url = f.start(t)
	for _, args := range [][]string{{"dr", "target"}, {"dr", "target", drTargetDisk, "--default"}} {
		_, _, err := execRoot(t, append(args, "--server", url, "--token", "session-secret")...)
		if err == nil || exitcode.From(err) != exitcode.Usage {
			t.Errorf("%v = %v, want a usage refusal", args, err)
		}
	}
	if len(f.auths) != 0 {
		t.Errorf("a usage refusal reached the engine %d time(s)", len(f.auths))
	}
}

// The engine asks every registration for the administrative step-up, retention on or
// off, which an API token never meets. The CLI says so and how to meet it, exits 3, and
// changes nothing on its own.
func TestDRTargetExplainsTheStepUpRefusal(t *testing.T) {
	f := &drScheduleFake{
		current:   drTargetScheduleJSON,
		refusePut: `{"error":{"code":"step_up_required","message":"this action requires the administrative step-up"}}`,
	}
	url := f.start(t)
	_, _, err := execRoot(t, "dr", "target", drTargetDisk, "--server", url, "--token", "operator-token")
	if err == nil || exitcode.From(err) != exitcode.Auth {
		t.Fatalf("dr target refused for the step-up = %v, want exit %d", err, exitcode.Auth)
	}
	if !strings.Contains(err.Error(), "olivares login") || strings.Contains(err.Error(), "operator-token") {
		t.Errorf("the refusal does not say how to meet the step-up, or prints the credential: %v", err)
	}
	if len(f.puts) != 1 {
		t.Errorf("PUT count = %d, want the one refused request and no retry", len(f.puts))
	}
}
