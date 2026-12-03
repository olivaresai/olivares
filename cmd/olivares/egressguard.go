// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"net/http"
	"time"

	"github.com/olivaresai/olivares/core/egress"
	"github.com/olivaresai/olivares/core/envconfig"
)

// The engine's egress guard as the CLI and the composition root reach it, outside any one
// module: the webhook delivery, the notification destinations and the CLI's own endpoint
// checks send through the same client and read the same loopback switch.

// eventingAllowLoopbackEnv ("1") permits loopback endpoints — single-box development ONLY;
// the production default refuses them (SSRF). The name is the published one, kept as it is.
const eventingAllowLoopbackEnv = "OLIVARES_EVENTING_ALLOW_LOOPBACK"

// envEventingEgressPolicy names the file holding the destination policy.
const envEventingEgressPolicy = "OLIVARES_EVENTING_EGRESS_POLICY"

// guardedClientTimeout bounds one request of the guarded client, as the eventing module's
// own delivery does.
const guardedClientTimeout = 10 * time.Second

// eventingAllowLoopback reports the loopback posture for every caller of the guard, so each
// reads the same switch.
func eventingAllowLoopback(getenv func(string) string) bool {
	return getenv(eventingAllowLoopbackEnv) == "1"
}

// cliGuardedClient is the engine's guarded client, not a copy of it. The copy this
// replaces refused any dial address that was not already an IP literal — while an
// http.Transport hands its dialer "hostname:port" — so every hostname destination was
// unreachable, and it carried a smaller reserved-address set than the engine's.
func cliGuardedClient() *http.Client {
	return egress.GuardedClient(eventingAllowLoopback(envconfig.Get), guardedClientTimeout)
}
