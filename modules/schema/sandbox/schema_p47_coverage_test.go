// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sandbox

import (
	"encoding/json"
	"errors"
	"io/fs"
	"reflect"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type p47SandboxRegistry struct {
	descriptors []model.EntityDescriptor
	failAt      int
	failErr     error
}

func (r *p47SandboxRegistry) Register(d model.EntityDescriptor) error {
	if r.failAt > 0 && len(r.descriptors)+1 == r.failAt {
		return r.failErr
	}
	r.descriptors = append(r.descriptors, d)
	return nil
}

func (r *p47SandboxRegistry) Migrations(string, fs.FS) error { return nil }
func (r *p47SandboxRegistry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}
func (r *p47SandboxRegistry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }
func (r *p47SandboxRegistry) RolloutControl(store.RolloutControl) error             { return nil }

func TestRegisterDeclaresAllSixSandboxEntitiesAndImmutabilityP47(t *testing.T) {
	reg := &p47SandboxRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() error: %v", err)
	}
	if len(reg.descriptors) != 6 {
		t.Fatalf("len(descriptors) = %d, want 6", len(reg.descriptors))
	}

	want := []struct {
		kind       model.Kind
		table      string
		appendOnly bool
	}{
		{ScenarioKind, ScenarioTable, false},
		{RunKind, RunTable, false},
		{OutputKind, OutputTable, true},
		{ComparisonKind, ComparisonTable, true},
		{MachineKind, MachineTable, false},
		{CommandKind, CommandTable, false},
	}

	for i, w := range want {
		got := reg.descriptors[i]
		if got.Kind != w.kind || got.Table != w.table || got.AppendOnly != w.appendOnly {
			t.Fatalf("descriptor[%d] = (%q, %q, appendOnly=%v), want (%q, %q, appendOnly=%v)",
				i, got.Kind, got.Table, got.AppendOnly, w.kind, w.table, w.appendOnly)
		}
		if !got.Kind.Valid() || got.Kind.Namespace() != "sandbox" {
			t.Fatalf("descriptor[%d] kind %q invalid or wrong namespace", i, got.Kind)
		}
		if len(got.Table) > 40 {
			t.Fatalf("descriptor[%d] table %q exceeds 40-char cap", i, got.Table)
		}
	}
}

func TestSandboxUniqueIndexesLeadWithTenantIDP47(t *testing.T) {
	reg := &p47SandboxRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() error: %v", err)
	}

	uniqueChecked := 0
	for _, d := range reg.descriptors {
		for _, idx := range d.Indexes {
			if !idx.Unique {
				continue
			}
			uniqueChecked++
			if len(idx.Columns) < 2 || idx.Columns[0] != model.ColTenantID {
				t.Fatalf("descriptor %q unique index %q columns %v must lead with %q", d.Kind, idx.Name, idx.Columns, model.ColTenantID)
			}
		}
	}
	if uniqueChecked != 2 {
		t.Fatalf("checked %d unique indexes (scenario + machine), want 2", uniqueChecked)
	}
}

func TestSandboxFieldsAvoidReservedBaseColumnsAndDuplicatesP47(t *testing.T) {
	reg := &p47SandboxRegistry{}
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
				t.Fatalf("descriptor %q declares duplicate field %q", d.Kind, f.Name)
			}
			seen[f.Name] = true
		}
	}
}

func TestStepAndMockDTOJSONRoundTripP47(t *testing.T) {
	stepsIn := []StepDTO{
		{Key: "step-1", Input: "summarize status"},
		{Key: "step-2", Input: "check policy"},
	}
	rawSteps, err := json.Marshal(stepsIn)
	if err != nil {
		t.Fatalf("marshal StepDTO slice: %v", err)
	}
	var stepsOut []StepDTO
	if err := json.Unmarshal(rawSteps, &stepsOut); err != nil {
		t.Fatalf("unmarshal StepDTO slice: %v", err)
	}
	if !reflect.DeepEqual(stepsOut, stepsIn) {
		t.Fatalf("StepDTO round-trip mismatch: got %+v, want %+v", stepsOut, stepsIn)
	}

	mocksIn := []MockDTO{
		{Resource: "mcp://docs/policy", Response: "allow"},
	}
	rawMocks, err := json.Marshal(mocksIn)
	if err != nil {
		t.Fatalf("marshal MockDTO slice: %v", err)
	}
	var mocksOut []MockDTO
	if err := json.Unmarshal(rawMocks, &mocksOut); err != nil {
		t.Fatalf("unmarshal MockDTO slice: %v", err)
	}
	if !reflect.DeepEqual(mocksOut, mocksIn) {
		t.Fatalf("MockDTO round-trip mismatch: got %+v, want %+v", mocksOut, mocksIn)
	}
}

func TestRegisterPropagatesRegistryErrorAtEveryStepP47(t *testing.T) {
	sentinel := errors.New("p47 sandbox register failure")
	for step := 1; step <= 6; step++ {
		reg := &p47SandboxRegistry{failAt: step, failErr: sentinel}
		err := Register(reg)
		if !errors.Is(err, sentinel) {
			t.Fatalf("step %d: Register() error = %v, want %v", step, err, sentinel)
		}
		if len(reg.descriptors) != step-1 {
			t.Fatalf("step %d: registered %d descriptors before failing, want %d", step, len(reg.descriptors), step-1)
		}
	}
}
