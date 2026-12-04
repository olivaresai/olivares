//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Orchestration (EDITIONS R31: a session that drives other sessions' work under an operator's
// grant) is part of Olivares AI Business. A build without it mints no orchestration credential and
// confines no work scope for one: a launch that names a session work grant is refused naming
// Business, a renewal keeps the worker's own credential, and every work route refuses an
// orchestration credential (orchestrationWorkRegistrar, OrchestrationScopes nil).

// errOrchestrationEditionRequired is the refusal of an orchestration credential below Business.
var errOrchestrationEditionRequired = api.NewEditionRequired(license.EditionBusiness, "orchestration", "Orchestration")

// OrchestrationCredentialSpec mints no orchestration credential: a launch without a session work
// grant keeps the worker issuer, one with a grant is refused, and a renewal keeps the worker's
// own credential.
func (m *Module) OrchestrationCredentialSpec(_ context.Context, req WorkSessionCredentialRequest, mint bool) (*auth.OrchestrationSessionCredentialSpec, error) {
	if mint && req.OrchestrationGrant != "" {
		return nil, errOrchestrationEditionRequired
	}
	return nil, nil
}

// WithOrchestrationWorkScope confines no work scope: no orchestration credential holds one here.
func (m *Module) WithOrchestrationWorkScope(context.Context, store.Scope, auth.Principal, model.TenantID, bool, func(store.Scope) error) error {
	return broken(http.StatusForbidden, "forbidden")
}
