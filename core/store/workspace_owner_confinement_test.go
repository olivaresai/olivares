// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package store_test

import (
	"context"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/core/store/scopetreetest"
)

const (
	ownedNoteKind  model.Kind = "ownt.note"
	plainNoteKind  model.Kind = "ownt.plain"
	ownedNoteOwner            = "owner"
)

// registerOwnedNotes declares a person-owned entity (owner lineage in the audit-actor
// form, as consoleviews.saved_view and governance.approval spell it) and one entity
// with no lineage at all.
func registerOwnedNotes(reg store.ExtensionRegistry) error {
	fields := []model.FieldSpec{
		{Name: "body", Kind: model.KindText, Principal: model.None("test prose, only compared")},
		{Name: ownedNoteOwner, Kind: model.KindText, Indexed: true, Principal: model.Ref(model.EncodeUserRef, model.ClassEvidence)},
	}
	if err := reg.Register(model.EntityDescriptor{
		Kind: ownedNoteKind, Table: "ownt_note", Fields: fields,
		OwnerLineage: model.OwnerLineageSpec{Column: ownedNoteOwner, Encoding: model.OwnerLineageUserActor},
	}); err != nil {
		return err
	}
	return reg.Register(model.EntityDescriptor{Kind: plainNoteKind, Table: "ownt_plain", Fields: fields})
}

// A person placed in a department keeps their own rows of a person-owned entity, and
// nothing else: another person's row is neither listed nor got, and a write must name the
// caller as owner (naming nobody or someone else is refused). An entity that declares neither
// lineage stays refused, and a confinement with no person behind it admits nothing.
func TestConfineWorkspaceForOwnerAdmitsOwnRowsOnly(t *testing.T) {
	st, tenant, tree := scopetreetest.Open(t, registerOwnedNotes)
	ctx := context.Background()
	me, other := model.NewID(), model.NewID()
	var mine, theirs model.ID
	if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(ownedNoteKind)
		if err != nil {
			return err
		}
		for _, row := range []struct {
			owner string
			id    *model.ID
		}{{"user:" + me.String(), &mine}, {"user:" + other.String(), &theirs}} {
			rec, err := repo.Create(ctx, model.Record{"body": "note of " + row.owner, ownedNoteOwner: row.owner})
			if err != nil {
				return err
			}
			*row.id = model.ID(rec.String(model.ColID))
		}
		plain, err := sc.Ext(plainNoteKind)
		if err != nil {
			return err
		}
		_, err = plain.Create(ctx, model.Record{"body": "tenant-wide", ownedNoteOwner: "user:" + me.String()})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	err := st.Mutate(ctx, tenant, func(raw store.Scope) error {
		sc, err := store.ConfineWorkspaceFor(ctx, raw, tree.WorkspaceA.ID, me)
		if err != nil {
			return err
		}
		repo, err := sc.Ext(ownedNoteKind)
		if err != nil {
			t.Fatalf("confined Ext of an owner-declaring entity = %v, want own rows", err)
		}
		// A caller-supplied owner predicate is replaced, never ANDed or obeyed.
		recs, _, err := repo.List(ctx, model.Query{Filters: []model.Filter{{Column: ownedNoteOwner, Op: model.OpEq, Value: "user:" + other.String()}}})
		if err != nil {
			t.Fatal(err)
		}
		if len(recs) != 1 || model.ID(recs[0].String(model.ColID)) != mine {
			t.Fatalf("confined List = %v, want exactly the caller's row %s", recs, mine)
		}
		if _, err := repo.Get(ctx, mine); err != nil {
			t.Fatalf("confined Get of own row = %v", err)
		}
		if _, err := repo.Get(ctx, theirs); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("confined Get of another person's row = %v, want ErrNotFound", err)
		}
		if err := repo.Delete(ctx, theirs); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("confined Delete of another person's row = %v, want ErrNotFound", err)
		}
		created, err := repo.Create(ctx, model.Record{"body": "own", ownedNoteOwner: "user:" + me.String()})
		if err != nil {
			t.Fatalf("confined Create of an own row = %v", err)
		}
		if got := created.String(ownedNoteOwner); got != "user:"+me.String() {
			t.Fatalf("confined Create stored owner %q, want the caller", got)
		}
		if _, err := repo.Create(ctx, model.Record{"body": "nobody's"}); !errors.Is(err, store.ErrWorkspaceConfinement) {
			t.Fatalf("confined Create naming no owner = %v, want ErrWorkspaceConfinement", err)
		}
		if _, err := repo.Create(ctx, model.Record{"body": "forged", ownedNoteOwner: "user:" + other.String()}); !errors.Is(err, store.ErrWorkspaceConfinement) {
			t.Fatalf("confined Create for another person = %v, want ErrWorkspaceConfinement", err)
		}
		stored, err := repo.Get(ctx, mine)
		if err != nil {
			return err
		}
		stored[ownedNoteOwner] = "user:" + other.String()
		if _, err := repo.Update(ctx, stored); !errors.Is(err, store.ErrWorkspaceConfinement) {
			t.Fatalf("confined Update handing a row to another person = %v, want ErrWorkspaceConfinement", err)
		}
		if _, err := sc.Ext(plainNoteKind); !errors.Is(err, store.ErrWorkspaceLineageRequired) {
			t.Fatalf("confined Ext of a lineage-less entity = %v, want ErrWorkspaceLineageRequired", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// No person behind the confinement: the owner-declaring entity is refused as before.
	if err := st.View(ctx, tenant, func(raw store.Scope) error {
		sc, err := store.ConfineWorkspace(ctx, raw, tree.WorkspaceA.ID)
		if err != nil {
			return err
		}
		if _, err := sc.Ext(ownedNoteKind); !errors.Is(err, store.ErrWorkspaceLineageRequired) {
			t.Fatalf("ownerless confinement Ext = %v, want ErrWorkspaceLineageRequired", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// An owner lineage is validated at registration like a workspace lineage: a column the
// entity does not have, an unknown encoding, or both lineages on one entity fail boot.
func TestOwnerLineageRegistrationIsValidated(t *testing.T) {
	field := model.FieldSpec{Name: "owner", Kind: model.KindText, Principal: model.Ref(model.EncodeUserRef, model.ClassEvidence)}
	ws := model.FieldSpec{Name: "workspace_id", Kind: model.KindUUID, Nullable: true, Principal: model.None("test lineage")}
	cases := map[string]model.EntityDescriptor{
		"missing column": {Kind: "ownv.a", Table: "ownv_a", Fields: []model.FieldSpec{field},
			OwnerLineage: model.OwnerLineageSpec{Column: "nobody", Encoding: model.OwnerLineageUserActor}},
		"unknown encoding": {Kind: "ownv.b", Table: "ownv_b", Fields: []model.FieldSpec{field},
			OwnerLineage: model.OwnerLineageSpec{Column: "owner", Encoding: "email"}},
		"both lineages": {Kind: "ownv.c", Table: "ownv_c", Fields: []model.FieldSpec{field, ws},
			WorkspaceLineage: model.WorkspaceLineageSpec{Column: "workspace_id", Encoding: model.WorkspaceLineageID, Unset: model.WorkspaceUnsetHidden},
			OwnerLineage:     model.OwnerLineageSpec{Column: "owner", Encoding: model.OwnerLineageUserActor}},
	}
	for name, desc := range cases {
		t.Run(name, func(t *testing.T) {
			st, err := engine.Open(context.Background(), store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, func(reg store.ExtensionRegistry) error {
				return reg.Register(desc)
			})
			if err == nil {
				_ = st.Close()
				t.Fatalf("Register(%s) accepted the descriptor, want a refusal", name)
			}
		})
	}
}
