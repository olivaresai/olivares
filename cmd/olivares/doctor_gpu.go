// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/modules/sessions"
)

// doctorGPUDevices lists the GPU and accelerator devices of this host, by the names a provider
// profile's device allowance takes, and says when the installed service cannot see them. It is
// optional: a host without one is as healthy. It opens no device and changes nothing.
func doctorGPUDevices(ctx context.Context, deps doctorDeps, o doctorOptions, found sessions.HostDevices) doctorCheck {
	c := doctorCheck{Name: "gpu-devices", Status: "pass"}
	if deps.goos != "linux" {
		c.Status, c.Detail = "not_applicable", "sessions are given devices on Linux only"
		return c
	}
	var parts []string
	if len(found.Nodes) == 0 {
		parts = append(parts, "no GPU or accelerator device was found under /dev")
	} else {
		parts = append(parts, "devices "+strings.Join(found.Nodes, ", "))
	}
	if len(found.CDI) > 0 {
		parts = append(parts, "container device names "+strings.Join(found.CDI, ", "))
	} else if len(found.Nodes) > 0 {
		parts = append(parts, "no container device name (CDI) is declared on this host, so a container session cannot be given one")
	}
	if len(found.Nodes)+len(found.CDI) > 0 {
		parts = append(parts, "no session gets one until an administrator declares it on a provider profile (olivares agent profile update --device)")
	}
	if unbound, denied := doctorHiddenDevices(ctx, deps, o, found.Nodes); len(unbound)+len(denied) > 0 {
		hidden := slices.DeleteFunc(slices.Clone(found.Nodes), func(node string) bool {
			return !slices.Contains(unbound, node) && !slices.Contains(denied, node)
		})
		systemctl := "sudo systemctl"
		if o.mode == "user" {
			systemctl = "systemctl --user"
		}
		parts = append(parts, "the olivares service does not see "+strings.Join(hidden, ", ")+" (PrivateDevices=)")
		var lines []string
		if len(unbound) > 0 {
			lines = append(lines, "BindPaths=-"+strings.Join(unbound, " -"))
		}
		for _, node := range denied {
			lines = append(lines, "DeviceAllow="+node+" rw")
		}
		c.Remediation = "to give them to sessions, run `" + systemctl + " edit olivares`, add under [Service] the lines " +
			strings.Join(lines, " | ") + " (one per line), then `" + systemctl + " restart olivares`"
	}
	if len(found.UnreadableCDI) > 0 {
		c.Status = "warn"
		parts = append(parts, "could not read "+strings.Join(found.UnreadableCDI, ", "))
		fix := "run olivares doctor as root, or regenerate the CDI specification with the GPU vendor's tool"
		if c.Remediation != "" {
			fix = c.Remediation + "; " + fix
		}
		c.Remediation = fix
	}
	c.Detail = strings.Join(parts, "; ")
	return c
}

// doctorHiddenDevices are the nodes the unit in force keeps from the engine: PrivateDevices= gives
// the service a /dev of its own, so a node needs BindPaths= to be there (unbound without it) and
// DeviceAllow= to be read and written (denied without it). `systemctl show` answers for the unit
// with all of its drop-ins. No answer hides nothing: the launch itself refuses a device the
// service does not see.
func doctorHiddenDevices(ctx context.Context, deps doctorDeps, o doctorOptions, nodes []string) (unbound, denied []string) {
	if len(nodes) == 0 || o.init != "systemd" || deps.runOutput == nil {
		return nil, nil
	}
	args := []string{"show", "olivares", "-p", "LoadState", "-p", "PrivateDevices", "-p", "DeviceAllow", "-p", "BindPaths"}
	if o.mode == "user" {
		args = append([]string{"--user"}, args...)
	}
	ctx, cancel := context.WithTimeout(ctx, o.timeout)
	defer cancel()
	rc, body, err := deps.runOutput(ctx, "systemctl", args...)
	if err != nil || rc != 0 {
		return nil, nil
	}
	private, loaded := false, false
	var allowed, bound []string
	for _, line := range strings.Split(string(body), "\n") {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch key {
		case "LoadState":
			loaded = value == "loaded"
		case "PrivateDevices":
			private = value == "yes"
		case "DeviceAllow":
			// One line per device, "/dev/net/tun rw".
			device, access, _ := strings.Cut(value, " ")
			if strings.Contains(access, "r") && strings.Contains(access, "w") {
				allowed = append(allowed, device)
			}
		case "BindPaths":
			// One line per path, "-/dev/dri:/dev/dri:rbind".
			for _, bind := range strings.Fields(value) {
				source, rest, _ := strings.Cut(strings.TrimPrefix(bind, "-"), ":")
				destination, _, _ := strings.Cut(rest, ":")
				if destination == "" {
					destination = source
				}
				bound = append(bound, destination)
			}
		}
	}
	if !loaded || !private {
		return nil, nil
	}
	for _, node := range nodes {
		if !slices.ContainsFunc(bound, func(at string) bool { return node == at || strings.HasPrefix(node, strings.TrimSuffix(at, "/")+"/") }) {
			unbound = append(unbound, node)
		}
		if !slices.Contains(allowed, node) {
			denied = append(denied, node)
		}
	}
	return unbound, denied
}
