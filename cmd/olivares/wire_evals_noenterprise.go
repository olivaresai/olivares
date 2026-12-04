// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
)

// A Community build does not carry module XII, evaluation (EDITIONS R16): the
// Community export withholds the evals module and its composition-root glue. Its registry
// placeholder registers the evals tables and holds the namespace, so a signed-in request
// under /v1/m/evals answers 403 edition_required naming Engineer, as the route gate
// answered every evals route before. The licensed build configures the module
// (evals_wire_enterprise.go).

// evalsWiring holds no reference in a Community build.
type evalsWiring struct{}

// newEvalsWiring configures nothing in a Community build.
func newEvalsWiring(claudeInference, *sessions.Module, *slog.Logger) (evalsWiring, []api.Module) {
	return evalsWiring{}, nil
}

func (evalsWiring) bindEvalsBudget(budgetChecker, *moduleActivity) {}

// seedDemoEvals seeds no evaluation in a Community build: the evals tables are the
// licensed module's, and a Community build never writes them.
func seedDemoEvals(context.Context, store.Scope, time.Time) error { return nil }
