// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// `olivares doctor` ended with «OVERALL healthy» on a server whose database file was damaged. It
// repeats what the engine's own check of the file found, says what to do, and names the command
// that shows the last backup.
func TestDoctorNamesADamagedDatabase(t *testing.T) {
	const at = "2026-12-23T04:05:06Z"
	for _, c := range []struct {
		name, component, check string // check is empty where doctor has nothing to say
		code                   int
		detail, remedy         string
	}{
		{"damaged", `"status":"degraded","reason":"database_damaged","database":{"state":"damaged","checked_at":"` + at + `"}`,
			"fail", exitcode.Err, at, "keep a copy of the file"},
		{"intact", `"status":"operational","database":{"state":"intact","checked_at":"` + at + `"}`, "pass", exitcode.OK, at, ""},
		{"not read yet", `"status":"operational","database":{"state":"unchecked"}`, "unknown", exitcode.OK, "has not read", "again"},
		{"PostgreSQL, or an engine before this version", `"status":"operational"`, "", exitcode.OK, "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			o, deps := doctorFixture(t)
			deps.httpGet = func(_ context.Context, rawURL, _ string, _ time.Duration) (int, []byte, error) {
				if strings.HasSuffix(rawURL, "/status") {
					return http.StatusOK, []byte(`{"status":"operational","components":[{"name":"store",` + c.component + `}]}`), nil
				}
				return http.StatusOK, []byte("ok"), nil
			}
			report, code, err := runDoctor(context.Background(), o, deps)
			if err != nil {
				t.Fatal(err)
			}
			if code != c.code || (code == exitcode.OK) != (report.Overall == "healthy") {
				t.Errorf("doctor = code %d overall %q, want code %d", code, report.Overall, c.code)
			}
			var got doctorCheck
			for _, check := range report.Checks {
				if check.Name == "database" {
					got = check
				}
			}
			if got.Status != c.check || !strings.Contains(got.Detail, c.detail) || !strings.Contains(got.Remediation, c.remedy) {
				t.Fatalf("database check = %+v; want status %q, detail with %q, remedy with %q", got, c.check, c.detail, c.remedy)
			}
			if c.check == "fail" {
				if next := doctorNextCommand(report); next != "olivares dr status" {
					t.Errorf("next command = %q, want the one that shows the last backup", next)
				}
			}
		})
	}
}
