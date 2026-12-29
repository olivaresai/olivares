// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// A connection that outlives its request's first answer.
//
// A request is authenticated and authorized once, when it arrives. Most are answered in
// milliseconds; some are not: a live stream (server-sent events), a terminal's output, a
// download, a gRPC stream. A person removed from the organization while such a connection
// is open must stop receiving on it, as their next request would be refused.
//
// So every request that carries a credential is watched while it is served: once it has
// lived standingRecheck, and every standingRecheck after that, the person's standing is
// asked again, from the credential they presented, as a new request asks it:
//
//   - the credential itself is checked again (Authenticate), and the organizations that
//     suspended them since. In each organization the request acts in, a role lower than the
//     one it was admitted with is a loss too: a connection opened as an administrator ends
//     when its person is made a viewer, and their next request is decided with the new role.
//     So is the end of a system administrator's right, and a limit to one workspace that was
//     not there, or was another;
//   - what the request was admitted to is asked again with the rights of now
//     (auth.Authorizer.StillAdmits): a scoped grant that carried it and was withdrawn, or has
//     expired, ends it.
//     Authenticating first returns the live credential version, so an
//     in-place session update such as step-up (ElevateSession) does not make the watch ask
//     about a stale version;
//   - in each organization the request acts in, their authority is reconstructed from the
//     store (ResolvePrincipalScope) using that live credential reference. The store
//     answering that their membership is gone or that the organization excluded them is a
//     loss (auth.TenantAccessLost), even when the same credential still signs them in to
//     another organization. A global credential is not reconstructed per organization
//     (ErrPrincipalScopeAdmissionRequired) and is judged by Authenticate alone; any other
//     resolution error means standing could not be proven and counts toward the grace.
//
// A loss ends the request at once: its context is canceled with ErrStandingLost, which
// every stream handler already waits on. A question that could not be answered (a store
// outage, a deadline) proves nothing and ends nothing at once; when standing stays unproven
// for standingUnverifiedGrace the request ends with ErrStandingUnverified, the same bound a
// terminal's shell has. A request answered before standingRecheck costs nothing: the watch
// never asks.
//
// The watch is installed where the credential is authenticated (authenticate, and the gRPC
// interceptors), so a stream cannot skip it: every route behind the engine's
// authentication is watched, whatever module serves it.

var (
	// standingRecheck is how often a request still being served asks its person's standing
	// again, and so the most it serves after a removal (plus one question).
	standingRecheck = 5 * time.Second
	// standingCheckDeadline bounds one question. A question that ran into it was not
	// answered, whatever its error says.
	standingCheckDeadline = 10 * time.Second
	// standingUnverifiedGrace is how long standing may stay unproven before the request ends.
	standingUnverifiedGrace = 5 * time.Minute
)

// ErrStandingLost is the cause of a request context the server ended because the person
// behind its credential lost their access while it was served.
var ErrStandingLost = errors.New("api: the person's access ended while the request was served")

// ErrStandingUnverified is the cause of a request context the server ended because the
// person's standing could not be proven for standingUnverifiedGrace.
var ErrStandingUnverified = errors.New("api: the person's standing could not be proven while the request was served")

type standingVerdict int

const (
	standingHolds standingVerdict = iota
	standingLost
	standingUnverified
)

type standingWatchKey struct{}

// standingWatch is one request's watch.
type standingWatch struct {
	s      *Server
	held   auth.Principal
	token  string
	reads  bool // the request changes nothing: what it names is still there to be asked about
	cancel context.CancelCauseFunc

	mu              sync.Mutex
	tenants         []model.TenantID
	admitted        []auth.Request // what the request was admitted to, without its principal
	timer           *time.Timer
	stopped         bool
	unverifiedSince time.Time
}

// watchStanding returns ctx watched for p, authenticated from token, acting in tenant (zero
// when the request names none yet), and the stop to call when the request was answered. reads says
// that the request changes nothing.
func (s *Server) watchStanding(ctx context.Context, p auth.Principal, token string, tenant model.TenantID, reads bool) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(ctx)
	w := &standingWatch{s: s, held: p, token: token, reads: reads, cancel: cancel}
	if !tenant.IsZero() {
		w.tenants = []model.TenantID{tenant}
	}
	w.mu.Lock()
	w.timer = time.AfterFunc(standingRecheck, w.check)
	w.mu.Unlock()
	return context.WithValue(ctx, standingWatchKey{}, w), func() {
		w.mu.Lock()
		w.stopped = true
		w.timer.Stop()
		w.mu.Unlock()
		cancel(nil)
	}
}

// noteStandingTenant adds tenant to the organizations the watched request acts in. A gRPC
// call names its organization in each message, after the watch began.
func noteStandingTenant(ctx context.Context, tenant model.TenantID) {
	w, ok := ctx.Value(standingWatchKey{}).(*standingWatch)
	if !ok || tenant.IsZero() {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !slices.Contains(w.tenants, tenant) {
		w.tenants = append(w.tenants, tenant)
	}
}

// noteStandingAdmission adds what the watched request was admitted to with its own credential. A request
// that may move or delete the one thing it names is not asked about it again: once that is done, the
// question has another answer.
func noteStandingAdmission(ctx context.Context, req auth.Request) {
	w, ok := ctx.Value(standingWatchKey{}).(*standingWatch)
	if !ok || !w.reads && req.Resource.ID != "" || req.Principal.Kind != w.held.Kind || req.Principal.UserID != w.held.UserID || req.Principal.CredID != w.held.CredID {
		return
	}
	req.Principal, req.EvidenceRedactor = auth.Principal{}, nil
	w.mu.Lock()
	defer w.mu.Unlock()
	if !slices.ContainsFunc(w.admitted, func(a auth.Request) bool { return reflect.DeepEqual(a, req) }) {
		w.admitted = append(w.admitted, req)
	}
}

// standingEnded is why the watch ended ctx's request, or nil when it did not.
func standingEnded(ctx context.Context) error {
	cause := context.Cause(ctx)
	if errors.Is(cause, ErrStandingLost) || errors.Is(cause, ErrStandingUnverified) {
		return cause
	}
	return nil
}

func (w *standingWatch) check() {
	w.mu.Lock()
	if w.stopped {
		w.mu.Unlock()
		return
	}
	tenants, admitted := slices.Clone(w.tenants), slices.Clone(w.admitted)
	w.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), standingCheckDeadline)
	verdict := w.s.standingNow(ctx, w.held, w.token, tenants, admitted)
	// Read before cancel(), which always leaves the context done: a question that ran into
	// its own deadline was not answered, and its refusal proves nothing.
	if ctx.Err() != nil && verdict == standingLost {
		verdict = standingUnverified
	}
	cancel()

	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopped {
		return
	}
	switch verdict {
	case standingHolds:
		w.unverifiedSince = time.Time{}
	case standingLost:
		w.end(ErrStandingLost)
		return
	default:
		if w.unverifiedSince.IsZero() {
			w.unverifiedSince = time.Now()
		}
		if time.Since(w.unverifiedSince) >= standingUnverifiedGrace {
			w.end(ErrStandingUnverified)
			return
		}
	}
	w.timer.Reset(standingRecheck)
}

// end cancels the request with why. w.mu is held.
func (w *standingWatch) end(why error) {
	w.stopped = true
	w.cancel(why)
	if w.s.log != nil {
		w.s.log.Info("api: a request ended with its person's standing", "actor", w.held.Actor(), "reason", why.Error())
	}
}

// standingNow asks the standing of held, authenticated from token, in tenants, and whether what
// it was admitted to still would be, as a new request would ask it.
func (s *Server) standingNow(ctx context.Context, held auth.Principal, token string, tenants []model.TenantID, admitted []auth.Request) standingVerdict {
	current, err := s.standingAuthenticate(ctx, token)
	switch {
	case errors.Is(err, auth.ErrUnauthenticated):
		return standingLost
	case err != nil:
		return standingUnverified
	}
	if held.Superadmin && !current.Superadmin {
		return standingLost
	}
	for _, tenant := range tenants {
		if current.SuspendedFrom(tenant) {
			return standingLost
		}
		// What it receives was chosen for the workspace its person was, or was not, limited to.
		if now, confined := current.ConfinedWorkspaceIn(tenant); confined {
			if was, had := held.ConfinedWorkspaceIn(tenant); !had || was != now {
				return standingLost
			}
		}
		// The request was authorized with a role that its credential has no more: what it still
		// receives is asked for again, by a new request.
		was, had := held.RoleIn(tenant)
		if now, _ := current.RoleIn(tenant); had && !auth.RoleCovers(now, was) {
			return standingLost
		}
	}
	unverified := false
	inTenant := map[model.TenantID]auth.Principal{} // current as a route that asks for evidence sees it
	if ref, ok := current.Ref(); ok {
		for _, tenant := range tenants {
			if _, member := held.RoleIn(tenant); !member && !held.Superadmin {
				continue // they never stood there: there is nothing to lose
			}
			resolved, err := s.standingResolve(ctx, ref, tenant)
			if auth.TenantAccessLost(err) || errors.Is(err, auth.ErrCredentialBindingCeiling) {
				// An in-place credential update (such as step-up ElevateSession) can bump the
				// session version between Authenticate and ResolvePrincipalScope. Re-authenticate
				// once: if the credential now carries a newer reference and is not suspended,
				// retry resolution with that live reference before declaring standing lost.
				fresh, aerr := s.standingAuthenticate(ctx, token)
				if errors.Is(aerr, auth.ErrUnauthenticated) {
					return standingLost
				}
				if aerr != nil {
					unverified = true
					continue
				}
				if fresh.SuspendedFrom(tenant) {
					return standingLost
				}
				freshRef, fok := fresh.Ref()
				if !fok || freshRef == ref {
					return standingLost
				}
				ref = freshRef
				resolved, err = s.standingResolve(ctx, ref, tenant)
				if auth.TenantAccessLost(err) || errors.Is(err, auth.ErrCredentialBindingCeiling) {
					return standingLost
				}
			}
			// A global credential is not reconstructed per organization
			// (ErrPrincipalScopeAdmissionRequired), so Authenticate above already decided
			// it. Any other error means standing in this organization could not be proven;
			// keep checking remaining tenants for a loss, and report standingUnverified
			// rather than swallowing the error.
			if err != nil && !errors.Is(err, auth.ErrPrincipalScopeAdmissionRequired) {
				unverified = true
			}
			if err == nil {
				inTenant[tenant] = resolved
			}
		}
	}
	for _, req := range admitted {
		req.Principal = current
		admits, decided := s.authz.StillAdmits(ctx, req)
		if resolved, ok := inTenant[req.Tenant]; ok && !admits {
			// A route that asks for evidence is admitted as the organization's own principal: a
			// system administrator enters as its owner.
			req.Principal = resolved
			var known bool
			admits, known = s.authz.StillAdmits(ctx, req)
			decided = decided && known
		}
		switch {
		case admits:
		case decided:
			return standingLost
		default:
			unverified = true
		}
	}
	if unverified {
		return standingUnverified
	}
	return standingHolds
}

// standingResolve reconstructs a credential's authority in one tenant; tests replace it to
// stand for a store that cannot answer.
func (s *Server) standingResolve(ctx context.Context, ref auth.PrincipalRef, tenant model.TenantID) (auth.Principal, error) {
	if s.standingResolver != nil {
		return s.standingResolver(ctx, ref, tenant)
	}
	return s.authr.ResolvePrincipalScope(ctx, ref, tenant)
}

// standingAuthenticate checks the credential again; tests replace it as standingResolve.
func (s *Server) standingAuthenticate(ctx context.Context, token string) (auth.Principal, error) {
	if s.standingAuthenticator != nil {
		return s.standingAuthenticator(ctx, token)
	}
	return s.authr.Authenticate(ctx, token)
}
