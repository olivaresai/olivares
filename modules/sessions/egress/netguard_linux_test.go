// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package egress

import (
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeInterfaces describes interfaces under a temporary /sys/class/net: each bridge with its ports,
// and each port's driver as ethtool would name it.
func fakeInterfaces(t *testing.T, bridges map[string][]string, drivers map[string]string, plain ...string) {
	t.Helper()
	root := t.TempDir()
	for bridge, ports := range bridges {
		if err := os.MkdirAll(filepath.Join(root, bridge, "bridge"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(root, bridge, "brif"), 0o755); err != nil {
			t.Fatal(err)
		}
		for _, port := range ports {
			if err := os.MkdirAll(filepath.Join(root, bridge, "brif", port), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, name := range plain {
		if err := os.MkdirAll(filepath.Join(root, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	savedSys, savedDriver := sysClassNet, portDriver
	sysClassNet = root
	portDriver = func(name string) (string, error) {
		if d, ok := drivers[name]; ok {
			return d, nil
		}
		return "", errors.New("no such device")
	}
	t.Cleanup(func() { sysClassNet, portDriver = savedSys, savedDriver })
}

// A container network is recognized positively. A bridge is one when every
// port is a veth or a tap (Docker, Podman, libvirt), or it has no port yet (a Docker network no
// container has joined), whatever its name; a bridge with any other port (a NIC, a bond, a VLAN,
// one beside a veth) is the organisation's LAN.
func TestOnlyABridgeOfVethsOrTapsIsAContainerNetwork(t *testing.T) {
	fakeInterfaces(t, map[string][]string{
		"acme-backend": {"veth1a2b3c", "veth4d5e6f"}, // a Compose network with a custom bridge name
		"vm-net":       {"vnet0"},                    // libvirt's taps
		"br-lan":       {"bond0"},                    // the LAN over a bond
		"br-vlan10":    {"eno1.10"},                  // the LAN over a VLAN
		"br0":          {"enp1s0"},                   // the LAN over a NIC
		"mixed":        {"veth7a8b9c", "enp2s0"},     // a container port beside the NIC: LAN
		"idle":         {},                           // no port yet (a Docker network before any container): container
	}, map[string]string{
		"veth1a2b3c": "veth", "veth4d5e6f": "veth", "veth7a8b9c": "veth", "vnet0": "tun",
		"bond0": "bonding", "eno1.10": "802.1Q VLAN Support", "enp1s0": "e1000e", "enp2s0": "igb",
	}, "eth0", "wlan0")
	got, err := containerBridges([]string{"acme-backend", "vm-net", "br-lan", "br-vlan10", "br0", "mixed", "idle", "eth0", "wlan0"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"acme-backend": true, "vm-net": true, "idle": true}
	if len(got) != len(want) {
		t.Fatalf("container bridges %v, want %v", got, want)
	}
	for name := range want {
		if !got[name] {
			t.Errorf("%s is a container bridge", name)
		}
	}
}

// What the kernel does not let be read refuses (fail closed): the interfaces' description, a
// bridge's ports, a port's driver; and a dial checked against such a server is refused, naming that.
// A bridge with no port is a container network on its own too.
func TestABridgeWithNoPortIsAContainerNetwork(t *testing.T) {
	fakeInterfaces(t, map[string][]string{"compose-fresh": {}}, nil)
	got, err := containerBridges([]string{"compose-fresh"})
	if err != nil {
		t.Fatal(err)
	}
	if !got["compose-fresh"] {
		t.Fatalf("a bridge with no port is not a container network: %v", got)
	}
}

func TestAnUnreadableKernelDescriptionRefuses(t *testing.T) {
	t.Run("no /sys/class/net", func(t *testing.T) {
		saved := sysClassNet
		sysClassNet = filepath.Join(t.TempDir(), "missing")
		defer func() { sysClassNet = saved }()
		if _, err := containerBridges([]string{"eth0"}); err == nil {
			t.Fatal("an unreadable /sys/class/net gave container bridges")
		}
		if _, err := hostNetworkGuard(); err == nil {
			t.Fatal("an unreadable /sys/class/net gave a guard")
		}
		err := dialControl(t, hostGuardSource(), netip.MustParseAddr("192.0.2.8"))
		if err == nil || !strings.Contains(err.Error(), refusedUnreadable) {
			t.Fatalf("a dial = %v, want the refusal naming %q", err, refusedUnreadable)
		}
	})
	t.Run("a bridge's ports", func(t *testing.T) {
		fakeInterfaces(t, map[string][]string{}, nil)
		if err := os.MkdirAll(filepath.Join(sysClassNet, "br-x", "bridge"), 0o755); err != nil {
			t.Fatal(err)
		}
		// brif is not a directory: its ports cannot be listed.
		if err := os.WriteFile(filepath.Join(sysClassNet, "br-x", "brif"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := containerBridges([]string{"br-x"}); err == nil {
			t.Fatal("a bridge whose ports cannot be listed was classed")
		}
	})
	t.Run("a port's driver", func(t *testing.T) {
		fakeInterfaces(t, map[string][]string{"br-y": {"mystery0"}}, map[string]string{})
		if _, err := containerBridges([]string{"br-y"}); err == nil {
			t.Fatal("a bridge whose port's driver cannot be read was classed")
		}
	})
}
