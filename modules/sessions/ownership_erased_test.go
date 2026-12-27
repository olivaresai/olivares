// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"errors"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// TestTheWorkOfAnErasedPersonIsHandedOver: an erasure takes the person out of their account, not
// the work out of the organization. What they were responsible for is still given to someone else,
// and nothing is given to an erased account.
func TestTheWorkOfAnErasedPersonIsHandedOver(t *testing.T) {
	n := newStoredFolderNode(t, t.TempDir())
	ctx, m := t.Context(), n.h.m
	if err := m.UsePersonalFilesRoot(filepath.Join(n.data, "personal-files")); err != nil {
		t.Fatal(err)
	}
	account := func(token string) model.ID {
		t.Helper()
		who := n.h.do(http.MethodGet, "/v1/auth/whoami", token, nil)
		id, err := model.ParseID(who.body["user_id"].(string))
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	administrator := account(n.admin)
	leaver := account(n.h.userToken(n.admin, n.tenant, "leaver@folders.test", auth.RoleEditor))
	recipientToken := n.h.userToken(n.admin, n.tenant, "recipient@folders.test", auth.RoleAdmin)
	recipient := account(recipientToken)
	ref, err := m.ensurePersonalFolder(ctx, n.tenant, auth.Principal{UserID: leaver})
	if err != nil {
		t.Fatal(err)
	}
	authr := auth.NewAuthenticator(n.h.st, nil)
	if err := n.h.st.AuthMutate(ctx, func(as store.AuthScope) error {
		seen, err := as.Users().Get(ctx, leaver)
		if err != nil {
			return err
		}
		erased, err := authr.EraseFromTenant(ctx, as, seen, n.tenant)
		if err == nil && !erased.Anonymized {
			err = errors.New("the leaver's account was not anonymized")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}

	actor := WorkPrincipal{Actor: "user:" + administrator.String(), ActorKind: model.ActorUser, ActorRef: administrator.String(), Admin: true}
	inventory, err := m.OwnershipInventory(ctx, n.tenant, leaver)
	if err != nil || len(inventory.Folders) != 1 {
		t.Fatalf("what the erased person was responsible for = %+v, %v; want their folder", inventory, err)
	}
	prepared, err := m.PrepareOwnershipTransfer(ctx, n.tenant, actor, leaver, recipient, inventory.Digest)
	if err != nil {
		t.Fatalf("handing over the work of an erased person: %v", err)
	}
	if err := n.h.st.Mutate(ctx, n.tenant, func(sc store.Scope) error { return m.ApplyOwnershipTransfer(ctx, n.tenant, sc, prepared) }); err != nil {
		t.Fatal(err)
	}
	if r := n.h.do(http.MethodGet, "/v1/m/sessions/workspaces/"+ref+"/files", recipientToken, tenantHdr(n.tenant)); r.code != http.StatusOK {
		t.Errorf("the recipient opens the folder = %d %s, want 200", r.code, r.raw)
	}

	mine, err := m.OwnershipInventory(ctx, n.tenant, recipient)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.PrepareOwnershipTransfer(ctx, n.tenant, actor, recipient, leaver, mine.Digest); !errors.Is(err, auth.ErrSubjectErased) {
		t.Errorf("handing work to an erased account = %v, want %v", err, auth.ErrSubjectErased)
	}
}
