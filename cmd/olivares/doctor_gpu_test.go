// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/modules/sessions"
)

// doctor lists the devices an allowance can name, says that no session gets one by itself, and
// gives the lines that let the installed service see a device its unit hides.
func TestDoctorGPUDevices(t *testing.T) {
	nvidia := []string{"/dev/nvidia0", "/dev/nvidiactl"}
	const hides = "LoadState=loaded\nPrivateDevices=yes\nDeviceAllow=/dev/net/tun rw\n"
	for _, c := range []struct {
		name   string
		goos   string
		init   string
		found  sessions.HostDevices
		unit   string
		status string
		detail []string
		fix    []string
		notFix string
	}{
		{name: "no device is a healthy host", found: sessions.HostDevices{}, unit: hides, status: "pass", detail: []string{"no GPU or accelerator"}},
		{name: "another system", goos: "darwin", found: sessions.HostDevices{Nodes: nvidia}, status: "not_applicable", detail: []string{"Linux only"}},
		{name: "devices the service sees", found: sessions.HostDevices{Nodes: nvidia, CDI: []string{"nvidia.com/gpu=0"}}, unit: "LoadState=loaded\nPrivateDevices=no\n",
			status: "pass", detail: []string{"/dev/nvidia0, /dev/nvidiactl", "nvidia.com/gpu=0", "--device"}},
		{name: "no container name", found: sessions.HostDevices{Nodes: nvidia}, unit: "LoadState=not-found\n", status: "pass", detail: []string{"no container device name"}},
		{name: "devices the unit hides", found: sessions.HostDevices{Nodes: nvidia}, unit: hides, status: "pass", detail: []string{"does not see /dev/nvidia0, /dev/nvidiactl"},
			fix: []string{"BindPaths=-/dev/nvidia0 -/dev/nvidiactl", "DeviceAllow=/dev/nvidia0 rw", "DeviceAllow=/dev/nvidiactl rw", "systemctl restart olivares"}},
		{name: "one of them is put back already", found: sessions.HostDevices{Nodes: nvidia}, unit: hides + "DeviceAllow=/dev/nvidia0 rw\nBindPaths=-/dev/nvidia0:/dev/nvidia0:rbind\n", status: "pass",
			detail: []string{"does not see /dev/nvidiactl"}, fix: []string{"BindPaths=-/dev/nvidiactl", "DeviceAllow=/dev/nvidiactl rw"}, notFix: "nvidia0"},
		{name: "all of them are put back", found: sessions.HostDevices{Nodes: []string{"/dev/dri/renderD128", "/dev/nvidia0"}}, status: "pass", detail: []string{"/dev/nvidia0"},
			unit: hides + "DeviceAllow=/dev/nvidia0 rwm\nDeviceAllow=/dev/dri/renderD128 rw\nBindPaths=/dev/nvidia0:/dev/nvidia0:rbind\nBindPaths=-/dev/dri:/dev/dri:rbind\n"},
		{name: "one that may only be read", found: sessions.HostDevices{Nodes: nvidia[:1]}, unit: hides + "DeviceAllow=/dev/nvidia0 r\nBindPaths=/dev/nvidia0:/dev/nvidia0:rbind\n", status: "pass",
			detail: []string{"does not see /dev/nvidia0"}, fix: []string{"DeviceAllow=/dev/nvidia0 rw"}, notFix: "BindPaths"},
		{name: "one that is allowed and not there", found: sessions.HostDevices{Nodes: nvidia[:1]}, unit: hides + "DeviceAllow=/dev/nvidia0 rw\n", status: "pass",
			detail: []string{"does not see /dev/nvidia0"}, fix: []string{"BindPaths=-/dev/nvidia0"}, notFix: "DeviceAllow"},
		{name: "a host without systemd", init: "openrc", found: sessions.HostDevices{Nodes: nvidia}, unit: hides, status: "pass", detail: []string{"/dev/nvidia0"}},
		{name: "a specification that does not read", found: sessions.HostDevices{UnreadableCDI: []string{"/etc/cdi/nvidia.yaml"}}, unit: hides, status: "warn",
			detail: []string{"/etc/cdi/nvidia.yaml"}, fix: []string{"CDI"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			deps := doctorDeps{goos: "linux", runOutput: func(_ context.Context, name string, args ...string) (int, []byte, error) {
				if name != "systemctl" || args[0] != "show" {
					t.Errorf("doctor ran %s %v", name, args)
				}
				return 0, []byte(c.unit), nil
			}}
			if c.goos != "" {
				deps.goos = c.goos
			}
			o := doctorOptions{mode: "system", init: "systemd", timeout: time.Minute}
			if c.init != "" {
				o.init = c.init
			}
			got := doctorGPUDevices(context.Background(), deps, o, c.found)
			if got.Name != "gpu-devices" || got.Required || got.Status != c.status {
				t.Fatalf("got %+v, want an optional %s", got, c.status)
			}
			for _, want := range c.detail {
				if !strings.Contains(got.Detail, want) {
					t.Errorf("detail %q does not say %q", got.Detail, want)
				}
			}
			for _, want := range c.fix {
				if !strings.Contains(got.Remediation, want) {
					t.Errorf("remediation %q does not say %q", got.Remediation, want)
				}
			}
			if (len(c.fix) == 0) != (got.Remediation == "") || c.notFix != "" && strings.Contains(got.Remediation, c.notFix) {
				t.Errorf("remediation = %q", got.Remediation)
			}
		})
	}
}
