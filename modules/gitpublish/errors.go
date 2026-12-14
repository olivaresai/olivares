// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"context"
	"errors"
	"net/http"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// Error is the closed refusal vocabulary of CONTRACT-J10-S3 §3.9.
type Error struct {
	Path, Class string
	Code        string
	Status      int
	// Intent names the intent the refusal concerns, when one exists.
	Intent model.ID
	// message is the answer's message when the code alone does not say what to
	// change: which field of a request is missing or wrong, or why the folder refused
	// a commit. Empty, the message is the code.
	message string
	// Reason is the cause of a commit_refused or nothing_to_ship, answered as the
	// envelope's reason so a client says that cause alone.
	Reason string
	// LeftOut and LeftOutTruncated carry the folder's left-out changes on a 409
	// nothing_to_ship with reason nothing_of_this_session (N11).
	LeftOut          []gp.LeftChange
	LeftOutTruncated bool
	// cause is why a host lookup failed (lookup_incomplete), for the operator's log
	// only (OnLookupFailure); it never reaches the answer.
	cause error
}

func (e *Error) Error() string { return "gitpublish: " + e.Code }

func refuse(code string, status int) *Error { return &Error{Code: code, Status: status} }

// invalidField refuses a request whose field is missing or wrong, naming the
// field and what it must be, so the caller knows what to change.
func invalidField(field, want string) *Error {
	return &Error{Code: errInvalid.Code, Status: errInvalid.Status, message: field + " " + want}
}

// incomplete refuses a request whose host lookup failed, keeping the cause for the log.
func incomplete(cause error) *Error {
	return &Error{Code: "lookup_incomplete", Status: http.StatusServiceUnavailable, cause: cause}
}

var (
	errNotFound          = refuse("not_found", http.StatusNotFound)
	errInvalid           = refuse("invalid_request", http.StatusBadRequest)
	errUnavailable       = refuse("authority_unavailable", http.StatusServiceUnavailable)
	errRuntimeCredential = refuse("runtime_credential_refused", http.StatusForbidden)
	errUnsupported       = refuse("unsupported_requirement", http.StatusUnprocessableEntity)
	errSeparationOfDuty  = refuse("separation_of_duty", http.StatusForbidden)
	errIdentityMismatch  = refuse("identity_mismatch", http.StatusForbidden)
)

func withIntent(e *Error, id model.ID) *Error {
	c := *e
	c.Intent = id
	return &c
}

// authError maps an A1 or A4 authorization error. A policy denial on a stored
// target is concealed as not_found; step-up and scoped grant keep their own
// answers; anything else is "nothing could be decided".
func authError(err error) *Error {
	switch {
	case errors.Is(err, auth.ErrStepUpPolicyUnavailable):
		return refuse("policy_unavailable", http.StatusServiceUnavailable)
	case errors.Is(err, auth.ErrStepUpRequired):
		return refuse("step_up_required", http.StatusForbidden)
	case errors.Is(err, auth.ErrScopedGrantRequired):
		return refuse("scoped_grant_required", http.StatusForbidden)
	case errors.Is(err, auth.ErrRouteDenied):
		return errNotFound
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return refuse("authority_expired", http.StatusServiceUnavailable)
	}
	return errUnavailable
}

// hostCode keeps only the bounded code of a host error.
func hostCode(err error) string {
	var he *gp.HostError
	if errors.As(err, &he) {
		return he.Code
	}
	return "unavailable"
}
