// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
)

// A gate that cannot read the step-up policy refuses, and its refusal names the read, never
// the step-up: the read failed, or it did not answer within its bound.
func TestAnUnreadablePolicyIsRefusedAsUnavailableNotAsStepUp(t *testing.T) {
	person := auth.Principal{Kind: auth.KindUser, AAL: auth.AAL1}
	for name, source := range map[string]auth.StepUpSource{
		"a read that fails": func(context.Context) (string, error) { return "", errors.New("store unavailable") },
		"a read slower than its bound": func(ctx context.Context) (string, error) {
			<-ctx.Done()
			return "", ctx.Err()
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := auth.WithStepUpSource(context.Background(), source)
			started := time.Now()
			if auth.StepUpSatisfied(ctx, person) {
				t.Fatal("an unreadable policy let the action through")
			}
			if took := time.Since(started); took > 10*time.Second {
				t.Errorf("the gate waited %v for the policy", took)
			}
			refusal := auth.StepUpRefusal(ctx, person)
			if !errors.Is(refusal, auth.ErrStepUpPolicyUnavailable) || errors.Is(refusal, auth.ErrStepUpRequired) {
				t.Errorf("refusal = %v, want ErrStepUpPolicyUnavailable and not ErrStepUpRequired", refusal)
			}
		})
	}
	// A policy that was read keeps its own answer: a passkey policy asks for the step-up.
	passkey := auth.WithStepUpSource(context.Background(), func(context.Context) (string, error) { return auth.StepUpPasskey, nil })
	if auth.StepUpSatisfied(passkey, person) || !errors.Is(auth.StepUpRefusal(passkey, person), auth.ErrStepUpRequired) {
		t.Errorf("a readable passkey policy = %v, want the step-up refusal", auth.StepUpRefusal(passkey, person))
	}
	// A token never passes, whatever the policy: its refusal stays the step-up one.
	token := auth.Principal{Kind: auth.KindToken}
	broken := auth.WithStepUpSource(context.Background(), func(context.Context) (string, error) { return "", errors.New("down") })
	if err := auth.StepUpRefusal(broken, token); !errors.Is(err, auth.ErrStepUpRequired) {
		t.Errorf("a token's refusal under an unreadable policy = %v, want the step-up refusal", err)
	}
}
