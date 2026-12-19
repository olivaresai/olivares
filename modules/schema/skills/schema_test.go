// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package skills

import (
	"context"
	"errors"
	"io/fs"
	"reflect"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type recordingRegistry struct {
	descs  []model.EntityDescriptor
	failAt int
	err    error
}

func (r *recordingRegistry) Register(d model.EntityDescriptor) error {
	if r.err != nil && len(r.descs) == r.failAt {
		return r.err
	}
	r.descs = append(r.descs, d)
	return nil
}

func (r *recordingRegistry) Migrations(string, fs.FS) error { return nil }

func (r *recordingRegistry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}

func (r *recordingRegistry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }

func (r *recordingRegistry) RolloutControl(store.RolloutControl) error { return nil }

func TestRegisterDescriptorsAndWorkspaceLineageContracts(t *testing.T) {
	reg := &recordingRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register: %v", err)
	}

	want := []struct {
		kind       model.Kind
		table      string
		appendOnly bool
		readOnly   bool
		lineage    model.WorkspaceLineageSpec
		uniqCols   []string
	}{
		{
			PackKind, "skills_pack", false, true,
			model.WorkspaceLineageSpec{Column: "workspace_id", Encoding: model.WorkspaceLineageID, Unset: model.WorkspaceUnsetMeansDefault},
			[]string{model.ColTenantID, "name"},
		},
		{
			RevisionKind, "skills_revision", true, true,
			model.WorkspaceLineageSpec{Column: "workspace_id", Encoding: model.WorkspaceLineageID, Unset: model.WorkspaceUnsetMeansDefault},
			nil,
		},
		{
			ReceiptKind, "skills_import_receipt", false, false,
			model.WorkspaceLineageSpec{},
			[]string{model.ColTenantID, "key_hash"},
		},
		{
			AssignmentKind, "skills_assignment", false, false,
			model.WorkspaceLineageSpec{Column: "workspace_id", Encoding: model.WorkspaceLineageID, Unset: model.WorkspaceUnsetHidden},
			[]string{model.ColTenantID, "target_kind", "target_id", "pack_id"},
		},
		{
			ProposalKind, ProposalTable, false, false,
			model.WorkspaceLineageSpec{Column: "workspace_id", Encoding: model.WorkspaceLineageID, Unset: model.WorkspaceUnsetMeansDefault},
			nil,
		},
	}

	if len(reg.descs) != len(want) {
		t.Fatalf("registered %d descriptors, want %d", len(reg.descs), len(want))
	}

	for i, w := range want {
		d := reg.descs[i]
		if d.Kind != w.kind || d.Table != w.table {
			t.Errorf("desc[%d] = (%q, %q), want (%q, %q)", i, d.Kind, d.Table, w.kind, w.table)
		}
		if !d.Kind.Valid() || d.Kind.Namespace() != "skills" {
			t.Errorf("desc[%d].Kind = %q invalid or wrong namespace", i, d.Kind)
		}
		if len(d.Table) > 40 || !strings.HasPrefix(d.Table, "skills_") {
			t.Errorf("desc[%d].Table = %q violates table naming bounds", i, d.Table)
		}
		if d.AppendOnly != w.appendOnly {
			t.Errorf("%s: AppendOnly = %v, want %v", d.Kind, d.AppendOnly, w.appendOnly)
		}
		if d.WorkspaceConfinedReadOnly != w.readOnly {
			t.Errorf("%s: WorkspaceConfinedReadOnly = %v, want %v", d.Kind, d.WorkspaceConfinedReadOnly, w.readOnly)
		}
		if d.WorkspaceLineage != w.lineage {
			t.Errorf("%s: WorkspaceLineage = %+v, want %+v", d.Kind, d.WorkspaceLineage, w.lineage)
		}
		for _, f := range d.Fields {
			if model.IsReservedColumn(f.Name) {
				t.Errorf("%s declares reserved column %q", d.Kind, f.Name)
			}
			if !f.Kind.Valid() {
				t.Errorf("%s.%s has invalid SQLKind %v", d.Kind, f.Name, f.Kind)
			}
			switch f.Kind {
			case model.KindText, model.KindJSON, model.KindUUID, model.KindBytes:
				if f.Principal == nil {
					t.Errorf("%s.%s (%s) missing Principal declaration", d.Kind, f.Name, f.Kind)
				}
			}
		}
		var gotUniq []string
		for _, idx := range d.Indexes {
			if idx.Unique {
				if len(idx.Columns) == 0 || idx.Columns[0] != model.ColTenantID {
					t.Errorf("%s unique index %q must lead with %s", d.Kind, idx.Name, model.ColTenantID)
				}
				gotUniq = idx.Columns
			}
		}
		if !reflect.DeepEqual(gotUniq, w.uniqCols) {
			t.Errorf("%s unique index columns = %v, want %v", d.Kind, gotUniq, w.uniqCols)
		}
	}
}

func TestRegisterErrorPropagation(t *testing.T) {
	sentinel := errors.New("register failed")
	for failAt := 0; failAt < 5; failAt++ {
		reg := &recordingRegistry{failAt: failAt, err: sentinel}
		err := Register(reg)
		if !errors.Is(err, sentinel) {
			t.Fatalf("failAt=%d: err = %v, want %v", failAt, err, sentinel)
		}
		if len(reg.descs) != failAt {
			t.Fatalf("failAt=%d: registered %d descriptors before failure, want %d", failAt, len(reg.descs), failAt)
		}
	}
}

func TestSQLiteUniqueIndexesAppendOnlyAndWorkspaceConfinement(t *testing.T) {
	ctx := context.Background()
	st, err := engine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, Register)
	if err != nil {
		t.Fatalf("engine.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var tenantA, tenantB model.TenantID
	if err := st.System(ctx, func(sys store.SystemScope) error {
		orgA, err := sys.CreateOrg(ctx, model.Org{Name: "Tenant A", Slug: "skills-a", Status: model.StatusActive})
		if err != nil {
			return err
		}
		orgB, err := sys.CreateOrg(ctx, model.Org{Name: "Tenant B", Slug: "skills-b", Status: model.StatusActive})
		if err != nil {
			return err
		}
		tenantA, tenantB = model.TenantID(orgA.ID), model.TenantID(orgB.ID)
		return nil
	}); err != nil {
		t.Fatalf("provision tenants: %v", err)
	}

	packID := model.NewID().String()
	revID := model.NewID().String()

	uniqueCases := []struct {
		name string
		kind model.Kind
		rec  model.Record
	}{
		{
			name: "pack",
			kind: PackKind,
			rec: model.Record{
				"name": "starter-skills", "state": "active",
				"latest_revision_id": revID, "latest_revision": int64(1), "created_by": "user:u1",
			},
		},
		{
			name: "import_receipt",
			kind: ReceiptKind,
			rec: model.Record{
				"key_hash": "kh-1", "request_digest": "rd-1",
				"pack_id": packID, "revision_id": revID, "pack_snapshot": `{"name":"starter-skills"}`,
			},
		},
		{
			name: "assignment",
			kind: AssignmentKind,
			rec: model.Record{
				"target_kind": "agent", "target_id": "agent-1", "target_version": int64(1),
				"pack_id": packID, "revision_id": revID, "members": `["skill-a"]`, "created_by": "user:u1",
			},
		},
	}

	for _, tc := range uniqueCases {
		t.Run("unique/"+tc.name, func(t *testing.T) {
			var createdID model.ID
			if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
				repo, err := sc.Ext(tc.kind)
				if err != nil {
					return err
				}
				rec, err := repo.Create(ctx, tc.rec)
				if err != nil {
					return err
				}
				createdID = model.ID(rec.String(model.ColID))
				return nil
			}); err != nil {
				t.Fatalf("Create in tenantA: %v", err)
			}

			if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
				repo, err := sc.Ext(tc.kind)
				if err != nil {
					return err
				}
				_, err = repo.Create(ctx, tc.rec)
				return err
			}); !errors.Is(err, store.ErrConflict) {
				t.Fatalf("duplicate Create in tenantA = %v, want ErrConflict", err)
			}

			if err := st.Mutate(ctx, tenantB, func(sc store.Scope) error {
				repo, err := sc.Ext(tc.kind)
				if err != nil {
					return err
				}
				if _, err := repo.Get(ctx, createdID); !errors.Is(err, store.ErrNotFound) {
					t.Errorf("cross-tenant Get = %v, want ErrNotFound", err)
				}
				_, err = repo.Create(ctx, tc.rec)
				return err
			}); err != nil {
				t.Fatalf("same key in tenantB: %v", err)
			}
		})
	}

	// RevisionKind is append-only.
	var revRec model.Record
	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		revs, err := sc.Ext(RevisionKind)
		if err != nil {
			return err
		}
		revRec, err = revs.Create(ctx, model.Record{
			"pack_id": packID, "payload": `{"number":1}`, "created_by": "user:u1",
		})
		return err
	}); err != nil {
		t.Fatalf("Create revision: %v", err)
	}

	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		revs, err := sc.Ext(RevisionKind)
		if err != nil {
			return err
		}
		_, err = revs.Update(ctx, revRec)
		return err
	}); !errors.Is(err, store.ErrAppendOnly) {
		t.Errorf("Update revision = %v, want ErrAppendOnly", err)
	}

	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		revs, err := sc.Ext(RevisionKind)
		if err != nil {
			return err
		}
		return revs.Delete(ctx, model.ID(revRec.String(model.ColID)))
	}); !errors.Is(err, store.ErrAppendOnly) {
		t.Errorf("Delete revision = %v, want ErrAppendOnly", err)
	}

	// Verify workspace confinement semantics declared by Register:
	// - PackKind & RevisionKind: WorkspaceUnsetMeansDefault + WorkspaceConfinedReadOnly
	// - AssignmentKind: WorkspaceUnsetHidden (unset rows hidden even from default workspace)
	// - ReceiptKind: no workspace lineage (refused with ErrWorkspaceLineageRequired)
	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		defaultWS, err := sc.DefaultWorkspace(ctx)
		if err != nil {
			return err
		}

		// Create an assignment explicitly bound to the default workspace alongside the unset one.
		assignRepo, err := sc.Ext(AssignmentKind)
		if err != nil {
			return err
		}
		boundAssign, err := assignRepo.Create(ctx, model.Record{
			"target_kind": "agent", "target_id": "agent-2", "target_version": int64(1),
			"workspace_id": defaultWS.ID.String(), "pack_id": packID, "revision_id": revID,
			"members": `["skill-b"]`, "created_by": "user:u1",
		})
		if err != nil {
			return err
		}

		confined, err := store.ConfineWorkspace(ctx, sc, defaultWS.ID)
		if err != nil {
			return err
		}

		// ReceiptKind has no lineage and must be refused under confinement.
		if _, err := confined.Ext(ReceiptKind); !errors.Is(err, store.ErrWorkspaceLineageRequired) {
			t.Errorf("confined.Ext(ReceiptKind) = %v, want ErrWorkspaceLineageRequired", err)
		}

		// PackKind is readable (including unset workspace row for default workspace) and read-only.
		cPacks, err := confined.Ext(PackKind)
		if err != nil {
			return err
		}
		packs, _, err := cPacks.List(ctx, model.Query{Limit: 10})
		if err != nil {
			return err
		}
		if len(packs) != 1 {
			t.Errorf("confined default-workspace packs = %d, want 1", len(packs))
		}
		if _, err := cPacks.Create(ctx, model.Record{
			"workspace_id": defaultWS.ID.String(), "name": "blocked", "state": "active",
			"latest_revision_id": revID, "latest_revision": int64(1), "created_by": "user:u1",
		}); !errors.Is(err, store.ErrWorkspaceConfinement) {
			t.Errorf("confined Create(PackKind) = %v, want ErrWorkspaceConfinement", err)
		}

		// AssignmentKind uses WorkspaceUnsetHidden: only the explicitly bound row is visible.
		cAssigns, err := confined.Ext(AssignmentKind)
		if err != nil {
			return err
		}
		assigns, _, err := cAssigns.List(ctx, model.Query{Limit: 10})
		if err != nil {
			return err
		}
		if len(assigns) != 1 || assigns[0].String(model.ColID) != boundAssign.String(model.ColID) {
			t.Errorf("confined assignments = %d (want only explicitly bound %s)", len(assigns), boundAssign.String(model.ColID))
		}
		return nil
	}); err != nil {
		t.Fatalf("workspace confinement checks: %v", err)
	}
}
