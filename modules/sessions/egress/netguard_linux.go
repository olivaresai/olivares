// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package egress

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// sysClassNet is where the kernel describes each network interface; a variable for tests.
var sysClassNet = "/sys/class/net"

// portDriver names the kernel driver of a network interface (ethtool): "veth", "tun" for a tap,
// "bonding", "802.1Q VLAN Support", a NIC's own. A variable for tests.
var portDriver = func(name string) (string, error) {
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return "", err
	}
	defer unix.Close(fd)
	info, err := unix.IoctlGetEthtoolDrvinfo(fd, name)
	if err != nil {
		return "", err
	}
	return unix.ByteSliceToString(info.Driver[:]), nil
}

// containerPortDrivers are the drivers of the ports Docker, Podman and libvirt join to their bridges.
var containerPortDrivers = map[string]bool{"veth": true, "tun": true}

// containerBridges are the interfaces among names that are container or virtual-machine bridges,
// recognized positively by what they are, whatever their names: a kernel bridge
// (sysClassNet/<name>/bridge) whose ports are all veths or taps, or that has none yet (a Docker
// network no container has joined: it carries no LAN traffic, and its own address is refused as
// the server's own anyway). A bridge with any other port (a NIC, a bond, a VLAN) is the
// organisation's LAN.
// What the kernel does not let be read is an error: the guard is never built from part of the
// server (fail closed).
func containerBridges(names []string) (map[string]bool, error) {
	if _, err := os.ReadDir(sysClassNet); err != nil {
		return nil, fmt.Errorf("the interfaces' kernel description: %w", err)
	}
	out := map[string]bool{}
	for _, name := range names {
		info, err := os.Stat(filepath.Join(sysClassNet, name, "bridge"))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("interface %s: %w", name, err)
		}
		if !info.IsDir() {
			continue
		}
		ports, err := os.ReadDir(filepath.Join(sysClassNet, name, "brif"))
		if err != nil {
			return nil, fmt.Errorf("bridge %s ports: %w", name, err)
		}
		container := true
		for _, port := range ports {
			driver, err := portDriver(port.Name())
			if err != nil {
				return nil, fmt.Errorf("bridge %s port %s: %w", name, port.Name(), err)
			}
			if !containerPortDrivers[driver] {
				container = false
			}
		}
		if container {
			out[name] = true
		}
	}
	return out, nil
}
