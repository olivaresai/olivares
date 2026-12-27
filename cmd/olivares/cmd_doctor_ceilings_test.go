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

	// Real systemd failures keep failing with exit code 1.
	record(`{"checked_at":"2026-11-18T09:00:00Z","state":"missing","reason":"systemd-run failed: Failed to connect to bus",` +
		`"remedy":"the user manager of olivares refused the scope"}`)
	if check, code := run(); check.Status != "fail" || code != exitcode.Err {
		t.Fatalf("session-ceilings on a broken systemd scope = %+v (exit %d), want fail and exitcode.Err", check, code)
	}

	// Hosts without systemd (such as Alpine OpenRC) warn with the same sentence
	// and remedy instead of calling a working server unhealthy.
	for _, tc := range []struct {
		name   string
		reason string
		remedy string
	}{
		{
			name:   "OpenRC",
			reason: "this host runs OpenRC, not systemd: no systemd scope gives a session its own ceilings",
			remedy: "a session gets no ceilings of its own under OpenRC; cap the engine's service, which every session shares, with rc_cgroup_settings in /etc/conf.d/olivares",
		},
		{
			name:   "no systemd-run",
			reason: "this host has no systemd-run: no systemd scope gives a session its own ceilings",
			remedy: "run the engine on a host with systemd",
		},
		{
			name:   "systemd not running",
			reason: "systemd is not running on this host (no /run/systemd/system): no systemd scope gives a session its own ceilings",
			remedy: "run the engine on a host with systemd",
		},
		{
			name:   "no systemd and no control groups",
			reason: "this system has no systemd and no control groups: no scope gives a session its own ceilings",
			remedy: "run the server on Linux with systemd",
		},
	} {
		record(`{"checked_at":"2026-11-18T09:00:00Z","state":"missing","reason":"` + tc.reason + `","remedy":"` + tc.remedy + `"}`)
		check, code := run()
		if check.Status != "warn" || code != exitcode.OK ||
			!strings.Contains(check.Detail, "without their memory and task ceilings: "+tc.reason) ||
			!strings.Contains(check.Remediation, tc.remedy) {
			t.Fatalf("%s: session-ceilings = %+v (exit %d), want warn and exitcode.OK with same sentence and remedy", tc.name, check, code)
		}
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

// Servers that share a data directory share the records of what each found on its own host. Doctor
// names the host whose engine checked last when it is another one, and says that the step is for it,
// so nobody repairs the wrong machine. A record of this host, or of an engine that named none, reads
// as before.
func TestDoctorNamesTheServerWhoseEngineChecked(t *testing.T) {
	here, err := os.Hostname()
	if err != nil {
		t.Skip("this host has no name")
	}
	for _, c := range []struct{ check, file, record, step string }{
		{"session-ceilings", sessions.SessionCeilingsFile, `"state":"missing","reason":"no user manager","remedy":"sudo loginctl enable-linger olivares"`, "sudo loginctl enable-linger olivares"},
		{"selinux-tool-home-check", sessions.ToolHomeCheckFile, `"state":"cannot_look","reason":"SELinux is permissive","remedy":"sudo setenforce 1"`, "sudo setenforce 1"},
		{"session-confinement", sessions.ProcessViewCheckFile, `"available":false,"deployment":"systemd unit","refusal":"operation not permitted","remedy":"set RestrictNamespaces"`, "set RestrictNamespaces"},
		{"session-confinement", sessions.ProcessViewCheckFile, `"available":true,"deployment":"systemd unit","session_mounts":{"state":"refused","cause":"permission denied","remedy":"load the profile"}`, "load the profile"},
	} {
		for server, other := range map[string]bool{"": false, here: false, "another-" + here: true} {
			o, deps := doctorFixture(t)
			deps.processViewUnavailable = func() error { return nil }
			deps.executable = nil
			body := `{"checked_at":"2026-12-24T09:00:00Z","server":"` + server + `",` + c.record + `}`
			if err := os.WriteFile(filepath.Join(o.dataDir, c.file), []byte(body), 0o640); err != nil {
				t.Fatal(err)
			}
			report, _, err := runDoctor(t.Context(), o, deps)
			if err != nil {
				t.Fatal(err)
			}
			got := doctorCheckByName(report, c.check)
			if named := strings.Contains(got.Detail, "the engine on "+server+" "); !strings.Contains(got.Remediation, c.step) || named != other ||
				strings.Contains(got.Remediation, "on "+server+": "+c.step) != other {
				t.Errorf("%s with the record of %q on %q = %+v; want the other server named only when it is another one, and the step", c.check, server, here, got)
			}
		}
	}
}
