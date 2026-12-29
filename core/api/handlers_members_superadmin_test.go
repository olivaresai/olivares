// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// superadminMember is a member of tenant who also administers the server.
func (h *harness) superadminMember(root string, tenant model.TenantID, email string) model.ID {
	h.t.Helper()
	id, _ := h.guardMember(root, tenant, email, auth.RoleAdmin)
	if err := h.st.AuthMutate(context.Background(), func(as store.AuthScope) error {
		u, err := as.Users().Get(context.Background(), id)
		if err != nil {
			return err
		}
		u.IsSuperadmin = true
		_, err = as.Users().Update(context.Background(), u)
		return err
	}); err != nil {
		h.t.Fatal(err)
	}
	return id
}

// saysStillSuperadmin answers the still_superadmin of the records of user's removal, on the system
// chain and on the organization's.
func (h *harness) saysStillSuperadmin(tenant model.TenantID, user model.ID) map[string]any {
	h.t.Helper()
	ctx, says := context.Background(), map[string]any{}
	read := func(chain store.AuditLog) error {
		walker, ok := chain.(store.CanonicalWalker)
		if !ok {
			return errors.New("the ledger has no canonical metadata")
		}
		return walker.WalkCanonical(ctx, 1, func(ev model.AuditEvent, meta string, _ []byte) error {
			if ev.TargetID != user || ev.Action != "membership.offboard" && ev.Action != "scim.user.deprovision" {
				return nil
			}
			var m map[string]any
			if err := json.Unmarshal([]byte(meta), &m); err != nil {
				return err
			}
			says[ev.Action] = m["still_superadmin"]
			return nil
		})
	}
	if err := h.st.View(ctx, tenant, func(sc store.Scope) error { return read(sc.Audit()) }); err != nil {
		h.t.Fatal(err)
	}
	if err := h.st.AuthView(ctx, func(as store.AuthScope) error { return read(as.Audit()) }); err != nil {
		h.t.Fatal(err)
	}
	return says
}

// A removal from an organization does not end what a superadmin does on the server, and the answer
// and both records say so. Of anybody else they say nothing.
func TestRemovingASuperadminSaysThatTheyStillAdministerTheServer(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		root := h.elevatedAdmin()
		tenant := h.createOrg(root, "still-superadmin")
		super := h.superadminMember(root, tenant, "super@still.test")
		member, _ := h.guardMember(root, tenant, "member@still.test", auth.RoleAdmin)
		for id, want := range map[model.ID]struct {
			header string
			record any
		}{super: {"true", true}, member: {"", nil}} {
			r := h.do("DELETE", removeMemberPath(id), root, nil, tenantHdr(tenant))
			if r.code != http.StatusNoContent || r.hdr.Get("X-Olivares-Still-Superadmin") != want.header {
				t.Errorf("removal = %d %q, want 204 %q: %s", r.code, r.hdr.Get("X-Olivares-Still-Superadmin"), want.header, r.raw)
			}
			says := h.saysStillSuperadmin(tenant, id)
			if len(says) != 2 || says["membership.offboard"] != want.record || says["scim.user.deprovision"] != want.record {
				t.Errorf("the records say %v, want %v in both", says, want.record)
			}
		}
	})
}
