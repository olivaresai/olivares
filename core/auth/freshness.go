// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

// ErrRightsDataStale refuses a new sign-in or the administrative step-up because
// the data that grants the account its rights is older than its source allows.
// It is the one stable refusal of the freshness port; nothing already issued is
// touched.
//
// It also matches ErrStepUpRequired, as the policy's own step-up error does, so
// every consumer that classifies a refused floor keeps its answer; the ones that
// can tell them apart test ErrRightsDataStale first.
var ErrRightsDataStale error = rightsStaleError{}

type rightsStaleError struct{}

func (rightsStaleError) Error() string {
	return "auth: the data that grants this account's rights is out of date; ask an administrator to refresh it"
}

func (rightsStaleError) Is(target error) bool { return target == ErrStepUpRequired }

// ErrRightsDataUnavailable refuses the same acts because the freshness port did not answer: how old
// the data is was not read, so nothing says it is out of date. Nothing was changed, and the same
// request may succeed once the port answers. It also matches ErrStepUpPolicyUnavailable, the other
// answer a step-up gate could not read, so every consumer of that one answers 503; the ones that
// can tell them apart test ErrRightsDataUnavailable first (503 "rights_data_unavailable").
var ErrRightsDataUnavailable error = rightsUnavailableError{}

// RightsDataUnavailableSentence is the message a person reads for ErrRightsDataUnavailable, on REST
// and on gRPC: fixed text, so no read's error reaches the caller.
const RightsDataUnavailableSentence = "The server could not check that this account's rights are up to date, so nothing was changed. Try again in a few seconds."

type rightsUnavailableError struct{}

func (rightsUnavailableError) Error() string { return "auth: " + RightsDataUnavailableSentence }

func (rightsUnavailableError) Is(target error) bool { return target == ErrStepUpPolicyUnavailable }

// FreshnessSource is the optional port a source of rights data fills: for a
// user it returns the instant after which that data is too old, or the zero time
// when nothing bounds it (no data of that source, or a source without a limit).
// The composition root installs it; core names no source. It is called outside
// any store transaction and must be cheap. An error refuses (deny closed).
type FreshnessSource func(ctx context.Context, user model.ID) (notAfter time.Time, err error)

// WithFreshnessSource installs the optional port once before serving. Without
// it (the default) no sign-in and no step-up is ever refused for freshness.
func (a *Authenticator) WithFreshnessSource(src FreshnessSource) *Authenticator {
	a.freshness = src
	return a
}

// requireFresh is the one question both uses ask: a new sign-in and the
// administrative step-up. A port that cannot answer refuses too, and the decision is filed
// as not made, so that a caller who left is answered 408 (abandoned.go).
func (a *Authenticator) requireFresh(ctx context.Context, user model.ID) error {
	switch a.checkFresh(ctx, user, true) {
	case rightsCurrent:
		return nil
	case rightsUnread:
		DecisionNotMade(ctx)
		return ErrRightsDataUnavailable
	default:
		return ErrRightsDataStale
	}
}

// freshnessReason is the reason the ledger records for a refusal of requireFresh, and
// whether it records it: a caller who left before the port answered was refused nothing.
func freshnessReason(ctx context.Context, refusal error) (reason string, refused bool) {
	if errors.Is(refusal, ErrRightsDataUnavailable) {
		return "rights_data_unavailable", !CallerLeft(ctx)
	}
	return "rights_data_stale", true
}

// rightsMark is what the freshness port said of a session's rights data. Every mark but
// rightsCurrent refuses the administrative step-up.
type rightsMark uint8

const (
	rightsCurrent rightsMark = iota
	rightsPast               // the data's instant has passed
	rightsUnread             // the port did not answer
)

// checkFresh is requireFresh; logFailure says whether a port failure is logged
// (a sign-in or ceremony, rare) or not (every authenticated request, which would
// flood the log while the source is down).
func (a *Authenticator) checkFresh(ctx context.Context, user model.ID, logFailure bool) rightsMark {
	if a.freshness == nil {
		return rightsCurrent
	}
	notAfter, err := a.freshness(ctx, user)
	if err != nil {
		if logFailure && !CallerLeft(ctx) {
			a.log.Error("auth: freshness source failed", "err", err)
		}
		return rightsUnread
	}
	if !notAfter.IsZero() && !a.clock.Now().Time().Before(notAfter) {
		return rightsPast
	}
	return rightsCurrent
}

// withFreshness marks a session principal whose data is past its instant, so
// StepUpSatisfied refuses it. The principal and its session otherwise stay as
// they are. Call it outside a store transaction.
//
// ponytail: one port read per authenticated session request, two on a governed
// route (Authenticate and ResolvePrincipalScope), while a port is installed
// (none in Community); upgrade to a per-instant cache when the source's owner
// measures that read as costly.
func (a *Authenticator) withFreshness(ctx context.Context, p Principal) Principal {
	if a.freshness != nil && p.Kind == KindUser {
		p.rightsStale = a.checkFresh(ctx, p.UserID, false)
	}
	return p
}

// staleOr is the refusal of a failed step-up or floor: the freshness refusal when p's data
// is past its instant or was not read, else refusal.
func staleOr(p Principal, refusal error) error {
	switch p.rightsStale {
	case rightsCurrent:
		return refusal
	case rightsUnread:
		return ErrRightsDataUnavailable
	default:
		return ErrRightsDataStale
	}
}

// StepUpRefusal is the error a failed administrative step-up answers with:
// ErrRightsDataStale when p's data is past its instant, ErrRightsDataUnavailable when that
// could not be read, ErrStepUpPolicyUnavailable when the gate refused only because the policy
// could not be read, else the policy's own step-up requirement.
func StepUpRefusal(ctx context.Context, p Principal) error {
	return staleOr(p, stepUpOrUnavailable(ctx, p, StepUpRequiredFor(StepUpPolicyFrom(ctx))))
}

// stepUpOrUnavailable is refusal, the answer of a step-up gate that refused p, unless the
// one reason for the refusal is a read that failed (stepUpAnswer's unread): then it is
// ErrRightsDataUnavailable or ErrStepUpPolicyUnavailable, whichever was not read. Ask it with
// the context the gate asked, so both read the same memoised policy.
func stepUpOrUnavailable(ctx context.Context, p Principal, refusal error) error {
	switch _, unread := stepUpAnswer(ctx, p); {
	case !unread:
		return refusal
	case p.rightsStale == rightsUnread:
		return ErrRightsDataUnavailable
	default:
		return ErrStepUpPolicyUnavailable
	}
}

// requireFreshSignIn is requireFresh for a new sign-in: a refusal also lands on
// the ledger as a blocked login, so an account that should no longer sign in
// leaves a trace of each attempt.
func (a *Authenticator) requireFreshSignIn(ctx context.Context, user model.ID, ip string) error {
	err := a.requireFresh(ctx, user)
	if reason, refused := freshnessReason(ctx, err); err != nil && refused {
		a.auditLoginBlocked(ctx, "user:"+user.String(), ip, reason)
	}
	return err
}
