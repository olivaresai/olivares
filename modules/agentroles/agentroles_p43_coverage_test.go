// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agentroles

import (
	"context"
	"errors"
	"io/fs"
	"reflect"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/sdk"
)

type p43RoleRegistry struct {
	entities []model.EntityDescriptor
	failErr  error
}

var _ store.ExtensionRegistry = (*p43RoleRegistry)(nil)

func (r *p43RoleRegistry) Register(d model.EntityDescriptor) error {
	if r.failErr != nil {
		return r.failErr
	}
	r.entities = append(r.entities, d)
	return nil
}

func (*p43RoleRegistry) Migrations(string, fs.FS) error { return nil }
func (*p43RoleRegistry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}
func (*p43RoleRegistry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }
func (*p43RoleRegistry) RolloutControl(store.RolloutControl) error             { return nil }

func TestPlaceholderDescriptorAndMetadataP43(t *testing.T) {
	t.Parallel()
	m := New()
	desc := m.Descriptor()
	if desc.Name != "olivares.agentroles" {
		t.Fatalf("Descriptor().Name = %q, want olivares.agentroles", desc.Name)
	}
	if desc.Version != "0.1.0" || desc.APIVersion != sdk.APIVersion || desc.Type != sdk.TypeModule {
		t.Fatalf("unexpected Descriptor metadata: %+v", desc)
	}
	if desc.Title == "" || desc.Description == "" {
		t.Fatalf("expected non-empty Title and Description: %+v", desc)
	}
	if ns := m.APINamespace(); ns != "agentroles" {
		t.Fatalf("APINamespace() = %q, want agentroles", ns)
	}
	if perms := m.Permissions(); perms != nil {
		t.Fatalf("Permissions() = %v, want nil", perms)
	}
	m.APIRoutes(nil)
}

func TestPlaceholderLifecycleNoOpsP43(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m := New()
	for range 2 {
		if err := m.Init(ctx, nil); err != nil {
			t.Fatalf("Init: %v", err)
		}
		if err := m.Start(ctx); err != nil {
			t.Fatalf("Start: %v", err)
		}
		if err := m.Stop(ctx); err != nil {
			t.Fatalf("Stop: %v", err)
		}
	}
}

func TestRegisterSchemaRoleEntityAndFieldsP43(t *testing.T) {
	t.Parallel()
	reg := &p43RoleRegistry{}
	if err := New().RegisterSchema(reg); err != nil {
		t.Fatalf("RegisterSchema: %v", err)
	}
	if len(reg.entities) != 1 {
		t.Fatalf("registered %d entities, want 1", len(reg.entities))
	}
	ent := reg.entities[0]
	if ent.Kind != RoleKind || ent.Table != "agentroles_role" {
		t.Fatalf("unexpected role entity: %+v", ent)
	}
	wantNames := []string{
		"name", "role_kind", "prompt", "state",
		"forge_binding", "provider_profile", "accountable", "audit_seq",
	}
	gotNames := make([]string, len(ent.Fields))
	for i, f := range ent.Fields {
		gotNames[i] = f.Name
		if f.Name == "provider_profile" && !f.Nullable {
			t.Fatalf("expected provider_profile to be nullable")
		}
		if f.Name != "provider_profile" && f.Nullable {
			t.Fatalf("expected %s to be non-nullable", f.Name)
		}
		if f.Name == "audit_seq" && (!f.Indexed || f.Kind != model.KindInt) {
			t.Fatalf("audit_seq field mismatch: %+v", f)
		}
	}
	if !reflect.DeepEqual(gotNames, wantNames) {
		t.Fatalf("role fields = %v, want %v", gotNames, wantNames)
	}
}

func TestRegisterSchemaUniqueIndexesP43(t *testing.T) {
	t.Parallel()
	reg := &p43RoleRegistry{}
	if err := RegisterSchema(reg); err != nil {
		t.Fatalf("RegisterSchema: %v", err)
	}
	indexes := reg.entities[0].Indexes
	if len(indexes) != 2 {
		t.Fatalf("index count = %d, want 2", len(indexes))
	}
	want := []model.IndexSpec{
		{Name: "agentroles_role_name_uniq", Columns: []string{model.ColTenantID, "name"}, Unique: true},
		{Name: "agentroles_role_forge_uniq", Columns: []string{model.ColTenantID, "forge_binding"}, Unique: true},
	}
	if !reflect.DeepEqual(indexes, want) {
		t.Fatalf("indexes = %+v, want %+v", indexes, want)
	}
}

func TestRegisterSchemaErrorPropagationP43(t *testing.T) {
	t.Parallel()
	boom := errors.New("register role failed")
	reg := &p43RoleRegistry{failErr: boom}
	if err := RegisterSchema(reg); !errors.Is(err, boom) {
		t.Fatalf("RegisterSchema err = %v, want %v", err, boom)
	}
	if err := New().RegisterSchema(reg); !errors.Is(err, boom) {
		t.Fatalf("Placeholder.RegisterSchema err = %v, want %v", err, boom)
	}
}
