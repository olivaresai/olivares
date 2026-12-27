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
	"github.com/olivaresai/olivares/core/model"
)

func expiresIn(t *testing.T, got time.Time, want time.Duration, what string) {
	t.Helper()
	if d := time.Until(got) - want; d < -time.Minute || d > time.Minute {
		t.Fatalf("%s expires in %v, want about %v", what, time.Until(got), want)
	}
}

// TestInvitationPolicyDefaultsToSevenDaysAndFollowsTheSetting: how long an invitation stays valid is
// the deployment's invitations policy. Unset, it is the seven days it always was; once set, a new
// invitation and a resent one carry the saved number of days.
func TestInvitationPolicyDefaultsToSevenDaysAndFollowsTheSetting(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil)
	tenant := provisionTenant(t, st, "acme")
	actor := fedTestActor()

	policy, err := a.InvitationPolicy(ctx)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if policy.TTLDays != 7 {
		t.Fatalf("default policy = %+v, want 7 days", policy)
	}
	first, err := a.OnboardMember(ctx, actor, tenant, auth.OnboardInput{Email: "one@acme.test", Role: auth.RoleViewer, Invite: true})
	if err != nil || first.ExpiresAt == nil {
		t.Fatalf("first invite: %+v, %v", first, err)
	}
	expiresIn(t, first.ExpiresAt.Time(), 7*24*time.Hour, "an invitation under the default")

	saved, err := a.SetInvitationPolicy(ctx, actor, auth.InvitationPolicy{TTLDays: 14})
	if err != nil || saved.TTLDays != 14 {
		t.Fatalf("save = %+v, %v", saved, err)
	}
	if again, _ := a.InvitationPolicy(ctx); again.TTLDays != 14 {
		t.Fatalf("read back = %+v, want 14 days", again)
	}
	second, err := a.OnboardMember(ctx, actor, tenant, auth.OnboardInput{Email: "two@acme.test", Role: auth.RoleViewer, Invite: true})
	if err != nil || second.ExpiresAt == nil {
		t.Fatalf("second invite: %+v, %v", second, err)
	}
	expiresIn(t, second.ExpiresAt.Time(), 14*24*time.Hour, "a new invitation after the policy")
	resent, _, err := a.ResendInvite(ctx, actor, tenant, first.InviteID, false)
	if err != nil {
		t.Fatalf("resend: %v", err)
	}
	expiresIn(t, resent.ExpiresAt.Time(), 14*24*time.Hour, "a resent invitation")
}

// TestInvitationPolicyRefusesWhatIsNotAWindow: the days are 1 to 30; anything else is refused with
// nothing written, and the policy stays as it was.
func TestInvitationPolicyRefusesWhatIsNotAWindow(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil)
	actor := fedTestActor()
	for _, tc := range []struct {
		days  int
		valid bool
	}{{-1, false}, {0, false}, {1, true}, {7, true}, {31, false}, {30, true}, {45, false}} {
		_, err := a.SetInvitationPolicy(ctx, actor, auth.InvitationPolicy{TTLDays: tc.days})
		if tc.valid && err != nil {
			t.Fatalf("%d days refused: %v", tc.days, err)
		}
		if !tc.valid && !errors.Is(err, auth.ErrInvitationPolicyInvalid) {
			t.Fatalf("%d days = %v, want ErrInvitationPolicyInvalid", tc.days, err)
		}
	}
	if got, _ := a.InvitationPolicy(ctx); got.TTLDays != 30 {
		t.Fatalf("policy after refusals = %+v, want the last valid value, 30", got)
	}
}

// A policy is written by a person with a session: no anonymous or zero actor writes it.
func TestInvitationPolicyIsWrittenOnlyByAPerson(t *testing.T) {
	ctx := context.Background()
	a := auth.NewAuthenticator(testStore(t), nil)
	for _, actor := range []auth.Principal{{}, {Kind: auth.KindUser}, {Kind: auth.KindUser, UserID: model.NewID()}} {
		if _, err := a.SetInvitationPolicy(ctx, actor, auth.InvitationPolicy{TTLDays: 3}); !errors.Is(err, auth.ErrUnauthenticated) {
			t.Fatalf("actor %+v = %v, want ErrUnauthenticated", actor, err)
		}
	}
}
