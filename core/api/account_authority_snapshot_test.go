// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type accountAuthority struct {
	users       []model.User
	memberships []model.Membership
}

// Capture every account and membership in the small fixture, across tenants.
// Session activity belongs to authentication, not the authority being protected.
func accountAuthoritySnapshot(t *testing.T, h *harness) accountAuthority {
	t.Helper()
	ctx := context.Background()
	var snapshot accountAuthority
	err := h.st.AuthView(ctx, func(as store.AuthScope) error {
		users, userPage, err := as.Users().List(ctx, model.Query{Limit: 1000})
		if err != nil {
			return err
		}
		memberships, memberPage, err := as.Memberships().List(ctx, model.Query{Limit: 1000})
		if err != nil {
			return err
		}
		if userPage.HasMore || memberPage.HasMore {
			t.Fatal("authority snapshot would truncate the fixture")
		}
		snapshot = accountAuthority{users: users, memberships: memberships}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}
