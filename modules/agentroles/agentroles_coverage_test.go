// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agentroles

import (
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/sdk"
)

type b8RecordingRegistry struct {
	store.ExtensionRegistry
	registered []model.EntityDescriptor
	err        error
}

func (r *b8RecordingRegistry) Register(d model.EntityDescriptor) error {
	if r.err != nil {
		return r.err
	}
	r.registered = append(r.registered, d)
	return nil
}

func TestPlaceholderMetadataAndLifecycleB8(t *testing.T) {
	m := New()
	if m == nil {
		t.Fatal("New() returned nil")
	}

	desc := m.Descriptor()
	if desc.Name != "olivares.agentroles" || desc.Version != "0.1.0" || desc.APIVersion != sdk.APIVersion || desc.Type != sdk.TypeModule {
		t.Fatalf("Descriptor() = %+v", desc)
	}
	if desc.Title == "" || desc.Description == "" {
		t.Fatalf("Descriptor() missing title or description: %+v", desc)
	}
	if got := m.APINamespace(); got != "agentroles" {
		t.Fatalf("APINamespace() = %q, want %q", got, "agentroles")
	}
	if perms := m.Permissions(); perms != nil {
		t.Fatalf("Permissions() = %v, want nil", perms)
	}

	// APIRoutes must register nothing; nil registrar verifies no calls are made.
	m.APIRoutes(nil)

	ctx := t.Context()
	if err := m.Init(ctx, nil); err != nil {
		t.Fatalf("Init() error = %v", err)
	}
	if err := m.Start(ctx); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if err := m.Stop(ctx); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
}

func TestRegisterSchema(t *testing.T) {
	boom := errors.New("registry failure")

	cases := []struct {
		name      string
		invoke    func(store.ExtensionRegistry) error
		regErr    error
		wantErrIs error
	}{
		{
			name:   "package RegisterSchema succeeds",
			invoke: RegisterSchema,
		},
		{
			name:   "Placeholder.RegisterSchema succeeds",
			invoke: func(reg store.ExtensionRegistry) error { return New().RegisterSchema(reg) },
		},
		{
			name:      "package RegisterSchema propagates error",
			invoke:    RegisterSchema,
			regErr:    boom,
			wantErrIs: boom,
		},
		{
			name:      "Placeholder.RegisterSchema propagates error",
			invoke:    func(reg store.ExtensionRegistry) error { return New().RegisterSchema(reg) },
			regErr:    boom,
			wantErrIs: boom,
		},
	}

	wantFields := map[string]model.SQLKind{
		"name":             model.KindText,
		"role_kind":        model.KindText,
		"prompt":           model.KindText,
		"state":            model.KindText,
		"forge_binding":    model.KindText,
		"provider_profile": model.KindText,
		"accountable":      model.KindText,
		"audit_seq":        model.KindInt,
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reg := &b8RecordingRegistry{err: tc.regErr}
			err := tc.invoke(reg)
			if tc.wantErrIs != nil {
				if !errors.Is(err, tc.wantErrIs) {
					t.Fatalf("error = %v, want %v", err, tc.wantErrIs)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(reg.registered) != 1 {
				t.Fatalf("registered %d entities, want 1", len(reg.registered))
			}
			ed := reg.registered[0]
			if ed.Kind != RoleKind || ed.Table != "agentroles_role" {
				t.Fatalf("entity = (%q, %q), want (%q, %q)", ed.Kind, ed.Table, RoleKind, "agentroles_role")
			}
			if len(ed.Fields) != len(wantFields) {
				t.Fatalf("field count = %d, want %d", len(ed.Fields), len(wantFields))
			}
			for _, f := range ed.Fields {
				wantKind, ok := wantFields[f.Name]
				if !ok {
					t.Fatalf("unexpected field %q", f.Name)
				}
				if f.Kind != wantKind {
					t.Fatalf("field %q kind = %v, want %v", f.Name, f.Kind, wantKind)
				}
				if f.Name == "provider_profile" && !f.Nullable {
					t.Fatal("provider_profile should be nullable")
				}
				if f.Name == "audit_seq" && !f.Indexed {
					t.Fatal("audit_seq should be indexed")
				}
			}
			if len(ed.Indexes) != 2 {
				t.Fatalf("index count = %d, want 2", len(ed.Indexes))
			}
			for _, idx := range ed.Indexes {
				if !idx.Unique {
					t.Fatalf("index %q should be unique", idx.Name)
				}
			}
		})
	}
}
