// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// Steering a session (input, resume, peers) is Community for the person who started it.
// Steering a session another person started is Business oversight: the run routes' owner
// rule (refuseUnreachedRun) answers anyone but the launcher 404, unless the Business
// edition's Dependencies.SteerOthers, asked on each call, admits an administrator
// (sessions:run:admin on the session's folder). The role check (sessions:run:write) runs
// first and is the same in both editions.

// refuseForeignSteering writes the edition's refusal (Community's 501, or a Business
// engine's license refusal) and reports true when the caller is steering a session another
// person started. It also reports true, with the run error written, when the run cannot
// be read: the gate never opens on an error. The route already answered an unknown,
// concealed or unreached run with its own 404, so what reaches this gate as another
// person's is a row only its claim holder attributes (written before the launcher column),
// which the owner rule reads as nobody's.
func (m *Module) refuseForeignSteering(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) bool {
	var unlicensed error
	if m.rt.SteerOthers != nil {
		if unlicensed = m.rt.SteerOthers(); unlicensed == nil {
			return false
		}
	}
	rec, err := m.loadRun(r.Context(), mc.Tenant, chi.URLParam(r, "ref"))
	if err != nil {
		writeRunErr(w, r, err)
		return true
	}
	if !foreignSteering(runLauncher(rec), mc.Principal) {
		return false
	}
	if unlicensed != nil {
		status, body, _ := api.StoreErrorBodyForRequest(r.Context(), unlicensed)
		writeJSON(w, status, body)
		return true
	}
	writeJSON(w, http.StatusForbidden, api.EditionRequiredBody("business",
		"Steering a session another person started requires Olivares AI Business.", "steering"))
	return true
}

// runLauncher is who started the run: the account stamped when the row was created, which
// holds for a token launch too, and for a row written before that column the account
// inside its claim holder when that is a login's "user:<id>".
func runLauncher(rec model.Record) auth.PersonRef {
	ref := auth.PersonRefFromActor(rec.String(colClaimHolder))
	if user := rec.String(colRunLauncherUserID); user != "" {
		ref.User = user
	}
	return ref
}

// foreignSteering reports whether launcher is provably a different account than the caller.
// It asks auth.TwoDistinctPeople to refuse when the verdict is undetermined, so only two
// attributable accounts that differ count: the launcher's own API token is the launcher, and
// a run launched by an agent or a work lease, or one written before the account was stamped
// under a token, carries no account to compare and is not another person's.
func foreignSteering(launcher auth.PersonRef, caller auth.Principal) bool {
	distinct, _ := auth.TwoDistinctPeople(launcher, auth.PersonRefOf(caller), auth.RefuseWhenUndetermined)
	return distinct
}
