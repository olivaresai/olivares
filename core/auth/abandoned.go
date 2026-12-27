// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"
	"sync/atomic"
)

// A decision its caller did not wait for.
//
// Who a request is and what it may do are read from the store and the policy engines under
// the request's context. When the caller goes away (the console leaves the page, a client
// drops the connection) that context ends and every such read fails. A site that cannot
// complete its decision answers closed, as it must: the credential is not accepted, the
// right is not granted, the answer is 401, a refusal or 503. That is the right outcome and
// the wrong report: nobody was signed out, refused or let down by the server, and a log
// full of such lines hides the real one.
//
// The rule, in this one place. A decision that could not be completed BECAUSE ITS CALLER
// WENT AWAY is neither allowed nor refused. Nothing is granted: the site still returns
// its closed answer, and no site's flow changes here. Nothing is recorded as a failed
// sign-in or a denied authorization, and nothing is cached. The transport that holds the
// request answers it 408 request_abandoned (gRPC: Canceled). A decision that WAS made is
// answered and recorded as it was made, whatever happened earlier in the request.
//
// Three things, kept apart:
//
//   - CallerLeft is the one question, and it only reads. CanceledByCaller is the same
//     question for a boundary that holds an error.
//   - DecisionNotMade is the act of a site that could not complete a decision: it files
//     that outcome with the request. A decision that was completed files its own
//     (decided). So the request carries the outcome of ONE decision, its latest, and no
//     decision answers under the outcome of an earlier one.
//   - DecisionAbandoned is what the transport reads when it answers.
//
// A refusal that is no decision of this package (a module's own, reached from memory)
// files nothing, so it is answered under the latest outcome that was filed: after a
// question of the same request that its caller left undecided, it is answered 408. It
// grants nothing and leaves no authorization record either way.
//
// A decision that could not be completed because the SERVER's side failed stays what it is.
// The two are told apart by contexts only, never by an error's type or text alone (a store
// transaction whose context ended answers with errors that do not name a cancellation, and
// an error that does name one may be a dependency's):
//
//   - the caller went away when the request's own context, the one its transport made
//     (WithRequest), ended as context.Canceled with no other cause. net/http and gRPC end
//     it that way when the client disconnects or cancels;
//   - a deadline is the server's: a context.WithTimeout budget, the engine's or a
//     dependency's, ends as context.DeadlineExceeded, on the context the site read under.
//     So is a cancellation that names its cause (an errgroup's first error, the engine's
//     shutdown): context.Cause is then not context.Canceled.
//
// Outside a request (a queue, a job, the engine's own work) there is no caller to go away,
// and the rule never applies: CallerLeft is false. The same holds once a request was
// answered (EndRequest), for whatever work outlives it.
//
// What the contexts cannot tell, so that no boundary assumes more. A request's own context
// also ends as plain context.Canceled when the SERVER resets an HTTP/2 stream on its write
// deadline, and when a gRPC transport is closed under a call (grpc.Server.Stop; the engine
// stops with GracefulStop, which does not). Neither is reached by a decision today. A
// server failure that coincides with a caller who has left reads as the caller leaving.

type requestKey struct{}

// request is one request as its transport made it.
type request struct {
	own context.Context
	// undecided is the outcome of the request's latest decision: true when it was not
	// made because the caller went away, false once any later decision filed its own.
	undecided atomic.Bool
	// ended is set once the request was answered: it has no caller to go away any more.
	ended atomic.Bool
}

// WithRequest marks ctx as a request's own context. The transport calls it once, on the
// context it was handed, before anything is decided, and calls EndRequest on the context
// this returns when the request's handler has returned.
func WithRequest(ctx context.Context) context.Context {
	return context.WithValue(ctx, requestKey{}, &request{own: ctx})
}

// EndRequest says the request was answered. net/http and gRPC end a request's own context
// as a plain cancellation when its handler returns, which is the same end a caller going
// away gives it; work that outlives the request under a context that still carries its
// values would read every later cancellation as "the caller left". From here on the
// request has no caller, and CallerLeft is false.
func EndRequest(ctx context.Context) {
	if r, _ := ctx.Value(requestKey{}).(*request); r != nil {
		r.ended.Store(true)
	}
}

// InRequest reports whether ctx belongs to a request its transport marked, answered or not.
// It is false for the engine's own work (a queue, a job, a sweep), which no caller asked for.
func InRequest(ctx context.Context) bool {
	r, _ := ctx.Value(requestKey{}).(*request)
	return r != nil
}

// callerWentAway reports whether ctx ended because its caller went away, and for no reason
// the server gave.
func callerWentAway(ctx context.Context) bool {
	return context.Cause(ctx) == context.Canceled
}

// CallerLeft reports whether the request ctx belongs to was left by its own caller. It
// only reads, and it reads contexts only: the request's own context, the one its transport
// marked, and ctx, the context the work was done under. Both must have ended as a plain
// cancellation.
//
// It is false for a context no transport marked, for a request that was already answered
// (EndRequest), for a child context the server canceled under a caller who is still
// there, for a deadline (the request's own or a budget's), and for a cancellation that
// names its cause, as the engine's shutdown does. A dependency's
// error is not asked at all: an error that says "canceled" under a live caller changes
// nothing here.
func CallerLeft(ctx context.Context) bool {
	r, _ := ctx.Value(requestKey{}).(*request)
	return r != nil && !r.ended.Load() && callerWentAway(r.own) && callerWentAway(ctx)
}

// CanceledByCaller is the question for a boundary that holds an error and must choose
// between "the caller abandoned this" and a fault an operator has to hear about: err is a
// cancellation AND the request's own caller left (CallerLeft). Either alone is not enough.
// A cancellation under a live caller is the server's or a dependency's, and an error that
// is no cancellation is a fault whoever is listening.
func CanceledByCaller(ctx context.Context, err error) bool {
	return errors.Is(err, context.Canceled) && CallerLeft(ctx)
}

// DecisionNotMade is the act of a site that could not complete a decision and is about to
// answer closed. It files that outcome as the request's latest: not made because the caller
// went away (CallerLeft; the transport then answers 408), or not made for a reason of the
// server's, and then the closed answer stands as the site gives it. ctx is the context the
// decision read under. The site still returns its closed answer either way; a site that
// also logs or records asks CallerLeft for that.
func DecisionNotMade(ctx context.Context) {
	if r, _ := ctx.Value(requestKey{}).(*request); r != nil {
		r.undecided.Store(CallerLeft(ctx))
	}
}

// decided files a decision that was completed, allowed or refused: the answer given after
// it is that decision's, whatever was left undecided before.
func decided(ctx context.Context) {
	if r, _ := ctx.Value(requestKey{}).(*request); r != nil {
		r.undecided.Store(false)
	}
}

// DecisionAbandoned reports whether the request's latest decision was filed as not made
// because its caller went away. The transport asks it when the request is answered closed,
// and answers 408 request_abandoned instead. It is the filed outcome, not the question:
// a boundary that asks whether the caller left asks CallerLeft or CanceledByCaller.
func DecisionAbandoned(ctx context.Context) bool {
	r, _ := ctx.Value(requestKey{}).(*request)
	return r != nil && r.undecided.Load()
}
