// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package reporting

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

func TestRegisterDeclaresAllSixEntitiesP49(t *testing.T) {
	reg := &p49Registry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	want := []struct {
		kind  model.Kind
		table string
	}{
		{ScheduleKind, ScheduleTable},
		{ScheduleRunKind, ScheduleRunTbl},
		{RecipientKind, RecipientTable},
		{DeliveryKind, DeliveryTable},
		{BrandingKind, BrandingTable},
		{TemplateKind, TemplateTable},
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
	}
}

func TestRegisterPreservationMaterialRolesP49(t *testing.T) {
	reg := &p49Registry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	byKind := p49ByKind(t, reg.descriptors)

	for _, k := range []model.Kind{ScheduleRunKind, DeliveryKind} {
		if byKind[k].Preservation != model.PreservationMaterial {
			t.Fatalf("%s preservation = %v, want %v", k, byKind[k].Preservation, model.PreservationMaterial)
		}
	}
	for _, k := range []model.Kind{ScheduleKind, RecipientKind, BrandingKind, TemplateKind} {
		if byKind[k].Preservation != model.PreservationOrdinary {
			t.Fatalf("%s preservation = %v, want %v", k, byKind[k].Preservation, model.PreservationOrdinary)
		}
	}
}

func TestRegisterPrincipalDeclarationsAndEvidenceClassesP49(t *testing.T) {
	reg := &p49Registry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	var sawOutput, sawUserID bool
	for _, d := range reg.descriptors {
		for _, f := range d.Fields {
			if f.Kind != model.KindText && f.Kind != model.KindBytes && f.Kind != model.KindUUID && f.Kind != model.KindJSON {
				continue
			}
			if f.Principal == nil {
				t.Fatalf("%s.%s missing Principal declaration", d.Kind, f.Name)
			}
			switch {
			case d.Kind == ScheduleRunKind && f.Name == ColRunOutput:
				sawOutput = true
				if f.Kind != model.KindBytes || !f.Nullable || f.Principal.Form != model.FormScan || f.Principal.Class != model.ClassEvidence {
					t.Fatalf("unexpected ColRunOutput spec: %#v (principal=%#v)", f, f.Principal)
				}
			case d.Kind == RecipientKind && f.Name == ColRcptUserID:
				sawUserID = true
				if f.Principal.Form != model.FormRef || f.Principal.Encoding != model.EncodeUserID || f.Principal.Class != model.ClassEvidence {
					t.Fatalf("unexpected ColRcptUserID principal: %#v", f.Principal)
				}
			default:
				if f.Principal.Form != model.FormNone {
					t.Fatalf("%s.%s expected FormNone, got %v", d.Kind, f.Name, f.Principal.Form)
				}
			}
		}
	}
	if !sawOutput || !sawUserID {
		t.Fatalf("expected both ColRunOutput (%v) and ColRcptUserID (%v) to be verified", sawOutput, sawUserID)
	}
}

func TestRegisterNoReservedColumnsAndExpectedIndexesP49(t *testing.T) {
	reg := &p49Registry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	byKind := p49ByKind(t, reg.descriptors)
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
		}
	}

	mustBeIndexed := map[model.Kind][]string{
		ScheduleKind:    {ColSchedReportType},
		ScheduleRunKind: {ColRunScheduleID, ColRunRanAt},
		RecipientKind:   {ColRcptScheduleID},
		DeliveryKind:    {ColDlvRunID, ColDlvScheduleID},
		TemplateKind:    {ColTmplReportType},
	}
	for kind, cols := range mustBeIndexed {
		indexed := map[string]bool{}
		for _, f := range byKind[kind].Fields {
			if f.Indexed {
				indexed[f.Name] = true
			}
		}
		for _, col := range cols {
			if !indexed[col] {
				t.Fatalf("%s.%s expected Indexed=true", kind, col)
			}
		}
	}
}

func TestRegisterStopsOnFirstErrorP49(t *testing.T) {
	for step := 1; step <= 6; step++ {
		sentinel := errors.New("reporting register failed")
		reg := &p49Registry{failAt: step, failErr: sentinel}
		err := Register(reg)
		if !errors.Is(err, sentinel) {
			t.Fatalf("step %d: got err=%v, want sentinel", step, err)
		}
		if len(reg.descriptors) != step-1 {
			t.Fatalf("step %d: expected %d registered descriptors before failure, got %d", step, step-1, len(reg.descriptors))
		}
	}
}
