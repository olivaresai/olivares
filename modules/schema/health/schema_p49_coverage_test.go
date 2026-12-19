// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package health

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

func TestRegisterDeclaresAllFiveEntitiesP49(t *testing.T) {
	reg := &p49Registry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register returned unexpected error: %v", err)
	}
	want := []struct {
		kind  model.Kind
		table string
	}{
		{CheckKind, CheckTable},
		{EventKind, EventTable},
		{IncidentKind, IncidentTable},
		{SampleKind, SampleTable},
		{DependencyKind, DependencyTable},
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
			t.Fatalf("kind %q is invalid", got.Kind)
		}
		if len(got.Table) > 40 {
			t.Fatalf("table %q exceeds 40-char cap (%d)", got.Table, len(got.Table))
		}
	}
}

func TestRegisterAppendOnlyAndMutableSemanticsP49(t *testing.T) {
	reg := &p49Registry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	byKind := p49ByKind(t, reg.descriptors)

	if !byKind[EventKind].AppendOnly {
		t.Fatal("health.event must be AppendOnly")
	}
	for _, k := range []model.Kind{CheckKind, IncidentKind, SampleKind, DependencyKind} {
		d := byKind[k]
		if d.AppendOnly {
			t.Fatalf("%s must remain mutable (AppendOnly=false)", k)
		}
		if d.SoftDelete {
			t.Fatalf("%s must not enable SoftDelete", k)
		}
	}
}

func TestRegisterUniqueIndexesLeadWithTenantIDP49(t *testing.T) {
	reg := &p49Registry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	byKind := p49ByKind(t, reg.descriptors)

	checkIdx := byKind[CheckKind].Indexes
	if len(checkIdx) != 1 || !checkIdx[0].Unique || checkIdx[0].Name != "health_check_uniq" {
		t.Fatalf("unexpected health.check indexes: %#v", checkIdx)
	}
	wantCheckCols := []string{model.ColTenantID, ColSubjectKind, ColSubjectRef}
	if len(checkIdx[0].Columns) != len(wantCheckCols) {
		t.Fatalf("health_check_uniq columns = %v, want %v", checkIdx[0].Columns, wantCheckCols)
	}
	for i, col := range wantCheckCols {
		if checkIdx[0].Columns[i] != col {
			t.Fatalf("health_check_uniq column[%d] = %q, want %q", i, checkIdx[0].Columns[i], col)
		}
	}

	depIdx := byKind[DependencyKind].Indexes
	if len(depIdx) != 1 || !depIdx[0].Unique || depIdx[0].Name != "health_dependency_uniq" {
		t.Fatalf("unexpected health.dependency indexes: %#v", depIdx)
	}
	if len(depIdx[0].Columns) != 4 || depIdx[0].Columns[0] != model.ColTenantID {
		t.Fatalf("health_dependency_uniq must lead with tenant_id, got %v", depIdx[0].Columns)
	}
}

func TestRegisterFieldTypesAndPrincipalDeclarationsP49(t *testing.T) {
	reg := &p49Registry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	var sawOwnerActor bool
	for _, d := range reg.descriptors {
		seen := make(map[string]bool, len(d.Fields))
		for _, f := range d.Fields {
			if model.IsReservedColumn(f.Name) {
				t.Fatalf("%s declares reserved base column %q", d.Kind, f.Name)
			}
			if !f.Kind.Valid() {
				t.Fatalf("%s.%s has invalid SQLKind %v", d.Kind, f.Name, f.Kind)
			}
			if seen[f.Name] {
				t.Fatalf("%s declares duplicate column %q", d.Kind, f.Name)
			}
			seen[f.Name] = true
			if f.Kind == model.KindText || f.Kind == model.KindUUID || f.Kind == model.KindJSON || f.Kind == model.KindBytes {
				if f.Principal == nil {
					t.Fatalf("%s.%s missing Principal declaration", d.Kind, f.Name)
				}
			}
			if d.Kind == CheckKind && f.Name == ColOwnerActor {
				sawOwnerActor = true
				if f.Principal.Form != model.FormRef || f.Principal.Encoding != model.EncodeUserRef || f.Principal.Class != model.ClassEvidence {
					t.Fatalf("unexpected Principal for %s.%s: %#v", d.Kind, f.Name, f.Principal)
				}
			}
		}
	}
	if !sawOwnerActor {
		t.Fatal("expected ColOwnerActor on health.check")
	}
}

func TestRegisterPropagatesErrorAtEveryStepP49(t *testing.T) {
	for step := 1; step <= 5; step++ {
		sentinel := errors.New("register failed")
		reg := &p49Registry{failAt: step, failErr: sentinel}
		err := Register(reg)
		if !errors.Is(err, sentinel) {
			t.Fatalf("step %d: got err=%v, want sentinel", step, err)
		}
		if len(reg.descriptors) != step-1 {
			t.Fatalf("step %d: expected %d descriptors before failure, got %d", step, step-1, len(reg.descriptors))
		}
	}
}
