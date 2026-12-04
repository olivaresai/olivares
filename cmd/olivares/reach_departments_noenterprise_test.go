// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Administrators see the departments of the person requested. A member cannot
// open the administrative inventory, even for themselves. Groups filed in the
// same department contribute one department row with both grants.
func TestReachNamesTheDepartmentsAPersonIsIn(t *testing.T) {
	secretGrantEdition(t, license.EditionBusiness)
	thisEdition.memberRole = func() error { return nil }
	d := newDepartmentEngine(t)
	admin := secretAdministrator(t, d.s.eng, func() string { return d.login("dormant@olivares.ai") })
	anaID, ana := d.personWithRole("ana", auth.RoleMember)
	marcID, marc := d.personWithRole("marc", auth.RoleMember)
	contabilidad := d.group("Contabilidad", "", anaID)
	d.group("Ventas", "", marcID)

	departments := func(token string, person model.ID) []string {
		t.Helper()
		answer, raw := d.reachOf(token, person)
		for _, row := range answer.Departments {
			if row.ID == "" || len(row.Through) == 0 {
				t.Errorf("department row %+v has no id or no way it comes: %s", row, raw)
			}
		}
		return reachRowNames(answer.Departments)
	}
	d.requireSelfReachConcealed(ana, anaID)
	if got := departments(admin, anaID); !slices.Equal(got, []string{"Contabilidad"}) {
		t.Fatalf("an administrator reads Ana's departments as %v, want [Contabilidad]", got)
	}
	d.requireSelfReachConcealed(marc, marcID)
	if got := departments(admin, marcID); !slices.Equal(got, []string{"Ventas"}) {
		t.Fatalf("Marc's administrative inventory lists departments %v, want [Ventas]", got)
	}

	// Filed in a department, the group reads as the department; a second group filed in the
	// same department does not repeat it.
	var department model.Workspace
	if err := d.s.eng.store.View(t.Context(), d.tenant, func(sc store.Scope) (err error) {
		department, err = sc.DefaultWorkspace(t.Context())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	second := d.group("Facturas", "", anaID)
	if err := d.s.eng.store.AuthMutate(t.Context(), func(as store.AuthScope) error {
		for _, id := range []model.ID{contabilidad, second} {
			g, err := as.Groups().Get(t.Context(), id)
			if err != nil {
				return err
			}
			g.WorkspaceID = department.ID
			if _, err := as.Groups().Update(t.Context(), g); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	answer, raw := d.reachOf(admin, anaID)
	if len(answer.Departments) != 1 || answer.Departments[0].Name != department.Name || answer.Departments[0].ID != department.ID.String() {
		t.Fatalf("Ana in two groups filed in %q reads departments %+v, want that one department once: %s", department.Name, answer.Departments, raw)
	}
	if through := answer.Departments[0].Through; len(through) != 2 {
		t.Errorf("the department comes through %+v, want both groups", through)
	}
}

// At Engineer an administrator sees that the department list requires Business.
// The person still cannot read their own administrative inventory.
func TestReachNamesDepartmentsClosedBelowBusiness(t *testing.T) {
	secretGrantEdition(t, license.EditionEngineer)
	d := newDepartmentEngine(t)
	admin := secretAdministrator(t, d.s.eng, func() string { return d.login("dormant@olivares.ai") })
	anaID, ana := d.personWithRole("ana", auth.RoleEditor)
	d.group("Contabilidad", "", anaID)
	d.requireSelfReachConcealed(ana, anaID)
	answer, raw := d.reachOf(admin, anaID)
	if answer.Departments != nil {
		t.Errorf("administrator reads departments %v under Engineer, want the list absent: %s", reachRowNames(answer.Departments), raw)
	}
	for _, c := range answer.Closed {
		if c.List == "departments" && c.Edition == license.EditionBusiness {
			return
		}
	}
	t.Errorf("closed = %+v, want departments named at Business: %s", answer.Closed, raw)
}
