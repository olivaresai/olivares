// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package consoleviews_test

import (
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/consoleviews"
)

// A Community binary still withholds the recorder when an embedder reports a paid edition.
func TestCommunityBinaryPreservesStoredTabRequestWithoutOpeningIt(t *testing.T) {
	h := newHarnessForEdition(t, func() string { return "business" })
	root := h.rootLogin()
	ten := h.createOrg(root, "acme")
	editor := h.roleToken(root, ten, "owner@acme.io", "editor")
	admin := h.roleToken(root, ten, "admin@acme.io", "admin")
	who := h.do("GET", "/v1/auth/whoami", editor, nil, ten)
	actor, ok := who.body["actor"].(string)
	if who.code != 200 || !ok || actor == "" {
		t.Fatalf("whoami: status %d, missing actor", who.code)
	}
	ctx := t.Context()
	id := seedLegacyTabRequest(t, h, ten, actor)
	requireAccessRequestEdition(t, h.do("POST", accessRequests, editor, map[string]any{"feature_id": "finops"}, ten))
	requireAccessRequestEdition(t, h.do("GET", accessRequests, admin, nil, ten))
	requireAccessRequestEdition(t, h.do("GET", "/v1/m/consoleviews/views/"+id, editor, nil, ten))
	requireAccessRequestEdition(t, h.do("DELETE", "/v1/m/consoleviews/views/"+id, admin, nil, ten))
	if err := h.st.View(ctx, ten, func(sc store.Scope) error {
		repo, err := sc.Ext(consoleviews.SavedViewKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, model.ID(id))
		if err == nil && rec.String("owner") != actor {
			t.Error("stored requester changed")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
