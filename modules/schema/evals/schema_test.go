// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package evals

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
		audited    bool
		uniqCols   []string
	}{
		{ComparisonKind, "evals_comparison", true, false, []string{model.ColTenantID, ColRunRef}},
		{SuiteKind, SuiteTable, false, true, []string{model.ColTenantID, ColName, ColSuiteVer}},
		{CaseKind, CaseTable, true, false, []string{model.ColTenantID, ColSuiteRef, ColCaseKey}},
		{RunKind, RunTable, false, false, nil},
		{ResultKind, ResultTable, true, false, nil},
		{BaseKind, BaseTable, false, true, []string{model.ColTenantID, ColSuiteRef, ColSubjectRef}},
		{CalItemKind, CalItemTable, false, true, []string{model.ColTenantID, ColSetName, ColCaseKey}},
		{CalReportKind, CalReportTbl, true, false, nil},
		{GateKind, GateTable, false, true, nil},
		{CacheKind, CacheTable, true, false, []string{model.ColTenantID, ColInputHash}},
	}

	if len(reg.descs) != len(want) {
		t.Fatalf("registered %d descriptors, want %d", len(reg.descs), len(want))
	}

	for i, w := range want {
		d := reg.descs[i]
		if d.Kind != w.kind {
			t.Errorf("desc[%d].Kind = %q, want %q", i, d.Kind, w.kind)
		}
		if !d.Kind.Valid() || d.Kind.Namespace() != "evals" {
			t.Errorf("desc[%d].Kind = %q invalid or wrong namespace", i, d.Kind)
		}
		if d.Table != w.table {
			t.Errorf("desc[%d].Table = %q, want %q", i, d.Table, w.table)
		}
		if len(d.Table) > 40 || !strings.HasPrefix(d.Table, "evals_") {
			t.Errorf("desc[%d].Table = %q violates table naming bounds", i, d.Table)
		}
		if d.AppendOnly != w.appendOnly {
			t.Errorf("%s: AppendOnly = %v, want %v", d.Kind, d.AppendOnly, w.appendOnly)
		}
		if d.Audited != w.audited {
			t.Errorf("%s: Audited = %v, want %v", d.Kind, d.Audited, w.audited)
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

	// Verify the secondary non-unique selection index on evals.comparison.
	comp := reg.descs[0]
	if len(comp.Indexes) != 2 {
		t.Fatalf("evals.comparison indexes = %d, want 2", len(comp.Indexes))
	}
	wantSelect := []string{model.ColTenantID, ColComparisonKey, ColEligible, ColFinishedAt, model.ColID}
	if comp.Indexes[1].Unique || !reflect.DeepEqual(comp.Indexes[1].Columns, wantSelect) {
		t.Errorf("evals.comparison secondary index = %+v, want non-unique %v", comp.Indexes[1], wantSelect)
	}
	if comparisonDeclaration() == nil {
		t.Fatal("comparisonDeclaration() returned nil")
	}
}

func TestRegisterErrorPropagation(t *testing.T) {
	sentinel := errors.New("register failed")
	for failAt := 0; failAt < 10; failAt++ {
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
		orgA, err := sys.CreateOrg(ctx, model.Org{Name: "Tenant A", Slug: "evals-a", Status: model.StatusActive})
		if err != nil {
			return err
		}
		orgB, err := sys.CreateOrg(ctx, model.Org{Name: "Tenant B", Slug: "evals-b", Status: model.StatusActive})
		if err != nil {
			return err
		}
		tenantA, tenantB = model.TenantID(orgA.ID), model.TenantID(orgB.ID)
		return nil
	}); err != nil {
		t.Fatalf("provision tenants: %v", err)
	}

	ts := model.NewTimestamp(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)).String()
	suiteID := model.NewID().String()
	runID := model.NewID().String()

	uniqueCases := []struct {
		name string
		kind model.Kind
		rec  model.Record
	}{
		{
			name: "comparison",
			kind: ComparisonKind,
			rec: model.Record{
				ColRunRef: runID, ColComparisonKey: "cmp-key-1", ColEligible: true,
				ColFinishedAt: ts, ColComparisonEvidence: `{"version":1,"status":"ok"}`,
			},
		},
		{
			name: "suite",
			kind: SuiteKind,
			rec: model.Record{
				ColName: "core-qa", ColSubjKind: "agent", ColScorer: "exact",
				ColPassThresh: 0.85, ColRegThresh: 0.05, ColSuiteVer: int64(1), ColSuiteStat: "active",
			},
		},
		{
			name: "case",
			kind: CaseKind,
			rec: model.Record{
				ColSuiteRef: suiteID, ColSuiteVer: int64(1), ColCaseKey: "case-1",
				ColInput: "2+2?", ColWeight: 1.0,
			},
		},
		{
			name: "baseline",
			kind: BaseKind,
			rec: model.Record{
				ColSuiteRef: suiteID, ColSubjectRef: "agent-1", ColBaseRunRef: runID, ColPinnedBy: "user:u1",
			},
		},
		{
			name: "calib_item",
			kind: CalItemKind,
			rec: model.Record{
				ColSetName: "golden-v1", ColCaseKey: "item-1", ColOutput: "4",
				ColHumanPassed: true, ColLabeledBy: "user:u1",
			},
		},
		{
			name: "judge_cache",
			kind: CacheKind,
			rec: model.Record{
				ColInputHash: "hash-001", ColJudgeModel: "judge-a", ColResScore: 0.9,
				ColPassedFlag: true, ColOccurredAt: ts,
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

			err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
				repo, err := sc.Ext(tc.kind)
				if err != nil {
					return err
				}
				_, err = repo.Create(ctx, tc.rec)
				return err
			})
			if !errors.Is(err, store.ErrConflict) {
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

	// Mutable tables (RunKind and GateKind) support create, update, and delete.
	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		runs, err := sc.Ext(RunKind)
		if err != nil {
			return err
		}
		runRec, err := runs.Create(ctx, model.Record{
			ColSuiteRef: suiteID, ColSuiteVer: int64(1), ColSubjKind: "agent",
			ColSubjectRef: "agent-1", ColScorer: "exact", ColRunStatus: "running",
			ColTotal: int64(1), ColPassed: int64(0), ColFailed: int64(0), ColErrors: int64(0),
			ColSkipped: int64(0), ColScore: 0.0, ColPassRate: 0.0, ColRegressed: false,
			ColDrift: 0.0, ColStartedAt: ts, ColLaunchedBy: "user:u1",
		})
		if err != nil {
			return err
		}
		runRec[ColRunStatus] = "completed"
		runRec[ColPassed] = int64(1)
		runRec[ColScore] = 1.0
		if _, err := runs.Update(ctx, runRec); err != nil {
			return err
		}

		gates, err := sc.Ext(GateKind)
		if err != nil {
			return err
		}
		gateRec, err := gates.Create(ctx, model.Record{
			ColSuiteRef: suiteID, ColSubjectRef: "agent-1", ColVerdict: "fail",
			ColSampled: int64(1), ColTotal: int64(1), ColOverridden: false,
			ColLaunchedBy: "user:u1", ColOccurredAt: ts,
		})
		if err != nil {
			return err
		}
		gateRec[ColOverridden] = true
		gateRec[ColOverrideBy] = "user:approver"
		_, err = gates.Update(ctx, gateRec)
		return err
	}); err != nil {
		t.Fatalf("mutable run/gate lifecycle: %v", err)
	}

	// Append-only tables reject Update and Delete with ErrAppendOnly.
	appendOnlyCases := []struct {
		name string
		kind model.Kind
		rec  model.Record
	}{
		{
			name: "comparison",
			kind: ComparisonKind,
			rec: model.Record{
				ColRunRef: model.NewID().String(), ColComparisonKey: "cmp-key-2", ColEligible: true,
				ColFinishedAt: ts, ColComparisonEvidence: `{"version":1}`,
			},
		},
		{
			name: "case",
			kind: CaseKind,
			rec: model.Record{
				ColSuiteRef: suiteID, ColSuiteVer: int64(1), ColCaseKey: "case-2",
				ColInput: "3+3?", ColWeight: 1.0,
			},
		},
		{
			name: "case_result",
			kind: ResultKind,
			rec: model.Record{
				ColRunRef: runID, ColCaseKey: "case-1", ColResScorer: "exact",
				ColOutcome: "pass", ColResScore: 1.0, ColPassedFlag: true, ColOccurredAt: ts,
			},
		},
		{
			name: "calib_report",
			kind: CalReportKind,
			rec: model.Record{
				ColSetName: "golden-v1", ColJudgeModel: "judge-a", ColRunStatus: "completed",
				ColItemsTotal: int64(10), ColItemsScored: int64(10), ColItemsError: int64(0),
				ColAgreement: 0.9, ColAgreeLo: 0.7, ColAgreeHi: 0.99, ColKappa: 0.8, ColKappaOK: true,
				ColSens: 0.9, ColSensN: int64(5), ColSpec: 0.9, ColSpecN: int64(5),
				ColMeanAbsErr: 0.1, ColVerbCorr: 0.05, ColVerbCorrOK: true,
				ColTarget: 0.85, ColKappaFloor: 0.7, ColMeets: true,
				ColLaunchedBy: "user:u1", ColOccurredAt: ts,
			},
		},
		{
			name: "judge_cache",
			kind: CacheKind,
			rec: model.Record{
				ColInputHash: "hash-002", ColJudgeModel: "judge-a", ColResScore: 0.8,
				ColPassedFlag: true, ColOccurredAt: ts,
			},
		},
	}

	for _, tc := range appendOnlyCases {
		t.Run("append_only/"+tc.name, func(t *testing.T) {
			var rec model.Record
			if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
				repo, err := sc.Ext(tc.kind)
				if err != nil {
					return err
				}
				rec, err = repo.Create(ctx, tc.rec)
				return err
			}); err != nil {
				t.Fatalf("Create: %v", err)
			}

			if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
				repo, err := sc.Ext(tc.kind)
				if err != nil {
					return err
				}
				_, err = repo.Update(ctx, rec)
				return err
			}); !errors.Is(err, store.ErrAppendOnly) {
				t.Errorf("Update = %v, want ErrAppendOnly", err)
			}

			if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
				repo, err := sc.Ext(tc.kind)
				if err != nil {
					return err
				}
				return repo.Delete(ctx, model.ID(rec.String(model.ColID)))
			}); !errors.Is(err, store.ErrAppendOnly) {
				t.Errorf("Delete = %v, want ErrAppendOnly", err)
			}
		})
	}
}
