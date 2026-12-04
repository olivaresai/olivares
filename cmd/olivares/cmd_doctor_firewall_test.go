// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

// The doctor says plainly when the host firewall keeps other machines from the console, with the one command that
// opens it, and never changes a rule itself.
func TestDoctorHostFirewall(t *testing.T) {
	type answer struct {
		rc   int
		body string
	}
	cases := []struct {
		name    string
		have    []string
		answers map[string]answer // "firewall-cmd --zone=public --query-service=olivares" -> answer; absent: rc 1
		console string            // console.json body; empty: none recorded
		status  string
		detail  string
		fix     string
	}{
		{"firewalld running, zone public admits nothing", []string{"firewall-cmd"},
			map[string]answer{"firewall-cmd --state": {0, "running\n"}, "firewall-cmd --get-active-zones": {0, "public\n  interfaces: eth0\n"}},
			"", "warn", "firewalld (zone public) admits neither the olivares service nor 8443/tcp and 8444/tcp", firewalldOpenCommand},
		{"firewalld admits the olivares service", []string{"firewall-cmd"},
			map[string]answer{"firewall-cmd --state": {0, "running\n"}, "firewall-cmd --get-active-zones": {0, "public\n  interfaces: eth0\n"},
				"firewall-cmd --zone=public --query-service=olivares": {0, "yes\n"}},
			"", "pass", "firewalld (zone public) admits 8443/tcp and 8444/tcp", ""},
		{"firewalld admits both ports one by one", []string{"firewall-cmd"},
			map[string]answer{"firewall-cmd --state": {0, "running\n"}, "firewall-cmd --get-active-zones": {0, "public\n  interfaces: eth0\n"},
				"firewall-cmd --zone=public --query-port=8443/tcp": {0, "yes\n"}, "firewall-cmd --zone=public --query-port=8444/tcp": {0, "yes\n"}},
			"", "pass", "admits 8443/tcp and 8444/tcp", ""},
		{"firewalld admits 8443 alone: 8444 is still closed", []string{"firewall-cmd"},
			map[string]answer{"firewall-cmd --state": {0, "running\n"}, "firewall-cmd --get-active-zones": {0, "public\n  interfaces: eth0\n"},
				"firewall-cmd --zone=public --query-port=8443/tcp": {0, "yes\n"}},
			"", "warn", "zone public", firewalldOpenCommand},
		{"firewalld refuses the query: unknown, run as root", []string{"firewall-cmd"},
			map[string]answer{"firewall-cmd --state": {0, "running\n"}, "firewall-cmd --get-active-zones": {0, "public\n  interfaces: eth0\n"},
				"firewall-cmd --zone=public --query-service=olivares": {11, ""}},
			"", "unknown", "zone public could not be read", "sudo olivares doctor"},
		{"ufw active without the rule", []string{"ufw"},
			map[string]answer{"ufw status": {0, "Status: active\n\nTo  Action  From\n--  ------  ----\n22/tcp  ALLOW  Anywhere\n"}},
			"", "warn", "ufw is active and admits neither the «Olivares AI» profile nor 8443/tcp and 8444/tcp", ufwOpenCommand},
		{"ufw active with the profile allowed", []string{"ufw"},
			map[string]answer{"ufw status": {0, "Status: active\n\nTo  Action  From\n--  ------  ----\nOlivares AI  ALLOW  Anywhere\n"}},
			"", "pass", "ufw admits", ""},
		{"ufw needs root to read", []string{"ufw"}, map[string]answer{"ufw status": {1, "ERROR: You need to be root to run this script\n"}},
			"", "unknown", "ufw status needs root", "sudo olivares doctor"},
		{"firewalld stopped, ufw inactive", []string{"firewall-cmd", "ufw"},
			map[string]answer{"firewall-cmd --state": {252, "not running\n"}, "ufw status": {0, "Status: inactive\n"}},
			"", "pass", "inactive", ""},
		{"no host firewall manager", nil, nil, "", "pass", "neither firewalld nor ufw is running", ""},
		{"the engine listens on loopback only", []string{"firewall-cmd"},
			map[string]answer{"firewall-cmd --state": {0, "running\n"}},
			`{"version":1,"listen":"127.0.0.1:8443","grpc_listen":"127.0.0.1:8444"}`, "not_applicable", "loopback only", ""},
		{"the recorded listeners decide the ports", []string{"firewall-cmd"},
			map[string]answer{"firewall-cmd --state": {0, "running\n"}, "firewall-cmd --get-active-zones": {0, "public\n  interfaces: eth0\n"}},
			`{"version":1,"listen":":9443","grpc_listen":"127.0.0.1:8444"}`, "warn", "nor 9443/tcp:", firewalldOpenCommand},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var calls []string
			deps := doctorDeps{goos: "linux",
				lookPath: func(name string) (string, error) {
					for _, h := range c.have {
						if h == name {
							return "/usr/sbin/" + name, nil
						}
					}
					return "", errors.New("absent")
				},
				runOutput: func(_ context.Context, name string, args ...string) (int, []byte, error) {
					key := strings.TrimPrefix(name, "/usr/sbin/") + " " + strings.Join(args, " ")
					calls = append(calls, key)
					if a, ok := c.answers[key]; ok {
						return a.rc, []byte(a.body), nil
					}
					return 1, nil, nil
				},
				readFile: func(string) ([]byte, error) {
					if c.console == "" {
						return nil, os.ErrNotExist
					}
					return []byte(c.console), nil
				},
			}
			got := doctorHostFirewallCheck(context.Background(), deps, doctorOptions{dataDir: "/var/lib/olivares"})
			if got.Status != c.status || !strings.Contains(got.Detail, c.detail) || !strings.Contains(got.Remediation, c.fix) {
				t.Fatalf("got %+v; want status %q, detail with %q, remediation with %q", got, c.status, c.detail, c.fix)
			}
			if got.Required {
				t.Fatal("the host firewall is IT's decision: the check is not required")
			}
			for _, call := range calls {
				for _, change := range []string{"--add-", "--remove-", "--reload", "--set-", "--change-", "allow", "enable", "delete"} {
					if strings.Contains(call, change) {
						t.Fatalf("the doctor changed the firewall: %s", call)
					}
				}
			}
		})
	}
}
