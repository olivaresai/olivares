// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package egress

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

const seqpacketProbeEnv = "OLIVARES_TEST_SEQPACKET_PROBE"

// Rust's std::process::Command opens a connected AF_UNIX seqpacket pair before it forks a child,
// so under the session's socket filter every Rust program that starts another (uutils timeout,
// Ubuntu 26.04's default) failed with "Operation not permitted". The filter lets a tool open that
// pair; the pair reaches only its peer, never a pathname socket on the host; a datagram pair stays
// refused.
func TestTheSessionFilterLetsAToolOpenTheSeqpacketPairRustSpawnsWith(t *testing.T) {
	if path := os.Getenv(seqpacketProbeEnv); path != "" {
		os.Exit(seqpacketProbe(path))
	}
	dir, err := os.MkdirTemp("", "sp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "host.sock")
	host, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	ctx, cancel := context.WithTimeout(t.Context(), testHangBound)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestTheSessionFilterLetsAToolOpenTheSeqpacketPairRustSpawnsWith$")
	cmd.Env = append(os.Environ(), seqpacketProbeEnv+"="+path)
	// The session helper installs the filter as root of its own user namespace; so does the probe.
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}},
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("under the session filter: %v: %s", err, out)
	}
	if err := host.SetReadDeadline(time.Now()); err != nil {
		t.Fatal(err)
	}
	if n, _, err := host.ReadFromUnix(make([]byte, 64)); err == nil {
		t.Fatalf("the seqpacket pair reached the host's socket %s (%d bytes)", path, n)
	}
}

// seqpacketProbe runs under the session's socket filter and says what it met.
func seqpacketProbe(hostPath string) int {
	if err := restrictSockets(false); err != nil {
		fmt.Println("socket restrictions:", err)
		return 3
	}
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_SEQPACKET|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		fmt.Println("the seqpacket pair Rust spawns with:", err)
		return 4
	}
	// An address given on the pair is the host's socket; the message still goes to the peer.
	err = unix.Sendmsg(pair[0], []byte("peer"), nil, &unix.SockaddrUnix{Name: hostPath}, 0)
	switch {
	case err == nil:
		buf := make([]byte, 16)
		n, _, err := unix.Recvfrom(pair[1], buf, unix.MSG_DONTWAIT)
		if err != nil || string(buf[:n]) != "peer" {
			fmt.Printf("the peer did not get the message: %q %v\n", buf[:n], err)
			return 5
		}
	case !errors.Is(err, unix.EISCONN):
		fmt.Println("send on the pair:", err)
		return 5
	}
	if err := unix.Connect(pair[0], &unix.SockaddrUnix{Name: hostPath}); err == nil {
		fmt.Println("the pair connected to the host's socket")
		return 6
	}
	if _, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_DGRAM, 0); !errors.Is(err, unix.EPERM) {
		fmt.Println("a datagram pair was not refused:", err)
		return 7
	}
	return 0
}
