// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
)

// singleQuerySelector preserves the presence of an invalid or repeated selector.
// URL.Query drops malformed pairs, which would turn a narrowed read into a full list.
func singleQuerySelector(raw, name string) (value string, present bool) {
	for pair := range strings.SplitSeq(raw, "&") {
		key, encoded, _ := strings.Cut(pair, "=")
		key, err := url.QueryUnescape(key)
		if err != nil || key != name {
			continue
		}
		if present {
			return "", true
		}
		present = true
		value, err = url.QueryUnescape(encoded)
		if err != nil {
			return "", true
		}
	}
	return value, present
}

func decodeWorkJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	if err := api.DecodeRequestBody(w, r, dst, api.RequestBodySpec{MaxBytes: 1 << 20}); err != nil {
		writeWorkError(w, r, errors.Join(broken(http.StatusBadRequest, "invalid_command"), err))
		return false
	}
	return true
}

// writeWorkError answers on the WORK vocabulary, not the module one: a verdict and
// a stable code alongside the status, which is why this module has its own
// classifier (classifyWorkStoreError) instead of a copy of writeStoreError. That
// shape is deliberate and is kept exactly.
//
// What the StoreErrorStatus call adds is ONLY the status, and only for a sentinel
// the work classifier does not name. Before it, store.ErrTenantSuspended,
// store.ErrTenantNotInService, store.ErrResidencyViolation and
// store.ErrCursorWithSort all fell past the classifier and were answered 500 —
// the same drift core/api/moduleerrors.go was written for, in the one member of
// the family that could not simply delegate.
//
// THE CODE AND THE VERDICT ARE NOT TOUCHED, and that is a decision rather than an
// omission. They are the work vocabulary, the console switches on them
// (web/src/features/work/work-section.tsx:55 reads the code and falls back to
// observation_unavailable), and inventing a name for a state this vocabulary has
// never had is a semantic call for whoever owns K1 — not a side effect of
// centralizing a status. So these four now answer 423/423/403/400 with the code
// still internal_error: honest about the refusal, honest that the work layer has
// no name for it yet. Naming them is left declared, not done.
func writeWorkError(w http.ResponseWriter, r *http.Request, err error) {
	if writeAccountFenceRefusal(w, err) {
		return
	}
	err = classifyWorkStoreError(err)
	status, code, verdict := http.StatusInternalServerError, "internal_error", VerdictUnknown
	// ⛔ `field` WAS LOST HERE, and half of the fix with it. `validate` and `plan` leave through
	// `assessmentFromError`, which does put it in `evidence_ref`; `apply` leaves HERE, and this
	// function read status/code/verdict and DROPPED the field. Result: the same command that in
	// `validate` told you «blocked_code (or code)» answered you MUTE in `apply`: half of the
	// three-phase path still forced you to guess. A cross-check uncovered it; my witness test
	// did not see it because it only exercised the validate path.
	campo := ""
	if we := asWorkError(err); we != nil {
		status, code, verdict = we.status, we.code, we.verdict
		campo = we.field
	} else if shared, _, ok := api.StoreErrorStatusForRequest(r.Context(), err); ok {
		// A caller who left is answered 408 here, asked of the request; the code
		// stays internal_error, as for the other shared statuses above.
		status = shared
	} else if auth.CanceledByCaller(r.Context(), err) || errors.Is(err, context.DeadlineExceeded) {
		// Asked of the request, not of the error alone: a cancellation under a
		// caller who is still there is the server's or a dependency's, and it is logged
		// as the fault it is in the arm below. A caller who left reaches here only with a
		// commit whose outcome is unknown, which keeps its 500.
		//
		// ⛔ A CLIENT THAT GOES AWAY IS NOT AN INCIDENT, and without this branch it was one.
		//
		// `classifyWorkStoreError` does not know these two (work_service.go), so they fell into
		// the arm below and EVERY navigation that abandons a work-plane request wrote an ERROR
		// line. It is the same noise defect that the third assertion of my own test exists to
		// prevent for classified errors, and I introduced it in the previous commit. A review of
		// my diff caught it.
		//
		// The module already treats these two separately elsewhere (work_outbox.go:971-973), so
		// this follows its precedent instead of inventing one.
		slog.Default().Debug("sessions: work-plane request abandoned by its caller",
			"err", redactErr(err))
	} else {
		// ⛔ THE ERROR WAS DESTROYED HERE, AND IT WAS THE ONLY COPY THERE WAS.
		//
		// An error that is not classified goes out as `internal_error`, and toward the
		// CLIENT that is correct and deliberate: the body leaks no internals. What cannot
		// be is that it is not kept on the SERVER either. Measured on 2026-08-24 against
		// a real engine: `POST …/lease/acquire?mode=apply` answered 500 and the request
		// log said `status=500 dur_ms=7` and nothing more. The operator has nowhere to
		// start, and neither does whoever wrote the code.
		//
		// There are 86 callers in four files of the work plane: the whole class
		// was blind. `redactErr` bounds the message as in the rest of the module.
		// `err.Error()` and NOT `redactErr`: this destination is the SERVER LOG, which has no
		// disclosure limit. `redactErr` cuts at 160 bytes and at the first line (a
		// budget written for a message that also travels in an API body), and a wrapped
		// store string (`work item …: mutate …: exec …: <cause>`) runs past it: what was
		// lost was exactly the root cause. The response body still carries nothing, which
		// is where the limit DOES apply.
		slog.Default().Error("sessions: unclassified work-plane error surfaced as internal_error",
			"err", err.Error())
	}
	cuerpo := map[string]any{
		"verdict": verdict, "code": code,
		"error": map[string]string{"code": code, "message": api.RequestBodyErrorMessage(err, code)},
	}
	if campo != "" {
		// Same key name as in `validate`/`plan`, so that the caller does not have to
		// look in two different places depending on the phase.
		cuerpo["evidence_ref"] = campo
	}
	writeJSON(w, status, cuerpo)
}
