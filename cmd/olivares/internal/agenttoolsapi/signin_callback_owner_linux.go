// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package agenttoolsapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/olivaresai/olivares/modules/sessions"
)

const (
	maxSignInTreePIDs          = 4096
	verifyPeerOwnedDeadline    = 3 * time.Second
	verifyPeerSameUIDGraceTime = 100 * time.Millisecond
)

var (
	errSignInCallbackListenerMissing  = errors.New("sign-in child is not listening on the pinned loopback callback port")
	errSignInCallbackListenerMismatch = errors.New("loopback callback peer does not belong to the sign-in child")
	errLoopbackCallbackRedirect       = errors.New("loopback callback redirect refused")
)

type signInCallbackOwner struct {
	pid       int
	startTime uint64
	// network is the login's own network, where its callback listener is; nil when it keeps this
	// server's (sessions.WallToolChild).
	network *sessions.ToolChildNetwork
}

// netProcess is the process whose TCP tables hold the login's listener: the login itself in a
// network of its own, any process of this server's network otherwise.
func (o signInCallbackOwner) netProcess() string {
	if o.network != nil {
		return strconv.Itoa(o.pid)
	}
	return "self"
}

type procStatInfo struct {
	state     byte
	startTime uint64
}

type ownedDialTarget struct {
	network string
	addr    string
	urlHost string
}

func captureSignInCallbackOwner(pid int) signInCallbackOwner {
	if pid <= 0 {
		return signInCallbackOwner{}
	}
	st, ok := readProcStatIn("/proc", pid)
	if !ok {
		return signInCallbackOwner{pid: pid}
	}
	return signInCallbackOwner{
		pid:       pid,
		startTime: st.startTime,
	}
}

func readProcStatIn(procfs string, pid int) (procStatInfo, bool) {
	raw, err := os.ReadFile(filepath.Join(procfs, strconv.Itoa(pid), "stat"))
	if err != nil {
		return procStatInfo{}, false
	}
	return parseProcStat(raw)
}

func parseProcStat(raw []byte) (procStatInfo, bool) {
	s := string(raw)
	closeParen := strings.LastIndexByte(s, ')')
	if closeParen < 0 || closeParen+2 >= len(s) {
		return procStatInfo{}, false
	}
	fields := strings.Fields(s[closeParen+1:])
	// After ") ", field 0 is state (stat field 3) and field 19 is starttime (stat field 22).
	if len(fields) < 20 || len(fields[0]) == 0 {
		return procStatInfo{}, false
	}
	startTime, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil || startTime == 0 {
		return procStatInfo{}, false
	}
	return procStatInfo{
		state:     fields[0][0],
		startTime: startTime,
	}, true
}

// collectChildTreePIDsIn returns the live sign-in child and the descendants listed
// beneath it through /proc/<pid>/task/<tid>/children. Only the child's own process
// tree is read — never unrelated /proc/<pid> entries of other domains.
func collectChildTreePIDsIn(procfs string, owner signInCallbackOwner) ([]int, error) {
	if owner.pid <= 0 || owner.startTime == 0 {
		return nil, errSignInCallbackListenerMissing
	}
	rootStat, ok := readProcStatIn(procfs, owner.pid)
	if !ok || rootStat.startTime != owner.startTime || rootStat.state == 'Z' {
		return nil, errSignInCallbackListenerMissing
	}

	seen := map[int]bool{owner.pid: true}
	pids := []int{owner.pid}
	for i := 0; i < len(pids) && len(pids) < maxSignInTreePIDs; i++ {
		taskDir := filepath.Join(procfs, strconv.Itoa(pids[i]), "task")
		tasks, err := os.ReadDir(taskDir)
		if err != nil {
			continue
		}
		for _, task := range tasks {
			raw, err := os.ReadFile(filepath.Join(taskDir, task.Name(), "children"))
			if err != nil {
				continue
			}
			for _, field := range strings.Fields(string(raw)) {
				pid, perr := strconv.Atoi(field)
				if perr != nil || pid <= 1 || seen[pid] {
					continue
				}
				seen[pid] = true
				pids = append(pids, pid)
				if len(pids) >= maxSignInTreePIDs {
					break
				}
			}
			if len(pids) >= maxSignInTreePIDs {
				break
			}
		}
	}
	return pids, nil
}

func collectOwnedSocketInodesIn(procfs string, owner signInCallbackOwner) (map[uint64]struct{}, error) {
	pids, err := collectChildTreePIDsIn(procfs, owner)
	if err != nil {
		return nil, err
	}
	inodes := make(map[uint64]struct{}, 16)
	var unread error
	for _, pid := range pids {
		fdDir := filepath.Join(procfs, strconv.Itoa(pid), "fd")
		entries, err := os.ReadDir(fdDir)
		if err != nil {
			if unread == nil && !os.IsNotExist(err) {
				unread = err
			}
			continue
		}
		for _, entry := range entries {
			target, err := os.Readlink(filepath.Join(fdDir, entry.Name()))
			if err != nil {
				if unread == nil && !os.IsNotExist(err) {
					unread = err
				}
				continue
			}
			inodeStr, ok := strings.CutPrefix(target, "socket:[")
			if !ok || !strings.HasSuffix(inodeStr, "]") {
				continue
			}
			inode, err := strconv.ParseUint(strings.TrimSuffix(inodeStr, "]"), 10, 64)
			if err == nil && inode != 0 {
				inodes[inode] = struct{}{}
			}
		}
	}
	if len(inodes) == 0 && unread != nil {
		return nil, fmt.Errorf("read sign-in child socket descriptors: %w", unread)
	}
	return inodes, nil
}

func findOwnedLoopbackTargetsIn(procfs string, owner signInCallbackOwner, pinnedHost string, pinnedPort int) ([]ownedDialTarget, error) {
	inodes, err := collectOwnedSocketInodesIn(procfs, owner)
	if err != nil {
		if !errors.Is(err, errSignInCallbackListenerMissing) {
			slog.Warn("sign-in callback: could not read child socket descriptors", "pid", owner.pid, "err", err)
		}
		return nil, err
	}
	if len(inodes) == 0 {
		return nil, errSignInCallbackListenerMissing
	}

	rows, err := readProcNetTCP(procfs, owner.netProcess())
	if err != nil {
		slog.Warn("sign-in callback: could not read the login's TCP tables", "process", owner.netProcess(), "err", err)
		return nil, fmt.Errorf("read /proc/%s/net TCP tables: %w", owner.netProcess(), err)
	}

	portU16 := uint16(pinnedPort)
	portStr := strconv.Itoa(pinnedPort)
	v4Loop := netip.MustParseAddr("127.0.0.1")
	v4Any := netip.MustParseAddr("0.0.0.0")
	v6Loop := netip.MustParseAddr("::1")
	v6Any := netip.MustParseAddr("::")

	hasV4 := false
	hasV6 := false
	hasV6Wildcard := false

	for _, r := range rows {
		if r.state != 0x0A || r.localPort != portU16 {
			continue
		}
		if _, owned := inodes[r.inode]; !owned {
			continue
		}
		if !r.ipv6 {
			if r.localIP == v4Loop || r.localIP == v4Any {
				hasV4 = true
			}
			continue
		}
		unmapped := r.localIP.Unmap()
		switch {
		case unmapped == v4Loop:
			hasV4 = true
		case r.localIP == v6Loop:
			hasV6 = true
		case r.localIP == v6Any:
			hasV6 = true
			hasV6Wildcard = true
		}
	}

	var targets []ownedDialTarget
	switch pinnedHost {
	case "::1":
		if hasV6 {
			targets = append(targets, ownedDialTarget{"tcp6", net.JoinHostPort("::1", portStr), "[::1]:" + portStr})
		}
	case "localhost":
		if hasV4 {
			targets = append(targets, ownedDialTarget{"tcp4", net.JoinHostPort("127.0.0.1", portStr), "localhost:" + portStr})
		}
		if hasV6 {
			targets = append(targets, ownedDialTarget{"tcp6", net.JoinHostPort("::1", portStr), "localhost:" + portStr})
		}
	default: // "127.0.0.1"
		if hasV4 || hasV6Wildcard {
			targets = append(targets, ownedDialTarget{"tcp4", net.JoinHostPort("127.0.0.1", portStr), "127.0.0.1:" + portStr})
		}
	}
	if len(targets) == 0 {
		return nil, errSignInCallbackListenerMissing
	}
	return targets, nil
}

// verifyEstablishedPeerOwned confirms after the TCP handshake (before any HTTP bytes
// are written) that the server-side ESTABLISHED socket inode belongs to the live sign-in
// child tree. While the connection is queued before accept() (inode 0) it keeps checking
// up to verifyPeerOwnedDeadline (~3 s) so an honest slow child is not refused; a foreign
// peer (different UID immediately, or same-UID inode that remains unowned past the brief
// fd-install window) is refused without sending any bytes.
func verifyEstablishedPeerOwned(ctx context.Context, owner signInCallbackOwner, conn net.Conn) error {
	return verifyEstablishedPeerOwnedIn(ctx, "/proc", owner, conn)
}

func verifyEstablishedPeerOwnedIn(ctx context.Context, procfs string, owner signInCallbackOwner, conn net.Conn) error {
	localTCP, ok1 := conn.LocalAddr().(*net.TCPAddr)
	remoteTCP, ok2 := conn.RemoteAddr().(*net.TCPAddr)
	if !ok1 || !ok2 {
		return errSignInCallbackListenerMismatch
	}
	localIP, ok1 := netip.AddrFromSlice(localTCP.IP)
	remoteIP, ok2 := netip.AddrFromSlice(remoteTCP.IP)
	if !ok1 || !ok2 {
		return errSignInCallbackListenerMismatch
	}
	localIP = localIP.Unmap()
	remoteIP = remoteIP.Unmap()
	localPort := uint16(localTCP.Port)
	remotePort := uint16(remoteTCP.Port)
	ownUID := uint32(os.Geteuid())

	deadline := time.Now().Add(verifyPeerOwnedDeadline)
	var firstUnownedSeen time.Time
	var seenUnownedInode uint64
	for {
		rows, err := readProcSelfNetTCP(procfs)
		if err != nil {
			slog.Warn("sign-in callback: could not read /proc/self/net TCP tables after connect", "err", err)
			return fmt.Errorf("read /proc/self/net TCP tables: %w", err)
		}
		var matched bool
		var peerInode uint64
		var peerUID uint32
		for _, r := range rows {
			if r.state != 0x01 {
				continue
			}
			if r.localIP.Unmap() == remoteIP && r.localPort == remotePort &&
				r.remIP.Unmap() == localIP && r.remPort == localPort {
				matched = true
				peerInode = r.inode
				peerUID = r.uid
				break
			}
		}
		if matched && peerInode != 0 {
			if peerUID != ownUID {
				return errSignInCallbackListenerMismatch
			}
			inodes, ierr := collectOwnedSocketInodesIn(procfs, owner)
			if ierr != nil {
				if errors.Is(ierr, errSignInCallbackListenerMissing) {
					return errSignInCallbackListenerMismatch
				}
				slog.Warn("sign-in callback: could not read child socket descriptors after connect", "pid", owner.pid, "err", ierr)
				return ierr
			}
			if _, owned := inodes[peerInode]; owned {
				return nil
			}
			// Allow a brief grace window for the kernel's sock_graft -> fd_install
			// step during accept(), then refuse a foreign same-UID socket promptly.
			now := time.Now()
			if seenUnownedInode != peerInode {
				seenUnownedInode = peerInode
				firstUnownedSeen = now
			} else if now.Sub(firstUnownedSeen) >= verifyPeerSameUIDGraceTime {
				return errSignInCallbackListenerMismatch
			}
		}
		if time.Now().After(deadline) {
			return errSignInCallbackListenerMismatch
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
}

// deliverOwnedLoopbackCallback is the shared loopback callback relay for tool sign-ins.
// On Linux it resolves the listening socket owned by the sign-in child's process tree,
// dials only that exact address/family, re-verifies the accepted peer's socket owner
// before writing any HTTP bytes, and never follows redirects. A login in a network of its own is
// dialed inside it, where no process but its own can hold the port.
// accepted is true only when the verified child responded with 2xx or an unfollowed 3xx.
func deliverOwnedLoopbackCallback(ctx context.Context, owner signInCallbackOwner, pinnedHost string, pinnedPort int, pinnedPath, code, state string) (bool, error) {
	if pinnedPort < 1024 || pinnedPort > 65535 {
		return false, errors.New("invalid callback port")
	}
	if pinnedPath == "" {
		pinnedPath = "/"
	}
	targets, err := findOwnedLoopbackTargetsIn("/proc", owner, pinnedHost, pinnedPort)
	if err != nil {
		return false, err
	}
	dialer := &net.Dialer{Timeout: 3 * time.Second}
	tr := &http.Transport{
		Proxy:             nil,
		DisableKeepAlives: true,
		DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) {
			if owner.network != nil {
				// Only the login and what it started are in this network, and one of them holds
				// the listener (findOwnedLoopbackTargetsIn): no other peer can answer here.
				var lastErr error
				for _, t := range targets {
					c, derr := owner.network.Dial(dctx, t.addr)
					if derr == nil {
						return c, nil
					}
					lastErr = derr
				}
				return nil, lastErr
			}
			var lastErr error
			for _, t := range targets {
				c, derr := dialer.DialContext(dctx, t.network, t.addr)
				if derr != nil {
					lastErr = derr
					continue
				}
				if verr := verifyEstablishedPeerOwned(dctx, owner, c); verr != nil {
					_ = c.Close()
					lastErr = verr
					continue
				}
				return c, nil
			}
			return nil, lastErr
		},
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{
		Timeout:   8 * time.Second,
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	vals := url.Values{}
	vals.Set("code", code)
	vals.Set("state", state)
	targetURL := fmt.Sprintf("http://%s%s?%s", targets[0].urlHost, pinnedPath, vals.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return false, withoutCallbackURL(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, withoutCallbackURL(err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return true, nil
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		// Redirect is never followed (http.ErrUseLastResponse), and the verified child
		// already received and answered the callback.
		return true, errLoopbackCallbackRedirect
	}
	return false, fmt.Errorf("callback status %d", resp.StatusCode)
}
