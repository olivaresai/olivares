// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import "context"

// errTokenStepUpOwed refuses an API token whose person still owed the step-up when they
// obtained it, at a gate that asks the step-up of people.
var errTokenStepUpOwed error = &stepUpError{"auth: step-up required: this API token was obtained from a session that had not met the administrative step-up; " +
	"meet it in that session, get a new token from it, then repeat the action"}

// owesStepUp reports whether an API token that actor obtains now carries the mark
// model.APIToken.StepUpOwed: the deployment has a step-up policy and actor's session has not
// met it. A token gives the token obtained with it its own mark, so an exchange launders
// nothing. A local operator is no session and owes none. Ask it before opening a store
// transaction: the policy is its own view.
func (a *Authenticator) owesStepUp(ctx context.Context, actor Principal) bool {
	if actor.Kind != KindUser {
		return actor.stepUpOwed
	}
	ctx = a.withStepUpPolicy(ctx)
	if actor.IsLocalOperator() || StepUpPolicyFrom(ctx) == StepUpNone {
		return false
	}
	satisfied, _ := stepUpAnswer(ctx, actor)
	return !satisfied
}

// TokenStepUpRefusal is the answer of a gate that asks the step-up of people and lets API
// tokens through, for a token: nil, unless its person still owed the step-up when they
// obtained it and the deployment asks one now. Without it, a session that the gate refuses
// would only have to exchange itself for a token.
func TokenStepUpRefusal(ctx context.Context, p Principal) error {
	if !p.stepUpOwed {
		return nil
	}
	switch policy, unread := stepUpPolicy(ctx); {
	case unread:
		return ErrStepUpPolicyUnavailable
	case policy == StepUpNone:
		return nil
	}
	return errTokenStepUpOwed
}
