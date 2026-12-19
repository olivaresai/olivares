// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agentroles

import (
	"context"
	"errors"
	"io/fs"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/sdk"
)

type recordingRegistry struct {
	entities []model.EntityDescriptor
	err      error
}

func (r *recordingRegistry) Register(d model.EntityDescriptor) error {
	if r.err != nil {
		return r.err
	}
	r.entities = append(r.entities, d)
	return nil
}

func (*recordingRegistry) Migrations(string, fs.FS) error { return nil }
func (*recordingRegistry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}
func (*recordingRegistry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }
func (*recordingRegistry) RolloutControl(store.RolloutControl) error             { return nil }

func TestPlaceholderMetadataAndLifecycle(t *testing.T) {
	p := New()
	if p == nil {
		t.Fatal("New() returned nil")
	}

	desc := p.Descriptor()
	if desc.Name != "olivares.agentroles" || desc.Version != "0.1.0" || desc.APIVersion != sdk.APIVersion || desc.Type != sdk.TypeModule {
		t.Fatalf("unexpected Descriptor: %+v", desc)
	}
	if desc.Title == "" || desc.Description == "" {
		t.Fatalf("Descriptor missing Title or Description: %+v", desc)
	}
	if got := p.APINamespace(); got != "agentroles" {
		t.Fatalf("APINamespace() = %q, want agentroles", got)
	}
	if perms := p.Permissions(); perms != nil {
		t.Fatalf("Permissions() = %v, want nil (Community edition slot exposes no permissions)", perms)
	}
	p.APIRoutes(nil)

	ctx := context.Background()
	if err := p.Init(ctx, nil); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := p.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := p.Stop(ctx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
}

func TestPlaceholderRegisterSchema(t *testing.T) {
	p := New()
	reg := &recordingRegistry{}
	if err := p.RegisterSchema(reg); err != nil {
		t.Fatalf("RegisterSchema: %v", err)
	}
	if len(reg.entities) != 1 {
		t.Fatalf("registered %d entities, want 1", len(reg.entities))
	}
	ent := reg.entities[0]
	if ent.Kind != RoleKind || ent.Table != "agentroles_role" {
		t.Fatalf("entity = {Kind:%q Table:%q}, want {Kind:%q Table:%q}", ent.Kind, ent.Table, RoleKind, "agentroles_role")
	}
	if ent.AppendOnly {
		t.Fatal("agentroles_role must not be AppendOnly")
	}

	fields := make(map[string]model.FieldSpec, len(ent.Fields))
	for _, f := range ent.Fields {
		fields[f.Name] = f
	}
	for _, name := range []string{"name", "role_kind", "prompt", "state", "forge_binding", "provider_profile", "accountable", "audit_seq"} {
		if _, ok := fields[name]; !ok {
			t.Errorf("missing expected field %q", name)
		}
	}
	if !fields["provider_profile"].Nullable {
		t.Error("provider_profile should be nullable")
	}
	if !fields["audit_seq"].Indexed || fields["audit_seq"].Kind != model.KindInt {
		t.Errorf("audit_seq = %+v, want indexed KindInt", fields["audit_seq"])
	}

	if len(ent.Indexes) != 2 {
		t.Fatalf("got %d indexes, want 2", len(ent.Indexes))
	}
	for _, idx := range ent.Indexes {
		if !idx.Unique {
			t.Errorf("index %q must be unique", idx.Name)
		}
	}

	wantErr := errors.New("registry failure")
	if err := RegisterSchema(&recordingRegistry{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("RegisterSchema error = %v, want %v", err, wantErr)
	}
}
