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

type b8RecordingRegistry struct {
	descriptors []model.EntityDescriptor
	failAt      int
	failErr     error
}

var _ store.ExtensionRegistry = (*b8RecordingRegistry)(nil)

func (r *b8RecordingRegistry) Register(d model.EntityDescriptor) error {
	call := len(r.descriptors) + 1
	if r.failAt > 0 && call == r.failAt {
		return r.failErr
	}
	r.descriptors = append(r.descriptors, d)
	return nil
}

func (r *b8RecordingRegistry) Migrations(string, fs.FS) error { return nil }
func (r *b8RecordingRegistry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}
func (r *b8RecordingRegistry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }
func (r *b8RecordingRegistry) RolloutControl(store.RolloutControl) error             { return nil }

func TestRegisterInferenceProxySchemasCoverage(t *testing.T) {
	t.Parallel()

	reg := &b8RecordingRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() unexpected error: %v", err)
	}

	wantOrder := []struct {
		kind       model.Kind
		table      string
		fieldCount int
		indexes    []model.IndexSpec
	}{
		{
			kind:       ConfigKind,
			table:      ConfigTable,
			fieldCount: 15,
			indexes: []model.IndexSpec{{
				Name:    "inferenceproxy_config_uniq",
				Columns: []string{model.ColTenantID},
				Unique:  true,
			}},
		},
		{
			kind:       DLPRuleKind,
			table:      DLPRuleTable,
			fieldCount: 4,
			indexes: []model.IndexSpec{{
				Name:    "inferenceproxy_dlp_rule_uniq",
				Columns: []string{model.ColTenantID, ColClass},
				Unique:  true,
			}},
		},
		{
			kind:       DeviceGrantKind,
			table:      DeviceGrantTable,
			fieldCount: 7,
			indexes: []model.IndexSpec{
				{
					Name:    "inferenceproxy_device_grant_device_uniq",
					Columns: []string{model.ColTenantID, ColDeviceCode},
					Unique:  true,
				},
				{
					Name:    "inferenceproxy_device_grant_user_uniq",
					Columns: []string{model.ColTenantID, ColUserCode},
					Unique:  true,
				},
			},
		},
	}

	if len(reg.descriptors) != len(wantOrder) {
		t.Fatalf("registered %d descriptors, want %d", len(reg.descriptors), len(wantOrder))
	}

	for i, want := range wantOrder {
		d := reg.descriptors[i]
		if d.Kind != want.kind {
			t.Errorf("descriptor[%d].Kind = %q, want %q", i, d.Kind, want.kind)
		}
		if !d.Kind.Valid() {
			t.Errorf("descriptor[%d].Kind %q is not valid", i, d.Kind)
		}
		if d.Table != want.table {
			t.Errorf("descriptor[%d].Table = %q, want %q", i, d.Table, want.table)
		}
		if len(d.Table) > 40 {
			t.Errorf("descriptor[%d].Table %q exceeds 40-char cap (%d)", i, d.Table, len(d.Table))
		}
		if d.AppendOnly {
			t.Errorf("kind %q AppendOnly = true, want false", d.Kind)
		}
		if len(d.Fields) != want.fieldCount {
			t.Errorf("kind %q field count = %d, want %d", d.Kind, len(d.Fields), want.fieldCount)
		}
		seenFields := make(map[string]bool, len(d.Fields))
		for _, f := range d.Fields {
			if model.IsReservedColumn(f.Name) {
				t.Errorf("kind %q declares reserved column %q", d.Kind, f.Name)
			}
			if seenFields[f.Name] {
				t.Errorf("kind %q declares duplicate field %q", d.Kind, f.Name)
			}
			seenFields[f.Name] = true
			if model.DeclaredSQLKind(f.Kind) && f.Principal == nil {
				t.Errorf("kind %q field %q missing Principal declaration", d.Kind, f.Name)
			}
		}
		if defects := d.PrincipalDefects(); len(defects) != 0 {
			t.Errorf("kind %q PrincipalDefects() = %v, want none", d.Kind, defects)
		}
		if len(d.Indexes) != len(want.indexes) {
			t.Fatalf("kind %q index count = %d, want %d", d.Kind, len(d.Indexes), len(want.indexes))
		}
		for j, wantIdx := range want.indexes {
			gotIdx := d.Indexes[j]
			if gotIdx.Name != wantIdx.Name || gotIdx.Unique != wantIdx.Unique {
				t.Errorf("kind %q index[%d] = (%q, unique=%v), want (%q, unique=%v)", d.Kind, j, gotIdx.Name, gotIdx.Unique, wantIdx.Name, wantIdx.Unique)
			}
			if len(gotIdx.Columns) != len(wantIdx.Columns) {
				t.Errorf("kind %q index[%d] cols = %v, want %v", d.Kind, j, gotIdx.Columns, wantIdx.Columns)
			} else {
				for k := range wantIdx.Columns {
					if gotIdx.Columns[k] != wantIdx.Columns[k] {
						t.Errorf("kind %q index[%d] col[%d] = %q, want %q", d.Kind, j, k, gotIdx.Columns[k], wantIdx.Columns[k])
					}
				}
			}
		}
	}

	// Expand-only contract: ColRecordMandatoryChosen must remain last and nullable.
	cfgFields := reg.descriptors[0].Fields
	last := cfgFields[len(cfgFields)-1]
	if last.Name != ColRecordMandatoryChosen || !last.Nullable || last.Kind != model.KindBool {
		t.Errorf("config last field = %+v, want nullable bool %q", last, ColRecordMandatoryChosen)
	}
}

func TestRegisterInferenceProxyErrorPropagationCoverage(t *testing.T) {
	t.Parallel()

	sentinel := errors.New("registry failure")
	for failAt := 1; failAt <= 3; failAt++ {
		reg := &b8RecordingRegistry{failAt: failAt, failErr: sentinel}
		err := Register(reg)
		if !errors.Is(err, sentinel) {
			t.Errorf("failAt=%d: Register() err = %v, want %v", failAt, err, sentinel)
		}
		if len(reg.descriptors) != failAt-1 {
			t.Errorf("failAt=%d: recorded %d descriptors, want %d", failAt, len(reg.descriptors), failAt-1)
		}
	}
}
