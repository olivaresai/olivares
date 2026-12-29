// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package agenttoolsapi

import (
	"bufio"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type procSelfNetTCPRow struct {
	localIP   netip.Addr
	localPort uint16
	remIP     netip.Addr
	remPort   uint16
	state     uint8
	uid       uint32
	inode     uint64
	inodeText string
	ipv6      bool
}

// readProcSelfNetTCP reads the engine's own /proc/self/net/tcp and /proc/self/net/tcp6
// tables (never the /proc/net symlink, which SELinux restricts). A missing tcp6 file is
// ignored when IPv6 is disabled; every other open or read error is returned.
func readProcSelfNetTCP(procfs string) ([]procSelfNetTCPRow, error) {
	return readProcNetTCP(procfs, "self")
}

// readProcNetTCP reads the TCP tables of the network that process (a pid, or "self") is in.
func readProcNetTCP(procfs, process string) ([]procSelfNetTCPRow, error) {
	var rows []procSelfNetTCPRow
	for _, table := range []string{"tcp", "tcp6"} {
		f, err := os.Open(filepath.Join(procfs, process, "net", table))
		if err != nil {
			if table == "tcp6" && os.IsNotExist(err) {
				continue // IPv6 is disabled on this host
			}
			return nil, err
		}
		isV6 := table == "tcp6"
		lines := bufio.NewScanner(f)
		lines.Scan() // header
		for lines.Scan() {
			// sl local rem st queues tr retrnsmt uid timeout inode
			fields := strings.Fields(lines.Text())
			if len(fields) < 10 {
				continue
			}
			localIP, localPort, ok1 := procNetAddrPort(fields[1])
			remIP, remPort, ok2 := procNetAddrPort(fields[2])
			stVal, errSt := strconv.ParseUint(fields[3], 16, 8)
			uidVal, errUID := strconv.ParseUint(fields[7], 10, 32)
			inodeVal, errInode := strconv.ParseUint(fields[9], 10, 64)
			if !ok1 || !ok2 || errSt != nil || errUID != nil || errInode != nil {
				continue
			}
			rows = append(rows, procSelfNetTCPRow{
				localIP:   localIP,
				localPort: localPort,
				remIP:     remIP,
				remPort:   remPort,
				state:     uint8(stVal),
				uid:       uint32(uidVal),
				inode:     inodeVal,
				inodeText: fields[9],
				ipv6:      isV6,
			})
		}
		err = lines.Err()
		_ = f.Close()
		if err != nil {
			return nil, err
		}
	}
	return rows, nil
}

// ollamaListenerHeldBy confirms that the socket listening on addr in the engine's own
// network is one that process pid holds open. A 200 on the loopback port alone may come
// from any local process that bound it first: the appliance policy lets every installed
// tool bind the model runtime ports.
func ollamaListenerHeldBy(pid int, addr string) error {
	return listenerHeldBy("/proc", pid, addr)
}

// listenerHeldBy is ollamaListenerHeldBy over procfs. Every listener that can take a
// connection to addr (its own address or the wildcard, on its port) must be one of
// pid's sockets, and there must be one.
func listenerHeldBy(procfs string, pid int, addr string) error {
	host, portText, err := net.SplitHostPort(addr)
	wantIP, aerr := netip.ParseAddr(host)
	port, perr := strconv.ParseUint(portText, 10, 16)
	if err != nil || perr != nil || aerr != nil {
		return fmt.Errorf("%s is not an IP address and port", addr)
	}
	wantIP = wantIP.Unmap()
	held := map[string]bool{}
	dir := filepath.Join(procfs, strconv.Itoa(pid), "fd")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return errors.New("the started Ollama's open sockets could not be read: " + err.Error())
	}
	var unread error
	for _, e := range entries {
		target, err := os.Readlink(filepath.Join(dir, e.Name()))
		if err != nil {
			if unread == nil && !os.IsNotExist(err) { // a descriptor closed since ReadDir is not hidden
				unread = err
			}
			continue
		}
		if inode, ok := strings.CutPrefix(target, "socket:["); ok {
			held[strings.TrimSuffix(inode, "]")] = true
		}
	}
	if len(held) == 0 && unread != nil {
		return errors.New("the started Ollama's descriptors could not be read: " + unread.Error())
	}
	rows, err := readProcSelfNetTCP(procfs)
	if err != nil {
		return errors.New("the engine's listening sockets could not be read: " + err.Error())
	}
	found := false
	for _, r := range rows {
		if r.state != 0x0A || uint64(r.localPort) != port {
			continue
		}
		ip := r.localIP.Unmap()
		if ip != wantIP && !ip.IsUnspecified() {
			continue
		}
		if !held[r.inodeText] {
			return fmt.Errorf("another process listens on %s", addr)
		}
		found = true
	}
	if !found {
		return fmt.Errorf("the started Ollama does not listen on %s", addr)
	}
	return nil
}

// procNetAddrPort decodes a /proc/self/net/tcp{,6} address: hex, each 32-bit word in
// host order, then the port.
func procNetAddrPort(field string) (netip.Addr, uint16, bool) {
	hexIP, hexPort, ok := strings.Cut(field, ":")
	raw, err := hex.DecodeString(hexIP)
	port, perr := strconv.ParseUint(hexPort, 16, 16)
	if !ok || err != nil || perr != nil || (len(raw) != 4 && len(raw) != 16) {
		return netip.Addr{}, 0, false
	}
	ip := make([]byte, len(raw))
	for i := 0; i < len(raw); i += 4 {
		binary.NativeEndian.PutUint32(ip[i:], binary.BigEndian.Uint32(raw[i:]))
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return netip.Addr{}, 0, false
	}
	return addr, uint16(port), true
}
