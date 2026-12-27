// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"log/slog"
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/runtime"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
)

// A Community build does not carry module VII, deployment: the
// Community export withholds the deploy module and its composition-root glue. Its
// registry placeholder registers the deploy tables and keeps the refusal the module
// answered (modules.json refusal): a signed-in call under /v1/m/deploy answers 501 with
// the Business sentence, and a caller who is not signed in 401. The licensed build
// configures the module (deploy_wire_enterprise.go).

// deployWiringConfig holds nothing in a Community build.
type deployWiringConfig struct{}

// loadDeployWiringConfig reads no deploy executor file in a Community build: it would
// build an executor, an identity binder and a drift loop that act on nothing. An operator
// who set OLIVARES_DEPLOY_EXECUTOR_CONFIG is told once, at Error level, why it has no effect.
func loadDeployWiringConfig(log *slog.Logger) (deployWiringConfig, error) {
	if osGetenv("OLIVARES_DEPLOY_EXECUTOR_CONFIG") != "" {
		log.Error("deploy: OLIVARES_DEPLOY_EXECUTOR_CONFIG is set, but deployment is an Olivares AI Business capability; this build wires no deploy executor, identity binder or drift loop", "pricing", pricingURL)
	}
	return deployWiringConfig{}, nil
}

// deployWiring holds no reference in a Community build.
type deployWiring struct{}

// newDeployWiring configures nothing in a Community build: the registry placeholder
// answers the deploy namespace.
func newDeployWiring(deployWiringConfig, *wifCredentialBroker, *approvalBridge, *governance.Module, *slog.Logger) (deployWiring, []api.Module) {
	return deployWiring{}, nil
}

func (deployWiring) bindDeployStore(*auth.SecretStore, store.Store) {}

func (deployWiring) bindDeployHandler(http.Handler) {}

func (deployWiring) registerDeployDrift(http.Handler, *runtime.Runtime, *slog.Logger) {}
