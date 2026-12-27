// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// fixtureToolAssignment grants the named driver to the authenticated people
// of one fixture tenant. Named profiles must be assigned separately.
type fixtureToolAssignment struct {
	prior      *fixtureToolAssignment
	tenant     model.TenantID
	drivers    []string
	profiles   []string
	users      []model.ID
	credential model.ID
}

func toolForPeople(t *testing.T, h *harness, tenant model.TenantID, driver string, tokens ...string) fixtureToolAssignment {
	t.Helper()
	a := fixtureToolAssignment{tenant: tenant, drivers: []string{driver}}
	issuer := auth.NewAuthenticator(h.st, nil)
	for _, token := range tokens {
		person, err := issuer.Authenticate(t.Context(), token)
		if err != nil {
			t.Fatal(err)
		}
		if person.UserID.IsZero() {
			t.Fatal("tool assignment requires a person")
		}
		a.users = append(a.users, person.UserID)
	}
	return a
}

func (a fixtureToolAssignment) MayUse(ctx context.Context, tenant model.TenantID, person auth.Principal, _ string, driver string) (bool, error) {
	limited, _ := a.Limited(ctx, tenant, person, "", driver)
	if !limited {
		return true, nil
	}
	return a.AssignedTool(ctx, tenant, person, driver)
}

func (a fixtureToolAssignment) Limited(_ context.Context, tenant model.TenantID, _ auth.Principal, _ string, driver string) (bool, error) {
	for grant := &a; grant != nil; grant = grant.prior {
		if tenant == grant.tenant && slices.Contains(grant.drivers, driver) {
			return true, nil
		}
	}
	return false, nil
}

func (a fixtureToolAssignment) withProfiles(refs ...string) fixtureToolAssignment {
	a.profiles = append(slices.Clone(a.profiles), refs...)
	return a
}

func (a fixtureToolAssignment) reaches(tenant model.TenantID, person auth.Principal) bool {
	if tenant != a.tenant {
		return false
	}
	return (!person.UserID.IsZero() && slices.Contains(a.users, person.UserID)) ||
		(!a.credential.IsZero() && person.Kind == auth.KindToken && a.credential == person.CredID)
}

func (fixtureToolAssignment) Forbidden(context.Context, model.TenantID, auth.Principal, string) (bool, error) {
	return false, nil
}

func (a fixtureToolAssignment) Assigned(_ context.Context, tenant model.TenantID, person auth.Principal, profile string) (bool, error) {
	for grant := &a; grant != nil; grant = grant.prior {
		if slices.Contains(grant.profiles, profile) && grant.reaches(tenant, person) {
			return true, nil
		}
	}
	return false, nil
}

func (a fixtureToolAssignment) AssignedTool(_ context.Context, tenant model.TenantID, person auth.Principal, driver string) (bool, error) {
	for grant := &a; grant != nil; grant = grant.prior {
		if slices.Contains(grant.drivers, driver) && grant.reaches(tenant, person) {
			return true, nil
		}
	}
	return false, nil
}
