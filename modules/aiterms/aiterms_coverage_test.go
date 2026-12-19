// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package aiterms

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
	failOnCall int
	calls      int
	err        error
}

func (r *b8RecordingRegistry) Register(d model.EntityDescriptor) error {
	r.calls++
	if r.failOnCall > 0 && r.calls == r.failOnCall {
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
	if desc.Name != "olivares.aiterms" || desc.Version != "0.1.0" || desc.APIVersion != sdk.APIVersion || desc.Type != sdk.TypeModule {
		t.Fatalf("Descriptor() = %+v", desc)
	}
	if desc.Title == "" || desc.Description == "" {
		t.Fatalf("Descriptor() missing title or description: %+v", desc)
	}
	if got := m.APINamespace(); got != "aiterms" {
		t.Fatalf("APINamespace() = %q, want %q", got, "aiterms")
	}
	if perms := m.Permissions(); perms != nil {
		t.Fatalf("Permissions() = %v, want nil", perms)
	}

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
	boom := errors.New("register failed")

	cases := []struct {
		name           string
		invoke         func(store.ExtensionRegistry) error
		failOnCall     int
		wantErr        error
		wantRegistered int
	}{
		{
			name:           "package RegisterSchema registers both tables",
			invoke:         RegisterSchema,
			wantRegistered: 2,
		},
		{
			name:           "Placeholder.RegisterSchema registers both tables",
			invoke:         func(reg store.ExtensionRegistry) error { return New().RegisterSchema(reg) },
			wantRegistered: 2,
		},
		{
			name:           "error on policy registration stops before acceptance",
			invoke:         RegisterSchema,
			failOnCall:     1,
			wantErr:        boom,
			wantRegistered: 0,
		},
		{
			name:           "error on acceptance registration propagates",
			invoke:         RegisterSchema,
			failOnCall:     2,
			wantErr:        boom,
			wantRegistered: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reg := &b8RecordingRegistry{failOnCall: tc.failOnCall, err: boom}
			err := tc.invoke(reg)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("error = %v, want %v", err, tc.wantErr)
				}
				if len(reg.registered) != tc.wantRegistered {
					t.Fatalf("registered %d tables before error, want %d", len(reg.registered), tc.wantRegistered)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(reg.registered) != 2 {
				t.Fatalf("registered %d tables, want 2", len(reg.registered))
			}

			policy := reg.registered[0]
			if policy.Kind != PolicyKind || policy.Table != "aiterms_policy" || !policy.AppendOnly || len(policy.Fields) != 5 {
				t.Fatalf("policy descriptor = %+v", policy)
			}

			acc := reg.registered[1]
			if acc.Kind != AcceptanceKind || acc.Table != "aiterms_acceptance" || !acc.AppendOnly || len(acc.Fields) != 4 {
				t.Fatalf("acceptance descriptor = %+v", acc)
			}
			if len(acc.Indexes) != 1 || acc.Indexes[0].Name != "aiterms_acceptance_unique" || !acc.Indexes[0].Unique {
				t.Fatalf("acceptance indexes = %+v", acc.Indexes)
			}
		})
	}
}
