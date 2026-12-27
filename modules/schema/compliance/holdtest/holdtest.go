// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package holdtest places stored legal holds in tests, through the store as the compliance
// module places them, and watches a placement that a destruction in flight makes wait. It
// lets a test stop a destruction at its hook, place a hold, and decide from what happened,
// never from how long it took.
package holdtest

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/core/store/storetest"
	complianceschema "github.com/olivaresai/olivares/modules/schema/compliance"
	knowledgeschema "github.com/olivaresai/olivares/modules/schema/knowledge"
)

// Mutator is the write half of a store or of a module's data handle.
type Mutator interface {
	Mutate(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error
}

// Hold is what a hold names: a scope (tenant, data_class or subject) and, for a subject
// hold, the subject's kind and reference, for a class hold its class.
type Hold struct {
	Scope       string
	SubjectKind string
	SubjectRef  string
	DataClass   string
}

// Subject is a subject-scope hold on (kind, ref).
func Subject(kind, ref string) Hold {
	return Hold{Scope: complianceschema.HoldScopeSubject, SubjectKind: kind, SubjectRef: ref}
}

func (h Hold) record() model.Record {
	rec := model.Record{
		complianceschema.ColLHMatterRef: "matter-hold-window",
		complianceschema.ColLHScopeKind: h.Scope,
		complianceschema.ColLHReason:    "a test places it",
		complianceschema.ColStatus:      complianceschema.HoldStatusActive,
		complianceschema.ColLHCreatedBy: "test",
	}
	if h.SubjectKind != "" {
		rec[complianceschema.ColSubjectKind] = h.SubjectKind
		rec[complianceschema.ColSubjectRef] = h.SubjectRef
	}
	if h.DataClass != "" {
		rec[complianceschema.ColDataClass] = h.DataClass
	}
	return rec
}

// Place stores h as an active hold of tenant and returns once it committed: the moment the
// compliance module answers 201 active.
func Place(ctx context.Context, st Mutator, tenant model.TenantID, h Hold) error {
	return st.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(complianceschema.LegalHoldKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, h.record())
		return err
	})
}

// Placement is a hold placed while a destruction stands still at its test hook.
type Placement struct {
	// Answered is true when the hold was answered active before the destruction resumed,
	// false when the placement was seen waiting on the tenant's disposition lock.
	Answered bool
	done     chan placed
}

type placed struct {
	err      error
	material bool
}

// PlaceDuring places h from another goroutine while the caller, a destruction's hook, holds
// the destruction still. It returns once the hold was answered active, or once the store
// reports, through its disposition wait hook, that the placement waits for the tenant's
// disposition lock. material reports whether the material the destruction would destroy
// still exists; it is read right after the hold is answered.
func PlaceDuring(t testing.TB, st Mutator, tenant model.TenantID, h Hold, material func() bool) *Placement {
	t.Helper()
	p := &Placement{done: make(chan placed, 1)}
	waiting := make(chan struct{})
	var once sync.Once
	restore := storetest.SetDispositionWaitTestHook(func(waiter model.TenantID) {
		if waiter == tenant {
			once.Do(func() { close(waiting) })
		}
	})
	t.Cleanup(restore)
	go func() {
		err := Place(context.Background(), st, tenant, h)
		out := placed{err: err}
		if err == nil {
			out.material = material()
		}
		p.done <- out
	}()
	select {
	case out := <-p.done:
		p.done <- out
		if out.err != nil {
			t.Fatalf("placing the hold: %v", out.err)
		}
		p.Answered = true
	case <-waiting:
	}
	return p
}

// Wait returns once the hold was answered, with whether the material still existed then.
func (p *Placement) Wait(t testing.TB) (materialAtAnswer bool) {
	t.Helper()
	out := <-p.done
	if out.err != nil {
		t.Fatalf("placing the hold: %v", out.err)
	}
	return out.material
}

// Records reads the stored holds of a store, as every edition's composition root does.
func Records(data interface {
	View(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error
	Mutate(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error
}) *complianceschema.Records {
	return complianceschema.NewRecords(data, nil, nil, nil)
}

// SubjectGate is a hold gate of (kind, ref) over the stored holds: the sessions module's
// shape, as cmd/olivares adapts it.
type SubjectGate struct {
	Records atomic.Pointer[complianceschema.Records]
}

// Check reports whether an active stored hold covers (kind, ref).
func (g *SubjectGate) Check(ctx context.Context, tenant model.TenantID, kind, ref string) (bool, error) {
	rec := g.Records.Load()
	if rec == nil {
		return false, errors.New("holdtest: no stored holds bound")
	}
	dec, err := rec.CheckHold(ctx, tenant, complianceschema.HoldSubject{Kind: kind, Ref: ref})
	return dec.Held, err
}

// CheckInScope is Check for several refs in the caller's transaction.
func (g *SubjectGate) CheckInScope(ctx context.Context, sc store.Scope, kind string, refs []string) ([]bool, error) {
	rec := g.Records.Load()
	if rec == nil {
		return nil, errors.New("holdtest: no stored holds bound")
	}
	subs := make([]complianceschema.HoldSubject, len(refs))
	for i, ref := range refs {
		subs[i] = complianceschema.HoldSubject{Kind: kind, Ref: ref}
	}
	decs, err := rec.CheckHoldsInScope(ctx, sc, subs)
	held := make([]bool, len(decs))
	for i, dec := range decs {
		held[i] = dec.Held
	}
	return held, err
}

// ClassGate is a hold gate of (kind, ref, data class) over the stored holds: the knowledge
// module's shape, as cmd/olivares adapts it.
type ClassGate struct {
	Records atomic.Pointer[complianceschema.Records]
}

// Check reports whether an active stored hold covers (kind, ref) or class, and which.
func (g *ClassGate) Check(ctx context.Context, tenant model.TenantID, kind, ref, class string) (bool, []knowledgeschema.HoldRef, error) {
	rec := g.Records.Load()
	if rec == nil {
		return false, nil, errors.New("holdtest: no stored holds bound")
	}
	dec, err := rec.CheckHold(ctx, tenant, complianceschema.HoldSubject{Kind: kind, Ref: ref, DataClass: class})
	if err != nil {
		return false, nil, err
	}
	var holds []knowledgeschema.HoldRef
	for _, h := range dec.Holds {
		holds = append(holds, knowledgeschema.HoldRef{ID: h.ID, MatterRef: h.MatterRef, ScopeKind: h.ScopeKind})
	}
	return dec.Held, holds, nil
}
