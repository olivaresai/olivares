// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package consoleviews

import (
	"net/http"

	"github.com/olivaresai/olivares/core/api"
)

const accessRequestsIncluded = false

// handleAccessRequestCreate records the caller's request for access to a console tab; asking again for the same tab answers the request already recorded.
// This build does not carry the recorder and refuses the request, naming Business.
func (*Module) handleAccessRequestCreate(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext) {
	writeStoreError(w, tabRequestEditionRequired())
}

// handleAccessRequestList returns the access requests of the tenant to an administrator, and only the caller's own to anyone else.
// This build does not carry the collection and refuses the read, naming Business.
func (*Module) handleAccessRequestList(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext) {
	writeStoreError(w, tabRequestEditionRequired())
}
