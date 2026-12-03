// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package serverhandover provides the zero-downtime handover primitive for
// `olivares serve` restarts and OTA upgrades: a TCP listener with
// SO_REUSEPORT so a NEW process can bind the SAME address while the OLD one drains
// its in-flight requests. During the overlap the kernel load-balances new
// connections across both listeners, so there is no window where nothing is
// accepting. This is an accept-gap guarantee, not a zero-request-loss guarantee:
// Linux's default listener teardown may reset connections still assigned to the
// old accept queue. Use HA behind a load balancer when every request must survive.
//
// This is the HONEST mechanism for "zero-downtime OTA": a Go binary is NOT
// live-patched (docs/UPGRADE-AND-ROLLBACK.md). The sequence is: install the new
// binary (verified, atomic — see `olivares upgrade`), start the new process (it
// binds the same port via SO_REUSEPORT and passes its health check), then send the
// old process SIGTERM (it stops accepting, finishes in-flight, exits). The HA path
// is the same idea across nodes: a rolling restart behind a load balancer.
//
// Where SO_REUSEPORT is unavailable (e.g. Windows) Listen returns a plain listener
// and Supported() is false; the caller then falls back to a drain-then-restart
// (a brief accept gap) instead of an overlap.
package serverhandover

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// Supported reports whether SO_REUSEPORT overlap is available on this platform.
func Supported() bool { return reuseSupported }

// Listen returns a listener for network/addr with SO_REUSEPORT set where supported,
// so a second process may bind the same addr for an overlapping handover.
func Listen(ctx context.Context, network, addr string) (net.Listener, error) {
	lc := net.ListenConfig{Control: controlReusePort}
	return lc.Listen(ctx, network, addr)
}

// reservedConsolePorts are never the console's: SSH, the product's gRPC listener and Cockpit.
var reservedConsolePorts = map[int]string{22: "SSH's", 8444: "the product's gRPC listener's", 9090: "Cockpit's"}

// CheckImageConsolePort checks a pending request without binding an as-yet
// unlabeled port. Both the Server image engine and its root helper recheck it.
func CheckImageConsolePort(tcpTableDir string, port int) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("port %d is outside 1 to 65535", port)
	}
	if owner, ok := reservedConsolePorts[port]; ok {
		return fmt.Errorf("port %d is %s: %w", port, owner, syscall.EACCES)
	}
	if port < 1024 {
		return fmt.Errorf("port %d is below 1024, which the product may not bind: %w", port, syscall.EACCES)
	}
	for _, family := range []string{"tcp", "tcp6"} {
		used, err := listeningPort(filepath.Join(tcpTableDir, family), port)
		if err != nil {
			return fmt.Errorf("cannot check whether port %d is in use: %w", port, err)
		}
		if used {
			return fmt.Errorf("port %d is in use by another program: %w", port, syscall.EADDRINUSE)
		}
	}
	return nil
}

// listeningPort reads the kernel's TCP table in the service's network namespace.
// The local port is hexadecimal and state 0A is TCP_LISTEN.
func listeningPort(path string, port int) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	if !scanner.Scan() || !strings.Contains(scanner.Text(), "local_address") {
		return false, fmt.Errorf("missing local_address column in %s", path)
	}
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 4 {
			return false, fmt.Errorf("incomplete TCP socket row in %s", path)
		}
		_, value, ok := strings.Cut(fields[1], ":")
		local, err := strconv.ParseUint(value, 16, 16)
		if !ok || err != nil {
			return false, fmt.Errorf("invalid local port in %s", path)
		}
		if fields[3] == "0A" && int(local) == port {
			return true, nil
		}
	}
	return false, scanner.Err()
}
