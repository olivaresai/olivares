// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/olivaresai/olivares/core/api"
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
	campo, message := "", ""
	if we := asWorkError(err); we != nil {
		status, code, verdict = we.status, we.code, we.verdict
		campo, message = we.field, workErrorMessage(we)
	} else if shared, _, ok := api.StoreErrorStatusForRequest(r.Context(), err); ok {
		// A caller who left is answered 408 here, asked of the request; the code
		// stays internal_error, as for the other shared statuses above.
		status = shared
	} else {
		// The body says internal_error and no more; why goes to the server's log, with the
		// request id. A caller who left (they reach here only with a commit whose outcome is
		// unknown, which keeps its 500) is no fault and logs nothing. A deadline is the
		// server's own budget, and is one.
		api.LogRequestFailed(r.Context(), fmt.Errorf("unclassified work-plane error: %w", err))
	}
	if message == "" {
		message = code
	}
	cuerpo := map[string]any{
		"verdict": verdict, "code": code,
		"error": map[string]string{"code": code, "message": api.RequestBodyErrorMessage(err, message)},
	}
	if campo != "" {
		// Same key name as in `validate`/`plan`, so that the caller does not have to
		// look in two different places depending on the phase.
		cuerpo["evidence_ref"] = campo
	}
	writeJSON(w, status, cuerpo)
}

// workAnswers is the sentence a person reads for each code these answers carry. The codes
// here are the ones session code of every build writes; the work items add theirs in
// work_answers.go.
var workAnswers = map[string]string{
	"invalid_command": "The request is not valid.",
	"forbidden":       "You do not have permission to do this.",
	"not_found":       "This does not exist, or you cannot open it.",
}

// workErrorMessage is the sentence of one refusal: its own when the handler wrote one, else
// the one of its code, with the field at fault when the refusal names one. It is "" for a
// code without a sentence, whose answer says the code as before.
func workErrorMessage(e *workError) string {
	message := e.message
	if message == "" {
		message = workAnswers[e.code]
	}
	if message != "" && e.message == "" && e.field != "" {
		message += " Check " + e.field + "."
	}
	return message
}
