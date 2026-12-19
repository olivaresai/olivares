// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package sessions

import (
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
)

// limitResumeEdition answers whether this build continues a session after its usage limit
// resets: a resume scheduled for the reset (POST /runs/{ref}/resume with at_reset), the
// automatic setting turned on, and the sweep that schedules for that setting. It is part of a
// person's own limits, Olivares AI Engineer (key usage), so the
// Community build answers the refusal the route gate gives for the usage row: 403
// edition_required naming Engineer. Turning the setting off, canceling a scheduled resume and
// a plain resume stay open in every edition.
func limitResumeEdition() error {
	return api.EditionRouteRefusal(license.EditionCommunity, http.MethodGet, "/v1/m/sessions/usage")
}

// checkLimitResumeEdition enforces Olivares AI Engineer (U3) in Community builds.
func (m *Module) checkLimitResumeEdition(*api.ModuleContext) error {
	return limitResumeEdition()
}
