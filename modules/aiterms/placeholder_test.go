// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package aiterms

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
	failOn   int // 1-based registration call to fail on; 0 means never
	err      error
}

func (r *recordingRegistry) Register(d model.EntityDescriptor) error {
	if r.failOn > 0 && len(r.entities)+1 == r.failOn {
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
	if desc.Name != "olivares.aiterms" || desc.Version != "0.1.0" || desc.APIVersion != sdk.APIVersion || desc.Type != sdk.TypeModule {
		t.Fatalf("unexpected Descriptor: %+v", desc)
	}
	if desc.Title == "" || desc.Description == "" {
		t.Fatalf("Descriptor missing Title or Description: %+v", desc)
	}
	if got := p.APINamespace(); got != "aiterms" {
		t.Fatalf("APINamespace() = %q, want aiterms", got)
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
	if len(reg.entities) != 2 {
		t.Fatalf("registered %d entities, want 2", len(reg.entities))
	}

	policy := reg.entities[0]
	if policy.Kind != PolicyKind || policy.Table != "aiterms_policy" || !policy.AppendOnly {
		t.Fatalf("unexpected policy descriptor: Kind=%q Table=%q AppendOnly=%v", policy.Kind, policy.Table, policy.AppendOnly)
	}
	policyFields := make(map[string]model.FieldSpec, len(policy.Fields))
	for _, f := range policy.Fields {
		policyFields[f.Name] = f
	}
	for _, name := range []string{"policy_version", "text", "digest", "enabled", "audit_seq"} {
		if _, ok := policyFields[name]; !ok {
			t.Errorf("aiterms_policy missing field %q", name)
		}
	}
	if !policyFields["audit_seq"].Indexed || policyFields["audit_seq"].Kind != model.KindInt {
		t.Errorf("aiterms_policy.audit_seq = %+v, want indexed KindInt", policyFields["audit_seq"])
	}

	acc := reg.entities[1]
	if acc.Kind != AcceptanceKind || acc.Table != "aiterms_acceptance" || !acc.AppendOnly {
		t.Fatalf("unexpected acceptance descriptor: Kind=%q Table=%q AppendOnly=%v", acc.Kind, acc.Table, acc.AppendOnly)
	}
	accFields := make(map[string]model.FieldSpec, len(acc.Fields))
	for _, f := range acc.Fields {
		accFields[f.Name] = f
	}
	for _, name := range []string{"actor", "policy_version", "digest", "audit_seq"} {
		if _, ok := accFields[name]; !ok {
			t.Errorf("aiterms_acceptance missing field %q", name)
		}
	}
	if len(acc.Indexes) != 1 || !acc.Indexes[0].Unique || acc.Indexes[0].Name != "aiterms_acceptance_unique" {
		t.Fatalf("unexpected acceptance indexes: %+v", acc.Indexes)
	}

	// Verify error propagation on both first and second table registration.
	wantErr := errors.New("register failed")
	reg1 := &recordingRegistry{failOn: 1, err: wantErr}
	if err := RegisterSchema(reg1); !errors.Is(err, wantErr) || len(reg1.entities) != 0 {
		t.Fatalf("failOn=1: err=%v entities=%d, want %v and 0", err, len(reg1.entities), wantErr)
	}
	reg2 := &recordingRegistry{failOn: 2, err: wantErr}
	if err := RegisterSchema(reg2); !errors.Is(err, wantErr) || len(reg2.entities) != 1 {
		t.Fatalf("failOn=2: err=%v entities=%d, want %v and 1", err, len(reg2.entities), wantErr)
	}
}
