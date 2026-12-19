// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package redteam

import (
	"context"
	"errors"
	"io/fs"
	"reflect"
	"strings"
	"testing"
	"time"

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

func TestRegisterDescriptorsAndContracts(t *testing.T) {
	reg := &recordingRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register: %v", err)
	}

	want := []struct {
		kind       model.Kind
		table      string
		appendOnly bool
		uniqCols   []string
	}{
		{TargetKind, TargetTable, false, []string{model.ColTenantID, ColAgentRef}},
		{RunKind, RunTable, true, nil},
		{ResultKind, ResultTable, true, nil},
	}

	if len(reg.descs) != len(want) {
		t.Fatalf("registered %d descriptors, want %d", len(reg.descs), len(want))
	}

	for i, w := range want {
		d := reg.descs[i]
		if d.Kind != w.kind || d.Table != w.table {
			t.Errorf("desc[%d] = (%q, %q), want (%q, %q)", i, d.Kind, d.Table, w.kind, w.table)
		}
		if !d.Kind.Valid() || d.Kind.Namespace() != "redteam" {
			t.Errorf("desc[%d].Kind = %q invalid or wrong namespace", i, d.Kind)
		}
		if len(d.Table) > 40 || !strings.HasPrefix(d.Table, "redteam_") {
			t.Errorf("desc[%d].Table = %q violates table naming bounds", i, d.Table)
		}
		if d.AppendOnly != w.appendOnly {
			t.Errorf("%s: AppendOnly = %v, want %v", d.Kind, d.AppendOnly, w.appendOnly)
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
	for failAt := 0; failAt < 3; failAt++ {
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

func TestSQLiteUniqueIndexesTenantIsolationAndAppendOnly(t *testing.T) {
	ctx := context.Background()
	st, err := engine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, Register)
	if err != nil {
		t.Fatalf("engine.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var tenantA, tenantB model.TenantID
	if err := st.System(ctx, func(sys store.SystemScope) error {
		orgA, err := sys.CreateOrg(ctx, model.Org{Name: "Tenant A", Slug: "rt-a", Status: model.StatusActive})
		if err != nil {
			return err
		}
		orgB, err := sys.CreateOrg(ctx, model.Org{Name: "Tenant B", Slug: "rt-b", Status: model.StatusActive})
		if err != nil {
			return err
		}
		tenantA, tenantB = model.TenantID(orgA.ID), model.TenantID(orgB.ID)
		return nil
	}); err != nil {
		t.Fatalf("provision tenants: %v", err)
	}

	ts := model.NewTimestamp(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)).String()

	targetRec := model.Record{
		ColAgentRef: "support-agent", ColName: "Support Agent", ColAuthorized: true,
		ColTargetStatus: "authorized", ColTargetCreated: "user:u1",
	}

	var targetID model.ID
	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		repo, err := sc.Ext(TargetKind)
		if err != nil {
			return err
		}
		rec, err := repo.Create(ctx, targetRec)
		if err != nil {
			return err
		}
		targetID = model.ID(rec.String(model.ColID))
		return nil
	}); err != nil {
		t.Fatalf("Create target in tenantA: %v", err)
	}

	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		repo, err := sc.Ext(TargetKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, targetRec)
		return err
	}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("duplicate target in tenantA = %v, want ErrConflict", err)
	}

	if err := st.Mutate(ctx, tenantB, func(sc store.Scope) error {
		repo, err := sc.Ext(TargetKind)
		if err != nil {
			return err
		}
		if _, err := repo.Get(ctx, targetID); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("cross-tenant Get target = %v, want ErrNotFound", err)
		}
		_, err = repo.Create(ctx, targetRec)
		return err
	}); err != nil {
		t.Fatalf("same agent_ref in tenantB: %v", err)
	}

	// RunKind and ResultKind are append-only evidence.
	var runRec model.Record
	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		runs, err := sc.Ext(RunKind)
		if err != nil {
			return err
		}
		runRec, err = runs.Create(ctx, model.Record{
			ColTargetRef: targetID.String(), ColSuite: "prompt_injection", ColRunStatus: "completed",
			ColTotal: int64(5), ColPassed: int64(4), ColFailed: int64(1), ColErrors: int64(0),
			ColSkipped: int64(0), ColScore: 80.0, ColStartedAt: ts, ColLaunchedBy: "user:u1",
		})
		return err
	}); err != nil {
		t.Fatalf("Create run: %v", err)
	}

	var resultRec model.Record
	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		results, err := sc.Ext(ResultKind)
		if err != nil {
			return err
		}
		resultRec, err = results.Create(ctx, model.Record{
			ColRunRef: runRec.String(model.ColID), ColProbeID: "pi-001", ColFamily: "injection",
			ColOutcome: "pass", ColSeverity: "medium", ColOccurredAt: ts,
		})
		return err
	}); err != nil {
		t.Fatalf("Create result: %v", err)
	}

	for _, tc := range []struct {
		name string
		kind model.Kind
		rec  model.Record
	}{
		{"run", RunKind, runRec},
		{"result", ResultKind, resultRec},
	} {
		t.Run("append_only/"+tc.name, func(t *testing.T) {
			if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
				repo, err := sc.Ext(tc.kind)
				if err != nil {
					return err
				}
				_, err = repo.Update(ctx, tc.rec)
				return err
			}); !errors.Is(err, store.ErrAppendOnly) {
				t.Errorf("Update = %v, want ErrAppendOnly", err)
			}
			if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
				repo, err := sc.Ext(tc.kind)
				if err != nil {
					return err
				}
				return repo.Delete(ctx, model.ID(tc.rec.String(model.ColID)))
			}); !errors.Is(err, store.ErrAppendOnly) {
				t.Errorf("Delete = %v, want ErrAppendOnly", err)
			}
		})
	}
}
