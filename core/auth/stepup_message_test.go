// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
)

// The step-up is met in place: the refused session gives its code and the act
// goes on. The refusal's message, which a CLI or API client prints, says so and
// never sends the caller to sign in again.
func TestTOTPStepUpRefusalDirectsToTheInPlaceCheck(t *testing.T) {
	err := auth.StepUpRequiredFor(auth.StepUpTOTP)
	if !errors.Is(err, auth.ErrStepUpRequired) {
		t.Fatalf("StepUpRequiredFor(totp) = %v, want an ErrStepUpRequired", err)
	}
	msg := err.Error()
	for _, want := range []string{"authenticator code", "this session", "POST /v1/auth/totp/step-up", "repeat the action", "no new sign-in"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message %q does not say %q", msg, want)
		}
	}
	if strings.Contains(strings.ToLower(msg), "sign in again") {
		t.Errorf("message %q sends the caller to sign in again", msg)
	}
	for _, policy := range []string{auth.StepUpPasskey, auth.StepUpNone, ""} {
		if got := auth.StepUpRequiredFor(policy); got != auth.ErrStepUpRequired {
			t.Errorf("StepUpRequiredFor(%q) = %v, want ErrStepUpRequired itself", policy, got)
		}
	}
}
