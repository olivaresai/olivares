// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/sensitivity"
	"github.com/olivaresai/olivares/core/store"
)

// StoreErrorStatus is the ONE place a product module decides what a store or
// license sentinel means on the wire. Every module's writeStoreError delegates
// its default arm here, so the answer for a sentinel is decided once instead of
// thirty-six times.
//
// WHY THIS EXISTS, measured on 2026-08-12 over the whole modules tree. The family
// is thirty-six functions with the signature func(http.ResponseWriter, error) —
// twenty-six named writeStoreError plus ten siblings — each enumerating by hand
// the sentinels its author happened to know about. Nothing watched them, and they
// had drifted in a direction nobody was looking at: not in the six holes anyone
// had noticed, but in the sentinels core/api added LATER and no copy ever
// received.
//
//	store.ErrTenantSuspended        core/api answers 423   0 of 36 copies had it
//	store.ErrTenantNotInService     core/api answers 423   0 of 36 copies had it
//	store.ErrNotLeader              core/api answers 503   2 of 36 copies had it
//	store.ErrResidencyViolation     core/api answers 403   1 of 36 copies had it
//
// All four are REACHABLE from an ordinary module route, and that is the point:
// suspension.Guard and residency.Guard decorate the very store a module reaches
// through mc.Data (cmd/olivares/boot.go:758,771 — the suspension guard is armed
// unconditionally and checks View AND Mutate), and sqlStore.Mutate answers
// ErrNotLeader on any standby (core/internal/store/sqlstore/store.go:1381) while
// the middleware that would intercept it is opt-in (middleware.go:176). So a
// suspended tenant was answered 423 by /v1/orgs and 500 "internal error" by every
// /v1/m/ route in the product, for the same refusal, on the same request.
//
// A 500 is not merely the wrong number. It blames the server for a decision the
// server made on purpose, it is indistinguishable from a real fault in the logs,
// and — for ErrNotLeader — it is not retried, where the 503 it should have been
// is. That is the same reasoning the addon_requires_license arm of statusFor was
// written for, one layer out.
//
// THE STATUS IS NOT RE-DECIDED HERE. It comes from statusFor, so core/api and the
// modules cannot answer differently for the same error however either changes; a
// sentinel added to statusFor tomorrow reaches all thirty-six copies without
// touching one of them. What this function adds is the module envelope's MESSAGE;
// StoreErrorBody below adds the envelope itself, with the code.
//
// The returned message is safe to hand a client by construction: it is keyed on
// the curated code statusFor produced, never on err.Error(), so it cannot echo a
// wrapped error's internals. ok reports whether the error was a sentinel this
// family answers for; when it is false the status and message are the 500
// "internal error" fallback, so a caller that ignores ok stays correct and one
// that reads it can keep its own default arm.
//
// It holds no request, so nothing it answers is abandoned: a cancellation is answered
// as what else it is. A mapper that answers a request asks StoreErrorStatusForRequest.
//
// The Status forms only ask, and log nothing: a mapper that reads ok has an answer of its
// own for an error this family does not know, and says there why. The Body forms are the
// answer, so they log that error themselves (StoreErrorBodyForRequest).
func StoreErrorStatus(err error) (status int, message string, ok bool) {
	return StoreErrorStatusForRequest(context.Background(), err)
}

// StoreErrorStatusForRequest is StoreErrorStatus for the mapper that answers a request:
// ctx is the context the request was served under (r.Context()). The one answer that
// needs it is 408 request_abandoned, given only when the request's own caller left
// (auth.CanceledByCaller, through statusForRequest), never for a cancellation under a
// caller who is still there.
func StoreErrorStatusForRequest(ctx context.Context, err error) (status int, message string, ok bool) {
	status, _, message, ok = storeErrorAnswer(ctx, err)
	return status, message, ok
}

// StoreErrorBody is StoreErrorStatus with the module envelope built:
// {"error":{"code":…,"message":…}}, the code being the one core/api's own envelope
// carries for the same error. A client then tells an add-on license refusal
// (addon_requires_license) from a role refusal (forbidden) by the code, without
// reading the sentence. The fallback is 500 with the code "internal", as on
// core/api. ok is StoreErrorStatus's.
//
// It names no request, so the line it logs for an unknown error has no id to find it by.
// No module calls it (scripts/check-error-mappers).
func StoreErrorBody(err error) (status int, body map[string]any, ok bool) {
	return StoreErrorBodyForRequest(context.Background(), err)
}

// StoreErrorBodyForRequest is StoreErrorBody for the mapper that answers a request, as
// StoreErrorStatusForRequest is StoreErrorStatus's.
//
// A fault is logged here, where it becomes the answer (LogRequestFailed): the answer says
// «internal error» and no more, and most mappers drop ok, so nothing else would say why. A
// fault is an error this family does not know, or a database that cannot be reached, which
// writeError logs at ERROR too, and on the same condition. Every other refusal is one the
// family gives on purpose, and logs nothing.
func StoreErrorBodyForRequest(ctx context.Context, err error) (status int, body map[string]any, ok bool) {
	status, code, message, ok := storeErrorAnswer(ctx, err)
	if !ok || code == "request_abandoned" || code == "store_unavailable" && !auth.DecisionAbandoned(ctx) {
		LogRequestFailed(ctx, err)
	}
	switch code {
	case "edition_required":
		return status, EditionRefusalBody(editionRefusal(err)), ok
	case "license_not_activated", "license_not_renewed", "license_renewal_refused":
		return status, licenseStateRefusalBody(code, message, err), ok
	case "addon_requires_license":
		return status, addonRefusalBody(err, message), ok
	}
	return status, ErrorBody(code, message), ok
}

// errNoError is what LogRequestFailed says of a mapper that was handed no error.
var errNoError = errors.New("the answer of an error was asked for with no error")

// LogRequestFailed writes the one line that says why a request was answered as a fault of
// the server: the error, at ERROR, with the request id the answer carries. The answer
// itself never says it, so this line is where an administrator who copied the id finds the
// reason. It is writeError's line, with its message and its keys, for a handler outside
// this package; ctx is the request's (r.Context(), or RequestContext of its writer).
//
// The text may be a dependency's, so it is written as the console's log page would show it:
// without a credential (RedactLogFloor and the catalog) and bounded.
//
// A caller who left is no fault, as in writeError: only what failed beside their own
// cancellation is logged, at WARN. Outside a request (auth.InRequest) there is no id, and a
// cancellation is the end of the work: it writes no line.
func LogRequestFailed(ctx context.Context, err error) {
	level, message, id := slog.LevelError, "api: request failed", requestID(ctx)
	switch {
	case err == nil:
		err = errNoError
	case auth.CanceledByCaller(ctx, err):
		if err = faultBesideEndedRequest(err); err == nil {
			return
		}
		level, message = slog.LevelWarn, "api: abandoned request met a fault"
	case !auth.InRequest(ctx) && errors.Is(err, context.Canceled):
		return
	}
	line, _ := ctx.Value(ctxKeyRequestLog).(requestLog)
	if line.log == nil {
		line.log = slog.Default()
	}
	text, _ := sensitivity.RedactCredentials(RedactLogFloor(err.Error()))
	line.log.Log(ctx, level, message, "err", clampLogText(text), "path", line.path, "request_id", id)
}

// storeErrorAnswer is the one decision behind StoreErrorStatus and StoreErrorBody. ctx is
// the request's (context.Background() where there is none).
func storeErrorAnswer(ctx context.Context, err error) (status int, code, message string, ok bool) {
	if err == nil {
		// A nil error is not this function's business — every mapper in the family
		// answers it 200 with an empty body in its own first arm, which is a writing
		// decision and not a mapping one. Reaching here with nil is a caller bug, so
		// it fails closed rather than manufacturing a success.
		return http.StatusInternalServerError, "internal", "internal error", false
	}
	if errors.Is(err, store.ErrCursorWithSort) || errors.Is(err, store.ErrUnknownEntity) {
		// ⚠ A MEASURED DIVERGENCE THAT IS DELIBERATELY *NOT* RESOLVED HERE, named so
		// the next session finds it instead of rediscovering it.
		//
		// ErrCursorWithSort agrees: statusFor answers 400 and so does the family.
		// ErrUnknownEntity does NOT — statusFor folds it in with ErrNotFound and
		// answers 404, while twenty-three module copies answer 400 "invalid query",
		// modules/sessions/api.go:190 answers 404 (it moved deliberately, with its
		// reason written beside it) and modules/claudeadoption/dto.go:188 answers 503
		// "adoption store not ready". Three readings exist because the sentinel has
		// two producers with opposite blame: an unknown SORT COLUMN is the client's
		// (400), an unregistered entity KIND is the deployment's (503, or 500).
		//
		// Routing it through statusFor would silently move twenty-three modules from
		// 400 to 404 in a change nobody asked for and only five tests in the whole
		// modules tree would notice. Picking the right answer is a semantic decision
		// about what the sentinel MEANS, and it belongs to whoever splits the two
		// producers apart — not to the session that centralized the mapping.
		return http.StatusBadRequest, "bad_request", "invalid query", true
	}
	if errors.Is(err, license.ErrNotActivated) {
		return http.StatusForbidden, "license_not_activated", license.NotActivatedSentence, true
	}
	if errors.Is(err, license.ErrNotRenewed) {
		return http.StatusForbidden, "license_not_renewed", license.NotRenewedSentence, true
	}
	if errors.Is(err, license.ErrRenewalRefused) {
		return http.StatusForbidden, "license_renewal_refused", license.RenewalRefusedSentence, true
	}
	if refusal := editionRefusal(err); refusal != nil {
		return http.StatusForbidden, "edition_required", refusal.Error(), true
	}
	if edition, addon, operation, isRefusal := addonRefusal(err); isRefusal {
		return http.StatusForbidden, "addon_requires_license", AddonRefusalMessageIn(edition, addon, operation), true
	}
	if errors.Is(err, store.ErrCommitOutcomeUnknown) {
		// Ahead of the request's question, and the order is the decision: statusForRequest
		// answers a caller who left before its commit arm, but a commit whose outcome was
		// never learned stays the work seam's to word even when its caller also hung up,
		// because the write may be durable. It keeps the shared 500, as the missing
		// commit_outcome_unknown entry below says (TestWorkStoreErrorCommitOutcomePreserved).
		return http.StatusInternalServerError, "internal", "internal error", false
	}
	status, code = statusForRequest(ctx, err)
	msg, known := moduleErrorMessage[code]
	if !known {
		// Deliberately closed: a code with no sentence here is one the module family
		// has never been able to receive, or one nobody has decided a wording for.
		// Inventing a humanized form of the code (which writeError does for its
		// honest-seam band) would put an unreviewed sentence in front of a customer.
		return http.StatusInternalServerError, "internal", "internal error", false
	}
	return status, code, msg, true
}

// moduleErrorMessage is the module envelope's sentence for each statusFor code a
// product module can actually receive from the store. It is keyed on the CODE and
// not on the sentinel so it cannot drift from statusFor's grouping: fold two
// sentinels into one code there and both arrive here with one wording, as
// ErrWorkspaceConfinement and ErrWorkspaceLineageRequired already do.
//
// Every sentence below is the wording twenty or more of the thirty-six copies
// already emitted on 2026-08-12, so centralizing them changed no bytes on the
// wire for those. The three module-local wordings that differ (catalog's longer
// conflict sentence, notify's "not the active writer; retry against the leader",
// finops/models' "version conflict") keep their own arm ahead of the delegation
// and are unchanged.
//
// tenant_suspended and tenant_not_in_service are the two that had no wording at
// all, because no copy carried them. They are short on purpose: core/api answers
// these two with err.Error(), which names the tenant and its raw org status, and
// that is an operator sentence rather than a client one.
// There is deliberately NO "bad_request" entry, and no "addon_requires_license"
// one. Both codes are already answered above the statusFor call — the query
// sentinels by the divergence arm, the refusal by AddonRefusalMessage — so an
// entry here would be dead. Worse than dead for bad_request: statusFor also folds
// auth.ErrInvalidRole and auth.ErrInvalidToken into that code, and a module that
// reaches this function with one of those would be moved from its current 500 to
// a 400 reading "invalid query", which is neither asked for nor true.
var moduleErrorMessage = map[string]string{
	"audit_export_unavailable": honestSeamMessage["audit_export_unavailable"],
	"not_found":                "not found",
	"conflict":                 "conflict",
	"workspace_confined":       "workspace confined",
	"residency_violation":      "residency violation",
	"legal_hold":               "disposition refused",
	"tenant_suspended":         "tenant suspended",
	"tenant_not_in_service":    "tenant not in service",
	"not_leader":               "not leader",
	"audit_spool_full":         "audit spool full",
	// The sentinel's own text (core/store errors.go), like not_leader and
	// audit_spool_full above: the module envelope keeps the short wording the
	// family has always used for store sentinels, never the wrapper's.
	"store_unavailable": "store backend unavailable",
	// The request's own caller hung up before the route answered: statusForRequest's
	// 408, not a server fault, and reached only through the ForRequest forms. Without
	// this entry the family turned it into its 500 fallback, so every console page that
	// was left while a module read was open logged status=500 for it (: attach,
	// queue, runs, profiles and the rest, first-hour proof run 43322668428).
	"request_abandoned": "request abandoned",
	// A module path that gives the member role (an event subscription's role, a custom
	// role's base, a scoped grant) refuses it with auth.MemberRoleGiven, as core/api's own
	// paths do: the same 501 role_unavailable and sentence, not the family's 500 fallback.
	"role_unavailable": honestSeamMessage["role_unavailable"],
	// A module route that gives authority refuses a token whose person no longer has its role
	// (ModuleContext.RefuseRetainedTokenGrant): a refusal, not the family's 500 fallback.
	"cannot_change_own_role": "nobody raises their own access, and an API token made before its person's role was lowered does not do it for them",
	// There is deliberately NO "commit_outcome_unknown" entry, and this is a
	// pinned contract, not an omission. The work plane words an undetermined
	// commit itself (modules/sessions classifyWorkStoreError + writeWorkError,
	// HP-9/E9): a canceled commit keeps the shared 500 internal_error and a
	// deadline commit answers its own observation_unavailable, and
	// TestWorkStoreErrorCommitOutcomePreserved fails if anything changes either.
	// statusFor answers the sentinel (503, core REST/gRPC), but without an entry
	// here StoreErrorStatus reports ok=false and the module family keeps today's
	// answers — exactly like bad_request above, an arm above the delegation that
	// must not be silently re-routed from below.
}

// AddonRefusalMessage is the client-facing sentence for an add-on entitlement
// refusal whose edition its caller does not know: Business, the edition every add-on
// family is included in (AddonRefusalMessageIn names another). It moved here from
// modules/compliance/helpers.go so all thirty-six mappers say the same thing:
// compliance was the ONLY one of them that answered this refusal at all, and the
// other thirty-five sent it to their default arm and answered 500 "internal error"
// — telling an operator their server is broken when in fact their license lapsed.
//
// The reassurance is not decoration. The refusal gates a commercial ADD-ON
// operation, never a read of your own data, and an operator who reads "forbidden"
// without that clause has no way to tell the two apart at the moment they are
// least able to check.
//
// INERT IN THIS BUILD, and that is not a reason to leave it out. Nothing in the
// open tree constructs the error: license.AddonRequired (core/license/entitlement.go:65)
// has no caller outside its own file and tests, because the addonGate that builds
// it lives in the closed enterprise overlay. The arm is here for the same reason
// statusFor keeps user_cap_requires_enterprise mapped after B10 made it
// unreachable — the wire meaning of a refusal does not depend on which build is
// currently able to produce it.
func AddonRefusalMessage(addon, operation string) string {
	return AddonRefusalMessageIn(license.EditionBusiness, addon, operation)
}

// AddonRefusalMessageIn is AddonRefusalMessage naming edition, the edition that includes
// the add-on, in full: «compliance.depth.export (the compliance-packs add-on) is part of
// Olivares AI Business. Reading, verifying and exporting your data are unaffected.» An
// edition that is not one of the three is Business.
func AddonRefusalMessageIn(edition, addon, operation string) string {
	const unaffected = " Reading, verifying and exporting your data are unaffected."
	in := " is part of Olivares AI " + editionNames[addonEdition(edition)] + "."
	switch {
	case addon != "" && operation != "":
		return operation + " (the " + addon + " add-on)" + in + unaffected
	case addon != "":
		return "The " + addon + " add-on" + in + unaffected
	case operation != "":
		return operation + in + unaffected
	default:
		return "This operation" + in + unaffected
	}
}

// addonEdition is edition when it names one of the editions an add-on is included in, and
// otherwise errorEdition's for the code: Business.
func addonEdition(edition string) string {
	if editionNames[edition] == "" {
		return errorEdition["addon_requires_license"]
	}
	return edition
}

// addonRefusal is the add-on refusal in err, if err is one: the edition that includes the
// add-on (Business when the refusal names none), the add-on and the operation, either of
// which may be empty.
func addonRefusal(err error) (edition, addon, operation string, ok bool) {
	addon, operation, ok = license.AddonRefusal(err)
	if !ok {
		return "", "", "", false
	}
	var refusal *license.AddonRequiredError
	if errors.As(err, &refusal) {
		edition = refusal.RequiredEdition()
	}
	return addonEdition(edition), addon, operation, true
}

// AddonRefusalBody is the answer to an add-on refusal, for a module that writes the code
// itself: the envelope of addon_requires_license with the sentence naming the edition, the
// edition that includes the add-on in error.edition and the add-on in error.capability
// (omitted when the refusal names none), as writeError and StoreErrorBody answer it.
func AddonRefusalBody(err error) map[string]any {
	edition, addon, operation, _ := addonRefusal(err)
	return addonRefusalBody(err, AddonRefusalMessageIn(edition, addon, operation))
}

// addonRefusalBody is AddonRefusalBody with message, the sentence the caller chose.
func addonRefusalBody(err error, message string) map[string]any {
	body := ErrorBody("addon_requires_license", message)
	if edition, addon, _, ok := addonRefusal(err); ok {
		e := body["error"].(map[string]string)
		e["edition"] = edition
		if addon != "" {
			e["capability"] = addon
		}
	}
	return body
}

// WriteDispositionRefusal uses the same permission and tenant as the
// authority's read route, even when the attempted mutation was system-wide.
func (mc ModuleContext) WriteDispositionRefusal(ctx context.Context, w http.ResponseWriter, err error) bool {
	held, ok := store.HeldDisposition(err)
	if !ok {
		return false
	}
	detail := map[string]any{"code": "legal_hold", "message": "disposition refused"}
	perm := auth.Permission(held.ReadPermission)
	if mc.Admission != nil && perm != "" && mc.Admission(ctx, auth.Request{
		Principal: mc.Principal, Tenant: held.Tenant, Permission: perm, Resource: auth.ResourceFor(perm),
	}) {
		if _, confined := mc.Principal.ConfinedWorkspaceIn(held.Tenant); !confined {
			detail["holds"] = []map[string]any{{"id": held.HoldID}}
		}
	}
	writeJSON(w, http.StatusLocked, map[string]any{"error": detail})
	return true
}
