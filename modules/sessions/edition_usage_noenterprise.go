//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
)

// The usage page (EDITIONS U2): the totals of the runs across sessions, the uses of each
// connection and of each secret, is part of Olivares AI Engineer, and its reads are placed
// (core/api placedRoutes, key usage). A build without it registers the same routes, which the
// route gate already refuses, and answers each with the same refusal. The tokens and cost of each
// session stay in that session and in the Sessions list (U1), and the limit windows of each
// provider account on the AI tools page (U7).

// errUsageEditionRequired is the refusal of a usage read below Engineer.
var errUsageEditionRequired = api.NewEditionRequired(license.EditionEngineer, "usage", "Usage and limit management")

// usageEditionRequired writes the refusal of a usage read below Engineer.
func usageEditionRequired(w http.ResponseWriter) {
	writeJSON(w, http.StatusForbidden, api.EditionRefusalBody(errUsageEditionRequired))
}

// handleRunUsage returns HTTP 403 with edition_required because the usage page is part of Olivares AI Engineer; nothing is read.
func (m *Module) handleRunUsage(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext) {
	usageEditionRequired(w)
}

// handleConnectionUsage returns HTTP 403 with edition_required because the usage page is part of Olivares AI Engineer; nothing is read.
func (m *Module) handleConnectionUsage(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext) {
	usageEditionRequired(w)
}

// handleSecretUsage returns HTTP 403 with edition_required because the usage page is part of Olivares AI Engineer; nothing is read.
func (m *Module) handleSecretUsage(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext) {
	usageEditionRequired(w)
}

// sessionsRunUsageResponses publishes nothing of its own: the Community documents leave the
// placed usage reads out.
func sessionsRunUsageResponses(string, string) (map[string]any, bool) {
	return nil, false
}

// sessionsRunUsageParameters publishes no parameter, for the same reason.
func sessionsRunUsageParameters(string, string) []map[string]any {
	return nil
}
