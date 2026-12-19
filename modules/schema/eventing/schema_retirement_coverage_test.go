// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package eventing

import (
	"context"
	"errors"
	"io/fs"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type evFakeRegistry struct {
	descs          []model.EntityDescriptor
	controls       []store.RolloutControl
	migrationNS    string
	migrationFS    fs.FS
	failDescAt     int
	failControlAt  int
	failMigrations bool
}

func (f *evFakeRegistry) Register(d model.EntityDescriptor) error {
	if f.failDescAt > 0 && len(f.descs)+1 == f.failDescAt {
		return errors.New("register failed")
	}
	f.descs = append(f.descs, d)
	return nil
}

func (f *evFakeRegistry) Migrations(namespace string, fsys fs.FS) error {
	if f.failMigrations {
		return errors.New("migrations failed")
	}
	f.migrationNS = namespace
	f.migrationFS = fsys
	return nil
}

func (f *evFakeRegistry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}

func (f *evFakeRegistry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }

func (f *evFakeRegistry) RolloutControl(c store.RolloutControl) error {
	if f.failControlAt > 0 && len(f.controls)+1 == f.failControlAt {
		return errors.New("rollout control failed")
	}
	f.controls = append(f.controls, c)
	return nil
}

func TestEventingRegisterSchemasAndControls(t *testing.T) {
	reg := &evFakeRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() unexpected error: %v", err)
	}
	wantKinds := []model.Kind{
		RevisionKind,
		SubscriptionKind,
		EventKind,
		DeliveryKind,
		CursorKind,
		SubscriptionSinkKind,
		EgressExceptionKind,
		EgressSeedKind,
		WriterAttestKind,
	}
	if len(reg.descs) != len(wantKinds) {
		t.Fatalf("got %d descriptors, want %d", len(reg.descs), len(wantKinds))
	}
	for i, want := range wantKinds {
		if reg.descs[i].Kind != want {
			t.Fatalf("desc[%d].Kind = %q, want %q", i, reg.descs[i].Kind, want)
		}
	}
	if len(reg.controls) != 2 {
		t.Fatalf("got %d rollout controls, want 2", len(reg.controls))
	}
	if reg.migrationNS != Namespace || reg.migrationFS == nil {
		t.Fatalf("migrations = (%q, %v), want (%q, non-nil)", reg.migrationNS, reg.migrationFS, Namespace)
	}

	if err := Register(&evFakeRegistry{failDescAt: 1}); err == nil {
		t.Fatalf("expected descriptor register error")
	}
	if err := Register(&evFakeRegistry{failControlAt: 1}); err == nil {
		t.Fatalf("expected rollout control 1 error")
	}
	if err := Register(&evFakeRegistry{failControlAt: 2}); err == nil {
		t.Fatalf("expected rollout control 2 error")
	}
	if err := Register(&evFakeRegistry{failMigrations: true}); err == nil {
		t.Fatalf("expected migrations error")
	}
}

func TestEventingEgressCompatProjections(t *testing.T) {
	projs := EgressCompatProjections()
	if len(projs) != 2 {
		t.Fatalf("got %d compat projections, want 2", len(projs))
	}
	if projs[0].Kind != EgressSeedKind || !projs[0].AppendOnly {
		t.Fatalf("proj[0] = %+v, want AppendOnly %q", projs[0], EgressSeedKind)
	}
	if projs[1].Kind != EgressExceptionKind || !projs[1].AppendOnly {
		t.Fatalf("proj[1] = %+v, want AppendOnly %q", projs[1], EgressExceptionKind)
	}
}

func TestEventingRolloutControls(t *testing.T) {
	c1 := egressRolloutControl()
	if c1.Key != EgressRolloutControlKey || c1.WitnessTable != SubscriptionTable || c1.LegacyMode != store.RolloutLegacyCompat || c1.FreshMode != store.RolloutEnforced {
		t.Fatalf("unexpected egressRolloutControl: %+v", c1)
	}
	c2 := egressWriterFenceControl()
	if c2.Key != EgressWriterFenceControlKey || c2.WitnessTable != SubscriptionTable || c2.LegacyMode != store.RolloutLegacyCompat || c2.FreshMode != store.RolloutEnforced {
		t.Fatalf("unexpected egressWriterFenceControl: %+v", c2)
	}
}

func TestEventingRetirementMetadataAndNilData(t *testing.T) {
	step := RetirementStep(nil)
	if step.Module() != retirementModule {
		t.Fatalf("Module() = %q, want %q", step.Module(), retirementModule)
	}
	covers := RetirementCovers()
	if len(covers) != 1 || covers[0] != string(SubscriptionKind)+"."+ColSubOwnerActor {
		t.Fatalf("RetirementCovers() = %v", covers)
	}
	covers[0] = "mutated"
	if RetirementCovers()[0] == "mutated" {
		t.Fatalf("RetirementCovers() must return a defensive copy")
	}

	req := auth.RetirementRequest{Tenant: "t1", User: "u1"}
	if _, err := RetirementStep(nil).RetireUser(context.Background(), req); err == nil {
		t.Fatalf("RetireUser with nil func expected error")
	}
	if _, err := RetirementStep(func() api.ModuleData { return nil }).RetireUser(context.Background(), req); err == nil {
		t.Fatalf("RetireUser with nil ModuleData expected error")
	}
}
