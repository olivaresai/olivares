// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// processStart is when pid started, in clock ticks after boot, if it is a live process.
func processStart(pid int) (uint64, bool) {
	start, zombie, gone, err := procStart(pid)
	return start, err == nil && !gone && !zombie && start > 0
}

// connectionFromRun answers whether the client end of a TCP connection to this engine from this
// host (client; server is the engine's end) is held by one of the run's own processes: those
// the kernel lists below the run's first process root (started at start), or, for a container
// run, the members of the container's own control group (group, its directory in cgroupfs). The
// kernel's socket table names the client socket by the two addresses of the connection; each
// process's descriptors name the sockets it holds. No other process of the host is read: the
// cost follows the run's own processes, and no other domain's /proc entry is touched.
func connectionFromRun(client, server netip.AddrPort, root int, start uint64, group string) error {
	return connectionFrom("/proc", client, server, root, start, group)
}

func connectionFrom(procfs string, client, server netip.AddrPort, root int, start uint64, group string) error {
	inode, err := clientSocketInode(procfs, client, server)
	if err != nil {
		return err
	}
	if startTime(procfs, root) == start {
		for _, pid := range runProcesses(procfs, root) {
			if holdsSocket(procfs, pid, inode) {
				return nil
			}
		}
	} else if group == "" {
		return errors.New("its session's first process has ended")
	}
	if group != "" {
		for _, pid := range groupMembers(group) {
			if holdsSocket(procfs, pid, inode) {
				return nil
			}
		}
	}
	return errors.New("the connection is not held by a process of its session")
}

// maxRunProcesses bounds the processes of one run the binding reads.
const maxRunProcesses = 4096

// maxGroupProcsBytes bounds the read of a group's cgroup.procs: maxRunProcesses pids, and more.
const maxGroupProcsBytes = 1 << 20

// runProcesses are root and the processes the kernel lists below it, child by child: each task
// of a process names the children it started (/proc/<pid>/task/<tid>/children). A process the
// session left running when its parent ended is reparented to the session guard, a subreaper,
// so it stays below root. Only the run's own processes are read, never the rest of the host.
func runProcesses(procfs string, root int) []int {
	seen := map[int]bool{root: true}
	pids := []int{root}
	for i := 0; i < len(pids) && len(pids) < maxRunProcesses; i++ {
		dir := filepath.Join(procfs, strconv.Itoa(pids[i]), "task")
		tasks, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, task := range tasks {
			raw, err := os.ReadFile(filepath.Join(dir, task.Name(), "children"))
			if err != nil {
				continue
			}
			for _, field := range strings.Fields(string(raw)) {
				if pid, err := strconv.Atoi(field); err == nil && pid > 1 && !seen[pid] {
					seen[pid] = true
					pids = append(pids, pid)
				}
			}
		}
	}
	return pids
}

// groupMembers are the processes in the control group whose cgroupfs directory is dir
// (cgroup.procs): one read, whatever the host runs. The file is opened and read, never
// stat'ed: os.ReadFile asks the size with fstat, which SELinux checks as getattr, and on the
// Server appliance the engine holds open and read on control group files only (GORT-34).
func groupMembers(dir string) []int {
	f, err := os.Open(filepath.Join(dir, "cgroup.procs"))
	if err != nil {
		return nil
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxGroupProcsBytes))
	if err != nil {
		return nil
	}
	var pids []int
	for _, field := range strings.Fields(string(raw)) {
		if pid, err := strconv.Atoi(field); err == nil && pid > 1 && len(pids) < maxRunProcesses {
			pids = append(pids, pid)
		}
	}
	return pids
}

// cgroupDirOf is the cgroupfs directory, under root, of the control group a /proc/<pid>/cgroup
// text names: the unified hierarchy's (cgroup v2), else the pids controller's (cgroup v1).
func cgroupDirOf(root, cgroups string) (string, error) {
	var v1 string
	for _, line := range strings.Split(cgroups, "\n") {
		parts := strings.SplitN(line, ":", 3)
		if len(parts) != 3 || !strings.HasPrefix(parts[2], "/") {
			continue
		}
		if parts[0] == "0" && parts[1] == "" {
			return filepath.Join(root, parts[2]), nil
		}
		for _, controller := range strings.Split(parts[1], ",") {
			if controller == "pids" {
				v1 = filepath.Join(root, "pids", parts[2])
			}
		}
	}
	if v1 == "" {
		return "", errors.New("the process names no control group of its own")
	}
	return v1, nil
}

// clientSocketInode is the inode of the socket whose local address is client and whose peer is
// server, from the kernel's TCP tables of this network namespace. The tables are read through
// self/net, the engine's own process directory, and never through the /proc/net link: on the
// Server appliance the link has the base policy's proc_net_t, a type the engine holds no link
// read of, while the engine's own process files carry its own domain.
func clientSocketInode(procfs string, client, server netip.AddrPort) (string, error) {
	for _, table := range []string{"tcp", "tcp6"} {
		f, err := os.Open(filepath.Join(procfs, "self", "net", table))
		if err != nil {
			continue
		}
		lines := bufio.NewScanner(f)
		lines.Scan() // the header
		for lines.Scan() {
			fields := strings.Fields(lines.Text())
			if len(fields) < 10 || fields[9] == "0" {
				continue
			}
			from, ok1 := socketAddress(fields[1])
			to, ok2 := socketAddress(fields[2])
			if ok1 && ok2 && sameEndpoint(from, client) && sameEndpoint(to, server) {
				_ = f.Close()
				return fields[9], nil
			}
		}
		_ = f.Close()
	}
	return "", errors.New("its connection is not in this host's socket table")
}

// socketAddress decodes an address of /proc/self/net/tcp{,6}: the address in hexadecimal, each
// 32-bit word in host order, a colon and the port in hexadecimal.
func socketAddress(field string) (netip.AddrPort, bool) {
	hexIP, hexPort, ok := strings.Cut(field, ":")
	raw, err := hex.DecodeString(hexIP)
	port, perr := strconv.ParseUint(hexPort, 16, 16)
	if !ok || err != nil || perr != nil || (len(raw) != 4 && len(raw) != 16) {
		return netip.AddrPort{}, false
	}
	ip := make([]byte, len(raw))
	for i := 0; i < len(raw); i += 4 {
		binary.NativeEndian.PutUint32(ip[i:], binary.BigEndian.Uint32(raw[i:]))
	}
	addr, ok := netip.AddrFromSlice(ip)
	return netip.AddrPortFrom(addr, uint16(port)), ok
}

func sameEndpoint(a, b netip.AddrPort) bool {
	return a.Port() == b.Port() && a.Addr().Unmap() == b.Addr().Unmap()
}

// holdsSocket reports whether process pid holds a descriptor of the socket inode.
func holdsSocket(procfs string, pid int, inode string) bool {
	dir := filepath.Join(procfs, strconv.Itoa(pid), "fd")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	want := "socket:[" + inode + "]"
	for _, e := range entries {
		if target, err := os.Readlink(filepath.Join(dir, e.Name())); err == nil && target == want {
			return true
		}
	}
	return false
}

// containerGroupTimeout bounds the runtime's answer to the container's pid.
const containerGroupTimeout = 10 * time.Second

// containerGroupOf is the cgroupfs directory of the control group of the container the runtime at
// path runs as name: the group of the process the runtime reports as the container's first
// (inspect, {{.State.Pid}}, which podman and Docker answer alike), read from its
// /proc/<pid>/cgroup. The run's origin calls it once, at the first request it needs it for.
func containerGroupOf(runtime, name string, clientEnv []string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), containerGroupTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, runtime, "inspect", "--format", "{{.State.Pid}}", name) // #nosec G204 -- the runtime the engine launched the container with, and the name it gave it
	if len(clientEnv) > 0 {
		cmd.Env = clientEnv
	} else {
		cmd.Env = containerClientEnviron()
	}
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("the runtime did not report the container's process: %w", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || pid <= 1 {
		return "", errors.New("the runtime reported no process for the container")
	}
	raw, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "cgroup"))
	if err != nil {
		return "", err
	}
	return cgroupDirOf("/sys/fs/cgroup", string(raw))
}
