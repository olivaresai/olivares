// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package deploy

import (
	"encoding/json"
	"errors"
	"io/fs"
	"reflect"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type p47DeployRegistry struct {
	descriptors []model.EntityDescriptor
	failAt      int
	failErr     error
}

func (r *p47DeployRegistry) Register(d model.EntityDescriptor) error {
	if r.failAt > 0 && len(r.descriptors)+1 == r.failAt {
		return r.failErr
	}
	r.descriptors = append(r.descriptors, d)
	return nil
}

func (r *p47DeployRegistry) Migrations(string, fs.FS) error { return nil }
func (r *p47DeployRegistry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}
func (r *p47DeployRegistry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }
func (r *p47DeployRegistry) RolloutControl(store.RolloutControl) error             { return nil }

func TestRegisterDeclaresFourDeployEntitiesAndAppendOnlyFlagsP47(t *testing.T) {
	reg := &p47DeployRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() error: %v", err)
	}
	if len(reg.descriptors) != 4 {
		t.Fatalf("len(descriptors) = %d, want 4", len(reg.descriptors))
	}

	want := []struct {
		kind       model.Kind
		table      string
		appendOnly bool
	}{
		{DefinitionKind, DefinitionTable, false},
		{RevisionKind, RevisionTable, true},
		{WiringKind, WiringTable, false},
		{OperationKind, OperationTable, true},
	}

	for i, w := range want {
		got := reg.descriptors[i]
		if got.Kind != w.kind || got.Table != w.table || got.AppendOnly != w.appendOnly {
			t.Fatalf("descriptor[%d] = (%q, %q, appendOnly=%v), want (%q, %q, appendOnly=%v)",
				i, got.Kind, got.Table, got.AppendOnly, w.kind, w.table, w.appendOnly)
		}
		if !got.Kind.Valid() || got.Kind.Namespace() != "deploy" {
			t.Fatalf("descriptor[%d] kind %q invalid or wrong namespace", i, got.Kind)
		}
	}
}

func TestDeployUniqueIndexesLeadWithTenantIDP47(t *testing.T) {
	reg := &p47DeployRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() error: %v", err)
	}

	uniqueCount := 0
	for _, d := range reg.descriptors {
		for _, idx := range d.Indexes {
			if !idx.Unique {
				continue
			}
			uniqueCount++
			if len(idx.Columns) < 2 || idx.Columns[0] != model.ColTenantID {
				t.Fatalf("descriptor %q unique index %q columns %v must lead with %q", d.Kind, idx.Name, idx.Columns, model.ColTenantID)
			}
		}
	}
	if uniqueCount != 3 {
		t.Fatalf("checked %d unique indexes (definition, revision, wiring), want 3", uniqueCount)
	}
}

func TestDeployFieldsAvoidReservedBaseColumnsAndDuplicatesP47(t *testing.T) {
	reg := &p47DeployRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() error: %v", err)
	}

	for _, d := range reg.descriptors {
		seen := make(map[string]bool, len(d.Fields))
		for _, f := range d.Fields {
			if model.IsReservedColumn(f.Name) {
				t.Fatalf("descriptor %q declares reserved column %q", d.Kind, f.Name)
			}
			if seen[f.Name] {
				t.Fatalf("descriptor %q declares duplicate column %q", d.Kind, f.Name)
			}
			seen[f.Name] = true
		}
	}
}

func TestSpecDTOJSONRoundTripAndOmitemptyP47(t *testing.T) {
	in := specDTO{
		Image:     "ghcr.io/olivaresai/agent:1.0.3",
		Command:   "/usr/local/bin/agent serve",
		Replicas:  2,
		Resources: map[string]string{"cpu": "500m", "memory": "512Mi"},
		EnvRefs: []envRefDTO{
			{Name: "API_TOKEN", SecretRef: "vault:secret/data/agent/token"},
		},
		Wirings: []wiringDTO{
			{ResourceKind: "postgres.table", ResourceRef: "analytics.events", Mode: "read", SecretRef: "vault:secret/data/db/ro"},
		},
		Identity: &identityDTO{IdentityRef: "nhi:agent-runner", Mint: true},
	}

	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("marshal specDTO: %v", err)
	}
	var out specDTO
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal specDTO: %v", err)
	}
	if !reflect.DeepEqual(out, in) {
		t.Fatalf("specDTO round-trip mismatch:\ngot  %+v\nwant %+v", out, in)
	}

	emptyRaw, err := json.Marshal(specDTO{})
	if err != nil {
		t.Fatalf("marshal empty specDTO: %v", err)
	}
	if string(emptyRaw) != "{}" {
		t.Fatalf("empty specDTO marshaled to %s, want {}", string(emptyRaw))
	}
}

func TestRegisterPropagatesRegistryErrorAtEveryStepP47(t *testing.T) {
	sentinel := errors.New("p47 deploy register failure")
	for step := 1; step <= 4; step++ {
		reg := &p47DeployRegistry{failAt: step, failErr: sentinel}
		err := Register(reg)
		if !errors.Is(err, sentinel) {
			t.Fatalf("step %d: Register() error = %v, want %v", step, err, sentinel)
		}
		if len(reg.descriptors) != step-1 {
			t.Fatalf("step %d: registered %d descriptors before failing, want %d", step, len(reg.descriptors), step-1)
		}
	}
}
