// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/governance"
)

// A role's deny takes the read away from the console as well as from the engine. A viewer
// given a Helpdesk-like role tenant-wide holds the read by the viewer role and loses it to
// the role's deny: whoami must not report it, or the console offers an action that answers
// 403 every time. The refusal names the deny, not «viewer and above», which the person
// already is. A deny at a narrower scope holds for particular resources only: whoami keeps
// the read, and the engine refuses it only inside that scope.
func TestARoleDenyLeavesTheWhoamiSetAndNamesItselfInTheRefusal(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "helpdesk-denies")
	hdr := tenantHdr(tenant)
	tenantWide, tenantWideToken := h.roleUser(admin, tenant, "helena@helpdesk-denies.test", auth.RoleViewer)
	inSupport, inSupportToken := h.roleUser(admin, tenant, "ivan@helpdesk-denies.test", auth.RoleViewer)
	_, plainToken := h.roleUser(admin, tenant, "pau@helpdesk-denies.test", auth.RoleViewer)

	grant := func(user, tree, ref string) model.Record {
		return model.Record{"subject_kind": "user", "subject_ref": user, "grant_role": "helpdesk", "role_custom": true,
			"scope_tree": tree, "scope_ref": ref, "scope_class": "", "created_by": "test", "note": ""}
	}
	if err := governance.SeedStoredAuthorizationForTest(context.Background(), h.st, tenant, map[model.Kind][]model.Record{
		"governance.custom_role":  {{"name": "helpdesk", "base_role": auth.RoleViewer, "permissions": `[]`, "denies": `["agent:read"]`, "created_by": "test"}},
		"governance.scoped_grant": {grant(tenantWide, "tenant", ""), grant(inSupport, "workspace", "support")},
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.gov.ReloadActivePDP(context.Background(), tenant); err != nil {
		t.Fatal(err)
	}

	perms := permSet(t, whoamiGrant(t, h, tenantWideToken, tenant.String()))
	if perms["agent:read"] {
		t.Error("whoami reports agent:read to a viewer whose tenant-wide role denies it")
	}
	if len(perms) == 0 {
		t.Error("whoami reports an empty set: the deny must take one read away, not every one")
	}
	for name, token := range map[string]string{"a deny scoped to one workspace": inSupportToken, "no denying role": plainToken} {
		if !permSet(t, whoamiGrant(t, h, token, tenant.String()))["agent:read"] {
			t.Errorf("%s: whoami lost agent:read", name)
		}
	}

	// The set agrees with the engine, and the refusal names the deny.
	r := h.do("GET", "/v1/agents", tenantWideToken, nil, hdr)
	if r.code != http.StatusForbidden {
		t.Fatalf("GET /v1/agents by the denied viewer = %d %s, want 403", r.code, r.raw)
	}
	e, _ := r.body["error"].(map[string]any)
	const want = `This needs the "agent:read" permission, which a role you hold in this organization denies you; an administrator of this organization can remove the deny or the grant that carries it.`
	if e["code"] != "forbidden" || e["message"] != want {
		t.Fatalf("refusal = %v %q, want forbidden %q", e["code"], e["message"], want)
	}
	for name, token := range map[string]string{"a deny scoped to one workspace": inSupportToken, "no denying role": plainToken} {
		if r := h.do("GET", "/v1/agents", token, nil, hdr); r.code != http.StatusOK {
			t.Errorf("%s: GET /v1/agents = %d %s, want 200", name, r.code, r.raw)
		}
	}
}
