// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"strconv"
	"strings"

	"github.com/olivaresai/olivares/cmd/olivares/internal/termrender"
)

// parseSessionDeviceFlags reads each --device value,
// name=<name>[,node=/dev/...][,cdi=<vendor/class=device>] with node= and cdi= repeatable; an
// empty value contributes none, so `--device ""` withdraws them all. The engine validates the
// values themselves.
func parseSessionDeviceFlags(values []string) ([]map[string]any, error) {
	out := []map[string]any{}
	for _, value := range values {
		if strings.TrimSpace(value) == "" {
			continue
		}
		name := ""
		lists := map[string][]string{}
		for _, part := range strings.Split(value, ",") {
			key, val, ok := strings.Cut(strings.TrimSpace(part), "=")
			switch {
			case !ok || (key != "name" && key != "node" && key != "cdi"):
				return nil, sessionCLIUsage("--device takes name=<name>[,node=/dev/...][,cdi=<vendor/class=device>], not " + strconv.Quote(part))
			case val == "":
				return nil, sessionCLIUsage("--device has an empty " + key + "=; leave it out instead")
			case key == "name" && name != "":
				return nil, sessionCLIUsage("--device names name twice; repeat --device for another allowance")
			case key == "name":
				name = val
			default:
				lists[key] = append(lists[key], val)
			}
		}
		if name == "" {
			return nil, sessionCLIUsage("--device needs name=<name>")
		}
		if len(lists) == 0 {
			return nil, sessionCLIUsage("--device " + name + " needs a node=/dev/... or a cdi=<vendor/class=device>")
		}
		device := map[string]any{"name": name}
		if nodes := lists["node"]; len(nodes) > 0 {
			device["nodes"] = nodes
		}
		if cdi := lists["cdi"]; len(cdi) > 0 {
			device["cdi"] = cdi
		}
		out = append(out, device)
	}
	return out, nil
}

// sessionDeviceFields shows each declared device allowance; none when the profile declares none.
func sessionDeviceFields(rec map[string]any) []termrender.Field {
	var fields []termrender.Field
	raw, _ := rec["session_devices"].([]any)
	for _, item := range raw {
		device, _ := item.(map[string]any)
		var given []string
		for _, key := range []string{"nodes", "cdi"} {
			list, _ := device[key].([]any)
			for _, entry := range list {
				if s, ok := entry.(string); ok {
					given = append(given, s)
				}
			}
		}
		fields = append(fields, termrender.Field{Key: "device", Value: str(device, "name") + " (" + strings.Join(given, ", ") + ")"})
	}
	return fields
}
