// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// systemctlShows fakes the service manager: `systemctl show olivares` answers body (or err), and
// the arguments it was asked with are kept in asked.
func systemctlShows(deps *doctorDeps, body string, err error, asked *[]string) {
	deps.runOutput = func(_ context.Context, name string, args ...string) (int, []byte, error) {
		if name != "systemctl" {
			return -1, nil, errors.New("doctor ran " + name)
		}
		*asked = append([]string(nil), args...)
		if err != nil {
			return -1, nil, err
		}
		return 0, []byte(body), nil
	}
}

// A package install whose administrator keeps their own unit under /etc/systemd/system, or a
// drop-in that sets SystemCallErrorNumber=, keeps a system call filter that ends the caller of
// a refused call: every terminal ends before it takes any input. doctor says so, from the unit
// in force with its drop-ins, and says how to change it.
func TestDoctorReportsAUnitWhoseRefusedCallEndsItsCaller(t *testing.T) {
	const filter = "SystemCallFilter=_llseek accept access setfsuid\n"
	cases := []struct {
		name, body, status string
	}{
		{"nothing set, as a 0.9 unit", "LoadState=loaded\n" + filter + "SystemCallErrorNumber=\n", "warn"},
		{"kill, as a drop-in may set", "LoadState=loaded\n" + filter + "SystemCallErrorNumber=kill\n", "warn"},
		{"the number systemd stores for kill", "LoadState=loaded\n" + filter + "SystemCallErrorNumber=2147483647\n", "warn"},
		{"zero, as an older systemd shows nothing set", "LoadState=loaded\n" + filter + "SystemCallErrorNumber=0\n", "warn"},
		{"EPERM, as this release's units set", "LoadState=loaded\n" + filter + "SystemCallErrorNumber=EPERM\n", "pass"},
		{"an errno number", "LoadState=loaded\n" + filter + "SystemCallErrorNumber=1\n", "pass"},
		{"no filter at all", "LoadState=loaded\nSystemCallFilter=\nSystemCallErrorNumber=\n", "pass"},
		{"a value doctor cannot read", "LoadState=loaded\n" + filter + "SystemCallErrorNumber=perhaps\n", "unknown"},
		{"no load state in the answer", "SystemCallErrorNumber=\n", "unknown"},
		{"no olivares unit", "LoadState=not-found\nSystemCallFilter=\nSystemCallErrorNumber=0\n", "not_applicable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			o, deps := doctorFixture(t)
			o.mode = "system"
			var asked []string
			systemctlShows(&deps, tc.body, nil, &asked)
			c := doctorSyscallErrnoCheck(context.Background(), deps, *o)
			if c.Status != tc.status || c.Required {
				t.Fatalf("check = %+v, want an optional %s", c, tc.status)
			}
			if got := strings.Join(asked, " "); got != "show olivares -p LoadState -p SystemCallFilter -p SystemCallErrorNumber" {
				t.Fatalf("systemctl was asked %q", got)
			}
			if tc.status == "warn" {
				if !strings.Contains(c.Detail, "every terminal ends before it takes any input") ||
					!strings.Contains(c.Remediation, "SystemCallErrorNumber=EPERM") ||
					!strings.Contains(c.Remediation, "systemctl edit olivares") ||
					!strings.Contains(c.Remediation, "systemctl restart olivares") {
					t.Fatalf("a unit that ends the caller is reported as %+v", c)
				}
			}
		})
	}

	t.Run("a user install asks its own service manager", func(t *testing.T) {
		o, deps := doctorFixture(t)
		var asked []string
		systemctlShows(&deps, "LoadState=loaded\n"+filter+"SystemCallErrorNumber=\n", nil, &asked)
		c := doctorSyscallErrnoCheck(context.Background(), deps, *o)
		if len(asked) == 0 || asked[0] != "--user" {
			t.Fatalf("systemctl was asked %q, want --user first", asked)
		}
		if c.Status != "warn" || !strings.Contains(c.Remediation, "systemctl --user edit olivares") {
			t.Fatalf("check = %+v", c)
		}
	})

	t.Run("a service manager that does not answer is unknown, not a failure", func(t *testing.T) {
		o, deps := doctorFixture(t)
		var asked []string
		systemctlShows(&deps, "", errors.New("no bus"), &asked)
		if c := doctorSyscallErrnoCheck(context.Background(), deps, *o); c.Status != "unknown" || c.Required || c.Remediation == "" {
			t.Fatalf("check = %+v", c)
		}
	})

	t.Run("another service manager is not asked", func(t *testing.T) {
		o, deps := doctorFixture(t)
		o.init, o.mode = "openrc", "system"
		deps.runOutput = func(context.Context, string, ...string) (int, []byte, error) {
			t.Fatal("doctor ran a command for an OpenRC install")
			return -1, nil, nil
		}
		if c := doctorSyscallErrnoCheck(context.Background(), deps, *o); c.Status != "not_applicable" {
			t.Fatalf("check = %+v", c)
		}
	})

	t.Run("the report carries it and stays healthy", func(t *testing.T) {
		o, deps := doctorFixture(t)
		var asked []string
		systemctlShows(&deps, "LoadState=loaded\n"+filter+"SystemCallErrorNumber=kill\n", nil, &asked)
		report, code, err := runDoctor(context.Background(), o, deps)
		if err != nil {
			t.Fatal(err)
		}
		if c := doctorCheckByName(report, "service-syscall-errno"); c.Status != "warn" {
			t.Fatalf("service-syscall-errno = %+v, want warn", c)
		}
		// Terminals do not start, and the engine still serves: the verdict is the engine's.
		if code != exitcode.OK || report.Overall != "healthy" {
			t.Fatalf("doctor = code %d overall %q", code, report.Overall)
		}
	})
}
