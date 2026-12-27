// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"net/http"
	"strings"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
)

// What quarantines an identity: an outside revocation, in these words, or a guardian rule, in
// words that start like this.
const (
	quarantineRevokedOutside = "external credential revocation (CAEP)"
	quarantineByRule         = "guardian rule '"
)

// maxQuarantineLen bounds the reasons one quarantine gathers.
const maxQuarantineLen = 1024

// quarantineOf is why an identity is quarantined, "" when it is not. Only a person lifts a
// quarantine: what else writes the enforcement of a row (the staleness check, a rotation, an
// offboarding, its restoration) asks here first and keeps it.
func quarantineOf(rec model.Record) string {
	if why := rec.String(colNHIQuarantine); why != "" {
		return why
	}
	// A row from before the column has it in the reason of its block.
	why := rec.String(colNHIEnforceWhy)
	if rec.String(colNHIEnforce) == enforceBlocked && (why == quarantineRevokedOutside || strings.HasPrefix(why, quarantineByRule)) {
		return why
	}
	return ""
}

// quarantine blocks an identity until a person lifts it, for why and for whatever quarantined it
// before. It reports whether it changed the row: a reason that is already there does not.
func quarantine(rec model.Record, why string) bool {
	if held := quarantineOf(rec); held != "" {
		if strings.Contains(held, why) || len(held)+len(why) > maxQuarantineLen {
			return false
		}
		why = held + "; " + why
	}
	rec[colNHIQuarantine] = why
	if rec.String(colNHIOffboard) == offboardNone { // an offboarding keeps the words of its own block
		rec[colNHIEnforce], rec[colNHIEnforceWhy] = enforceBlocked, why
	}
	return true
}

// identityRequiresBusiness is what a build without the paid half of the identities answers.
const identityRequiresBusiness = "directory rosters and lifecycle management require Olivares AI Business Identity & Scale"

// nhiQuarantineLifter is the half of the route that Olivares AI Business has. It is asked for by
// type, not by build tag, so that each half still builds with a version of the other from before it.
type nhiQuarantineLifter interface {
	liftNHIQuarantine(w http.ResponseWriter, r *http.Request, mc api.ModuleContext)
}

// handleLiftNHIQuarantine requires Olivares AI Business Identity & Scale to lift the quarantine of a non-human identity;
// returns HTTP 501 when unavailable.
func (m *Module) handleLiftNHIQuarantine(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	lifter, ok := any(m).(nhiQuarantineLifter)
	if !ok {
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusNotImplemented, errorBody(identityRequiresBusiness))
		return
	}
	lifter.liftNHIQuarantine(w, r, mc)
}
