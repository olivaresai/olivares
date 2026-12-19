// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package deploy

import (
	"encoding/json"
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

func TestRegisterDeploySchemasCoverage(t *testing.T) {
	t.Parallel()

	reg := &b8RecordingRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() unexpected error: %v", err)
	}

	wantOrder := []struct {
		kind       model.Kind
		table      string
		appendOnly bool
		fieldCount int
		uniqName   string
		uniqCols   []string
	}{
		{
			kind:       DefinitionKind,
			table:      DefinitionTable,
			appendOnly: false,
			fieldCount: 12,
			uniqName:   "deploy_definition_uniq",
			uniqCols:   []string{model.ColTenantID, ColDefName, ColEnvironment},
		},
		{
			kind:       RevisionKind,
			table:      RevisionTable,
			appendOnly: true,
			fieldCount: 7,
			uniqName:   "deploy_revision_uniq",
			uniqCols:   []string{model.ColTenantID, ColDefinitionRef, ColRevNum},
		},
		{
			kind:       WiringKind,
			table:      WiringTable,
			appendOnly: false,
			fieldCount: 10,
			uniqName:   "deploy_wiring_uniq",
			uniqCols:   []string{model.ColTenantID, ColDefinitionRef, ColAgentRef, ColResourceRef, ColMode},
		},
		{
			kind:       OperationKind,
			table:      OperationTable,
			appendOnly: true,
			fieldCount: 11,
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
		if d.AppendOnly != want.appendOnly {
			t.Errorf("kind %q AppendOnly = %v, want %v", d.Kind, d.AppendOnly, want.appendOnly)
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
		if want.uniqName != "" {
			if len(d.Indexes) != 1 {
				t.Fatalf("kind %q index count = %d, want 1", d.Kind, len(d.Indexes))
			}
			idx := d.Indexes[0]
			if idx.Name != want.uniqName || !idx.Unique {
				t.Errorf("kind %q index = (%q, unique=%v), want (%q, unique=true)", d.Kind, idx.Name, idx.Unique, want.uniqName)
			}
			if len(idx.Columns) != len(want.uniqCols) {
				t.Errorf("kind %q index cols = %v, want %v", d.Kind, idx.Columns, want.uniqCols)
			} else {
				for j := range want.uniqCols {
					if idx.Columns[j] != want.uniqCols[j] {
						t.Errorf("kind %q index col[%d] = %q, want %q", d.Kind, j, idx.Columns[j], want.uniqCols[j])
					}
				}
			}
		} else if len(d.Indexes) != 0 {
			t.Errorf("kind %q index count = %d, want 0", d.Kind, len(d.Indexes))
		}
	}
}

func TestRegisterDeployErrorPropagationCoverage(t *testing.T) {
	t.Parallel()

	sentinel := errors.New("registry failure")
	for failAt := 1; failAt <= 4; failAt++ {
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

func TestSpecDTOJSONRoundTripCoverage(t *testing.T) {
	t.Parallel()

	in := specDTO{
		Image:     "registry.example.invalid/agent:v1",
		Command:   "/bin/agent",
		Replicas:  2,
		Resources: map[string]string{"cpu": "500m", "memory": "256Mi"},
		EnvRefs:   []envRefDTO{{Name: "API_TOKEN", SecretRef: "vault:kv/agent"}},
		Wirings: []wiringDTO{{
			ResourceKind: "postgres.table",
			ResourceRef:  "db/orders",
			Mode:         "read",
			SecretRef:    "vault:kv/db",
		}},
		Identity: &identityDTO{IdentityRef: "nhi-agent-1", Mint: true},
	}

	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("json.Marshal(specDTO): %v", err)
	}
	var out specDTO
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("json.Unmarshal(specDTO): %v", err)
	}
	if out.Image != in.Image || out.Replicas != in.Replicas || len(out.EnvRefs) != 1 || len(out.Wirings) != 1 {
		t.Fatalf("round-trip mismatch: got %+v, want %+v", out, in)
	}
	if out.Identity == nil || out.Identity.IdentityRef != "nhi-agent-1" || !out.Identity.Mint {
		t.Fatalf("identity round-trip mismatch: got %+v", out.Identity)
	}
}
