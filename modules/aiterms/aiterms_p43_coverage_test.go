// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package aiterms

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

type p43ExtensionRegistry struct {
	entities  []model.EntityDescriptor
	failAt    int
	failErr   error
	callCount int
}

var _ store.ExtensionRegistry = (*p43ExtensionRegistry)(nil)

func (r *p43ExtensionRegistry) Register(d model.EntityDescriptor) error {
	r.callCount++
	if r.failAt > 0 && r.callCount == r.failAt {
		return r.failErr
	}
	r.entities = append(r.entities, d)
	return nil
}

func (*p43ExtensionRegistry) Migrations(string, fs.FS) error { return nil }
func (*p43ExtensionRegistry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}
func (*p43ExtensionRegistry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }
func (*p43ExtensionRegistry) RolloutControl(store.RolloutControl) error             { return nil }

func TestPlaceholderDescriptorAndMetadataP43(t *testing.T) {
	t.Parallel()
	m := New()
	desc := m.Descriptor()
	if desc.Name != "olivares.aiterms" {
		t.Fatalf("Descriptor().Name = %q, want olivares.aiterms", desc.Name)
	}
	if desc.Version != "0.1.0" || desc.APIVersion != sdk.APIVersion || desc.Type != sdk.TypeModule {
		t.Fatalf("unexpected Descriptor metadata: %+v", desc)
	}
	if desc.Title == "" || desc.Description == "" {
		t.Fatalf("expected non-empty Title and Description: %+v", desc)
	}
	if ns := m.APINamespace(); ns != "aiterms" {
		t.Fatalf("APINamespace() = %q, want aiterms", ns)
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

func TestRegisterSchemaEntitiesAndFieldsP43(t *testing.T) {
	t.Parallel()
	reg := &p43ExtensionRegistry{}
	if err := New().RegisterSchema(reg); err != nil {
		t.Fatalf("RegisterSchema: %v", err)
	}
	if len(reg.entities) != 2 {
		t.Fatalf("registered %d entities, want 2", len(reg.entities))
	}

	policy := reg.entities[0]
	if policy.Kind != PolicyKind || policy.Table != "aiterms_policy" || !policy.AppendOnly {
		t.Fatalf("unexpected policy entity: %+v", policy)
	}
	wantPolicyFields := []string{"policy_version", "text", "digest", "enabled", "audit_seq"}
	gotPolicyFields := make([]string, len(policy.Fields))
	for i, f := range policy.Fields {
		gotPolicyFields[i] = f.Name
		if f.Name == "audit_seq" && (!f.Indexed || f.Kind != model.KindInt) {
			t.Fatalf("policy audit_seq field mismatch: %+v", f)
		}
	}
	if !reflect.DeepEqual(gotPolicyFields, wantPolicyFields) {
		t.Fatalf("policy fields = %v, want %v", gotPolicyFields, wantPolicyFields)
	}

	acc := reg.entities[1]
	if acc.Kind != AcceptanceKind || acc.Table != "aiterms_acceptance" || !acc.AppendOnly {
		t.Fatalf("unexpected acceptance entity: %+v", acc)
	}
	if len(acc.Fields) != 4 {
		t.Fatalf("acceptance field count = %d, want 4", len(acc.Fields))
	}
}

func TestRegisterSchemaAcceptanceUniqueIndexP43(t *testing.T) {
	t.Parallel()
	reg := &p43ExtensionRegistry{}
	if err := RegisterSchema(reg); err != nil {
		t.Fatalf("RegisterSchema: %v", err)
	}
	acc := reg.entities[1]
	if len(acc.Indexes) != 1 {
		t.Fatalf("acceptance indexes count = %d, want 1", len(acc.Indexes))
	}
	idx := acc.Indexes[0]
	wantCols := []string{model.ColTenantID, "actor", "policy_version"}
	if idx.Name != "aiterms_acceptance_unique" || !idx.Unique || !reflect.DeepEqual(idx.Columns, wantCols) {
		t.Fatalf("unexpected acceptance unique index: %+v", idx)
	}
}

func TestRegisterSchemaErrorPropagationP43(t *testing.T) {
	t.Parallel()
	firstErr := errors.New("policy register failed")
	reg1 := &p43ExtensionRegistry{failAt: 1, failErr: firstErr}
	if err := RegisterSchema(reg1); !errors.Is(err, firstErr) {
		t.Fatalf("first error = %v, want %v", err, firstErr)
	}
	if reg1.callCount != 1 {
		t.Fatalf("expected registration to stop after first failure, got %d calls", reg1.callCount)
	}

	secondErr := errors.New("acceptance register failed")
	reg2 := &p43ExtensionRegistry{failAt: 2, failErr: secondErr}
	if err := New().RegisterSchema(reg2); !errors.Is(err, secondErr) {
		t.Fatalf("second error = %v, want %v", err, secondErr)
	}
	if len(reg2.entities) != 1 {
		t.Fatalf("expected 1 registered entity before second failure, got %d", len(reg2.entities))
	}
}
