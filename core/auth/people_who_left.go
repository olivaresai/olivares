// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// PeopleWhoLeft reads which of users no longer work in tenant: a person removed from
// it (no membership there), suspended or otherwise excluded from it, or whose account
// is no longer active, and an id the store holds no account for. A superadmin belongs
// to no organization by membership, so their account leaves a tenant only when it is
// disabled or excluded there. A person who still works in tenant is not in the answer.
//
// It is what the folder listing asks before it lists another person's «My files» to
// an administrator of folders: only a leaver's, whose work is kept, so that the
// administrator can find it, hand it over or deregister it (J2). An active person's
// home is theirs alone.
func (a *Authenticator) PeopleWhoLeft(ctx context.Context, tenant model.TenantID, users []model.ID) (map[model.ID]bool, error) {
	if tenant.IsZero() || tenant.IsSystem() {
		return nil, ErrInvalidToken
	}
	left := make(map[model.ID]bool, len(users))
	err := a.st.AuthView(ctx, func(as store.AuthScope) error {
		for _, id := range users {
			if left[id] {
				continue
			}
			gone, err := hasLeft(ctx, as, tenant, id)
			if err != nil {
				return err
			}
			if gone {
				left[id] = true
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return left, nil
}

// hasLeft reports whether id no longer works in tenant (PeopleWhoLeft).
func hasLeft(ctx context.Context, as store.AuthScope, tenant model.TenantID, id model.ID) (bool, error) {
	user, err := as.Users().Get(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if user.Status != model.StatusActive {
		return true, nil
	}
	if !user.IsSuperadmin {
		if _, member, err := membershipOf(ctx, as, id, tenant); err != nil {
			return false, err
		} else if !member {
			return true, nil
		}
	}
	standing, err := loadStanding(ctx, as, id, "")
	if err != nil {
		return false, err
	}
	_, excluded := standing.excluded[tenant]
	return excluded, nil
}

// PeopleRemoved reports which of users have left tenant: removed from it (no membership
// there or offboarded there), whose account is deactivated or deleted, or an id the store
// holds no account for. Unlike PeopleWhoLeft, an active member who is only temporarily
// suspended in tenant (ExclusionSuspend) has NOT left and is NOT in the answer: their
// personal home stays theirs alone while they remain a member of the organization.
func (a *Authenticator) PeopleRemoved(ctx context.Context, tenant model.TenantID, users []model.ID) (map[model.ID]bool, error) {
	if tenant.IsZero() || tenant.IsSystem() {
		return nil, ErrInvalidToken
	}
	removed := make(map[model.ID]bool, len(users))
	err := a.st.AuthView(ctx, func(as store.AuthScope) error {
		for _, id := range users {
			if removed[id] {
				continue
			}
			gone, err := hasRemoved(ctx, as, tenant, id)
			if err != nil {
				return err
			}
			if gone {
				removed[id] = true
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return removed, nil
}

// hasRemoved reports whether id is removed from tenant, excluding temporary suspensions.
func hasRemoved(ctx context.Context, as store.AuthScope, tenant model.TenantID, id model.ID) (bool, error) {
	user, err := as.Users().Get(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if user.Status != model.StatusActive || user.DeletedAt != nil {
		return true, nil
	}
	if !user.IsSuperadmin {
		if _, member, err := membershipOf(ctx, as, id, tenant); err != nil {
			return false, err
		} else if !member {
			return true, nil
		}
	}
	standing, err := loadStanding(ctx, as, id, "")
	if err != nil {
		return false, err
	}
	_, offboarded := standing.offboarded[tenant]
	return offboarded, nil
}
