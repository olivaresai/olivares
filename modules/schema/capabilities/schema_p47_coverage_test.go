// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package capabilities

import (
	"encoding/json"
	"errors"
	"io/fs"
	"reflect"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type p47CapabilitiesRegistry struct {
	descriptors []model.EntityDescriptor
	failAt      int
	failErr     error
}

func (r *p47CapabilitiesRegistry) Register(d model.EntityDescriptor) error {
	if r.failAt > 0 && len(r.descriptors)+1 == r.failAt {
		return r.failErr
	}
	r.descriptors = append(r.descriptors, d)
	return nil
}

func (r *p47CapabilitiesRegistry) Migrations(string, fs.FS) error { return nil }
func (r *p47CapabilitiesRegistry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}
func (r *p47CapabilitiesRegistry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }
func (r *p47CapabilitiesRegistry) RolloutControl(store.RolloutControl) error             { return nil }

func TestRegisterDeclaresFourCapabilityEntitiesAndAppendOnlyRevisionP47(t *testing.T) {
	reg := &p47CapabilitiesRegistry{}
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
		{ConfigKind, ConfigTable, false},
		{RevisionKind, RevisionTable, true},
		{WiringKind, WiringTable, false},
		{HealthKind, HealthTable, false},
	}

	for i, w := range want {
		got := reg.descriptors[i]
		if got.Kind != w.kind || got.Table != w.table || got.AppendOnly != w.appendOnly {
			t.Fatalf("descriptor[%d] = (%q, %q, appendOnly=%v), want (%q, %q, appendOnly=%v)",
				i, got.Kind, got.Table, got.AppendOnly, w.kind, w.table, w.appendOnly)
		}
		if !got.Kind.Valid() || got.Kind.Namespace() != "capabilities" {
			t.Fatalf("descriptor[%d] kind %q invalid or wrong namespace", i, got.Kind)
		}
	}
}

func TestCapabilitiesUniqueIndexesLeadWithTenantIDP47(t *testing.T) {
	reg := &p47CapabilitiesRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() error: %v", err)
	}

	for _, d := range reg.descriptors {
		if len(d.Indexes) != 1 {
			t.Fatalf("descriptor %q declared %d indexes, want 1", d.Kind, len(d.Indexes))
		}
		idx := d.Indexes[0]
		if !idx.Unique {
			t.Fatalf("descriptor %q index %q expected Unique=true", d.Kind, idx.Name)
		}
		if len(idx.Columns) < 2 || idx.Columns[0] != model.ColTenantID {
			t.Fatalf("descriptor %q index %q columns %v must lead with %q", d.Kind, idx.Name, idx.Columns, model.ColTenantID)
		}
	}
}

func TestCapabilitiesEnumsAreDistinctAndNonEmptyP47(t *testing.T) {
	groups := map[string][]string{
		"origins": {OriginSession, OriginAgent, OriginMCPServer, OriginWorkspace},
		"caps":    {CapMCPServer, CapTool, CapSkill, CapResource, CapSubagent, CapPlugin, CapOutputStyle, CapHook},
		"subjs":   {SubjMCPServer, SubjSkill, SubjSession},
		"conns":   {ConnConnected, ConnDegraded, ConnDown, ConnUnknown},
	}

	for name, vals := range groups {
		seen := make(map[string]bool, len(vals))
		for _, v := range vals {
			if v == "" {
				t.Fatalf("group %q contains empty constant", name)
			}
			if seen[v] {
				t.Fatalf("group %q contains duplicate constant %q", name, v)
			}
			seen[v] = true
		}
	}
}

func TestSecretRefDTOJSONRoundTripAndOmitemptyHintP47(t *testing.T) {
	withHint := SecretRefDTO{
		Name:    "github_token",
		RefKind: "vault",
		Ref:     "secret/data/mcp/github",
		Hint:    "tok_****99",
	}
	raw, err := json.Marshal(withHint)
	if err != nil {
		t.Fatalf("marshal SecretRefDTO: %v", err)
	}
	var decoded SecretRefDTO
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal SecretRefDTO: %v", err)
	}
	if !reflect.DeepEqual(decoded, withHint) {
		t.Fatalf("SecretRefDTO round-trip mismatch: got %+v, want %+v", decoded, withHint)
	}

	noHintRaw, err := json.Marshal(SecretRefDTO{Name: "api_key", RefKind: "env", Ref: "MCP_API_KEY"})
	if err != nil {
		t.Fatalf("marshal SecretRefDTO without hint: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(noHintRaw, &m); err != nil {
		t.Fatalf("unmarshal map: %v", err)
	}
	if _, exists := m["hint"]; exists {
		t.Fatal("expected empty hint to be omitted in JSON")
	}
}

func TestRegisterPropagatesRegistryErrorAtEveryStepP47(t *testing.T) {
	sentinel := errors.New("p47 capabilities register failure")
	for step := 1; step <= 4; step++ {
		reg := &p47CapabilitiesRegistry{failAt: step, failErr: sentinel}
		err := Register(reg)
		if !errors.Is(err, sentinel) {
			t.Fatalf("step %d: Register() error = %v, want %v", step, err, sentinel)
		}
		if len(reg.descriptors) != step-1 {
			t.Fatalf("step %d: registered %d descriptors before failing, want %d", step, len(reg.descriptors), step-1)
		}
	}
}
