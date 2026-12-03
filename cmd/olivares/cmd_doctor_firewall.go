// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"fmt"
	"net"
	"path/filepath"
	"strings"
)

// Firewall commands the host-firewall check names to the person. The packages ship the ports as firewalld's
// olivares service (packaging/firewalld/olivares.xml) and ufw's «Olivares AI» application profile
// (packaging/ufw/olivares); neither is ever opened for IT.
const (
	firewalldOpenCommand = "sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload"
	ufwOpenCommand       = "sudo ufw allow 'Olivares AI'"
)

// doctorHostFirewallCheck says whether the host firewall that is running (firewalld, else ufw) lets other machines
// reach the engine's listeners, and the one command that opens them when it does not. It reads; it changes no rule.
// A listener bound to loopback alone needs no opening. Other host firewalls (plain nftables or iptables rules) are
// not read, and the detail says so.
func doctorHostFirewallCheck(ctx context.Context, deps doctorDeps, o doctorOptions) doctorCheck {
	c := doctorCheck{Name: "host-firewall", Status: "pass"}
	if deps.goos != "" && deps.goos != "linux" {
		c.Status, c.Detail = "not_applicable", "firewalld and ufw are Linux host firewalls"
		return c
	}
	ports := doctorListenerPorts(deps, o)
	if len(ports) == 0 {
		c.Status, c.Detail = "not_applicable", "the engine listens on loopback only: no other machine reaches it"
		return c
	}
	want := strings.Join(ports, " and ")
	if path, err := deps.lookPath("firewall-cmd"); err == nil {
		if rc, _, err := deps.runOutput(ctx, path, "--state"); err == nil && rc == 0 {
			return doctorFirewalld(ctx, deps, path, ports, want, c)
		}
	}
	if path, err := deps.lookPath("ufw"); err == nil {
		rc, body, err := deps.runOutput(ctx, path, "status")
		switch {
		case err != nil || rc != 0:
			c.Status = "unknown"
			c.Detail = "ufw is installed and its state could not be read (ufw status needs root)"
			c.Remediation = "run it again as root: sudo olivares doctor"
			return c
		case !strings.Contains(string(body), "Status: active"):
			c.Detail = "ufw is installed and inactive; firewalld is not running"
			return c
		}
		for _, line := range strings.Split(string(body), "\n") {
			if strings.HasPrefix(line, "Olivares AI ") || strings.HasPrefix(line, strings.TrimSuffix(ports[0], "/tcp")) {
				c.Detail = "ufw admits " + want
				return c
			}
		}
		c.Status = "warn"
		c.Detail = "ufw is active and admits neither the «Olivares AI» profile nor " + want + ": other machines cannot reach the console"
		c.Remediation = "open the console's ports: " + ufwOpenCommand
		return c
	}
	c.Detail = "neither firewalld nor ufw is running; other host firewall rules (nftables, iptables) are not read"
	return c
}

func doctorFirewalld(ctx context.Context, deps doctorDeps, path string, ports []string, want string, c doctorCheck) doctorCheck {
	var zones []string
	if rc, body, err := deps.runOutput(ctx, path, "--get-active-zones"); err == nil && rc == 0 {
		for _, line := range strings.Split(string(body), "\n") {
			if line != "" && line[0] != ' ' && line[0] != '\t' {
				zones = append(zones, strings.Fields(line)[0])
			}
		}
	}
	if len(zones) == 0 {
		if rc, body, err := deps.runOutput(ctx, path, "--get-default-zone"); err == nil && rc == 0 {
			zones = strings.Fields(string(body))
		}
	}
	if len(zones) == 0 {
		c.Status, c.Detail = "unknown", "firewalld is running and named no zone"
		c.Remediation = "run it again as root: sudo olivares doctor"
		return c
	}
	// firewall-cmd's query answers 0 (yes) or 1 (no); anything else is an error, such as an authorization refusal.
	query := func(zone, arg string) (bool, error) {
		rc, _, err := deps.runOutput(ctx, path, "--zone="+zone, arg)
		switch {
		case err != nil:
			return false, err
		case rc == 0:
			return true, nil
		case rc == 1:
			return false, nil
		}
		return false, fmt.Errorf("firewall-cmd %s exited %d", arg, rc)
	}
	var closed []string
	for _, zone := range zones {
		open, err := query(zone, "--query-service=olivares")
		if err != nil {
			c.Status, c.Detail = "unknown", fmt.Sprintf("firewalld is running and zone %s could not be read: %v", zone, err)
			c.Remediation = "run it again as root: sudo olivares doctor"
			return c
		}
		if !open { // the ports one by one, as an administrator may have added them
			open = true
			for _, port := range ports {
				if ok, err := query(zone, "--query-port="+port); err != nil || !ok {
					open = false
					break
				}
			}
		}
		if !open {
			closed = append(closed, zone)
		}
	}
	if len(closed) > 0 {
		c.Status = "warn"
		c.Detail = fmt.Sprintf("firewalld (zone %s) admits neither the olivares service nor %s: other machines cannot reach the console",
			strings.Join(closed, ", "), want)
		c.Remediation = "open the console's ports: " + firewalldOpenCommand
		return c
	}
	c.Detail = fmt.Sprintf("firewalld (zone %s) admits %s", strings.Join(zones, ", "), want)
	return c
}

// doctorListenerPorts are the TCP ports of the engine's listeners that other machines may reach: the binds the
// running engine recorded in its console state, else the defaults (cmd/olivares/binddefaults.go). A loopback bind
// is left out.
func doctorListenerPorts(deps doctorDeps, o doctorOptions) []string {
	binds := []string{defaultHTTPListen, defaultGRPCListen}
	if body, err := deps.readFile(filepath.Join(o.dataDir, consoleStateFile)); err == nil {
		if state, err := parseConsoleState(o.dataDir, body); err == nil && state.Listen != "" {
			binds = []string{state.Listen, state.GRPCListen}
		}
	}
	var ports []string
	for _, bind := range binds {
		host, port, err := net.SplitHostPort(bind)
		if err != nil || port == "" {
			continue
		}
		if ip := net.ParseIP(host); host == "localhost" || (ip != nil && ip.IsLoopback()) {
			continue
		}
		ports = append(ports, port+"/tcp")
	}
	return ports
}
