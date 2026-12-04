// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

func TestSessionGroupClosureComparesSubjectsAsASet(t *testing.T) {
	tenant := model.TenantID(model.NewID())
	scope := SessionScope{TenantID: tenant, WorkspaceID: model.NewID(), SessionRef: "session", RunRef: "run"}
	for _, tc := range []struct {
		name            string
		launch, current []string
		changed         bool
	}{
		{"same", []string{"a", "b"}, []string{"a", "b"}, false},
		{"reordered", []string{"a", "b"}, []string{"b", "a"}, false},
		{"duplicate", []string{"a", "b"}, []string{"a", "a", "b"}, false},
		{"added", []string{"a"}, []string{"a", "b"}, true},
		{"removed", []string{"a", "b"}, []string{"a"}, true},
		{"replaced", []string{"a"}, []string{"b"}, true},
		{"empty", nil, []string{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			user, credential := model.NewID(), model.NewID()
			launch := newPrincipal(KindUser, user, credential, false, "launcher", map[model.TenantID]string{tenant: RoleEditor}, map[model.TenantID][]string{tenant: tc.launch})
			current := newPrincipal(KindUser, user, credential, false, "launcher", map[model.TenantID]string{tenant: RoleOwner}, map[model.TenantID][]string{tenant: tc.current})
			narrowed, err := narrowSessionPrincipal(current, launch, scope)
			if tc.changed {
				if !errors.Is(err, ErrSessionAccessChanged) || !errors.Is(err, ErrUnauthenticated) {
					t.Fatalf("changed closure=%v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("identical closure refused: %v", err)
			}
			if role, _ := narrowed.RoleIn(tenant); role != RoleEditor {
				t.Fatal("identical closure widened the role ceiling")
			}
		})
	}
}

// A member and a viewer cover each other in neither direction, so a session
// launched under one and resumed under the other takes neither role: the resume
// must mint the current closure instead.
func TestSessionCeilingTakesNoRoleNeitherSideCovers(t *testing.T) {
	tenant := model.TenantID(model.NewID())
	scope := SessionScope{TenantID: tenant, WorkspaceID: model.NewID(), SessionRef: "session", RunRef: "run"}
	for _, tc := range [][2]string{{RoleViewer, RoleMember}, {RoleMember, RoleViewer}} {
		user, credential := model.NewID(), model.NewID()
		launch := newPrincipal(KindUser, user, credential, false, "launcher", map[model.TenantID]string{tenant: tc[0]}, nil)
		current := newPrincipal(KindUser, user, credential, false, "launcher", map[model.TenantID]string{tenant: tc[1]}, nil)
		narrowed, err := narrowSessionPrincipal(current, launch, scope)
		if !errors.Is(err, ErrSessionAccessChanged) {
			role, _ := narrowed.RoleIn(tenant)
			t.Errorf("launch %s, now %s: role %q err %v, want ErrSessionAccessChanged", tc[0], tc[1], role, err)
		}
	}
	if got := lowerRole(RoleMember, RoleViewer); got != "" {
		t.Errorf("lowerRole(member, viewer) = %q, want no role", got)
	}
}
