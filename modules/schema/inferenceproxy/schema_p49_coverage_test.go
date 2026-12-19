// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package inferenceproxy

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
		{ConfigKind, ConfigTable},
		{DLPRuleKind, DLPRuleTable},
		{DeviceGrantKind, DeviceGrantTable},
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

func TestRegisterConfigExpandOnlyNullableTailP49(t *testing.T) {
	reg := &p49Registry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	cfg := p49ByKind(t, reg.descriptors)[ConfigKind]
	wantTail := []struct {
		name string
		kind model.SQLKind
	}{
		{ColCeilingsEnforce, model.KindBool},
		{ColCeilingMaxTokens, model.KindInt},
		{ColCeilingMaxToolUses, model.KindInt},
		{ColCeilingTaskBudgetTokens, model.KindInt},
		{ColRecordMandatoryChosen, model.KindBool},
	}
	if len(cfg.Fields) < len(wantTail) {
		t.Fatalf("config has too few fields: %d", len(cfg.Fields))
	}
	tail := cfg.Fields[len(cfg.Fields)-len(wantTail):]
	for i, w := range wantTail {
		got := tail[i]
		if got.Name != w.name || got.Kind != w.kind || !got.Nullable {
			t.Fatalf("tail[%d] = (%q, %v, nullable=%v), want (%q, %v, nullable=true)",
				i, got.Name, got.Kind, got.Nullable, w.name, w.kind)
		}
	}
}

func TestRegisterUniqueIndexesTenantScopedP49(t *testing.T) {
	reg := &p49Registry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	byKind := p49ByKind(t, reg.descriptors)

	cfgIdx := byKind[ConfigKind].Indexes
	if len(cfgIdx) != 1 || !cfgIdx[0].Unique || len(cfgIdx[0].Columns) != 1 || cfgIdx[0].Columns[0] != model.ColTenantID {
		t.Fatalf("config must have tenant singleton unique index, got %#v", cfgIdx)
	}

	dlpIdx := byKind[DLPRuleKind].Indexes
	if len(dlpIdx) != 1 || !dlpIdx[0].Unique || len(dlpIdx[0].Columns) != 2 || dlpIdx[0].Columns[0] != model.ColTenantID || dlpIdx[0].Columns[1] != ColClass {
		t.Fatalf("dlp_rule unique index mismatch: %#v", dlpIdx)
	}

	grantIdx := byKind[DeviceGrantKind].Indexes
	if len(grantIdx) != 2 {
		t.Fatalf("expected 2 unique indexes on device_grant, got %d", len(grantIdx))
	}
	for _, idx := range grantIdx {
		if !idx.Unique || len(idx.Columns) != 2 || idx.Columns[0] != model.ColTenantID {
			t.Fatalf("device_grant index must be unique and lead with tenant_id: %#v", idx)
		}
	}
}

func TestRegisterPrincipalDeclarationsCompleteP49(t *testing.T) {
	reg := &p49Registry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	refCols := map[string]bool{
		ColUpdatedBy:  true,
		ColCreatedBy:  true,
		ColApprovedBy: true,
	}
	foundRefs := 0
	for _, d := range reg.descriptors {
		for _, f := range d.Fields {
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
}

func TestRegisterErrorPropagationP49(t *testing.T) {
	for step := 1; step <= 3; step++ {
		sentinel := errors.New("register error")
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
