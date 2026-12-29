// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// The CLI declares a profile's device allowances, shows them, and withdraws them with an empty
// value; nothing else travels with them, and a malformed one never leaves.
func TestAgentProfileUpdateDeclaresDevices(t *testing.T) {
	withDevices := strings.TrimSuffix(profileJSON, "}") +
		`,"session_devices":[{"name":"gpu0","nodes":["/dev/nvidia0","/dev/nvidiactl"],"cdi":["nvidia.com/gpu=0"]}]}`
	p := newCreateProbe(t, http.StatusOK, withDevices)
	t.Setenv("HOME", t.TempDir())

	out, _, err := execRoot(t, profileArgs(p.URL, "update", "ppf-1",
		"--device", "name=gpu0,node=/dev/nvidia0,node=/dev/nvidiactl,cdi=nvidia.com/gpu=0")...)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	got := decodeCreateBody(t, p.lastBody())
	devices, _ := got["session_devices"].([]any)
	if len(got) != 1 || len(devices) != 1 {
		t.Fatalf("body = %v, want session_devices alone", got)
	}
	device, _ := devices[0].(map[string]any)
	nodes, _ := device["nodes"].([]any)
	cdi, _ := device["cdi"].([]any)
	if device["name"] != "gpu0" || len(nodes) != 2 || nodes[1] != "/dev/nvidiactl" || len(cdi) != 1 || cdi[0] != "nvidia.com/gpu=0" {
		t.Fatalf("session_devices = %v", devices)
	}
	if !strings.Contains(out, "gpu0 (/dev/nvidia0, /dev/nvidiactl, nvidia.com/gpu=0)") {
		t.Fatalf("the printed record must show the devices, got %q", out)
	}

	if _, _, err := execRoot(t, profileArgs(p.URL, "update", "ppf-1", "--device", "")...); err != nil {
		t.Fatalf("withdraw: %v", err)
	}
	if list, ok := decodeCreateBody(t, p.lastBody())["session_devices"].([]any); !ok || len(list) != 0 {
		t.Fatal("an empty value must send an EMPTY session_devices list")
	}

	calls := p.calls.Load()
	for _, bad := range []string{"gpu0", "node=/dev/nvidia0", "name=gpu0", "name=gpu0,node=", "name=a,name=b,node=/dev/nvidia0", "name=gpu0,path=/dev/nvidia0"} {
		if _, _, err := execRoot(t, profileArgs(p.URL, "update", "ppf-1", "--device", bad)...); exitcode.From(err) != exitcode.Usage {
			t.Errorf("--device %q = %v, want a usage error", bad, err)
		}
	}
	if p.calls.Load() != calls {
		t.Fatal("a malformed device reached the server")
	}
}
