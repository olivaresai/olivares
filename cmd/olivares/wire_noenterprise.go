// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"fmt"
	"log/slog"
	"strings"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/eventbus/natsbus"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/agentroles"
	"github.com/olivaresai/olivares/modules/aiterms"
	"github.com/olivaresai/olivares/modules/sessioncockpit"
	"github.com/olivaresai/olivares/sdk/event"
)

// editionPortsForBuild is the Community edition: the zero value of editionPorts plus
// the behaviors Community really has. This file imports nothing from enterprise/, so
// the default artifact never links commercial code; the Business overlay fills the
// same value from its own constructors (edition_ports.go).
func editionPortsForBuild() editionPorts {
	return editionPorts{
		name: "community",
		// Since B10 self-hosted has no user cap in any tier: the policy reports
		// unlimited active accounts and never reads a license or the CRL.
		seatPolicy: func(*licenseHolder, crlViewFunc) auth.SeatPolicy {
			return auth.NewCommunitySeatPolicy()
		},
		// Every MCP upstream uses the operator-configured credential.
		upstreamCredentialProvider: func(staticAuth string) UpstreamCredentialProvider {
			return &staticCredentialProvider{authHeader: staticAuth}
		},
		// A capability placed above Community (modules.json, core/api placedRoutes)
		// answers 403 edition_required. Its stored data stays in the store; this build
		// does not carry the code that reads it (RefuseReadsBelow below).
		routeGate: func(method, pattern string) error {
			return api.EditionRouteRefusal(license.EditionCommunity, method, pattern)
		},
		// A share link is opened before any sign-in, so it meets its refusal in front of the
		// router (share_links_noenterprise.go), not at the route gate.
		httpRoutes:                 withShareLinkRefusal,
		durableBus:                 communityDurableBus,
		moduleRegistrars:           communityModuleRegistrars,
		circuitBreakerDeclarations: communityCircuitBreakerDeclarations,
		sessionDecoys:              communitySessionDecoys,
		withoutSingleSignOn:        endSingleSignOnAtStart,
	}
}

// Work items, channels, routine policies, custom policies, inheritance filters and session
// templates have refusal handlers in Community. Their stored reads and removals belong to the
// build carrying those capabilities (K2, K3, R6), and their data stays in the store for it.
func init() {
	api.RefuseReadsBelow("work-items", "channels", "routine-policies", "ent:custom-rbac", "scoped-grants", "session-templates")
}

// Nor does it carry single sign-on (EDITIONS I4, rule 5): every SSO route answers 403
// edition_required naming Business, and what was stored stays in the store.
func init() { api.RefuseSingleSignOn() }

// communityDurableBus refuses a configured durable event bus. Running the
// cluster non-durably while the operator believes enforcement events are durable
// would be a silent gap (docs/SECURITY-HARDENING.md), so a set OLIVARES_DURABLE_BUS_CONFIG fails the
// boot with an honest error; unset returns (nil, nil) and boot keeps the open
// in-proc / Core-NATS bus.
func communityDurableBus(getenv func(string) string, _ map[event.Type]natsbus.PayloadDecoder, _ func(error) bool, _ *slog.Logger, _, _ string) (injectGatedBus, error) {
	if strings.TrimSpace(getenv(envDurableBusConfig)) == "" {
		return nil, nil
	}
	return nil, fmt.Errorf("%s is set but this is the community edition: the HA durable event-bus "+
		"(at-least-once + dedup over NATS JetStream) is an Olivares AI Business capability (Identity & Scale) — run the Olivares AI Business "+
		"edition, or remove %s from the environment and from the activation manifest to use the open in-proc / Core-NATS bridge backend",
		envDurableBusConfig, envDurableBusConfig)
}

const envDecoyCredentialsConfig = "OLIVARES_DECOY_CREDENTIALS_CONFIG"

// communitySessionDecoys plants nothing: decoy credentials are a Business capability. A
// set key is named at boot rather than dropped in silence. It stays accepted, so boot is
// otherwise unchanged.
func communitySessionDecoys(getenv func(string) string, _ sessionDecoyDeps, log *slog.Logger) sessionDecoyEngine {
	if strings.TrimSpace(getenv(envDecoyCredentialsConfig)) != "" {
		log.Warn("decoy credentials are an Olivares AI Business capability, so the key is ignored in this edition", "key", envDecoyCredentialsConfig, "edition", "community")
	}
	return nil
}

// communityModuleRegistrars registers the AGPL availability descriptor. It declares
// one read permission and no routes: /v1/m/session-cockpit/availability answers 404
// by absence. Exactly one module owns the namespace.
func communityModuleRegistrars(EditionConfig) []api.Module {
	return []api.Module{sessioncockpit.NewPlaceholder(), aiterms.New(), agentroles.New()}
}

// communityCircuitBreakerDeclarations declares the breaker rule table's text columns.
// The table is registered in every edition, but this artifact links neither the engine
// that writes rules nor any reader of their configuration: the gate reads only the
// breaker state. The Business build declares these columns from its engine.
func communityCircuitBreakerDeclarations() circuitBreakerRuleDecls {
	return circuitBreakerRuleDecls{
		Config: model.None("breaker configuration no reader in this edition reads; the gate reads only the breaker state: cmd/olivares/internal/inferencepep/circuitbreakergate.go:34, cmd/olivares/internal/pepkit/ports.go:41"),
		Tier:   model.None("an agent risk tier from the tier vocabulary: modules/governance/agentrisk.go:526"),
		// No writer of this column is in this edition, so its spelling of the
		// author is not fixed here: it is matched against every alias.
		Author: model.Scan(model.ClassEvidence),
	}
}
