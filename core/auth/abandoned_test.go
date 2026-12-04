// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

// The rule tells a caller that went away from every end the server gives a context, by
// the contexts alone. The question only reads: asking it files nothing, and the outcome
// is filed by the site's own act.
func TestCallerLeftIsOnlyTheCallerGoingAway(t *testing.T) {
	canceled := func(parent context.Context) context.Context {
		ctx, cancel := context.WithCancel(parent)
		cancel()
		return ctx
	}
	expired := func(parent context.Context) context.Context {
		ctx, cancel := context.WithDeadline(parent, time.Now().Add(-time.Second))
		t.Cleanup(cancel)
		return ctx
	}
	withCause := func(parent context.Context) context.Context {
		ctx, cancel := context.WithCancelCause(parent)
		cancel(errors.New("the server is shutting down"))
		return ctx
	}
	budget := func(parent context.Context) context.Context {
		ctx, cancel := context.WithTimeout(parent, time.Hour)
		t.Cleanup(cancel)
		return ctx
	}
	for _, tc := range []struct {
		name string
		// own is the request's own context; site derives the one the decision read under.
		own  context.Context
		site func(context.Context) context.Context
		want bool
	}{
		{"the caller is still there", context.Background(), budget, false},
		{"the caller went away", canceled(context.Background()), budget, true},
		{"the caller went away, read on the request's own context", canceled(context.Background()), nil, true},
		{"the request's own deadline passed", expired(context.Background()), nil, false},
		{"the server ended the request and said why", withCause(context.Background()), nil, false},
		{"the decision's budget ran out and the caller is still there", context.Background(), expired, false},
		{"the decision's budget ran out before the caller went away", nil, nil, false},
		{"the server canceled the decision's context, not the caller", context.Background(), canceled, false},
		{"the decision read under a context detached from the caller", canceled(context.Background()),
			func(ctx context.Context) context.Context { return context.WithoutCancel(ctx) }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			own, site := tc.own, tc.site
			var ctx context.Context
			if own == nil {
				// The budget expires first; only then does the caller leave.
				parent, leave := context.WithCancel(context.Background())
				ctx = expired(WithRequest(parent))
				<-ctx.Done()
				leave()
			} else {
				ctx = WithRequest(own)
				if site != nil {
					ctx = site(ctx)
				}
			}
			if got := CallerLeft(ctx); got != tc.want {
				t.Fatalf("CallerLeft = %v, want %v", got, tc.want)
			}
			// A cancellation is the caller's only when the caller left; an error that is
			// no cancellation never is, whoever left.
			if got := CanceledByCaller(ctx, fmt.Errorf("read: %w", context.Canceled)); got != tc.want {
				t.Fatalf("CanceledByCaller(a cancellation) = %v, want %v", got, tc.want)
			}
			for _, fault := range []error{nil, errors.New("disk full"), context.DeadlineExceeded} {
				if CanceledByCaller(ctx, fault) {
					t.Fatalf("CanceledByCaller(%v) = true: an error that is no cancellation was read as the caller leaving", fault)
				}
			}
			if DecisionAbandoned(ctx) {
				t.Fatal("asking whether the caller left filed a decision as abandoned")
			}
			// The site's act files the outcome, and files what the question answers.
			DecisionNotMade(ctx)
			if got := DecisionAbandoned(ctx); got != tc.want {
				t.Fatalf("after DecisionNotMade, DecisionAbandoned = %v, want %v", got, tc.want)
			}
		})
	}

	// No request, no caller to go away: a job's canceled context is never abandoned.
	job := canceled(context.Background())
	DecisionNotMade(job)
	if CallerLeft(job) || CanceledByCaller(job, context.Canceled) || DecisionAbandoned(job) {
		t.Fatal("a context no transport marked was treated as an abandoned request")
	}
}

// The filed outcome is one decision's, the latest. A decision that could not be made for a
// reason of the server's files that, also after an earlier one its caller did not wait for:
// its closed answer is the server's failure, not an abandoned request.
func TestADecisionTheServerFailedIsNotFiledUnderAnEarlierAbandonedOne(t *testing.T) {
	own, leave := context.WithCancel(context.Background())
	ctx := WithRequest(own)
	// A later decision's budget, which runs out while the caller is still there.
	spent, cancel := context.WithDeadline(ctx, time.Now().Add(-time.Second))
	defer cancel()
	<-spent.Done()
	leave()
	DecisionNotMade(ctx)
	if !DecisionAbandoned(ctx) {
		t.Fatal("a decision whose caller left was not filed as abandoned")
	}
	// The next decision read under that budget, and the budget is what ended it.
	DecisionNotMade(spent)
	if DecisionAbandoned(ctx) {
		t.Fatal("a decision whose own budget ran out was answered under the earlier decision's outcome")
	}
}

// A request that was answered has no caller left to go away: its own context ends as a
// plain cancellation when its handler returns, and work that kept its values is the
// server's own from then on.
func TestCallerLeftIsFalseOnceTheRequestWasAnswered(t *testing.T) {
	own, end := context.WithCancel(context.Background())
	ctx := WithRequest(own)
	work, stop := context.WithCancel(context.WithoutCancel(ctx))
	EndRequest(ctx)
	end()
	stop()
	if CallerLeft(work) || CallerLeft(ctx) || CanceledByCaller(work, context.Canceled) {
		t.Fatal("a cancellation after the request was answered was read as its caller leaving")
	}

	// The caller of a request still being served does leave, under the same contexts.
	own, leave := context.WithCancel(context.Background())
	ctx = WithRequest(own)
	leave()
	if !CallerLeft(ctx) {
		t.Fatal("a caller that left a request still being served was not seen")
	}
}

// erroring is a policy engine whose evaluation fails.
type erroring struct{}

func (erroring) Evaluate(context.Context, Request) (Decision, error) {
	return Decision{}, errors.New("the policy store is unreachable")
}

// The authorizer still denies when its evaluation fails, whoever went away; what changes
// is that an abandoned evaluation is not kept as a denial, and that a decision an engine
// reached afterwards makes the request's answer a refusal again.
func TestAbandonedEvaluationDeniesAndIsNotRetained(t *testing.T) {
	admin := newPrincipal(KindUser, "user-1", "cred-1", true, "Root", nil, nil)
	req := Request{Principal: admin, Permission: "agent:write", Tenant: "tenant-1"}
	for _, tc := range []struct {
		name      string
		abandoned bool
	}{{"the caller went away", true}, {"the server failed", false}} {
		t.Run(tc.name, func(t *testing.T) {
			own, leave := context.WithCancel(context.Background())
			defer leave()
			if tc.abandoned {
				leave()
			}
			var kept []AuthorizationRecord
			ctx := WithAuthorizationRecording(WithRequest(own), func(r AuthorizationRecord) { kept = append(kept, r) })

			if dec := NewAuthorizer(erroring{}).Authorize(ctx, req); dec.Allow {
				t.Fatal("an evaluation that failed allowed the request")
			}
			if got := DecisionAbandoned(ctx); got != tc.abandoned {
				t.Fatalf("DecisionAbandoned = %v, want %v", got, tc.abandoned)
			}
			if want := map[bool]int{true: 0, false: 1}[tc.abandoned]; len(kept) != want {
				t.Fatalf("%d denials kept, want %d", len(kept), want)
			}

			// A refusal reached with no engine to fail is a decision, and is the answer.
			viewer := newPrincipal(KindUser, "user-2", "cred-2", false, "Viewer", nil, nil)
			if dec := NewAuthorizer(nil).Authorize(ctx, Request{Principal: viewer, Permission: "agent:write", Tenant: "tenant-1"}); dec.Allow {
				t.Fatal("a person with no role was allowed")
			}
			if DecisionAbandoned(ctx) {
				t.Fatal("a refusal the authorizer reached left the request abandoned")
			}
		})
	}
}

// The governed door's decision (AuthorizeRoute). A denial it established stays a denial,
// and is kept, when the caller leaves as it returns: the caller leaves in the authorization
// sink, which the decision calls after it filed its outcome and before it returns.
func TestGovernedDenialStaysADenialWhenItsCallerLeaves(t *testing.T) {
	f, principal := routeParityPrincipal(t, RoleViewer)
	req := routeParityRequest(principal, f.tenant, scopedGrantRoute())
	own, leave := context.WithCancel(context.Background())
	defer leave()
	var kept []AuthorizationRecord
	ctx := WithAuthorizationRecording(WithRequest(own), func(r AuthorizationRecord) {
		kept = append(kept, r)
		leave()
	})
	_, err := NewAuthorizer(nil).AuthorizeRoute(ctx, req)
	if !errors.Is(err, ErrRouteDenied) {
		t.Fatalf("a viewer without the grant = %v, want ErrRouteDenied", err)
	}
	if len(kept) == 0 || own.Err() == nil {
		t.Fatalf("the denial was not handed to the record (%d kept), so the caller never left", len(kept))
	}
	for _, r := range kept {
		if r.Outcome != EvidenceDeny {
			t.Errorf("the governed denial was kept as %v, want a denial", r.Outcome)
		}
	}
	if DecisionAbandoned(ctx) {
		t.Fatal("a denial the governed decision established was filed as abandoned: its 403 would be answered 408")
	}
}
