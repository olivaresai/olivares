// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"cmp"
	"context"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// A SESSION TAKEN FROM THE PERSON WHO STARTED IT.
//
// Most sessions end because their launcher stops them or their tool is done, and that is
// nobody else's news. Some are ended against their launcher: another person stops one, the
// launcher's access ends, an emergency stop reaches it, a policy cuts it. A system that trusts
// this server's sessions needs to know of those and of no others, so each stop says so where it
// is made, in the same step that marks the run as stopped, and the run's finalizer tells
// Dependencies.OnSessionRevoked once the process is gone. Nothing reads it back from the
// sentence a person sees.

// SessionRevocationCause says what took a session from the person who started it.
type SessionRevocationCause string

const (
	// RevokedByAnotherPerson: somebody other than its launcher stopped it.
	RevokedByAnotherPerson SessionRevocationCause = "another_person"
	// RevokedAccessEnded: its launcher was switched off, removed or left without access here.
	RevokedAccessEnded SessionRevocationCause = "access_ended"
	// RevokedAccessChanged: what its launcher may do changed; a resume has the new access.
	RevokedAccessChanged SessionRevocationCause = "access_changed"
	// RevokedSecretGrant: a secret it holds is no longer granted to its launcher.
	RevokedSecretGrant SessionRevocationCause = "secret_grant_ended"
	// RevokedEmergencyStop: an emergency stop covers it.
	RevokedEmergencyStop SessionRevocationCause = "emergency_stop"
	// RevokedByPolicy: the inspection of what it did ended it (StopSessionForPolicy).
	RevokedByPolicy SessionRevocationCause = "policy"
	// RevokedRepeatedDenials: it spent its budget of policy denials with nobody watching.
	RevokedRepeatedDenials SessionRevocationCause = "repeated_denials"
)

// SessionRevocation is one session that was taken from its launcher and whose process is gone.
type SessionRevocation struct {
	Tenant model.TenantID
	// SessionRef is the session's canonical ID, the one a person and the other gates know it by.
	SessionRef string
	Cause      SessionRevocationCause
}

type (
	stopperKey    struct{}
	revocationKey struct{}
)

// withStopper names in ctx the person a stop is made for.
func withStopper(ctx context.Context, p auth.Principal) context.Context {
	return context.WithValue(ctx, stopperKey{}, auth.PersonRefOf(p))
}

// withRevocation hands the cause a session ended with to the stop of the sessions its agent
// started below it.
func withRevocation(ctx context.Context, cause SessionRevocationCause) context.Context {
	return context.WithValue(ctx, revocationKey{}, cause)
}

// stopCauseOf is a context of its own that keeps only what revocationOf reads from ctx.
func stopCauseOf(ctx context.Context) context.Context {
	cause := context.Background()
	for _, key := range []any{revocationKey{}, stopperKey{}} {
		if value := ctx.Value(key); value != nil {
			cause = context.WithValue(cause, key, value)
		}
	}
	return cause
}

// revocationOf is what a stop of lr made with ctx takes it from its launcher for, "" when it does
// not: the launcher's own stop, or one that names nobody because the engine makes it for itself.
func revocationOf(ctx context.Context, lr *liveRun) SessionRevocationCause {
	if cause, ok := ctx.Value(revocationKey{}).(SessionRevocationCause); ok {
		return cause
	}
	by, ok := ctx.Value(stopperKey{}).(auth.PersonRef)
	if !ok {
		return ""
	}
	launcher := auth.PersonRefFromActor(lr.claim.Holder)
	if lr.stopDims.OwnerRef != "" {
		launcher.User = lr.stopDims.OwnerRef // a run started with a token names its account here
	}
	// AcceptWhenUndetermined: a credential with no account that did not start the run is not
	// known to be its launcher's, and a revocation too many is the safe one to tell.
	if other, _ := auth.TwoDistinctPeople(launcher, by, auth.AcceptWhenUndetermined); other {
		return RevokedByAnotherPerson
	}
	return ""
}

// tellRevoked tells the one listener that lr's session was taken from its launcher. finalize
// calls it once, after the run's end is recorded.
func (m *Module) tellRevoked(lr *liveRun, cause SessionRevocationCause) {
	if cause == "" || m.rt == nil || m.rt.OnSessionRevoked == nil {
		return
	}
	m.rt.OnSessionRevoked(SessionRevocation{Tenant: lr.tenant, SessionRef: cmp.Or(lr.claim.SID, lr.runRef), Cause: cause})
}
