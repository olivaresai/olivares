// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"net"
	"os"
	"time"

	"github.com/olivaresai/olivares/core/store"
)

// servicestatus.go tells the service manager what a starting engine is doing, so
// `systemctl status olivares` says it instead of a bare «active» while nothing answers yet:
// the first start after an upgrade or an edition switch prepares the store for minutes
// before any listener opens. It is systemd's notification protocol (sd_notify, STATUS=),
// sent to the socket systemd names in NOTIFY_SOCKET; the unit accepts it from the main
// process (NotifyAccess=main). Type stays simple: the status line is information, never a
// condition of the start.

// serviceStatus sends status as the service's status line. Without NOTIFY_SOCKET (not run by
// systemd, or a unit that does not ask) it does nothing, and a refused send changes nothing.
func serviceStatus(status string) {
	_ = sdNotify("STATUS=" + status)
}

// sdNotify sends one notification datagram to the service manager.
func sdNotify(state string) error {
	addr := os.Getenv("NOTIFY_SOCKET")
	switch {
	case addr == "":
		return nil
	case addr[0] == '@':
		addr = "\x00" + addr[1:] // an abstract socket
	case addr[0] != '/':
		return nil // not an address this protocol names
	}
	conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: addr, Net: "unixgram"})
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
	_, err = conn.Write([]byte(state))
	return err
}

// storeStepStatus is the status line while the store's preparation runs step (store.WithBootProgress).
func storeStepStatus(step string, since time.Time) string {
	at := since.UTC().Format("15:04:05 UTC")
	switch step {
	case "prepareSchema":
		return "Preparing the store since " + at + " (schema, migrations and their checks). The first start after an upgrade or an edition switch can take several minutes; the console answers when it ends."
	case "verifyReadiness":
		return "Verifying the prepared store since " + at + "; the console answers when it ends."
	default:
		return "Preparing the store (" + step + ") since " + at + "; the console answers when it ends."
	}
}

// withServiceStatus returns ctx reporting each step of the store's preparation as the
// service's status line.
func withServiceStatus(ctx context.Context) context.Context {
	return store.WithBootProgress(ctx, func(step string) {
		serviceStatus(storeStepStatus(step, time.Now()))
	})
}
