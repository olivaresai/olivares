// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package security

import (
	"errors"
	"io/fs"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type p48SecurityFakeRegistry struct {
	descriptors []model.EntityDescriptor
	failAt      int
	failErr     error
}

func (f *p48SecurityFakeRegistry) Register(d model.EntityDescriptor) error {
	if f.failAt > 0 && len(f.descriptors)+1 == f.failAt {
		return f.failErr
	}
	f.descriptors = append(f.descriptors, d)
	return nil
}

func (f *p48SecurityFakeRegistry) Migrations(string, fs.FS) error { return nil }
func (f *p48SecurityFakeRegistry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}
func (f *p48SecurityFakeRegistry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }
func (f *p48SecurityFakeRegistry) RolloutControl(store.RolloutControl) error             { return nil }

func TestRegisterDeclaresThreeSecurityEntitiesP48(t *testing.T) {
	reg := &p48SecurityFakeRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	want := []struct {
		kind  model.Kind
		table string
	}{
		{CaseKind, CaseTable},
		{CaseLinkKind, CaseLinkTable},
		{EnforcementKind, EnforcementTable},
	}

	if len(reg.descriptors) != len(want) {
		t.Fatalf("registered %d entities, want %d", len(reg.descriptors), len(want))
	}
	for i, w := range want {
		got := reg.descriptors[i]
		if got.Kind != w.kind || got.Table != w.table {
			t.Errorf("descriptor[%d] = (%q, %q), want (%q, %q)", i, got.Kind, got.Table, w.kind, w.table)
		}
		if len(got.Table) > 40 {
			t.Errorf("table %q exceeds 40-char cap (len=%d)", got.Table, len(got.Table))
		}
		if got.Audited {
			t.Errorf("descriptor %q Audited = true, want false (module uses semantic self-audit)", got.Kind)
		}
	}
}

func TestRegisterCaseLinkAppendOnlyAndEnforcementUniqueIndexP48(t *testing.T) {
	reg := &p48SecurityFakeRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	byKind := make(map[model.Kind]model.EntityDescriptor, len(reg.descriptors))
	for _, d := range reg.descriptors {
		byKind[d.Kind] = d
	}

	if byKind[CaseKind].AppendOnly {
		t.Error("CaseKind must be mutable (AppendOnly=false)")
	}
	if !byKind[CaseLinkKind].AppendOnly {
		t.Error("CaseLinkKind must be AppendOnly=true for immutable chain of custody")
	}
	if byKind[EnforcementKind].AppendOnly {
		t.Error("EnforcementKind must be mutable (AppendOnly=false)")
	}

	enf := byKind[EnforcementKind]
	if len(enf.Indexes) != 1 {
		t.Fatalf("EnforcementKind has %d indexes, want 1", len(enf.Indexes))
	}
	idx := enf.Indexes[0]
	if !idx.Unique || idx.Name != "security_enforcement_policy_uniq" {
		t.Errorf("EnforcementKind index = %+v, want unique security_enforcement_policy_uniq", idx)
	}
	if len(idx.Columns) != 2 || idx.Columns[0] != model.ColTenantID || idx.Columns[1] != ColClass {
		t.Errorf("EnforcementKind unique index columns = %v, want [%s %s]", idx.Columns, model.ColTenantID, ColClass)
	}
}

func TestRegisterFieldPrincipalsAndNoReservedColumnsP48(t *testing.T) {
	reg := &p48SecurityFakeRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	for _, d := range reg.descriptors {
		if len(d.Fields) == 0 {
			t.Errorf("descriptor %q declared zero fields", d.Kind)
		}
		seenFields := make(map[string]struct{}, len(d.Fields))
		for _, f := range d.Fields {
			if f.Name == "" {
				t.Errorf("descriptor %q has empty field name", d.Kind)
			}
			if model.IsReservedColumn(f.Name) {
				t.Errorf("descriptor %q declares reserved column %q", d.Kind, f.Name)
			}
			if _, dup := seenFields[f.Name]; dup {
				t.Errorf("descriptor %q declares duplicate field %q", d.Kind, f.Name)
			}
			seenFields[f.Name] = struct{}{}
			switch f.Kind {
			case model.KindText, model.KindJSON, model.KindBytes, model.KindUUID:
				if f.Principal == nil {
					t.Errorf("descriptor %q field %q (%s) missing Principal declaration", d.Kind, f.Name, f.Kind)
				}
			}
		}
	}
}

func TestRegisterErrorPropagationAtEveryPositionP48(t *testing.T) {
	sentinel := errors.New("security registration failed")
	for failAt := 1; failAt <= 3; failAt++ {
		reg := &p48SecurityFakeRegistry{failAt: failAt, failErr: sentinel}
		err := Register(reg)
		if !errors.Is(err, sentinel) {
			t.Fatalf("failAt=%d: err = %v, want sentinel", failAt, err)
		}
		if len(reg.descriptors) != failAt-1 {
			t.Fatalf("failAt=%d: registered %d descriptors, want %d", failAt, len(reg.descriptors), failAt-1)
		}
	}
}

func TestRegisterConcurrentIsolationP48(t *testing.T) {
	const workers = 8
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			reg := &p48SecurityFakeRegistry{}
			if err := Register(reg); err != nil {
				t.Errorf("concurrent Register() error = %v", err)
			}
			if len(reg.descriptors) != 3 {
				t.Errorf("concurrent Register() got %d descriptors, want 3", len(reg.descriptors))
			}
		}()
	}
	wg.Wait()
}
