// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package orchestration

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func openOrchestrationTestStore(t *testing.T) (store.Store, model.TenantID, model.TenantID) {
	t.Helper()
	ctx := context.Background()
	st, err := engine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, Register)
	if err != nil {
		t.Fatalf("engine.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var tenantA, tenantB model.TenantID
	if err := st.System(ctx, func(sys store.SystemScope) error {
		if _, err := sys.EnsureSystemTenant(ctx); err != nil {
			return err
		}
		orgA, err := sys.CreateOrg(ctx, model.Org{Name: "Tenant A", Slug: "tenant-a", Status: model.StatusActive})
		if err != nil {
			return err
		}
		tenantA = model.TenantID(orgA.ID)
		orgB, err := sys.CreateOrg(ctx, model.Org{Name: "Tenant B", Slug: "tenant-b", Status: model.StatusActive})
		if err != nil {
			return err
		}
		tenantB = model.TenantID(orgB.ID)
		return nil
	}); err != nil {
		t.Fatalf("provision tenants: %v", err)
	}
	return st, tenantA, tenantB
}

func TestDeclaredAutonomy_ValidationAndTriggers(t *testing.T) {
	ctx := context.Background()

	// Nil handle fails closed with state "unknown".
	got, err := DeclaredAutonomy(ctx, nil, model.TenantID(model.NewID()), "agent-1")
	if err == nil || got.State != "unknown" || got.Scheduled || got.Autonomous {
		t.Fatalf("nil data handle = (%+v, %v), want unknown + error", got, err)
	}

	st, tenantA, tenantB := openOrchestrationTestStore(t)
	data := api.NewModuleData(st)

	// Invalid / out-of-bounds inputs return unknown without error.
	badInputs := []struct {
		name     string
		tenant   model.TenantID
		agentRef string
	}{
		{name: "zero tenant", tenant: "", agentRef: "agent-1"},
		{name: "empty agent ref", tenant: tenantA, agentRef: ""},
		{name: "whitespace agent ref", tenant: tenantA, agentRef: "   \t\n"},
		{name: "overlength agent ref", tenant: tenantA, agentRef: strings.Repeat("a", maxRefLen+1)},
	}
	for _, tc := range badInputs {
		t.Run(tc.name, func(t *testing.T) {
			res, err := DeclaredAutonomy(ctx, data, tc.tenant, tc.agentRef)
			if err != nil || res.State != "unknown" || res.Scheduled || res.Autonomous {
				t.Fatalf("DeclaredAutonomy(%q, %q) = (%+v, %v), want unknown + nil err", tc.tenant, tc.name, res, err)
			}
		})
	}

	// Empty tenant yields none_declared.
	res, err := DeclaredAutonomy(ctx, data, tenantA, "agent-none")
	if err != nil || res.State != "none_declared" || res.Scheduled || res.Autonomous {
		t.Fatalf("empty tenant = (%+v, %v), want none_declared", res, err)
	}

	seedSched := func(tenant model.TenantID, name, subjectKind, subjectRef, triggerKind, status string) {
		t.Helper()
		if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(ScheduleKind)
			if err != nil {
				return err
			}
			_, err = repo.Create(ctx, model.Record{
				ColSchedName:   name,
				ColSubjectKind: subjectKind,
				ColSubjectRef:  subjectRef,
				ColTriggerKind: triggerKind,
				ColExpectedIvl: int64(3600),
				ColGraceFactor: int64(2),
				ColDesiredStat: status,
				ColOwnerActor:  "user:" + model.NewID().String(),
				ColOwnerActorK: model.ActorUser,
			})
			return err
		}); err != nil {
			t.Fatalf("seed schedule %q: %v", name, err)
		}
	}

	seedSched(tenantA, "manual-sched", "agent", "agent-manual", "manual", "active")
	seedSched(tenantA, "cron-sched", "agent", "agent-cron", "cron", "active")
	seedSched(tenantA, "event-sched", "agent", "agent-event", "event", "active")
	seedSched(tenantA, "paused-sched", "agent", "agent-paused", "cron", "paused")
	seedSched(tenantA, "swarm-sched", "swarm", "agent-swarm", "cron", "active")
	seedSched(tenantB, "other-tenant-cron", "agent", "agent-manual", "cron", "active")

	cases := []struct {
		name     string
		tenant   model.TenantID
		agentRef string
		want     AutonomyDeclarations
	}{
		{
			name:     "manual active is scheduled but not autonomous",
			tenant:   tenantA,
			agentRef: "  agent-manual  ", // leading/trailing whitespace trimmed
			want:     AutonomyDeclarations{State: "declared", Scheduled: true, Autonomous: false},
		},
		{
			name:     "cron active is scheduled and autonomous",
			tenant:   tenantA,
			agentRef: "agent-cron",
			want:     AutonomyDeclarations{State: "declared", Scheduled: true, Autonomous: true},
		},
		{
			name:     "event active is scheduled and autonomous",
			tenant:   tenantA,
			agentRef: "agent-event",
			want:     AutonomyDeclarations{State: "declared", Scheduled: true, Autonomous: true},
		},
		{
			name:     "paused schedule ignored",
			tenant:   tenantA,
			agentRef: "agent-paused",
			want:     AutonomyDeclarations{State: "none_declared"},
		},
		{
			name:     "non-agent subject kind ignored",
			tenant:   tenantA,
			agentRef: "agent-swarm",
			want:     AutonomyDeclarations{State: "none_declared"},
		},
		{
			name:     "tenant B cron does not leak into tenant A and is visible in tenant B",
			tenant:   tenantB,
			agentRef: "agent-manual",
			want:     AutonomyDeclarations{State: "declared", Scheduled: true, Autonomous: true},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := DeclaredAutonomy(ctx, data, tc.tenant, tc.agentRef)
			if err != nil {
				t.Fatalf("DeclaredAutonomy: %v", err)
			}
			if got != tc.want {
				t.Fatalf("DeclaredAutonomy = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestRunUnfinishedAndStoredRef(t *testing.T) {
	statusTests := []struct {
		status string
		want   bool
	}{
		{status: RunStatusCompleted, want: false},
		{status: RunStatusFailed, want: false},
		{status: RunStatusRunning, want: true},
		{status: "pending", want: true},
		{status: "paused", want: true},
		{status: "", want: true},
		{status: "unknown", want: true},
	}
	for _, tc := range statusTests {
		if got := runUnfinished(model.Record{ColWrStatus: tc.status}); got != tc.want {
			t.Errorf("runUnfinished(%q) = %v, want %v", tc.status, got, tc.want)
		}
	}

	user := model.NewID()
	if v, ok := storedRef(model.Ref(model.EncodeUserID, model.ClassAuthority), user); !ok || v != user.String() {
		t.Fatalf("storedRef(EncodeUserID) = (%q, %v), want (%q, true)", v, ok, user.String())
	}
	if v, ok := storedRef(model.Ref(model.EncodeUserRef, model.ClassAuthority), user); ok || v != "" {
		t.Fatalf("storedRef(EncodeUserRef) = (%q, %v), want (\"\", false)", v, ok)
	}
	if v, ok := storedRef(model.None("not a user"), user); ok || v != "" {
		t.Fatalf("storedRef(None) = (%q, %v), want (\"\", false)", v, ok)
	}
}

func TestStepKindTableAndWireShapes(t *testing.T) {
	kinds := stepConfigs.Kinds()
	if len(kinds) == 0 {
		t.Fatal("stepConfigs.Kinds() is empty")
	}
	if !slices.IsSorted(kinds) {
		t.Fatalf("stepConfigs.Kinds() not sorted: %v", kinds)
	}
	for _, k := range kinds {
		decl, ok := stepConfigs.Variant(k)
		if !ok || decl == nil {
			t.Errorf("stepConfigs.Variant(%q) = (%v, %v), want non-nil true", k, decl, ok)
		}
	}
	if decl, ok := stepConfigs.Variant("nonexistent-step-kind"); ok || decl != nil {
		t.Errorf("unknown step kind = (%v, %v), want (nil, false)", decl, ok)
	}

	shapes := WireShapes()
	for _, base := range []string{"steps", "run_steps", "schedule", "participant"} {
		if shapes[base] == nil {
			t.Errorf("WireShapes() missing %q", base)
		}
	}
	for _, k := range kinds {
		if shapes["step:"+k] == nil {
			t.Errorf("WireShapes() missing step:%s", k)
		}
	}
}

func TestRetirementStepAndTableNaming(t *testing.T) {
	ctx := context.Background()

	step := RetirementStep(nil)
	if step.Module() != "orchestration" {
		t.Fatalf("Module() = %q, want orchestration", step.Module())
	}
	if _, err := step.RetireUser(ctx, auth.RetirementRequest{}); err == nil {
		t.Fatal("RetireUser with nil handle succeeded, want error")
	}
	covers := RetirementCovers()
	if len(covers) == 0 {
		t.Fatal("RetirementCovers() is empty")
	}

	st, tenantA, _ := openOrchestrationTestStore(t)
	user := model.NewID()
	other := model.NewID()
	now := model.NewTimestamp(time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)).String()

	workCfgBytes, err := json.Marshal(workCreateConfig{
		WorkspaceID: model.NewID().String(),
		WorkKind:    "task",
		Title:       "review",
		Priority:    "normal",
		Owner:       workParticipantConfig{Kind: "user", Ref: user.String()},
		Provenance:  workProvenanceConfig{Kind: "manual", Ref: "op"},
	})
	if err != nil {
		t.Fatalf("marshal workCreateConfig: %v", err)
	}
	wfStepsBytes, err := json.Marshal([]stepDTO{{
		Ref:    "step-1",
		Kind:   stepWorkCreate,
		Config: workCfgBytes,
	}})
	if err != nil {
		t.Fatalf("marshal workflow steps: %v", err)
	}

	var wfID, runningRunID, schedID model.ID
	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		wfs, err := sc.Ext(WorkflowKind)
		if err != nil {
			return err
		}
		wf, err := wfs.Create(ctx, model.Record{
			ColWfName:    "wf-user-owner",
			ColWfEnabled: true,
			ColWfSteps:   string(wfStepsBytes),
			ColWfOwnerA:  "user:" + other.String(),
			ColWfOwnerK:  model.ActorUser,
		})
		if err != nil {
			return err
		}
		wfID = model.ID(wf.String(model.ColID))

		runs, err := sc.Ext(WfRunKind)
		if err != nil {
			return err
		}
		r1, err := runs.Create(ctx, model.Record{
			ColWrWorkflow:     wfID.String(),
			ColWrStatus:       RunStatusRunning,
			ColWrPlanHash:     strings.Repeat("c", 64),
			ColWrSteps:        `[]`,
			ColWrActor:        "user:" + user.String(),
			ColWrActorKind:    model.ActorUser,
			ColWrUserIdentity: user.String(),
			ColWrStartedAt:    now,
		})
		if err != nil {
			return err
		}
		runningRunID = model.ID(r1.String(model.ColID))

		// Completed and failed runs naming user must NOT block retirement.
		for _, termStatus := range []string{RunStatusCompleted, RunStatusFailed} {
			if _, err := runs.Create(ctx, model.Record{
				ColWrWorkflow:     wfID.String(),
				ColWrStatus:       termStatus,
				ColWrPlanHash:     strings.Repeat("d", 64),
				ColWrSteps:        `[]`,
				ColWrActor:        "user:" + user.String(),
				ColWrActorKind:    model.ActorUser,
				ColWrUserIdentity: user.String(),
				ColWrStartedAt:    now,
			}); err != nil {
				return err
			}
		}

		scheds, err := sc.Ext(ScheduleKind)
		if err != nil {
			return err
		}
		s1, err := scheds.Create(ctx, model.Record{
			ColSchedName:    "user-sched",
			ColSubjectKind:  "agent",
			ColSubjectRef:   "agent-1",
			ColTriggerKind:  "cron",
			ColExpectedIvl:  int64(3600),
			ColGraceFactor:  int64(2),
			ColDesiredStat:  "active",
			ColOwnerActor:   "user:" + user.String(),
			ColOwnerActorK:  model.ActorUser,
			ColOwnerUserRef: user.String(),
		})
		if err != nil {
			return err
		}
		schedID = model.ID(s1.String(model.ColID))
		return nil
	}); err != nil {
		t.Fatalf("seed orchestration records: %v", err)
	}

	// Unknown step kind is rejected at write time by the principal declaration seam.
	badSteps := `[{"ref":"s1","kind":"unknown-step-kind","config":{}}]`
	badWfErr := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		wfs, err := sc.Ext(WorkflowKind)
		if err != nil {
			return err
		}
		_, err = wfs.Create(ctx, model.Record{
			ColWfName:    "wf-bad-step",
			ColWfEnabled: true,
			ColWfSteps:   badSteps,
			ColWfOwnerA:  "user:" + other.String(),
			ColWfOwnerK:  model.ActorUser,
		})
		return err
	})
	if !errors.Is(badWfErr, model.ErrUnknownKind) {
		t.Fatalf("workflow with unknown step kind err = %v, want model.ErrUnknownKind", badWfErr)
	}

	req := auth.RetirementRequest{Tenant: tenantA, User: user}
	if err := st.View(ctx, tenantA, func(sc store.Scope) error {
		var allBlocking []string
		for _, tbl := range retirementTables {
			blocking, unk, err := tbl.naming(ctx, sc, req)
			if err != nil {
				return err
			}
			if unk {
				t.Errorf("table %s reported unknown step kind unexpectedly", tbl.kind)
			}
			allBlocking = append(allBlocking, blocking...)
		}
		want := []string{
			string(WorkflowKind) + ":" + wfID.String(),
			string(WfRunKind) + ":" + runningRunID.String(),
			string(ScheduleKind) + ":" + schedID.String(),
		}
		if !slices.Equal(allBlocking, want) {
			t.Errorf("retirement blocking = %v, want %v", allBlocking, want)
		}
		return nil
	}); err != nil {
		t.Fatalf("verify retirement naming: %v", err)
	}
}
