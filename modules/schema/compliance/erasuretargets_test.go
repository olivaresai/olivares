// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package compliance

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func openErasureTestStore(t *testing.T, extra ...model.EntityDescriptor) (store.Store, model.TenantID, model.TenantID) {
	t.Helper()
	ctx := context.Background()
	register := func(reg store.ExtensionRegistry) error {
		if err := Register(reg); err != nil {
			return err
		}
		for _, d := range extra {
			if err := reg.Register(d); err != nil {
				return err
			}
		}
		return nil
	}
	st, err := engine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, register)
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

func placeHold(t *testing.T, st store.Store, tenant model.TenantID, fields model.Record) {
	t.Helper()
	ctx := context.Background()
	rec := model.Record{
		ColLHMatterRef: "matter-erasure-test",
		ColLHReason:    "litigation preservation",
		ColStatus:      HoldStatusActive,
		ColLHCreatedBy: "dpo",
	}
	for k, v := range fields {
		rec[k] = v
	}
	if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
		holds, err := sc.Ext(LegalHoldKind)
		if err != nil {
			return err
		}
		_, err = holds.Create(ctx, rec)
		return err
	}); err != nil {
		t.Fatalf("place hold: %v", err)
	}
}

func outcomeByTarget(outcomes []TargetOutcome, target string) (TargetOutcome, bool) {
	for _, o := range outcomes {
		if o.Target == target {
			return o, true
		}
	}
	return TargetOutcome{}, false
}

func TestErasureTargets_CatalogInvariantsAndDefensiveCopy(t *testing.T) {
	targets := ErasureTargets()
	if len(targets) != len(erasureTargetRegistry) || len(targets) == 0 {
		t.Fatalf("ErasureTargets() returned %d targets, want %d", len(targets), len(erasureTargetRegistry))
	}

	seenLabels := map[string]bool{}
	validSubjects := map[string]bool{}
	for _, k := range ErasureSubjectKinds {
		validSubjects[k] = true
	}

	for _, tgt := range targets {
		if tgt.Label == "" || tgt.Kind == "" {
			t.Errorf("target %+v has empty label or kind", tgt)
		}
		if seenLabels[tgt.Label] {
			t.Errorf("duplicate target label %q", tgt.Label)
		}
		seenLabels[tgt.Label] = true

		if tgt.Mode != EraseModeDelete && tgt.Mode != EraseModeScrub {
			t.Errorf("target %q has unexpected mode %q", tgt.Label, tgt.Mode)
		}
		if tgt.DataClass != "" {
			if _, ok := DataClassByID[tgt.DataClass]; !ok {
				t.Errorf("target %q references unknown data class %q", tgt.Label, tgt.DataClass)
			}
		}
		if len(tgt.SubjectColumns) == 0 {
			t.Errorf("target %q has no subject columns", tgt.Label)
		}
		for subKind, cols := range tgt.SubjectColumns {
			if !validSubjects[subKind] {
				t.Errorf("target %q maps unknown subject kind %q", tgt.Label, subKind)
			}
			if len(cols) == 0 {
				t.Errorf("target %q maps subject kind %q to empty columns", tgt.Label, subKind)
			}
		}
	}

	// Mutating the returned slice and SubjectColumns map must not affect the registry.
	origLabel := targets[0].Label
	targets[0].Label = "mutated"
	targets[0].SubjectColumns["bogus"] = []string{"col"}

	fresh := ErasureTargets()
	if fresh[0].Label != origLabel {
		t.Fatalf("mutating ErasureTargets() slice mutated registry label: got %q, want %q", fresh[0].Label, origLabel)
	}
	if _, leaked := fresh[0].SubjectColumns["bogus"]; leaked {
		t.Fatalf("mutating SubjectColumns map leaked into registry")
	}
}

func TestAffectedClasses(t *testing.T) {
	tests := []struct {
		name        string
		subjectKind string
		want        []string
	}{
		{
			name:        "user subject",
			subjectKind: ErasureSubjectUser,
			want:        []string{ClassAgentMemory, ClassVoiceSession, ClassCostSample},
		},
		{
			name:        "agent subject",
			subjectKind: ErasureSubjectAgent,
			want:        []string{ClassAgentMemory, ClassSessionTimeline, ClassVoiceSession},
		},
		{
			name:        "session subject",
			subjectKind: ErasureSubjectSession,
			want:        []string{ClassAgentMemory, ClassSessionTimeline, ClassVoiceSession},
		},
		{
			name:        "document subject",
			subjectKind: ErasureSubjectDocument,
			want:        []string{ClassKnowledgeContent},
		},
		{
			name:        "identity subject unclassified",
			subjectKind: ErasureSubjectIdentity,
			want:        nil,
		},
		{
			name:        "empty subject kind",
			subjectKind: "",
			want:        nil,
		},
		{
			name:        "unknown subject kind",
			subjectKind: "nonexistent",
			want:        nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := AffectedClasses(tc.subjectKind)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("AffectedClasses(%q) = %v, want %v", tc.subjectKind, got, tc.want)
			}
		})
	}
}

func TestErasureHeldError_UnwrapAndError(t *testing.T) {
	holds := []HoldRef{{ID: "h-1", MatterRef: "matter-1", ScopeKind: HoldScopeSubject}}
	err := error(&ErasureHeldError{Holds: holds})

	if !errors.Is(err, ErrErasureHeld) {
		t.Fatalf("errors.Is(%v, ErrErasureHeld) = false, want true", err)
	}
	if err.Error() != ErrErasureHeld.Error() {
		t.Fatalf("Error() = %q, want %q", err.Error(), ErrErasureHeld.Error())
	}
	var heldErr *ErasureHeldError
	if !errors.As(err, &heldErr) || len(heldErr.Holds) != 1 || heldErr.Holds[0].MatterRef != "matter-1" {
		t.Fatalf("errors.As extracted %+v, want holds %+v", heldErr, holds)
	}
}

func TestRunErasureTargets_AgentMemoryTenantIsolationScopeAndAudit(t *testing.T) {
	ctx := context.Background()
	st, tenantA, tenantB := openErasureTestStore(t,
		model.EntityDescriptor{
			Kind:  "knowledge.memory",
			Table: "knowledge_memory",
			Fields: []model.FieldSpec{
				{Name: "agent_ref", Kind: model.KindText, Indexed: true},
			},
		},
		model.EntityDescriptor{
			Kind:  "knowledge.memory_scoped",
			Table: "knowledge_memory_scoped",
			Fields: []model.FieldSpec{
				{Name: "agent_ref", Kind: model.KindText, Indexed: true},
				{Name: "user_ref", Kind: model.KindText, Nullable: true, Indexed: true},
				{Name: "session_ref", Kind: model.KindText, Nullable: true, Indexed: true},
			},
		},
	)

	var targetMemID, otherMemID, targetScopedID, tenantBMemID model.ID
	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		mem, err := sc.Ext("knowledge.memory")
		if err != nil {
			return err
		}
		r1, err := mem.Create(ctx, model.Record{"agent_ref": "agent-erase"})
		if err != nil {
			return err
		}
		targetMemID = model.ID(r1.String(model.ColID))

		r2, err := mem.Create(ctx, model.Record{"agent_ref": "agent-keep"})
		if err != nil {
			return err
		}
		otherMemID = model.ID(r2.String(model.ColID))

		scoped, err := sc.Ext("knowledge.memory_scoped")
		if err != nil {
			return err
		}
		r3, err := scoped.Create(ctx, model.Record{
			"agent_ref": "agent-alias", "user_ref": "user-1", "session_ref": "sess-1",
		})
		if err != nil {
			return err
		}
		targetScopedID = model.ID(r3.String(model.ColID))
		return nil
	}); err != nil {
		t.Fatalf("seed tenant A: %v", err)
	}

	if err := st.Mutate(ctx, tenantB, func(sc store.Scope) error {
		mem, err := sc.Ext("knowledge.memory")
		if err != nil {
			return err
		}
		r, err := mem.Create(ctx, model.Record{"agent_ref": "agent-erase"})
		if err != nil {
			return err
		}
		tenantBMemID = model.ID(r.String(model.ColID))
		return nil
	}); err != nil {
		t.Fatalf("seed tenant B: %v", err)
	}

	recs := NewRecords(api.NewModuleData(st), nil, nil, nil)
	key := SubjectKey{
		Kind:    ErasureSubjectAgent,
		Ref:     "agent-erase",
		Aliases: []string{"agent-alias", "agent-erase"}, // duplicate alias must be deduplicated
	}
	outcomes, err := recs.RunErasureTargets(ctx, tenantA, "user:dpo", model.ActorUser, key, []string{ClassAgentMemory})
	if err != nil {
		t.Fatalf("RunErasureTargets: %v", err)
	}

	memOut, ok := outcomeByTarget(outcomes, "knowledge.memory")
	if !ok || memOut.Status != "ok" || memOut.Examined != 1 || memOut.Erased != 1 {
		t.Fatalf("knowledge.memory outcome = %+v (found=%v), want ok examined=1 erased=1", memOut, ok)
	}
	scopedOut, ok := outcomeByTarget(outcomes, "knowledge.memory_scoped")
	if !ok || scopedOut.Status != "ok" || scopedOut.Examined != 1 || scopedOut.Erased != 1 {
		t.Fatalf("knowledge.memory_scoped outcome = %+v (found=%v), want ok examined=1 erased=1", scopedOut, ok)
	}
	liveOut, ok := outcomeByTarget(outcomes, "sessions.live")
	if !ok || liveOut.Status != "skipped" {
		t.Fatalf("sessions.live outcome = %+v (found=%v), want skipped (outside data_class scope)", liveOut, ok)
	}

	// Verify tenant A deletions, preservation of other agent, and per-row audit anchors.
	if err := st.View(ctx, tenantA, func(sc store.Scope) error {
		mem, err := sc.Ext("knowledge.memory")
		if err != nil {
			return err
		}
		if _, err := mem.Get(ctx, targetMemID); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("erased memory row still readable: %v", err)
		}
		if _, err := mem.Get(ctx, otherMemID); err != nil {
			t.Errorf("unrelated agent memory row should remain: %v", err)
		}
		scoped, err := sc.Ext("knowledge.memory_scoped")
		if err != nil {
			return err
		}
		if _, err := scoped.Get(ctx, targetScopedID); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("erased alias scoped memory row still readable: %v", err)
		}
		var anchored []model.ID
		if err := sc.Audit().Walk(ctx, 1, func(ev model.AuditEvent) error {
			if ev.Action == erasureRowAction {
				anchored = append(anchored, ev.TargetID)
			}
			return nil
		}); err != nil {
			return err
		}
		if !slices.Contains(anchored, targetMemID) || !slices.Contains(anchored, targetScopedID) {
			t.Errorf("erasureRowAction audit anchors = %v, want %s and %s", anchored, targetMemID, targetScopedID)
		}
		return nil
	}); err != nil {
		t.Fatalf("verify tenant A: %v", err)
	}

	// Tenant B's identically named agent row must remain untouched.
	if err := st.View(ctx, tenantB, func(sc store.Scope) error {
		mem, err := sc.Ext("knowledge.memory")
		if err != nil {
			return err
		}
		if _, err := mem.Get(ctx, tenantBMemID); err != nil {
			t.Errorf("tenant B memory row should be untouched: %v", err)
		}
		return nil
	}); err != nil {
		t.Fatalf("verify tenant B: %v", err)
	}
}

func TestRunErasureTargets_UnregisteredModuleAndAbsentSubjectMapping(t *testing.T) {
	ctx := context.Background()
	// Register ONLY compliance (no knowledge/sessions/voice/finops/governance tables).
	st, tenantA, _ := openErasureTestStore(t)

	recs := NewRecords(api.NewModuleData(st), nil, nil, nil)
	key := SubjectKey{Kind: ErasureSubjectUser, Ref: "user-1"}
	outcomes, err := recs.RunErasureTargets(ctx, tenantA, "user:dpo", model.ActorUser, key, []string{ClassAgentMemory})
	if err != nil {
		t.Fatalf("RunErasureTargets: %v", err)
	}

	// knowledge.memory carries no user column -> absent with target-mapping detail.
	memOut, ok := outcomeByTarget(outcomes, "knowledge.memory")
	if !ok || memOut.Status != "absent" || !strings.Contains(memOut.Detail, "carries no user identifier") {
		t.Fatalf("knowledge.memory outcome = %+v (found=%v), want absent for unmapped subject", memOut, ok)
	}

	// knowledge.memory_scoped maps user_ref, but the owning module is not registered -> absent.
	scopedOut, ok := outcomeByTarget(outcomes, "knowledge.memory_scoped")
	if !ok || scopedOut.Status != "absent" || !strings.Contains(scopedOut.Detail, "not registered") {
		t.Fatalf("knowledge.memory_scoped outcome = %+v (found=%v), want absent for unregistered module", scopedOut, ok)
	}
}

func TestRunErasureTargets_MultiSubjectCrossHoldExclusion(t *testing.T) {
	ctx := context.Background()
	st, tenantA, _ := openErasureTestStore(t, model.EntityDescriptor{
		Kind:  "knowledge.memory_scoped",
		Table: "knowledge_memory_scoped",
		Fields: []model.FieldSpec{
			{Name: "agent_ref", Kind: model.KindText, Indexed: true},
			{Name: "user_ref", Kind: model.KindText, Nullable: true, Indexed: true},
			{Name: "session_ref", Kind: model.KindText, Nullable: true, Indexed: true},
		},
	})

	var heldRowID, freeRowID model.ID
	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		scoped, err := sc.Ext("knowledge.memory_scoped")
		if err != nil {
			return err
		}
		r1, err := scoped.Create(ctx, model.Record{
			"agent_ref": "agent-held", "user_ref": "user-target", "session_ref": "sess-1",
		})
		if err != nil {
			return err
		}
		heldRowID = model.ID(r1.String(model.ColID))

		r2, err := scoped.Create(ctx, model.Record{
			"agent_ref": "agent-free", "user_ref": "user-target", "session_ref": "sess-2",
		})
		if err != nil {
			return err
		}
		freeRowID = model.ID(r2.String(model.ColID))
		return nil
	}); err != nil {
		t.Fatalf("seed scoped memory: %v", err)
	}

	// Hold is on agent-held, NOT on user-target.
	placeHold(t, st, tenantA, model.Record{
		ColLHScopeKind: HoldScopeSubject,
		ColSubjectKind: SubjectKindAgent,
		ColSubjectRef:  "agent-held",
	})

	recs := NewRecords(api.NewModuleData(st), nil, nil, nil)
	key := SubjectKey{Kind: ErasureSubjectUser, Ref: "user-target"}
	outcomes, err := recs.RunErasureTargets(ctx, tenantA, "user:dpo", model.ActorUser, key, []string{ClassAgentMemory})
	if err != nil {
		t.Fatalf("RunErasureTargets: %v", err)
	}

	out, ok := outcomeByTarget(outcomes, "knowledge.memory_scoped")
	if !ok || out.Status != "ok" || out.Examined != 2 || out.Erased != 1 || out.ExcludedHeld != 1 {
		t.Fatalf("outcome = %+v (found=%v), want examined=2 erased=1 excluded_held=1", out, ok)
	}
	if !strings.Contains(out.Detail, "excluded_held") {
		t.Errorf("detail = %q, want mention of excluded_held", out.Detail)
	}

	if err := st.View(ctx, tenantA, func(sc store.Scope) error {
		scoped, err := sc.Ext("knowledge.memory_scoped")
		if err != nil {
			return err
		}
		if _, err := scoped.Get(ctx, heldRowID); err != nil {
			t.Errorf("row under other subject's hold should be preserved: %v", err)
		}
		if _, err := scoped.Get(ctx, freeRowID); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("unheld row should be erased: %v", err)
		}
		return nil
	}); err != nil {
		t.Fatalf("verify rows: %v", err)
	}
}

func TestRunErasureTargets_ActiveHoldAbortsWithoutDestruction(t *testing.T) {
	tests := []struct {
		name       string
		holdFields model.Record
	}{
		{
			name: "subject hold",
			holdFields: model.Record{
				ColLHScopeKind: HoldScopeSubject,
				ColSubjectKind: SubjectKindAgent,
				ColSubjectRef:  "agent-held",
			},
		},
		{
			name: "data class hold",
			holdFields: model.Record{
				ColLHScopeKind: HoldScopeClass,
				ColDataClass:   ClassAgentMemory,
			},
		},
		{
			name: "tenant wide hold",
			holdFields: model.Record{
				ColLHScopeKind: HoldScopeTenant,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			st, tenantA, _ := openErasureTestStore(t, model.EntityDescriptor{
				Kind:  "knowledge.memory",
				Table: "knowledge_memory",
				Fields: []model.FieldSpec{
					{Name: "agent_ref", Kind: model.KindText, Indexed: true},
				},
			})

			var rowID model.ID
			if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
				mem, err := sc.Ext("knowledge.memory")
				if err != nil {
					return err
				}
				r, err := mem.Create(ctx, model.Record{"agent_ref": "agent-held"})
				if err != nil {
					return err
				}
				rowID = model.ID(r.String(model.ColID))
				return nil
			}); err != nil {
				t.Fatalf("seed memory: %v", err)
			}

			placeHold(t, st, tenantA, tc.holdFields)

			recs := NewRecords(api.NewModuleData(st), nil, nil, nil)
			key := SubjectKey{Kind: ErasureSubjectAgent, Ref: "agent-held"}
			outcomes, err := recs.RunErasureTargets(ctx, tenantA, "user:dpo", model.ActorUser, key, []string{ClassAgentMemory})
			if !errors.Is(err, ErrErasureHeld) {
				t.Fatalf("RunErasureTargets err = %v, want ErrErasureHeld", err)
			}
			var heldErr *ErasureHeldError
			if !errors.As(err, &heldErr) || len(heldErr.Holds) == 0 {
				t.Fatalf("expected ErasureHeldError with hold refs, got %v", err)
			}
			out, ok := outcomeByTarget(outcomes, "knowledge.memory")
			if !ok || out.Status != "failed" {
				t.Fatalf("outcome = %+v (found=%v), want status=failed", out, ok)
			}

			if err := st.View(ctx, tenantA, func(sc store.Scope) error {
				mem, err := sc.Ext("knowledge.memory")
				if err != nil {
					return err
				}
				_, err = mem.Get(ctx, rowID)
				return err
			}); err != nil {
				t.Fatalf("held row must survive aborted erasure: %v", err)
			}
		})
	}
}

// costSampleStandIn is the part of the FinOps cost row an erasure touches.
func costSampleStandIn() model.EntityDescriptor {
	return model.EntityDescriptor{
		Kind:  "finops.cost_sample",
		Table: "finops_cost_sample",
		Fields: []model.FieldSpec{
			{Name: "actor", Kind: model.KindText, Nullable: true, Indexed: true},
			{Name: "cost_record_id", Kind: model.KindText, Nullable: true},
			{Name: "person_ref", Kind: model.KindText, Nullable: true, Indexed: true},
		},
	}
}

func TestRunErasureTargets_ScrubCostSampleAndLedgerActor(t *testing.T) {
	ctx := context.Background()
	st, tenantA, _ := openErasureTestStore(t, costSampleStandIn())

	now := model.SystemClock{}.Now()
	var linkedCR, orphanCR, otherCR model.ID
	var linkedSample, danglingSample, otherSample model.ID
	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		cr1, err := sc.Costs().Create(ctx, model.CostRecord{
			InputTokens: 10, OutputTokens: 5, CostMicroUSD: 100, Currency: "USD",
			OccurredAt: now,
			Metadata:   map[string]any{"actor": "alice@example.com", "team": "platform"},
		})
		if err != nil {
			return err
		}
		linkedCR = cr1.ID

		cr2, err := sc.Costs().Create(ctx, model.CostRecord{
			InputTokens: 20, OutputTokens: 8, CostMicroUSD: 200, Currency: "USD",
			OccurredAt: now,
			Metadata:   map[string]any{"actor": "alice-alias@example.com", "team": "platform"},
		})
		if err != nil {
			return err
		}
		orphanCR = cr2.ID

		cr3, err := sc.Costs().Create(ctx, model.CostRecord{
			InputTokens: 5, OutputTokens: 2, CostMicroUSD: 50, Currency: "USD",
			OccurredAt: now,
			Metadata:   map[string]any{"actor": "bob@example.com"},
		})
		if err != nil {
			return err
		}
		otherCR = cr3.ID

		samples, err := sc.Ext("finops.cost_sample")
		if err != nil {
			return err
		}
		s1, err := samples.Create(ctx, model.Record{
			"actor": "alice@example.com", "cost_record_id": linkedCR.String(),
		})
		if err != nil {
			return err
		}
		linkedSample = model.ID(s1.String(model.ColID))

		// Dangling cost_record_id tests id-drift tolerance in scrubRow.
		s2, err := samples.Create(ctx, model.Record{
			"actor": "alice@example.com", "cost_record_id": model.NewID().String(),
		})
		if err != nil {
			return err
		}
		danglingSample = model.ID(s2.String(model.ColID))

		s3, err := samples.Create(ctx, model.Record{
			"actor": "bob@example.com", "cost_record_id": otherCR.String(),
		})
		if err != nil {
			return err
		}
		otherSample = model.ID(s3.String(model.ColID))
		return nil
	}); err != nil {
		t.Fatalf("seed finops data: %v", err)
	}

	recs := NewRecords(api.NewModuleData(st), nil, nil, nil)
	key := SubjectKey{
		Kind:    ErasureSubjectUser,
		Ref:     "alice@example.com",
		Aliases: []string{"alice-alias@example.com"},
	}
	outcomes, err := recs.RunErasureTargets(ctx, tenantA, "user:dpo", model.ActorUser, key, []string{ClassCostSample})
	if err != nil {
		t.Fatalf("RunErasureTargets: %v", err)
	}

	sampleOut, ok := outcomeByTarget(outcomes, "finops.cost_sample")
	if !ok || sampleOut.Status != "ok" || sampleOut.Mode != EraseModeScrub || sampleOut.Examined != 2 || sampleOut.Scrubbed != 2 {
		t.Fatalf("finops.cost_sample outcome = %+v (found=%v), want ok scrub examined=2 scrubbed=2", sampleOut, ok)
	}
	ledgerOut, ok := outcomeByTarget(outcomes, "core.cost_records")
	if !ok || ledgerOut.Status != "ok" || ledgerOut.Mode != EraseModeScrub || ledgerOut.Examined != 1 || ledgerOut.Scrubbed != 1 {
		t.Fatalf("core.cost_records outcome = %+v (found=%v), want ok scrub examined=1 scrubbed=1 (linked already scrubbed)", ledgerOut, ok)
	}

	if err := st.View(ctx, tenantA, func(sc store.Scope) error {
		samples, err := sc.Ext("finops.cost_sample")
		if err != nil {
			return err
		}
		for _, id := range []model.ID{linkedSample, danglingSample} {
			rec, err := samples.Get(ctx, id)
			if err != nil {
				return err
			}
			if rec.String("actor") != "" {
				t.Errorf("sample %s actor = %q, want empty after scrub", id, rec.String("actor"))
			}
		}
		recBob, err := samples.Get(ctx, otherSample)
		if err != nil {
			return err
		}
		if recBob.String("actor") != "bob@example.com" {
			t.Errorf("unrelated sample actor = %q, want bob@example.com", recBob.String("actor"))
		}

		for _, id := range []model.ID{linkedCR, orphanCR} {
			cr, err := sc.Costs().Get(ctx, id)
			if err != nil {
				return err
			}
			if _, has := cr.Metadata["actor"]; has {
				t.Errorf("cost record %s still carries actor metadata: %v", id, cr.Metadata)
			}
			if cr.Metadata["team"] != "platform" {
				t.Errorf("cost record %s lost non-PII metadata: %v", id, cr.Metadata)
			}
		}
		crBob, err := sc.Costs().Get(ctx, otherCR)
		if err != nil {
			return err
		}
		if crBob.Metadata["actor"] != "bob@example.com" {
			t.Errorf("unrelated cost record actor = %v, want bob@example.com", crBob.Metadata["actor"])
		}
		return nil
	}); err != nil {
		t.Fatalf("verify scrub: %v", err)
	}
}

// What a person's API token spent names them beside the token. Erasing them takes their name off
// that row and off no other, and leaves the token on it and on its ledger entry.
func TestErasingAPersonTakesThemOffWhatTheirAPITokenSpent(t *testing.T) {
	ctx := context.Background()
	st, tenant, _ := openErasureTestStore(t, costSampleStandIn())
	const person, other = "user:11111111-2222-3333-4444-555555555555", "user:99999999-2222-3333-4444-555555555555"

	spent := func(sc store.Scope, token, holder string) (sample, ledger model.ID, err error) {
		entry, err := sc.Costs().Create(ctx, model.CostRecord{
			InputTokens: 10, CostMicroUSD: 100, Currency: "USD", OccurredAt: model.SystemClock{}.Now(),
			Metadata: map[string]any{"actor": token},
		})
		if err != nil {
			return "", "", err
		}
		samples, err := sc.Ext("finops.cost_sample")
		if err != nil {
			return "", "", err
		}
		row, err := samples.Create(ctx, model.Record{
			"actor": token, "person_ref": holder, "cost_record_id": entry.ID.String(),
		})
		return model.ID(row.String(model.ColID)), entry.ID, err
	}
	var sample, ledger, otherSample model.ID
	if err := st.Mutate(ctx, tenant, func(sc store.Scope) (err error) {
		if sample, ledger, err = spent(sc, "token:t-1", person); err != nil {
			return err
		}
		otherSample, _, err = spent(sc, "token:t-2", other)
		return err
	}); err != nil {
		t.Fatalf("seed the spend of two tokens: %v", err)
	}

	recs := NewRecords(api.NewModuleData(st), nil, nil, nil)
	key := SubjectKey{Kind: ErasureSubjectUser, Ref: "alice@example.com", Aliases: []string{person}}
	outcomes, err := recs.RunErasureTargets(ctx, tenant, "user:dpo", model.ActorUser, key, []string{ClassCostSample})
	if err != nil {
		t.Fatalf("RunErasureTargets: %v", err)
	}
	if out, ok := outcomeByTarget(outcomes, "finops.cost_sample"); !ok || out.Status != "ok" || out.Examined != 1 || out.Scrubbed != 1 {
		t.Errorf("finops.cost_sample outcome = %+v (found=%v), want ok examined=1 scrubbed=1", out, ok)
	}
	if err := st.View(ctx, tenant, func(sc store.Scope) error {
		samples, err := sc.Ext("finops.cost_sample")
		if err != nil {
			return err
		}
		row, err := samples.Get(ctx, sample)
		if err != nil {
			return err
		}
		if row.String("person_ref") != "" || row.String("actor") != "token:t-1" {
			t.Errorf("the token's row names person %q and actor %q, want nobody and the token",
				row.String("person_ref"), row.String("actor"))
		}
		entry, err := sc.Costs().Get(ctx, ledger)
		if err != nil {
			return err
		}
		if entry.Metadata["actor"] != "token:t-1" {
			t.Errorf("the ledger entry of the token names %v, want the token", entry.Metadata["actor"])
		}
		row, err = samples.Get(ctx, otherSample)
		if err != nil {
			return err
		}
		if row.String("person_ref") != other {
			t.Errorf("the row of another person's token names %q, want %q", row.String("person_ref"), other)
		}
		return nil
	}); err != nil {
		t.Fatalf("read the rows back: %v", err)
	}
}

func TestRunErasureTargets_DocumentCascadeAndIdempotency(t *testing.T) {
	ctx := context.Background()
	st, tenantA, _ := openErasureTestStore(t,
		model.EntityDescriptor{
			Kind:  "knowledge.base",
			Table: "knowledge_base",
			Fields: []model.FieldSpec{
				{Name: "doc_count", Kind: model.KindInt},
				{Name: "chunk_count", Kind: model.KindInt},
			},
		},
		model.EntityDescriptor{
			Kind:  "knowledge.document",
			Table: "knowledge_document",
			Fields: []model.FieldSpec{
				{Name: "kb_ref", Kind: model.KindText, Nullable: true},
			},
		},
		model.EntityDescriptor{
			Kind:  "knowledge.chunk",
			Table: "knowledge_chunk",
			Fields: []model.FieldSpec{
				{Name: "kb_ref", Kind: model.KindText, Nullable: true},
				{Name: "doc_ref", Kind: model.KindText, Indexed: true},
			},
		},
		model.EntityDescriptor{
			Kind:  "knowledge.sensitivity_label",
			Table: "knowledge_sensitivity_label",
			Fields: []model.FieldSpec{
				{Name: ColSubjectKind, Kind: model.KindText, Indexed: true},
				{Name: ColSubjectRef, Kind: model.KindText, Indexed: true},
			},
		},
		model.EntityDescriptor{
			Kind:  "knowledge.access_history",
			Table: "knowledge_access_history",
			Fields: []model.FieldSpec{
				{Name: "doc_ref", Kind: model.KindText, Nullable: true, Indexed: true},
			},
		},
	)

	var kbID, targetDocID, siblingDocID, targetChunk1, targetChunk2, siblingChunk, targetLabel, siblingLabel, targetAccess, siblingAccess model.ID
	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		kbs, err := sc.Ext("knowledge.base")
		if err != nil {
			return err
		}
		kb, err := kbs.Create(ctx, model.Record{"doc_count": int64(2), "chunk_count": int64(3)})
		if err != nil {
			return err
		}
		kbID = model.ID(kb.String(model.ColID))

		docs, err := sc.Ext("knowledge.document")
		if err != nil {
			return err
		}
		d1, err := docs.Create(ctx, model.Record{"kb_ref": kbID.String()})
		if err != nil {
			return err
		}
		targetDocID = model.ID(d1.String(model.ColID))

		d2, err := docs.Create(ctx, model.Record{"kb_ref": kbID.String()})
		if err != nil {
			return err
		}
		siblingDocID = model.ID(d2.String(model.ColID))

		chunks, err := sc.Ext("knowledge.chunk")
		if err != nil {
			return err
		}
		c1, err := chunks.Create(ctx, model.Record{"kb_ref": kbID.String(), "doc_ref": targetDocID.String()})
		if err != nil {
			return err
		}
		targetChunk1 = model.ID(c1.String(model.ColID))
		c2, err := chunks.Create(ctx, model.Record{"kb_ref": kbID.String(), "doc_ref": targetDocID.String()})
		if err != nil {
			return err
		}
		targetChunk2 = model.ID(c2.String(model.ColID))
		c3, err := chunks.Create(ctx, model.Record{"kb_ref": kbID.String(), "doc_ref": siblingDocID.String()})
		if err != nil {
			return err
		}
		siblingChunk = model.ID(c3.String(model.ColID))

		labels, err := sc.Ext("knowledge.sensitivity_label")
		if err != nil {
			return err
		}
		l1, err := labels.Create(ctx, model.Record{ColSubjectKind: "document", ColSubjectRef: targetDocID.String()})
		if err != nil {
			return err
		}
		targetLabel = model.ID(l1.String(model.ColID))
		l2, err := labels.Create(ctx, model.Record{ColSubjectKind: "document", ColSubjectRef: siblingDocID.String()})
		if err != nil {
			return err
		}
		siblingLabel = model.ID(l2.String(model.ColID))

		history, err := sc.Ext("knowledge.access_history")
		if err != nil {
			return err
		}
		a1, err := history.Create(ctx, model.Record{"doc_ref": targetDocID.String()})
		if err != nil {
			return err
		}
		targetAccess = model.ID(a1.String(model.ColID))
		a2, err := history.Create(ctx, model.Record{"doc_ref": siblingDocID.String()})
		if err != nil {
			return err
		}
		siblingAccess = model.ID(a2.String(model.ColID))
		return nil
	}); err != nil {
		t.Fatalf("seed document cascade: %v", err)
	}

	recs := NewRecords(api.NewModuleData(st), nil, nil, nil)
	key := SubjectKey{Kind: ErasureSubjectDocument, Ref: targetDocID.String()}
	outcomes, err := recs.RunErasureTargets(ctx, tenantA, "user:dpo", model.ActorUser, key, []string{ClassKnowledgeContent})
	if err != nil {
		t.Fatalf("RunErasureTargets: %v", err)
	}

	docOut, ok := outcomeByTarget(outcomes, "knowledge.document")
	if !ok || docOut.Status != "ok" || docOut.Examined != 1 || docOut.Erased != 3 {
		t.Fatalf("knowledge.document outcome = %+v (found=%v), want ok examined=1 erased=3 (1 doc + 2 chunks)", docOut, ok)
	}

	if err := st.View(ctx, tenantA, func(sc store.Scope) error {
		docs, err := sc.Ext("knowledge.document")
		if err != nil {
			return err
		}
		if _, err := docs.Get(ctx, targetDocID); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("target document should be erased: %v", err)
		}
		if _, err := docs.Get(ctx, siblingDocID); err != nil {
			t.Errorf("sibling document should remain: %v", err)
		}

		chunks, err := sc.Ext("knowledge.chunk")
		if err != nil {
			return err
		}
		for _, id := range []model.ID{targetChunk1, targetChunk2} {
			if _, err := chunks.Get(ctx, id); !errors.Is(err, store.ErrNotFound) {
				t.Errorf("target chunk %s should be erased: %v", id, err)
			}
		}
		if _, err := chunks.Get(ctx, siblingChunk); err != nil {
			t.Errorf("sibling chunk should remain: %v", err)
		}

		labels, err := sc.Ext("knowledge.sensitivity_label")
		if err != nil {
			return err
		}
		if _, err := labels.Get(ctx, targetLabel); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("target sensitivity label should be erased: %v", err)
		}
		if _, err := labels.Get(ctx, siblingLabel); err != nil {
			t.Errorf("sibling sensitivity label should remain: %v", err)
		}

		history, err := sc.Ext("knowledge.access_history")
		if err != nil {
			return err
		}
		if _, err := history.Get(ctx, targetAccess); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("target access history should be erased: %v", err)
		}
		if _, err := history.Get(ctx, siblingAccess); err != nil {
			t.Errorf("sibling access history should remain: %v", err)
		}

		kbs, err := sc.Ext("knowledge.base")
		if err != nil {
			return err
		}
		kb, err := kbs.Get(ctx, kbID)
		if err != nil {
			return err
		}
		if kb.Int("doc_count") != 1 || kb.Int("chunk_count") != 1 {
			t.Errorf("KB counters = (doc=%d, chunk=%d), want (1, 1)", kb.Int("doc_count"), kb.Int("chunk_count"))
		}
		return nil
	}); err != nil {
		t.Fatalf("verify document cascade: %v", err)
	}

	// Re-running on an already-erased document is idempotent and reports absent.
	again, err := recs.RunErasureTargets(ctx, tenantA, "user:dpo", model.ActorUser, key, []string{ClassKnowledgeContent})
	if err != nil {
		t.Fatalf("second RunErasureTargets: %v", err)
	}
	againOut, ok := outcomeByTarget(again, "knowledge.document")
	if !ok || againOut.Status != "absent" {
		t.Fatalf("second knowledge.document outcome = %+v (found=%v), want absent", againOut, ok)
	}

	// Placing a hold on the sibling document aborts cascade erasure without touching it.
	placeHold(t, st, tenantA, model.Record{
		ColLHScopeKind: HoldScopeSubject,
		ColSubjectKind: SubjectKindDocument,
		ColSubjectRef:  siblingDocID.String(),
	})
	siblingKey := SubjectKey{Kind: ErasureSubjectDocument, Ref: siblingDocID.String()}
	heldOutcomes, err := recs.RunErasureTargets(ctx, tenantA, "user:dpo", model.ActorUser, siblingKey, []string{ClassKnowledgeContent})
	if !errors.Is(err, ErrErasureHeld) {
		t.Fatalf("held document cascade err = %v, want ErrErasureHeld", err)
	}
	if heldOut, ok := outcomeByTarget(heldOutcomes, "knowledge.document"); !ok || heldOut.Status != "failed" {
		t.Fatalf("held document outcome = %+v (found=%v), want status=failed", heldOut, ok)
	}
	if err := st.View(ctx, tenantA, func(sc store.Scope) error {
		docs, err := sc.Ext("knowledge.document")
		if err != nil {
			return err
		}
		if _, err := docs.Get(ctx, siblingDocID); err != nil {
			t.Errorf("held sibling document should survive: %v", err)
		}
		chunks, err := sc.Ext("knowledge.chunk")
		if err != nil {
			return err
		}
		if _, err := chunks.Get(ctx, siblingChunk); err != nil {
			t.Errorf("held sibling chunk should survive: %v", err)
		}
		return nil
	}); err != nil {
		t.Fatalf("verify held sibling survival: %v", err)
	}
}

func TestRunErasureTargets_RosterIdentityAndNHILifecycle(t *testing.T) {
	ctx := context.Background()
	st, tenantA, _ := openErasureTestStore(t, model.EntityDescriptor{
		Kind:  "governance.nhi_lifecycle",
		Table: "governance_nhi_lifecycle",
		Fields: []model.FieldSpec{
			{Name: "owner_ref", Kind: model.KindText, Nullable: true, Indexed: true},
			{Name: "sponsor_ref", Kind: model.KindText, Nullable: true, Indexed: true},
		},
	})

	var bobIdentID, carolIdentID model.ID
	var bobNHI, carolNHI model.ID
	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		id1, err := sc.Identities().Create(ctx, model.Identity{
			Name:       "Bob Example",
			Kind:       "human",
			ExternalID: "bob@example.com",
			Provider:   "okta",
			Metadata:   map[string]any{"department": "engineering"},
		})
		if err != nil {
			return err
		}
		bobIdentID = id1.ID

		id2, err := sc.Identities().Create(ctx, model.Identity{
			Name:       "Carol Example",
			Kind:       "human",
			ExternalID: "carol@example.com",
			Provider:   "okta",
		})
		if err != nil {
			return err
		}
		carolIdentID = id2.ID

		nhi, err := sc.Ext("governance.nhi_lifecycle")
		if err != nil {
			return err
		}
		n1, err := nhi.Create(ctx, model.Record{
			"owner_ref": "bob@example.com", "sponsor_ref": "bob@example.com",
		})
		if err != nil {
			return err
		}
		bobNHI = model.ID(n1.String(model.ColID))

		n2, err := nhi.Create(ctx, model.Record{
			"owner_ref": "carol@example.com", "sponsor_ref": "carol@example.com",
		})
		if err != nil {
			return err
		}
		carolNHI = model.ID(n2.String(model.ColID))
		return nil
	}); err != nil {
		t.Fatalf("seed identities: %v", err)
	}

	recs := NewRecords(api.NewModuleData(st), nil, nil, nil)
	key := SubjectKey{Kind: ErasureSubjectIdentity, Ref: "bob@example.com"}
	// Unclassified targets run even with an empty data-class list.
	outcomes, err := recs.RunErasureTargets(ctx, tenantA, "user:dpo", model.ActorUser, key, nil)
	if err != nil {
		t.Fatalf("RunErasureTargets: %v", err)
	}

	nhiOut, ok := outcomeByTarget(outcomes, "governance.nhi_lifecycle")
	if !ok || nhiOut.Status != "ok" || nhiOut.Mode != EraseModeScrub || nhiOut.Scrubbed != 1 {
		t.Fatalf("governance.nhi_lifecycle outcome = %+v (found=%v), want ok scrub scrubbed=1", nhiOut, ok)
	}
	idOut, ok := outcomeByTarget(outcomes, "core.identities")
	if !ok || idOut.Status != "ok" || idOut.Mode != EraseModeScrub || idOut.Examined != 1 || idOut.Scrubbed != 1 {
		t.Fatalf("core.identities outcome = %+v (found=%v), want ok scrub examined=1 scrubbed=1", idOut, ok)
	}

	if err := st.View(ctx, tenantA, func(sc store.Scope) error {
		bob, err := sc.Identities().Get(ctx, bobIdentID)
		if err != nil {
			return err
		}
		wantExt := "erased:" + strings.ToLower(bobIdentID.String())
		if bob.Name != ErasedTokenDisplay || bob.ExternalID != wantExt || len(bob.Metadata) != 0 {
			t.Errorf("scrubbed identity = %+v, want Name=%q ExternalID=%q empty Metadata", bob, ErasedTokenDisplay, wantExt)
		}

		carol, err := sc.Identities().Get(ctx, carolIdentID)
		if err != nil {
			return err
		}
		if carol.Name != "Carol Example" || carol.ExternalID != "carol@example.com" {
			t.Errorf("unrelated identity altered: %+v", carol)
		}

		nhi, err := sc.Ext("governance.nhi_lifecycle")
		if err != nil {
			return err
		}
		n1, err := nhi.Get(ctx, bobNHI)
		if err != nil {
			return err
		}
		if n1.String("owner_ref") != "" || n1.String("sponsor_ref") != "" {
			t.Errorf("scrubbed NHI row still carries bob refs: owner=%q sponsor=%q", n1.String("owner_ref"), n1.String("sponsor_ref"))
		}
		n2, err := nhi.Get(ctx, carolNHI)
		if err != nil {
			return err
		}
		if n2.String("owner_ref") != "carol@example.com" || n2.String("sponsor_ref") != "carol@example.com" {
			t.Errorf("unrelated NHI row altered: %+v", n2)
		}
		return nil
	}); err != nil {
		t.Fatalf("verify identity scrub: %v", err)
	}

	// Re-running is idempotent: original external_id is gone, so core.identities reports absent.
	again, err := recs.RunErasureTargets(ctx, tenantA, "user:dpo", model.ActorUser, key, nil)
	if err != nil {
		t.Fatalf("second RunErasureTargets: %v", err)
	}
	againOut, ok := outcomeByTarget(again, "core.identities")
	if !ok || againOut.Status != "absent" {
		t.Fatalf("second core.identities outcome = %+v (found=%v), want absent", againOut, ok)
	}
}
