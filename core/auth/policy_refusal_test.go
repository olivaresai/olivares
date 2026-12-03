// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
package auth

import (
	"context"
	"errors"
	"testing"
)

type lateScopedPolicy struct {
	effect Effect
	err    error
	panic  bool
}

func (p lateScopedPolicy) Scoped(context.Context, Request) (ScopedDecision, error) {
	if p.panic {
		panic("unavailable")
	}
	return ScopedDecision{Effect: p.effect, Reason: "authored forbid", Class: ClassPolicy}, p.err
}

type lateOverlayPolicy bool

func (p lateOverlayPolicy) Evaluate(context.Context, Request) (Decision, error) {
	return Decision{Allow: bool(p), Reason: "overlay", Class: ClassPolicy}, nil
}

func TestLatePolicyQuestionNeverGrantsAndFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name    string
		scoped  lateScopedPolicy
		overlay bool
		refused bool
	}{
		{"authored forbid", lateScopedPolicy{effect: EffectForbid}, true, true},
		{"authored permit cannot grant", lateScopedPolicy{effect: EffectGrant}, false, true},
		{"abstain", lateScopedPolicy{}, true, false},
		{"grant imposes no new admission", lateScopedPolicy{effect: EffectGrant}, true, false},
		{"scoped error", lateScopedPolicy{err: errors.New("unavailable")}, true, true},
		{"scoped panic", lateScopedPolicy{panic: true}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			az := NewAuthorizer(lateOverlayPolicy(tc.overlay), WithScopedGrants(tc.scoped))
			question, ok := any(az).(interface {
				PolicyRefusal(context.Context, Request) (Decision, bool)
			})
			if !ok {
				t.Fatal("composed authorizer exposes no policy-only question including scoped denies")
			}
			decision, refused := question.PolicyRefusal(context.Background(), Request{})
			if refused != tc.refused || decision.Allow {
				t.Fatalf("policy-only decision=%+v refused=%v; want refused=%v and never a grant", decision, refused, tc.refused)
			}
		})
	}
}
