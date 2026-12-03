// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/runtime"
	"github.com/olivaresai/olivares/core/store"
)

// ssoclaimsprune.go keeps the claims debug view's 24 hours a storage limit
// (core/auth federation_claims.go): a sign-in's asserted identity is removed from the
// deployment settings document, and so from every later backup of it, within
// ssoClaimsPruneInterval of turning SSOClaimsRetention old, whether or not anyone signs in
// or opens the view. It runs on the runtime's existing periodic scheduler (the
// retention-sweep precedent, retentionsweep.go), and only on the active writer: a standby
// gates out per tick and a promoted standby prunes on its next one.

const (
	ssoClaimsPruneJobName  = "sso-claims-prune"
	ssoClaimsPruneInterval = 5 * time.Minute
)

// ssoClaimsPruneLoop drives the periodic prune.
type ssoClaimsPruneLoop struct {
	// prune removes the expired claims and says how many it removed (PruneSSOClaims).
	prune func(context.Context) (int, error)
	// active says this node is the active writer.
	active func() bool
	log    *slog.Logger
}

// newSSOClaimsPruneLoop builds the loop over the engine's federation service and store; nil
// when the engine has no federation service.
func newSSOClaimsPruneLoop(fed *auth.FederationService, st store.Store, log *slog.Logger) *ssoClaimsPruneLoop {
	if fed == nil || st == nil {
		return nil
	}
	return &ssoClaimsPruneLoop{prune: fed.PruneSSOClaims, active: func() bool { return st.Leader().Active() }, log: log}
}

// register schedules the prune on the runtime's own scheduler (before Start).
func (l *ssoClaimsPruneLoop) register(rt *runtime.Runtime) error {
	return rt.SchedulePeriodic(ssoClaimsPruneJobName, ssoClaimsPruneInterval, false, l.runOnce)
}

// runOnce prunes on the active writer. A failure is logged and the next tick tries again;
// the log carries the count only, never a claim.
func (l *ssoClaimsPruneLoop) runOnce(ctx context.Context) error {
	if !l.active() {
		return nil
	}
	dropped, err := l.prune(ctx)
	if err != nil {
		l.log.Warn("sso-claims-prune: could not remove the expired sign-in claims; the next tick tries again", "err", err)
		return nil
	}
	if dropped > 0 {
		l.log.Info("sso-claims-prune: removed expired sign-in claims", "entries", dropped)
	}
	return nil
}
