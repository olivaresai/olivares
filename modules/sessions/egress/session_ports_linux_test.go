// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"net"
	"testing"

	"github.com/olivaresai/olivares/sdk/netbind"
)

// The bridge's own port is the kernel's pick, and the engine's own control endpoints listen on a
// port the kernel picked too (the hook endpoint binds 127.0.0.1:0), so the kernel may hand the
// bridge the very port a relay must hold. The listen here stands for that pick: the bridge is
// given the relay's port whenever that port is still free. Every relay must still be bound at
// its own port, and the session must start.
func TestTheBridgeNeverTakesTheRelaysPort(t *testing.T) {
	probe, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := portOf(probe.Addr())
	if err := probe.Close(); err != nil {
		t.Fatal(err)
	}
	ds, err := destinations(Policy{Providers: []string{"https://api.example.test"}, Controls: []string{"http://127.0.0.1:" + port + "/session/mcp"}})
	if err != nil {
		t.Fatal(err)
	}
	unluckyKernel := func(network, address string, _ netbind.Policy) (net.Listener, error) {
		if address == "127.0.0.1:0" {
			if l, err := net.Listen(network, "127.0.0.1:"+port); err == nil {
				return l, nil
			}
		}
		return net.Listen(network, address)
	}
	bridge, relays, err := listenSessionPorts(ds, unluckyKernel)
	if err != nil {
		t.Fatalf("the session's ports = %v: the bridge took the port of the engine's control endpoint", err)
	}
	t.Cleanup(func() {
		_ = bridge.Close()
		for _, r := range relays {
			_ = r.l.Close()
		}
	})
	if len(relays) != 1 || portOf(relays[0].l.Addr()) != port {
		t.Fatalf("relays = %d, want the control endpoint's at port %s", len(relays), port)
	}
	if portOf(bridge.Addr()) == port {
		t.Fatalf("the bridge holds the control endpoint's port %s", port)
	}
}
