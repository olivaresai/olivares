// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A person confined to a department can seal writes (creating their own folder_activity row)
// in a folder granted to them, while another person's folder_activity rows remain unreachable
// and unforgeable through a confined Scope.
func TestFolderActivityOwnerLineageConfinement(t *testing.T) {
	ctx := context.Background()
	_, st, tenant, _ := newRuntimeHarness(t)

	var financeID model.ID
	if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
		ws, err := sc.Workspaces().Create(ctx, model.Workspace{
			Name: "Finance", Slug: "finance", Status: model.StatusActive,
		})
		if err != nil {
			return err
		}
		financeID = ws.ID
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	olivia := model.NewID()
	other := model.NewID()
	now := time.Now().UTC()

	// Seed another person's folder activity row in the tenant.
	if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
		return insertFolderActivity(ctx, sc, folderActivity{
			Folder: "/srv/shared/templates", Paths: []string{"other.txt"},
			Actor: "user:" + other.String(), User: other, Source: "files:write",
			Started: now, Ended: now,
		})
	}); err != nil {
		t.Fatalf("seed other person's folder activity: %v", err)
	}

	// Olivia, confined to Finance, records her own write (as sealWorkspaceMutation does)
	// and cannot forge or read the other person's row through the confined Scope.
	if err := st.Mutate(ctx, tenant, func(raw store.Scope) error {
		confined, err := store.ConfineWorkspaceFor(ctx, raw, financeID, olivia)
		if err != nil {
			return err
		}
		if err := insertFolderActivity(ctx, confined, folderActivity{
			Folder: "/srv/shared/templates", Paths: []string{"olivia.txt"},
			Actor: "user:" + olivia.String(), User: olivia, Source: "files:write",
			Started: now, Ended: now,
		}); err != nil {
			return err
		}
		if err := insertFolderActivity(ctx, confined, folderActivity{
			Folder: "/srv/shared/templates", Paths: []string{"forged.txt"},
			Actor: "user:" + other.String(), User: other, Source: "files:write",
			Started: now, Ended: now,
		}); !errors.Is(err, store.ErrWorkspaceConfinement) {
			t.Fatalf("confined forge for another user = %v, want ErrWorkspaceConfinement", err)
		}
		repo, err := confined.Ext(folderActivityKind)
		if err != nil {
			return err
		}
		rows, err := listAll(ctx, repo)
		if err != nil {
			return err
		}
		if len(rows) != 1 || rows[0].String(colActivityUser) != olivia.String() {
			t.Fatalf("confined list saw %d rows (%+v), want only Olivia's row", len(rows), rows)
		}
		return nil
	}); err != nil {
		t.Fatalf("confined folder activity mutation: %v", err)
	}
}
