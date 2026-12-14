// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package compliance

import (
	"context"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A build that withholds modules/compliance registers its tables through Register alone.
// A legal hold a Business engine stored there still vetoes the destruction it covers: the
// store refuses to delete the held agent's memory, deletes another agent's, and refuses to
// change the hold itself without its approved release.
func TestRegisterAloneGivesTheStoreTheHoldPolicy(t *testing.T) {
	ctx := context.Background()
	register := func(reg store.ExtensionRegistry) error {
		if err := Register(reg); err != nil {
			return err
		}
		// agent.memory of the registry (DataClassRegistry), as modules/knowledge declares it.
		return reg.Register(model.EntityDescriptor{Kind: "knowledge.memory", Table: "knowledge_memory", Fields: []model.FieldSpec{
			{Name: "agent_ref", Kind: model.KindText, Indexed: true},
		}})
	}
	st, err := engine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, register)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	var tenant model.TenantID
	if err := st.System(ctx, func(sys store.SystemScope) error {
		org, err := sys.EnsureSystemTenant(ctx)
		tenant = model.TenantID(org.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	var held, free, hold model.ID
	if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
		memory, err := sc.Ext("knowledge.memory")
		if err != nil {
			return err
		}
		for _, row := range []struct {
			agent string
			id    *model.ID
		}{{"agent-held", &held}, {"agent-free", &free}} {
			rec, err := memory.Create(ctx, model.Record{"agent_ref": row.agent})
			if err != nil {
				return err
			}
			*row.id = model.ID(rec.String(model.ColID))
		}
		holds, err := sc.Ext(LegalHoldKind)
		if err != nil {
			return err
		}
		rec, err := holds.Create(ctx, model.Record{
			ColLHMatterRef: "matter-1", ColLHScopeKind: HoldScopeSubject, ColSubjectKind: SubjectKindAgent,
			ColSubjectRef: "agent-held", ColLHReason: "litigation", ColStatus: HoldStatusActive, ColLHCreatedBy: "dpo",
		})
		hold = model.ID(rec.String(model.ColID))
		return err
	}); err != nil {
		t.Fatal(err)
	}

	remove := func(kind model.Kind, id model.ID) error {
		return st.Mutate(ctx, tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(kind)
			if err != nil {
				return err
			}
			return repo.Delete(ctx, id)
		})
	}
	if err := remove("knowledge.memory", held); !errors.Is(err, store.ErrDispositionHeld) {
		t.Errorf("deleting the held agent's memory = %v, want the store's disposition refusal", err)
	}
	if err := remove("knowledge.memory", free); err != nil {
		t.Errorf("deleting another agent's memory = %v, want it deleted", err)
	}
	if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(LegalHoldKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, hold)
		if err != nil {
			return err
		}
		rec[ColStatus] = HoldStatusReleased
		_, err = repo.Update(ctx, rec)
		return err
	}); !errors.Is(err, store.ErrDispositionHeld) {
		t.Errorf("releasing the hold without its approved release = %v, want the store's disposition refusal", err)
	}
	var refusal *store.HeldError
	if err := remove("knowledge.memory", held); !errors.As(err, &refusal) || refusal.ReadPermission != "" {
		t.Errorf("the refusal in a build without the hold routes = %#v, want one that names no hold to read", err)
	}
}

func TestEvalHoldsBatchReadsSingleSnapshot(t *testing.T) {
	ctx := context.Background()
	st, err := engine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, Register)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	var tenant model.TenantID
	if err := st.System(ctx, func(sys store.SystemScope) error {
		org, err := sys.EnsureSystemTenant(ctx)
		tenant = model.TenantID(org.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
		holds, err := sc.Ext(LegalHoldKind)
		if err != nil {
			return err
		}
		_, err = holds.Create(ctx, model.Record{
			ColLHMatterRef: "matter-agent",
			ColLHScopeKind: HoldScopeSubject,
			ColSubjectKind: SubjectKindAgent,
			ColSubjectRef:  "agent-1",
			ColLHReason:    "preserve agent",
			ColStatus:      HoldStatusActive,
			ColLHCreatedBy: "dpo",
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	var decs []HoldDecision
	if err := st.View(ctx, tenant, func(sc store.Scope) error {
		var verr error
		decs, verr = EvalHoldsBatch(ctx, sc, []HoldSubject{
			{Kind: "session", Ref: "sess-1", DataClass: "session.timeline"},
			{Kind: SubjectKindAgent, Ref: "agent-1", DataClass: "session.timeline"},
			{Kind: "user", Ref: "user-1", DataClass: "session.timeline"},
		})
		return verr
	}); err != nil {
		t.Fatalf("EvalHoldsBatch: %v", err)
	}
	if len(decs) != 3 {
		t.Fatalf("got %d decisions, want 3", len(decs))
	}
	if decs[0].Held || !decs[1].Held || decs[2].Held {
		t.Fatalf("unexpected batch decisions: %+v", decs)
	}
	if len(decs[1].Holds) != 1 || decs[1].Holds[0].MatterRef != "matter-agent" {
		t.Fatalf("unexpected matching hold refs: %+v", decs[1].Holds)
	}
}
