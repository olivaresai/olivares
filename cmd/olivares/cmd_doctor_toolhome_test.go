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

// Doctor reports the engine's own answer about its start check: whether it can ask SELinux,
// before each session and terminal, whether the tool or shell may reach its home. A check that
// cannot look lets every launch go on, so doctor warns with the step that makes it look and never
// calls the server unhealthy for it.
func TestDoctorReportsWhetherTheStartCheckCanLook(t *testing.T) {
	o, deps := doctorFixture(t)
	run := func() (doctorCheck, int) {
		t.Helper()
		report, code, err := runDoctor(t.Context(), o, deps)
		if err != nil {
			t.Fatal(err)
		}
		return doctorCheckByName(report, "selinux-tool-home-check"), code
	}
	record := func(body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(o.dataDir, sessions.ToolHomeCheckFile), []byte(body), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	if check, _ := run(); check.Status != "unknown" || check.Required || !strings.Contains(check.Detail, "recorded no start check") {
		t.Fatalf("with no record of the engine = %+v, want unknown and not required", check)
	}
	_, before := run()

	record(`{"checked_at":"2026-12-11T09:00:00Z","state":"cannot_look","reason":"the server could not ask SELinux whether a tool may reach its home (the SELinux policy cannot be asked: open /sys/fs/selinux/access: permission denied)",` +
		`"remedy":"sudo dnf upgrade olivares-selinux: the policy package of the version of olivares installed here lets the engine ask"}`)
	check, code := run()
	if check.Status != "warn" || code != before || !strings.Contains(check.Detail, "permission denied") ||
		!strings.Contains(check.Detail, "start without the check") || !strings.Contains(check.Remediation, "sudo dnf upgrade olivares-selinux") {
		t.Fatalf("a check that cannot look = %+v (exit %d, %d before), want a warning with the remedy and the same exit", check, code, before)
	}
	if code == exitcode.Err && before != exitcode.Err {
		t.Fatal("a check that cannot look made doctor unhealthy")
	}

	record(`{"checked_at":"2026-12-11T09:00:00Z","state":"asks"}`)
	if check, _ := run(); check.Status != "pass" {
		t.Fatalf("a check that asks = %+v, want pass", check)
	}
	record(`{"checked_at":"2026-12-11T09:00:00Z","state":"not_applicable","reason":"SELinux is not enabled on this host and the policy package olivares-selinux is not installed"}`)
	if check, _ := run(); check.Status != "not_applicable" || !strings.Contains(check.Detail, "SELinux is not enabled") {
		t.Fatalf("a host without SELinux = %+v, want not_applicable", check)
	}
}
