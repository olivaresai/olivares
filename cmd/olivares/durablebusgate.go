// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"

	"github.com/olivaresai/olivares/core/eventbus"
)

// durablebusgate.go is the AGPL composition-root glue for the OPTIONAL commercial
// HA durable event-bus backend (enterprise/durablebus — Fase 1 of the
// scale/reliability lever). It defines the build-neutral seam boot depends on so
// the bus selection in boot.go is identical in both editions; the factory itself
// is build-specific:
//
//   - wire_noenterprise.go (default AGPL build): communityDurableBus is INERT — it
//     returns (nil,nil) when unconfigured, so the bus is built exactly as before
//     (in-proc default, or the open Core-NATS bridge when OLIVARES_BUS_CONFIG is
//     set); it returns an ERROR when OLIVARES_DURABLE_BUS_CONFIG is set, because a
//     durable backend the community binary cannot honor must FAIL the boot, never
//     silently run non-durable (docs/SECURITY-HARDENING.md — never a silent gap).
//   - cmd-overlay/olivares/durablebus_enterprise.go (-tags enterprise, private
//     repo): its newDurableBus fills the port with the NATS backend the configuration names,
//     for a license that includes it. When the license has ended, the start asks once for its
//     renewal; if it is still over, a server on its own starts with in-process delivery
//     (warned), and servers in high availability refuse to start.
//
// The default artifact never references enterprise/durablebus (no rug-pull): the
// open in-proc bus and the open Core-NATS bridge are unchanged and remain the only
// backends the community edition can run.

// envDurableBusConfig points at the durable-backend JSON config file (a superset
// of natsbus.Config + the JetStream stream/dedup settings). It is mutually
// exclusive with envBusConfig (OLIVARES_BUS_CONFIG): the durable config already
// carries the NATS connection details, so setting both is an ambiguous-intent
// boot error.
const envDurableBusConfig = "OLIVARES_DURABLE_BUS_CONFIG"

// injectGatedBus is a Bus that accepts the late-bound HA leader predicate
// (store.Leader().Active). Both the open *natsbus.Bus and the enterprise durable
// bus satisfy it; the in-proc default does not (single-node, nothing to gate).
// boot installs the gate once, after leadership is resolved.
type injectGatedBus interface {
	eventbus.Bus
	SetInjectGate(func() bool)
}

// eventConsumer is a Bus that keeps events outside this process until they are handled: the
// enterprise durable bus. Its events must find the modules, so the engine starts it when they have
// subscribed and stops it before they leave. A bus without it only delivers what arrives while
// its subscribers exist.
type eventConsumer interface {
	// StartConsuming begins to deliver the stored events, while leads says so.
	StartConsuming(leads func() bool)
	// StopConsuming ends that for good and waits, until ctx ends, for the handlers of what it
	// delivered. What they do not finish is delivered again after the next start, or to the next
	// server that leads. The bus still takes what is published.
	StopConsuming(ctx context.Context) error
}

// The durableBus edition port is filled per build (wire_noenterprise.go refuses a
// configured backend; the enterprise overlay returns the real one). It is given the same payload
// decoders and not-leader demotion the open bridge uses, so a durable deployment
// re-materializes module-owned payloads (e.g. voice.Telemetry) identically and an
// HA standby's expected ErrNotLeader does not drown the logs.
//
// Return contract:
//   - (nil, nil)        — not configured for a durable backend; boot falls through
//     to the existing OLIVARES_BUS_CONFIG / in-proc selection unchanged.
//   - (bus, nil)        — the configured NATS backend (enterprise+licensed), OR
//     in-process delivery on a server on its own whose license has ended (warned).
//     Either way it is HA-gateable.
//   - (nil, err)        — configured but cannot be honored (community build, an
//     invalid/unreadable config, a license that never included it, or an ended one in
//     high availability): boot FAILS CLOSED, never degrades silently.
//
// The signature is fixed by the editionPorts.durableBus field:
//
//	func(getenv func(string) string, decoders map[event.Type]natsbus.PayloadDecoder,
//		demote func(error) bool, log *slog.Logger, licenseFile, dataDir string) (injectGatedBus, error)
//
// licenseFile/dataDir let the enterprise overlay resolve+verify the commercial license
// at boot (reusing resolveLicense + license.Verify), and once more after the renewal it
// asks for when the license has ended. Unlike the hot-applied add-on entitlements, the
// bus's gate is a boot-time backend selection: a license renewed or installed later
// brings NATS back at the next start. The community stub ignores both (it never reads a
// license).
//
// What a console reads to say that this server runs without the NATS it is configured
// with, all of it for system:admin:
//   - GET /v1/console/config/effective has an entry whose key is envDurableBusConfig or
//     envBusConfig: NATS is configured.
//   - GET /v1/console/bus has no "bridge": this process delivers its events inside itself.
//     With NATS the object is always there, also while the connection is down
//     ("connected": false).
//   - GET /v1/console/license tells the remedy. While its "status" is "expired" or "none":
//     renew the license, then start the server again. Otherwise: start the server again.
