// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// deviceProbeArg makes this test binary the confined program: it opens the device it is given,
// and sends /dev/net/tun an ioctl that needs no privilege and changes nothing.
const deviceProbeArg = "__device_probe"

// tunGetFeatures is TUNGETFEATURES of linux/if_tun.h.
const tunGetFeatures = 0x800454cf

func init() {
	if len(os.Args) != 3 || os.Args[1] != deviceProbeArg {
		return
	}
	fd, err := unix.Open(os.Args[2], unix.O_RDWR|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	switch {
	case errors.Is(err, unix.EACCES):
		fmt.Println("open=EACCES")
		os.Exit(0)
	case err != nil:
		fmt.Println("open=" + err.Error())
		os.Exit(0)
	}
	fmt.Println("open=ok")
	if os.Args[2] == "/dev/net/tun" {
		if _, err := unix.IoctlGetInt(fd, tunGetFeatures); err != nil {
			fmt.Println("ioctl=" + err.Error())
		} else {
			fmt.Println("ioctl=ok")
		}
	}
	os.Exit(0)
}

// openableDevice is a device node of this host that is not one every child is given and that this
// user can open unconfined: what a session gets EACCES on is then the confinement's work.
func openableDevice(t *testing.T) string {
	t.Helper()
	for _, node := range []string{"/dev/net/tun", "/dev/fuse"} {
		if fd, err := unix.Open(node, unix.O_RDWR|unix.O_NONBLOCK|unix.O_CLOEXEC, 0); err == nil {
			_ = unix.Close(fd)
			return node
		}
	}
	t.Skip("this host has neither /dev/net/tun nor /dev/fuse open to this user: device grants NOT RUN")
	return ""
}

// A child reaches a device only when its launch was granted it, with ioctl; the same device of a
// launch without the grant is refused with EACCES. Both ways a launch is built are held to it.
func TestAGrantedDeviceOpensAndAnyOtherLaunchIsRefusedIt(t *testing.T) {
	requireLandlock(t)
	node := openableDevice(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	folder := t.TempDir()
	probe := func(ctx context.Context, inFolder bool) string {
		t.Helper()
		p := Policy{ReadWrite: []string{folder}}
		cmd, state, err := Command(ctx, p, self, deviceProbeArg, node)
		if inFolder {
			held, oerr := OpenDirectory(folder)
			if oerr != nil {
				t.Fatal(oerr)
			}
			defer func() { _ = held.Close() }()
			cmd, state, err = CommandInFolder(ctx, p, false, held, nil, nil, nil, self, deviceProbeArg, node)
			if err == nil {
				out, _ := cmd.CombinedOutput()
				return string(out)
			}
		}
		if err != nil || state.Mode != ModeLandlock {
			t.Fatalf("state %v, err %v", state, err)
		}
		cmd.Dir = folder
		out, _ := cmd.CombinedOutput()
		return string(out)
	}
	for _, inFolder := range []bool{false, true} {
		if out := probe(context.Background(), inFolder); !strings.Contains(out, "open=EACCES") {
			t.Errorf("held folder %v: a launch without the grant reached %s: %q", inFolder, node, out)
		}
		out := probe(GrantDevices(context.Background(), node), inFolder)
		if !strings.Contains(out, "open=ok") || strings.Contains(out, "ioctl=") && !strings.Contains(out, "ioctl=ok") {
			t.Errorf("held folder %v: the granted device does not open with ioctl: %q", inFolder, out)
		}
	}
}

// Only a character device under /dev is a device: a file, a link, a directory or a name that is
// not there refuses the launch before anything starts.
func TestGrantDevicesRefusesWhatIsNotADevice(t *testing.T) {
	requireLandlock(t)
	folder := t.TempDir()
	file := filepath.Join(folder, "nvidia0")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, node := range []string{file, "/dev", "/dev/shm", "/dev/fd", "/dev/../etc/shadow", "/dev/olivares-no-such-device", "nvidia0"} {
		if err := CheckDeviceNode(node); err == nil {
			t.Errorf("%s passes as a device", node)
		}
		if cmd, _, err := Command(GrantDevices(context.Background(), node), Policy{ReadWrite: []string{folder}}, "true"); err == nil {
			t.Errorf("%s was granted: %v", node, cmd.Args)
		}
	}
	if err := CheckDeviceNode("/dev/null"); err != nil {
		t.Errorf("/dev/null is a character device: %v", err)
	}
}

// The helper reads the devices back as the launch named them, before the rest of its arguments.
func TestDeviceArgumentsRoundTrip(t *testing.T) {
	args := append([]string{"--require-truncate-protection", deviceArg, "/dev/nvidia0", deviceArg, "/dev/nvidiactl", ownTempArg, "src", "/tmp"},
		append(Policy{ReadWrite: []string{"/w"}}.encode(), "--", "/bin/true")...)
	required, devices, source, _, _, _, p, argv, err := decodeSessionArgs(args)
	if err != nil || !required || strings.Join(devices, " ") != "/dev/nvidia0 /dev/nvidiactl" || source != "src" || len(p.ReadWrite) != 1 || argv[0] != "/bin/true" {
		t.Fatalf("decoded %v %v %v %v %v %v", required, devices, source, p, argv, err)
	}
}
