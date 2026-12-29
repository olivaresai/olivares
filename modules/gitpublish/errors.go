// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// Error is the closed refusal vocabulary of CONTRACT-J10-S3 §3.9.
type Error struct {
	// Path, Commit and Class are the first of what a secret_detected found; Commit as in FoundSecret.
	Path, Commit, Class string
	Code                string
	Status              int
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

// namedSecrets lists everything that was found, for a person to read. An approval request holds
// 4096 characters, so a very long list ends in how many more there are.
func namedSecrets(found []FoundSecret) string {
	const enough = 2500
	var list strings.Builder
	for i, f := range found {
		if list.Len() > enough {
			fmt.Fprintf(&list, " and %d more", len(found)-i)
			break
		}
		if i > 0 {
			list.WriteString(", ")
		}
		list.WriteString(f.Path)
		if f.Commit != "" {
			list.WriteString(" of commit " + shortSHA(f.Commit))
		}
	}
	if len(found) == 1 {
		return list.String()
	}
	return fmt.Sprintf("%d places (%s)", len(found), list.String())
}

// wayOut is what a person can always do about commits that give a credential, also where nobody
// else can approve them. The commits themselves are changed: a push sends the history, so one more
// commit on top would send the credential too. found has the oldest first, and a rewrite from that
// one reaches the others.
//
// The server cannot always tell that the remote has a commit already: it compares with the
// remote's branches and tags, and one that moved on may name a commit this server never got. Such a
// commit is not to be rewritten, and an updated branch says that the remote has it.
func wayOut(found []FoundSecret) string {
	for _, f := range found {
		if f.Commit != "" {
			return "rewrite that commit without it (git rebase -i " + shortSHA(f.Commit) + "~1, or git rebase -i --root when it is the first commit) and publish again; removing it in a later commit leaves it in the history. If the remote has that commit already, leave it as it is: bring the branch up to date with the remote and publish again"
		}
	}
	return "remove it from the file, amend the commit (git commit --amend) and publish again"
}

// secretDetected refuses a publication that gives credentials.
func secretDetected(found []FoundSecret) *Error {
	return &Error{Code: "secret_detected", Status: http.StatusForbidden, Path: found[0].Path, Commit: found[0].Commit, Class: "secret.credential",
		message: "What would be sent contains what looks like a credential in " + namedSecrets(found) + ", so nothing was sent. To publish, " + wayOut(found) + "."}
}

// mismatched is a content_mismatch that says what does not match and how to go on: the code
// alone says neither, so every content_mismatch is made here or by notInFolder.
func mismatched(format string, args ...any) *Error {
	e := refuse("content_mismatch", http.StatusUnprocessableEntity)
	e.message = fmt.Sprintf(format, args...)
	return e
}

// The causes of a content_mismatch a person can act on: the host's branch holds commits
// the session's folder does not have.
const (
	reasonBaseNotInFolder   = "base_not_in_folder"
	reasonBranchNotInFolder = "branch_not_in_folder"
)

// notInFolder refuses a change the engine cannot compare with branch on the host, whose
// current commit is not in the change's history, and says how to go on. base tells the
// branch the change goes into from the branch it is pushed to.
func notInFolder(branch string, base bool) *Error {
	e := refuse("content_mismatch", http.StatusUnprocessableEntity)
	if base {
		e.Reason = reasonBaseNotInFolder
		e.message = fmt.Sprintf("Branch %s on the Git host has commits this folder does not have, so the change cannot be compared with it. Fetch and merge (or rebase onto) %s in the session's folder, then ship again.", branch, branch)
		return e
	}
	e.Reason = reasonBranchNotInFolder
	e.message = fmt.Sprintf("Branch %s on the Git host already holds commits this folder does not have. Nothing was overwritten. Fetch and merge that branch in the session's folder, or work on a branch with another name, then ship again.", branch)
	return e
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
	case errors.Is(err, auth.ErrRightsDataUnavailable):
		return &Error{Code: "rights_data_unavailable", Status: http.StatusServiceUnavailable, message: auth.RightsDataUnavailableSentence}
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
