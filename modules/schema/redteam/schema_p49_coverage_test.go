// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package redteam

import (
	"errors"
	"io/fs"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type p49Registry struct {
	descriptors []model.EntityDescriptor
	failAt      int
	failErr     error
}

func (r *p49Registry) Register(d model.EntityDescriptor) error {
	call := len(r.descriptors) + 1
	if r.failAt == call {
		return r.failErr
	}
	r.descriptors = append(r.descriptors, d)
	return nil
}

func (*p49Registry) Migrations(string, fs.FS) error { return nil }
func (*p49Registry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}
func (*p49Registry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }
func (*p49Registry) RolloutControl(store.RolloutControl) error             { return nil }

func p49ByKind(t *testing.T, descs []model.EntityDescriptor) map[model.Kind]model.EntityDescriptor {
	t.Helper()
	out := make(map[model.Kind]model.EntityDescriptor, len(descs))
	for _, d := range descs {
		if _, dup := out[d.Kind]; dup {
			t.Fatalf("duplicate descriptor registered for kind %q", d.Kind)
		}
		out[d.Kind] = d
	}
	return out
}

func TestRegisterDeclaresThreeEntitiesP49(t *testing.T) {
	reg := &p49Registry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	want := []struct {
		kind  model.Kind
		table string
	}{
		{TargetKind, TargetTable},
		{RunKind, RunTable},
		{ResultKind, ResultTable},
	}
	if len(reg.descriptors) != len(want) {
		t.Fatalf("expected %d descriptors, got %d", len(want), len(reg.descriptors))
	}
	for i, w := range want {
		got := reg.descriptors[i]
		if got.Kind != w.kind || got.Table != w.table {
			t.Fatalf("descriptor[%d] = (%q, %q), want (%q, %q)", i, got.Kind, got.Table, w.kind, w.table)
		}
		if !got.Kind.Valid() {
			t.Fatalf("invalid kind %q", got.Kind)
		}
		if len(got.Table) > 40 {
			t.Fatalf("table %q exceeds 40-char cap (%d)", got.Table, len(got.Table))
		}
		for _, f := range got.Fields {
			if model.IsReservedColumn(f.Name) {
				t.Fatalf("%s declares reserved base column %q", got.Kind, f.Name)
			}
			if !f.Kind.Valid() {
				t.Fatalf("%s.%s has invalid SQLKind %v", got.Kind, f.Name, f.Kind)
			}
		}
	}
}

func TestRegisterAppendOnlyEvidenceContractP49(t *testing.T) {
	reg := &p49Registry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	byKind := p49ByKind(t, reg.descriptors)

	if byKind[TargetKind].AppendOnly {
		t.Fatal("redteam.target must be mutable for consent lifecycle")
	}
	if !byKind[RunKind].AppendOnly {
		t.Fatal("redteam.run must be AppendOnly")
	}
	if !byKind[ResultKind].AppendOnly {
		t.Fatal("redteam.result must be AppendOnly")
	}
}

func TestRegisterTargetUniqueIndexLeadsWithTenantIDP49(t *testing.T) {
	reg := &p49Registry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	byKind := p49ByKind(t, reg.descriptors)

	idx := byKind[TargetKind].Indexes
	if len(idx) != 1 || !idx[0].Unique || idx[0].Name != "redteam_target_uniq" {
		t.Fatalf("unexpected redteam.target indexes: %#v", idx)
	}
	if len(idx[0].Columns) != 2 || idx[0].Columns[0] != model.ColTenantID || idx[0].Columns[1] != ColAgentRef {
		t.Fatalf("redteam_target_uniq columns = %v, want [%s %s]", idx[0].Columns, model.ColTenantID, ColAgentRef)
	}
	if len(byKind[RunKind].Indexes) != 0 || len(byKind[ResultKind].Indexes) != 0 {
		t.Fatalf("expected no custom indexes on run/result, got run=%d result=%d",
			len(byKind[RunKind].Indexes), len(byKind[ResultKind].Indexes))
	}
}

func TestRegisterFieldTypesAndPrincipalAuditP49(t *testing.T) {
	reg := &p49Registry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	refCols := map[string]bool{
		ColAuthorizedBy:  true,
		ColTargetCreated: true,
		ColLaunchedBy:    true,
	}
	foundRefs := 0
	var sawScoreFloat, sawTargetUUID, sawRunUUID bool

	for _, d := range reg.descriptors {
		for _, f := range d.Fields {
			if d.Kind == RunKind && f.Name == ColScore {
				sawScoreFloat = f.Kind == model.KindFloat
			}
			if d.Kind == RunKind && f.Name == ColTargetRef {
				sawTargetUUID = f.Kind == model.KindUUID && f.Indexed
			}
			if d.Kind == ResultKind && f.Name == ColRunRef {
				sawRunUUID = f.Kind == model.KindUUID && f.Indexed
			}
			if f.Kind != model.KindText && f.Kind != model.KindUUID && f.Kind != model.KindJSON && f.Kind != model.KindBytes {
				continue
			}
			if f.Principal == nil {
				t.Fatalf("%s.%s missing Principal declaration", d.Kind, f.Name)
			}
			if refCols[f.Name] {
				foundRefs++
				if f.Principal.Form != model.FormRef || f.Principal.Encoding != model.EncodeUserRef || f.Principal.Class != model.ClassEvidence {
					t.Fatalf("%s.%s expected FormRef(EncodeUserRef, ClassEvidence), got %#v", d.Kind, f.Name, f.Principal)
				}
			} else if f.Principal.Form != model.FormNone {
				t.Fatalf("%s.%s expected FormNone, got %v", d.Kind, f.Name, f.Principal.Form)
			}
		}
	}
	if foundRefs != len(refCols) {
		t.Fatalf("expected %d evidence ref columns, found %d", len(refCols), foundRefs)
	}
	if !sawScoreFloat || !sawTargetUUID || !sawRunUUID {
		t.Fatalf("unexpected key field specs: scoreFloat=%v targetUUID=%v runUUID=%v",
			sawScoreFloat, sawTargetUUID, sawRunUUID)
	}
}

func TestRegisterPropagatesErrorsAtEveryStepP49(t *testing.T) {
	for step := 1; step <= 3; step++ {
		sentinel := errors.New("redteam register failed")
		reg := &p49Registry{failAt: step, failErr: sentinel}
		err := Register(reg)
		if !errors.Is(err, sentinel) {
			t.Fatalf("step %d: got err=%v, want sentinel", step, err)
		}
		if len(reg.descriptors) != step-1 {
			t.Fatalf("step %d: expected %d registered descriptors before error, got %d", step, step-1, len(reg.descriptors))
		}
	}
}
