// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/modules/sessions"
)

// Doctor reports the engine's own answer about a session's memory and task ceilings, which
// the engine records when it starts, and names the step that gives them when they are
// missing: a server whose sessions run without them is never reported healthy in silence.
func TestDoctorReportsWhetherSessionsGetTheirCeilings(t *testing.T) {
	o, deps := doctorFixture(t)
	run := func() (doctorCheck, int) {
		t.Helper()
		report, code, err := runDoctor(t.Context(), o, deps)
		if err != nil {
			t.Fatal(err)
		}
		return doctorCheckByName(report, "session-ceilings"), code
	}
	record := func(body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(o.dataDir, sessions.SessionCeilingsFile), []byte(body), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	if check, _ := run(); check.Status != "unknown" || !strings.Contains(check.Detail, "recorded no check") {
		t.Fatalf("session-ceilings with no record of the engine = %+v, want unknown", check)
	}

	record(`{"checked_at":"2026-11-18T09:00:00Z","state":"missing","reason":"the engine's user has no user manager (no runtime directory)",` +
		`"remedy":"give the engine's account olivares a user manager that outlives a sign-in: sudo loginctl enable-linger olivares"}`)
	check, code := run()
	if check.Status != "fail" || code != exitcode.Err || !strings.Contains(check.Detail, "without their memory and task ceilings") ||
		!strings.Contains(check.Detail, "no user manager") || !strings.Contains(check.Remediation, "sudo loginctl enable-linger olivares") {
		t.Fatalf("session-ceilings where sessions run without them = %+v (exit %d), want a failure that names the step", check, code)
	}

	record(`{"checked_at":"2026-11-18T09:00:00Z","state":"applied"}`)
	if check, _ := run(); check.Status != "pass" || !strings.Contains(check.Detail, "under its memory and task ceilings") {
		t.Fatalf("session-ceilings where each session gets its scope = %+v, want pass", check)
	}

	record(`{"checked_at":"2026-11-18T09:00:00Z","state":"shared","reason":"this host has no systemd-run",` +
		`"remedy":"give the container its own limits (docker run --memory and --pids-limit)"}`)
	if check, _ := run(); check.Status != "warn" || !strings.Contains(check.Remediation, "--pids-limit") {
		t.Fatalf("session-ceilings in a container = %+v, want a warning naming the container's limits", check)
	}

	record(`{"checked_at":"2026-11-18T09:00:00Z","state":"off"}`)
	if check, _ := run(); check.Status != "warn" || !strings.Contains(check.Remediation, "OLIVARES_SESSION_MEMORY_MAX") {
		t.Fatalf("session-ceilings with none configured = %+v, want a warning naming the settings", check)
	}

	record(`{"checked_at":"2026-11-18T09:00:00Z","state":"later"}`)
	if check, _ := run(); check.Status != "unknown" || !strings.Contains(check.Remediation, "restart the engine") {
		t.Fatalf("session-ceilings with a state this build does not know = %+v, want unknown naming the step", check)
	}

	record(`not json`)
	if check, _ := run(); check.Status != "unknown" {
		t.Fatalf("session-ceilings with a record it cannot read = %+v, want unknown", check)
	}
}
