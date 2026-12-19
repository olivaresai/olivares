// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package notify

import (
	"errors"
	"io/fs"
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

func TestRegisterAllNotifySchemasCoverage(t *testing.T) {
	t.Parallel()
	reg := &b8RecordingRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register: %v", err)
	}

	wantTables := map[model.Kind]string{
		RouteRevisionKind: RouteRevisionTable,
		RouteKind:         RouteTable,
		DeliveryKind:      DeliveryTable,
		OutboxKind:        OutboxTable,
	}

	if len(reg.descriptors) != len(wantTables) {
		t.Fatalf("registered %d descriptors, want %d", len(reg.descriptors), len(wantTables))
	}

	wantAppendOnly := map[model.Kind]bool{
		RouteRevisionKind: true,
		DeliveryKind:      true,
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
		if d.AppendOnly != wantAppendOnly[d.Kind] {
			t.Errorf("kind %q AppendOnly = %v, want %v", d.Kind, d.AppendOnly, wantAppendOnly[d.Kind])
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
		for _, idx := range d.Indexes {
			if idx.Unique && (len(idx.Columns) == 0 || idx.Columns[0] != model.ColTenantID) {
				t.Errorf("unique index %q on %q does not lead with %q: %v", idx.Name, d.Table, model.ColTenantID, idx.Columns)
			}
		}
		seen[d.Kind] = true
	}
	if len(seen) != len(wantTables) {
		t.Errorf("seen %d distinct kinds, want %d", len(seen), len(wantTables))
	}
}

func TestRouteRevisionDescriptorCoverage(t *testing.T) {
	t.Parallel()
	d := RouteRevisionDescriptor()
	if d.Kind != RouteRevisionKind {
		t.Errorf("Kind = %q, want %q", d.Kind, RouteRevisionKind)
	}
	if d.Table != RouteRevisionTable {
		t.Errorf("Table = %q, want %q", d.Table, RouteRevisionTable)
	}
	if !d.AppendOnly {
		t.Errorf("AppendOnly = false, want true")
	}
	if len(d.Fields) != 5 {
		t.Fatalf("Fields count = %d, want 5", len(d.Fields))
	}
	wantFields := []string{ColRevSubject, ColRevOp, ColRevSnapshot, ColRevActor, ColRevActorK}
	for i, name := range wantFields {
		if d.Fields[i].Name != name {
			t.Errorf("Fields[%d].Name = %q, want %q", i, d.Fields[i].Name, name)
		}
		if d.Fields[i].Principal == nil {
			t.Errorf("Fields[%d] (%q) missing Principal declaration", i, name)
		}
	}
	if !d.Fields[0].Indexed {
		t.Errorf("field %q should be indexed", ColRevSubject)
	}
}

func TestRegisterNotifyErrorPropagationCoverage(t *testing.T) {
	t.Parallel()
	sentinel := errors.New("register notify failed")

	for failAt := 1; failAt <= 4; failAt++ {
		reg := &b8RecordingRegistry{failAt: failAt, failErr: sentinel}
		if err := Register(reg); !errors.Is(err, sentinel) {
			t.Errorf("Register(failAt=%d) = %v, want %v", failAt, err, sentinel)
		}
	}
}
