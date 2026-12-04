// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// MemberActivity is what the People table shows beside a member: how many sign-in
// sessions they hold now and when they were last active.
type MemberActivity struct {
	// ActiveSessions counts the member's live sessions that can act in the tenant.
	ActiveSessions int
	// LastActiveAt is the latest observed authentication of any session that can act
	// in the tenant (to within a minute, as the session records it); nil when the
	// member has never signed in. It is never invented.
	LastActiveAt *model.Timestamp
}

// MemberActivity reads the activity of userIDs in tenant. Only members of tenant get an
// entry: a user who is not one, however known, is omitted, so no other tenant's people
// are readable through it. A session counts when it can act in THIS tenant, the rule the
// delegation check applies: its own scope is the tenant, or it is an account-scope
// session (the person's one sign-in). A session scoped to another tenant, a pending
// pairing link and a deleted row never count; a revoked or expired session no longer
// counts as live but is still the last time the person signed in.
//
// SECURITY: like TenantRoster this performs no authorization; the CALLER MUST have
// gated a tenant-scoped user:read on tenant. It reads, never writes.
func (a *Authenticator) MemberActivity(ctx context.Context, tenant model.TenantID, userIDs []model.ID) (map[model.ID]MemberActivity, error) {
	out := make(map[model.ID]MemberActivity, len(userIDs))
	if tenant.IsZero() || tenant.IsSystem() || len(userIDs) == 0 {
		return out, nil
	}
	now := a.clock.Now().Time()
	err := a.st.AuthView(ctx, func(as store.AuthScope) error {
		for _, userID := range userIDs {
			if _, done := out[userID]; done {
				continue
			}
			if _, member, err := membershipOf(ctx, as, userID, tenant); err != nil {
				return err
			} else if !member {
				continue
			}
			sessions, err := drainList(ctx, as.Sessions().List, byEq("user_id", userID.String(), 0))
			if err != nil {
				return err
			}
			var act MemberActivity
			for _, s := range sessions {
				if s.DeletedAt != nil || !s.PairingSourceID.IsZero() {
					continue
				}
				if !s.TenantScope.IsZero() && s.TenantScope != tenant {
					continue
				}
				seen := s.CreatedAt
				if s.LastUsedAt != nil {
					seen = *s.LastUsedAt
				}
				if act.LastActiveAt == nil || seen.Time().After(act.LastActiveAt.Time()) {
					at := seen
					act.LastActiveAt = &at
				}
				if !s.Revoked && s.ExpiresAt.Time().After(now) {
					act.ActiveSessions++
				}
			}
			out[userID] = act
		}
		return nil
	})
	return out, err
}
