// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"context"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/modules/governance/testsupport"
)

// The confinement forbid says what it is. A confined principal asked about another
// workspace is forbidden, marked OutsideConfinement: a resolver asking about the workspace
// an assignment was written for reads it as «that assignment does not reach this person»,
// not as a forbid of what the assignment names. Its own workspace is not forbidden by the
// confinement, and the forbids that are something else (a write that names no workspace, an
// authored forbid) are never marked.
func TestWorkspaceConfinementForbidSaysItIsTheConfinement(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "markco")
	wsA := h.createWorkspace(tenant, "wa")
	wsB := h.createWorkspace(tenant, "wb")
	uid, token := h.confinedUser(admin, tenant, "u@markco.io", "editor", wsA)
	principal := h.principalOf(token)
	ask := func(permission auth.Permission, resource auth.ResourceAttrs) auth.ScopedDecision {
		t.Helper()
		sd, err := h.gov.ScopedGrants().Scoped(context.Background(), auth.Request{
			Principal: principal, Tenant: tenant, Permission: permission, Resource: resource,
		})
		if err != nil {
			t.Fatalf("Scoped(%s on %+v): %v", permission, resource, err)
		}
		return sd
	}
	const read = auth.Permission("provider:read")

	if sd := ask(read, auth.ResourceAttrs{Kind: "provider", WorkspaceID: wsB}); sd.Effect != auth.EffectForbid || !sd.OutsideConfinement {
		t.Errorf("another workspace's scope = %+v, want the confinement forbid, marked as such", sd)
	}
	if sd := ask(read, auth.ResourceAttrs{Kind: "provider", WorkspaceID: wsA}); sd.Effect == auth.EffectForbid || sd.OutsideConfinement {
		t.Errorf("its own workspace's scope = %+v, want no confinement forbid", sd)
	}
	if sd := ask("sessions:profile:write", auth.ResourceAttrs{Kind: "profile"}); sd.Effect != auth.EffectForbid || sd.OutsideConfinement {
		t.Errorf("a write that names no workspace = %+v, want a forbid that does not say the target is outside the confinement", sd)
	}

	testsupport.SeedCedar(t, h.st, tenant, `forbid(principal in User::"`+uid+`", action == Action::"provider:read", resource) when { resource in Workspace::"wa" };`, h.gov)
	if sd := ask(read, auth.ResourceAttrs{Kind: "provider", WorkspaceID: wsA}); sd.Effect != auth.EffectForbid || sd.Class != auth.ClassPolicy || sd.OutsideConfinement {
		t.Errorf("an authored forbid in its own workspace = %+v, want the authored forbid, never marked as the confinement", sd)
	}
}
