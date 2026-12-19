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

type p44EventingRegistry struct {
	descriptors []model.EntityDescriptor
	controls    []store.RolloutControl
	migNS       string
	migFS       fs.FS

	failRegAt   int
	failRegErr  error
	failCtrlAt  int
	failCtrlErr error
	failMigErr  error
}

func (r *p44EventingRegistry) Register(d model.EntityDescriptor) error {
	if r.failRegErr != nil && len(r.descriptors) == r.failRegAt {
		return r.failRegErr
	}
	r.descriptors = append(r.descriptors, d)
	return nil
}

func (r *p44EventingRegistry) Migrations(ns string, fsys fs.FS) error {
	if r.failMigErr != nil {
		return r.failMigErr
	}
	r.migNS = ns
	r.migFS = fsys
	return nil
}

func (r *p44EventingRegistry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}

func (r *p44EventingRegistry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }

func (r *p44EventingRegistry) RolloutControl(c store.RolloutControl) error {
	if r.failCtrlErr != nil && len(r.controls) == r.failCtrlAt {
		return r.failCtrlErr
	}
	r.controls = append(r.controls, c)
	return nil
}

func TestRetirementStepMetadataAndCoversP44(t *testing.T) {
	step := RetirementStep(nil)
	if got := step.Module(); got != "eventing" {
		t.Fatalf("Module() = %q, want %q", got, "eventing")
	}

	covers := RetirementCovers()
	want := string(SubscriptionKind) + "." + ColSubOwnerActor
	if len(covers) != 1 || covers[0] != want {
		t.Fatalf("RetirementCovers() = %v, want [%s]", covers, want)
	}

	// Mutating the returned slice must not alter future calls.
	covers[0] = "mutated"
	again := RetirementCovers()
	if len(again) != 1 || again[0] != want {
		t.Fatalf("RetirementCovers() after caller mutation = %v, want [%s]", again, want)
	}
}

func TestRetirementStepNilDataHandleErrorsP44(t *testing.T) {
	ctx := context.Background()
	req := auth.RetirementRequest{Tenant: "tenant-1", User: "user-1"}

	if _, err := RetirementStep(nil).RetireUser(ctx, req); err == nil {
		t.Fatal("expected error when data callback is nil")
	}

	nilProvider := func() api.ModuleData { return nil }
	if _, err := RetirementStep(nilProvider).RetireUser(ctx, req); err == nil {
		t.Fatal("expected error when data callback returns nil handle")
	}
}

func TestRegisterDescriptorsAndControlsP44(t *testing.T) {
	reg := &p44EventingRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	wantKinds := map[model.Kind]bool{
		SubscriptionKind:     true,
		EventKind:            true,
		DeliveryKind:         true,
		CursorKind:           true,
		SubscriptionSinkKind: true,
		EgressExceptionKind:  true,
		EgressSeedKind:       true,
		WriterAttestKind:     true,
		RevisionKind:         true,
	}
	if len(reg.descriptors) != len(wantKinds) {
		t.Fatalf("registered %d descriptors, want %d", len(reg.descriptors), len(wantKinds))
	}
	for _, d := range reg.descriptors {
		if !wantKinds[d.Kind] {
			t.Fatalf("unexpected descriptor kind %q", d.Kind)
		}
		delete(wantKinds, d.Kind)
	}
	if len(wantKinds) != 0 {
		t.Fatalf("missing descriptor kinds: %v", wantKinds)
	}

	if len(reg.controls) != 2 {
		t.Fatalf("registered %d rollout controls, want 2", len(reg.controls))
	}
	if reg.controls[0].Key != EgressRolloutControlKey || reg.controls[1].Key != EgressWriterFenceControlKey {
		t.Fatalf("unexpected rollout control keys: %q, %q", reg.controls[0].Key, reg.controls[1].Key)
	}
	if reg.migNS != Namespace || reg.migFS == nil {
		t.Fatalf("unexpected migrations registration: ns=%q fs=%v", reg.migNS, reg.migFS)
	}
}

func TestRegisterErrorPropagationP44(t *testing.T) {
	regErr := errors.New("descriptor failed")
	if err := Register(&p44EventingRegistry{failRegAt: 2, failRegErr: regErr}); !errors.Is(err, regErr) {
		t.Fatalf("expected descriptor error %v, got %v", regErr, err)
	}

	ctrlErr := errors.New("rollout control failed")
	if err := Register(&p44EventingRegistry{failCtrlAt: 1, failCtrlErr: ctrlErr}); !errors.Is(err, ctrlErr) {
		t.Fatalf("expected rollout control error %v, got %v", ctrlErr, err)
	}

	migErr := errors.New("migrations failed")
	if err := Register(&p44EventingRegistry{failMigErr: migErr}); !errors.Is(err, migErr) {
		t.Fatalf("expected migrations error %v, got %v", migErr, err)
	}
}

func TestMigrationsFSContainsBothEnginesP44(t *testing.T) {
	sub, err := fs.Sub(MigrationsFS, "migrations")
	if err != nil {
		t.Fatalf("fs.Sub(migrations) error = %v", err)
	}
	for _, engine := range []string{"postgres", "sqlite"} {
		entries, err := fs.ReadDir(sub, engine)
		if err != nil {
			t.Fatalf("ReadDir(%s) error = %v", engine, err)
		}
		if len(entries) == 0 {
			t.Fatalf("expected at least one migration file for %s", engine)
		}
		for _, e := range entries {
			if e.IsDir() {
				t.Fatalf("unexpected subdirectory %q in %s migrations", e.Name(), engine)
			}
		}
	}
}
