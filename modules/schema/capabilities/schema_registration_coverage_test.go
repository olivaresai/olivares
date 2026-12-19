// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package capabilities

import (
	"errors"
	"io/fs"
	"reflect"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type b8RecordingRegistry struct {
	descriptors []model.EntityDescriptor
	failAt      int // 1-based call index to fail; 0 means never fail
	failErr     error
}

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

func (r *b8RecordingRegistry) RolloutControl(store.RolloutControl) error { return nil }

func TestRegisterAllCapabilitiesSchemasCoverage(t *testing.T) {
	t.Parallel()
	reg := &b8RecordingRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register: %v", err)
	}

	wantTables := map[model.Kind]string{
		ConfigKind:   ConfigTable,
		RevisionKind: RevisionTable,
		WiringKind:   WiringTable,
		HealthKind:   HealthTable,
	}

	if len(reg.descriptors) != len(wantTables) {
		t.Fatalf("registered %d descriptors, want %d", len(reg.descriptors), len(wantTables))
	}

	wantUniqueIndexes := map[model.Kind]string{
		ConfigKind:   "capabilities_mcp_config_uniq",
		RevisionKind: "capabilities_config_revision_uniq",
		WiringKind:   "capabilities_wiring_uniq",
		HealthKind:   "capabilities_health_uniq",
	}

	seen := make(map[model.Kind]bool, len(wantTables))
	for _, d := range reg.descriptors {
		wantTable, ok := wantTables[d.Kind]
		if !ok {
			t.Errorf("unexpected descriptor kind %q", d.Kind)
			continue
		}
		if d.Table != wantTable {
			t.Errorf("kind %q table = %q, want %q", d.Kind, d.Table, wantTable)
		}
		if len(d.Table) > 40 {
			t.Errorf("kind %q table %q exceeds 40-char cap (%d)", d.Kind, d.Table, len(d.Table))
		}
		wantAppendOnly := d.Kind == RevisionKind
		if d.AppendOnly != wantAppendOnly {
			t.Errorf("kind %q AppendOnly = %v, want %v", d.Kind, d.AppendOnly, wantAppendOnly)
		}
		if len(d.Fields) == 0 {
			t.Errorf("kind %q declared zero fields", d.Kind)
		}
		for _, f := range d.Fields {
			switch f.Kind {
			case model.KindText, model.KindJSON, model.KindUUID:
				if f.Principal == nil {
					t.Errorf("kind %q field %q (%v) missing Principal declaration", d.Kind, f.Name, f.Kind)
				}
			}
		}
		if len(d.Indexes) != 1 || !d.Indexes[0].Unique || d.Indexes[0].Name != wantUniqueIndexes[d.Kind] {
			t.Errorf("kind %q indexes = %+v, want single unique index %q", d.Kind, d.Indexes, wantUniqueIndexes[d.Kind])
		} else if len(d.Indexes[0].Columns) == 0 || d.Indexes[0].Columns[0] != model.ColTenantID {
			t.Errorf("unique index %q on %q does not lead with %q: %v", d.Indexes[0].Name, d.Table, model.ColTenantID, d.Indexes[0].Columns)
		}
		seen[d.Kind] = true
	}
	if len(seen) != len(wantTables) {
		t.Errorf("seen %d distinct kinds, want %d", len(seen), len(wantTables))
	}
}

func TestSecretRefDTOMinimalDataContractCoverage(t *testing.T) {
	t.Parallel()
	typ := reflect.TypeOf(SecretRefDTO{})
	if typ.NumField() != 4 {
		t.Fatalf("SecretRefDTO has %d fields, want 4", typ.NumField())
	}
	wantJSONTags := map[string]string{
		"Name":    "name",
		"RefKind": "ref_kind",
		"Ref":     "ref",
		"Hint":    "hint,omitempty",
	}
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		wantTag, ok := wantJSONTags[f.Name]
		if !ok {
			t.Errorf("unexpected SecretRefDTO field %q", f.Name)
			continue
		}
		if got := f.Tag.Get("json"); got != wantTag {
			t.Errorf("SecretRefDTO.%s json tag = %q, want %q", f.Name, got, wantTag)
		}
	}
}

func TestRegisterCapabilitiesErrorPropagationCoverage(t *testing.T) {
	t.Parallel()
	sentinel := errors.New("register capabilities failed")

	for failAt := 1; failAt <= 4; failAt++ {
		reg := &b8RecordingRegistry{failAt: failAt, failErr: sentinel}
		if err := Register(reg); !errors.Is(err, sentinel) {
			t.Errorf("Register(failAt=%d) = %v, want %v", failAt, err, sentinel)
		}
	}
}
