// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"
	"testing"
)

// The gates that ask stepUpOrUnavailable without staleOr (a credential change, a passkey
// change, a route floor) name what could not be read: the rights data, also when the policy is
// unreadable at the same time, or the policy.
func TestAnUnreadFreshnessIsNotNamedAsAnUnavailablePolicy(t *testing.T) {
	readable := func(context.Context) (string, error) { return StepUpNone, nil }
	unreadable := func(context.Context) (string, error) { return "", errors.New("store unavailable") }
	for _, tc := range []struct {
		name   string
		mark   rightsMark
		policy StepUpSource
		want   error
	}{
		{"rights data unread, policy read", rightsUnread, readable, ErrRightsDataUnavailable},
		{"rights data unread, policy unread", rightsUnread, unreadable, ErrRightsDataUnavailable},
		{"rights data past, policy unread", rightsPast, unreadable, ErrStepUpRequired},
		{"rights data current, policy unread", rightsCurrent, unreadable, ErrStepUpPolicyUnavailable},
		{"rights data current, policy read", rightsCurrent, readable, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := WithStepUpSource(context.Background(), tc.policy)
			person := Principal{Kind: KindUser, AAL: AAL1, rightsStale: tc.mark}
			// Compared by identity: ErrRightsDataStale also matches ErrStepUpRequired.
			if got := (&Authenticator{}).stepUpRefused(ctx, person); got != tc.want { //nolint:errorlint // identity is the point
				t.Errorf("refusal = %v, want %v", got, tc.want)
			}
		})
	}
}
