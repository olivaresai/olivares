// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"errors"
	"time"
)

// A running launch keeps its lease (claim.go, defaultLeaseTTL) by renewing it every half
// lease (credentialHeartbeatInterval) and checking, on the same timer, that the run is still
// its own (assertRunAuthority, assertRuntimeIncarnation). A failed renewal or check used to
// end the session at once whatever the failure was, so on a busy host a store that answered
// late or busy (a write lock held while the estate was seeded, a raced write to the claim
// row) ended a working session with half its lease left, and the next turn to it was refused
// as «the session authority is no longer valid».
//
// Now only an answer that settles the authority ends the session: the lease has lapsed, is
// held by another or is gone, or the store refused the launch as no longer the run's (a 4xx
// verdict). Any other failure keeps the session and the timer tries again soon
// (renewalRetryInterval), until the lease lapses by the launch's own last renewal: the session
// then ends, and its reason says that the lease lapsed before the store answered. So a
// session never runs past its lease without a renewal, which is all a lease grants, and a
// revoked or ended session is refused exactly as before: its next check settles it.

// renewalRetryInterval is how soon a renewal or check that failed without settling anything
// is tried again; a lease of five minutes leaves room for many attempts.
const renewalRetryInterval = 10 * time.Second

// runtimeAuthorityLost reports an answer that settles a launch's authority.
func runtimeAuthorityLost(err error) bool {
	if errors.Is(err, ErrLeaseLost) || errors.Is(err, ErrNoClaim) || errors.Is(err, errLapseNotRecorded) {
		return true
	}
	var refused *runErr
	return errors.As(err, &refused) && refused.status >= 400 && refused.status < 500
}

// renewalFailed decides what a failed renewal or authority check (what) means for the running
// launch lr. It ends the session, and reports false, when err settles that the authority is
// gone or when the lease has lapsed by the launch's own last renewal; otherwise it keeps the
// session, asks the heartbeat to try again soon, and reports true.
func (m *Module) renewalFailed(lr *liveRun, what string, err error) bool {
	switch {
	case runtimeAuthorityLost(err):
		m.warnf("sessions: "+what+"; stopping process", "run_ref", lr.runRef, "err", redactErr(err))
		m.terminateForRuntimeCredentialFailure(lr, what)
		return false
	case !m.leaseHeld(lr):
		m.warnf("sessions: "+what+" until the lease lapsed; stopping process", "run_ref", lr.runRef, "err", redactErr(err))
		m.terminateForRuntimeCredentialFailure(lr, what+": the session's lease lapsed before the server's store answered")
		return false
	}
	m.warnf("sessions: "+what+"; the session keeps running and the renewal is tried again before its lease lapses",
		"run_ref", lr.runRef, "err", redactErr(err))
	lr.mu.Lock()
	lr.renewSoon = true
	lr.mu.Unlock()
	return true
}

// leaseRenewed records the expiry a successful renewal gave the launch's lease.
func (m *Module) leaseRenewed(lr *liveRun, lease Lease) {
	lr.mu.Lock()
	if lease.ExpiresAt.After(lr.leaseExpires) {
		lr.leaseExpires = lease.ExpiresAt
	}
	lr.mu.Unlock()
}

// leaseHeld reports whether the launch's lease, as last granted to it, has not lapsed yet. A
// launch that knows no expiry holds none.
func (m *Module) leaseHeld(lr *liveRun) bool {
	lr.mu.Lock()
	expires := lr.leaseExpires
	if expires.IsZero() {
		expires = lr.claim.ExpiresAt
	}
	lr.mu.Unlock()
	return !expires.IsZero() && m.now().Before(expires)
}

// nextRenewal is how long the heartbeat waits before its next attempt: interval, or
// renewalRetryInterval when the last attempt failed without settling anything.
func (m *Module) nextRenewal(lr *liveRun, interval time.Duration) time.Duration {
	lr.mu.Lock()
	soon := lr.renewSoon
	lr.renewSoon = false
	lr.mu.Unlock()
	if soon && renewalRetryInterval < interval {
		return renewalRetryInterval
	}
	return interval
}
