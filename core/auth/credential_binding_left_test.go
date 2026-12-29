// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The API token of a person who has just left the tenant is not a valid credential there, as their session is not. It
// is no outage either: the same request never works again, however often it is tried.
func TestACredentialWhosePersonLeftTheTenantIsNotValid(t *testing.T) {
	f := newCredentialBindingFixture(t)
	session, _, _ := f.session(f.userA, nil)
	credentials := map[string]Principal{"session": session, "API token": f.token(f.userA, f.tenant, RoleEditor, "")}
	for _, p := range credentials {
		f.mustBind(p, f.subject(model.NewID(), f.userA.ID))
	}

	if err := f.st.AuthMutate(f.ctx, func(as store.AuthScope) error {
		rows, _, err := as.Memberships().List(f.ctx, model.Query{Filters: []model.Filter{
			{Column: "user_id", Op: model.OpEq, Value: f.userA.ID.String()},
		}, Limit: 10})
		for _, row := range rows {
			err = errors.Join(err, as.Memberships().Delete(f.ctx, row.ID))
		}
		return err
	}); err != nil {
		t.Fatalf("remove the person: %v", err)
	}
	for name, p := range credentials {
		_, err := f.a.BindCredential(f.ctx, p, f.subject(model.NewID(), f.userA.ID))
		if !errors.Is(err, ErrCredentialBindingInvalid) || errors.Is(err, ErrCredentialBindingUnavailable) {
			t.Errorf("bind the %s of a person who left = %v, want ErrCredentialBindingInvalid", name, err)
		}
	}
}
