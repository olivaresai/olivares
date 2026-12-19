// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package recording

import (
	"errors"
	"io/fs"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type p46RecRegistry struct {
	descs  []model.EntityDescriptor
	failAt int
	err    error
}

func (r *p46RecRegistry) Register(d model.EntityDescriptor) error {
	if r.failAt > 0 && len(r.descs)+1 == r.failAt {
		return r.err
	}
	r.descs = append(r.descs, d)
	return nil
}

func (r *p46RecRegistry) Migrations(string, fs.FS) error { return nil }
func (r *p46RecRegistry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}
func (r *p46RecRegistry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }
func (r *p46RecRegistry) RolloutControl(store.RolloutControl) error             { return nil }

func p46BaseSessionRecord() model.Record {
	return model.Record{
		ColSubjectUser: "user-1",
		ColSubjectKind: "user",
		ColSubject:     "user:user-1",
		ColCred:        "cred-1",
		ColReserved:    int64(1),
		ColWritten:     int64(1),
		ColAnchorSeq:   int64(0),
	}
}

func TestPreservesSessionMaterialIdentityChangesRejectedP46(t *testing.T) {
	fields := []string{ColSubjectUser, ColSubjectKind, ColSubject, ColCred}
	for _, field := range fields {
		oldRec := p46BaseSessionRecord()
		nextRec := p46BaseSessionRecord()
		nextRec[field] = "mutated-value"
		if preservesSessionMaterial(oldRec, nextRec) {
			t.Errorf("changing %q should return false", field)
		}
	}
}

func TestPreservesSessionMaterialSummaryTransitionsP46(t *testing.T) {
	// Adding the first summary and advancing counters is allowed.
	oldRec := p46BaseSessionRecord()
	nextRec := p46BaseSessionRecord()
	nextRec[ColReserved] = int64(5)
	nextRec[ColWritten] = int64(5)
	nextRec[ColAnchorSeq] = int64(12)
	nextRec[ColSummary] = "initial summary"
	nextRec[ColSummaryMeta] = `{"derived":true}`
	if !preservesSessionMaterial(oldRec, nextRec) {
		t.Fatal("expected first summary addition and counter advance to preserve material")
	}

	// Keeping an existing summary and metadata identical while advancing counters is allowed.
	oldWithSummary := p46BaseSessionRecord()
	oldWithSummary[ColSummary] = "locked summary"
	oldWithSummary[ColSummaryMeta] = `{"derived":true}`
	nextSameSummary := p46BaseSessionRecord()
	nextSameSummary[ColSummary] = "locked summary"
	nextSameSummary[ColSummaryMeta] = `{"derived":true}`
	nextSameSummary[ColWritten] = int64(9)
	if !preservesSessionMaterial(oldWithSummary, nextSameSummary) {
		t.Fatal("expected unchanged summary with counter update to preserve material")
	}

	// Replacing existing summary text is rejected.
	nextReplacedSummary := p46BaseSessionRecord()
	nextReplacedSummary[ColSummary] = "rewritten summary"
	nextReplacedSummary[ColSummaryMeta] = `{"derived":true}`
	if preservesSessionMaterial(oldWithSummary, nextReplacedSummary) {
		t.Fatal("expected replacing existing summary to return false")
	}

	// Replacing existing summary metadata is rejected.
	nextReplacedMeta := p46BaseSessionRecord()
	nextReplacedMeta[ColSummary] = "locked summary"
	nextReplacedMeta[ColSummaryMeta] = `{"derived":false}`
	if preservesSessionMaterial(oldWithSummary, nextReplacedMeta) {
		t.Fatal("expected replacing existing summary metadata to return false")
	}
}

func TestRegisterDeclaresAllThreeEntitiesP46(t *testing.T) {
	reg := &p46RecRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() error: %v", err)
	}
	if len(reg.descs) != 3 {
		t.Fatalf("registered %d entities, want 3", len(reg.descs))
	}

	byKind := make(map[model.Kind]model.EntityDescriptor, len(reg.descs))
	for _, d := range reg.descs {
		byKind[d.Kind] = d
	}

	sess, ok := byKind[SessionKind]
	if !ok || sess.Table != SessionTable {
		t.Fatalf("SessionKind descriptor missing or wrong table: %+v", sess)
	}
	if sess.Preservation != model.PreservationMaterial || sess.PreservesMaterialOnUpdate == nil {
		t.Fatalf("SessionKind preservation invariants not configured: %+v", sess)
	}

	frame, ok := byKind[FrameKind]
	if !ok || frame.Table != FrameTable || !frame.AppendOnly {
		t.Fatalf("FrameKind descriptor must be AppendOnly on %s: %+v", FrameTable, frame)
	}

	cfg, ok := byKind[ConfigKind]
	if !ok || cfg.Table != ConfigTable || cfg.AppendOnly {
		t.Fatalf("ConfigKind descriptor must be mutable on %s: %+v", ConfigTable, cfg)
	}
}

func TestRegisterUniqueIndexesLeadWithTenantIDP46(t *testing.T) {
	reg := &p46RecRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() error: %v", err)
	}
	for _, d := range reg.descs {
		if len(d.Table) == 0 || len(d.Table) > 40 {
			t.Errorf("entity %q table %q exceeds 40-char cap", d.Kind, d.Table)
		}
		for _, idx := range d.Indexes {
			if idx.Name == "" || len(idx.Columns) == 0 {
				t.Errorf("entity %q has incomplete index: %+v", d.Kind, idx)
				continue
			}
			if idx.Unique && idx.Columns[0] != model.ColTenantID {
				t.Errorf("entity %q unique index %q must lead with %q, got %v", d.Kind, idx.Name, model.ColTenantID, idx.Columns)
			}
		}
	}
}

func TestRegisterPropagatesErrorsAtEachStageP46(t *testing.T) {
	sentinel := errors.New("p46 register failure")
	for failAt := 1; failAt <= 3; failAt++ {
		reg := &p46RecRegistry{failAt: failAt, err: sentinel}
		err := Register(reg)
		if !errors.Is(err, sentinel) {
			t.Fatalf("failAt=%d: Register() = %v, want %v", failAt, err, sentinel)
		}
		if len(reg.descs) != failAt-1 {
			t.Fatalf("failAt=%d: recorded %d descriptors before failure, want %d", failAt, len(reg.descs), failAt-1)
		}
	}
}
