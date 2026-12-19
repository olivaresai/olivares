// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package siemforward

import (
	"errors"
	"io/fs"
	"slices"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type p50FakeRegistry struct {
	mu          sync.Mutex
	descriptors []model.EntityDescriptor
	seenKinds   map[model.Kind]bool
	rejectDup   bool
	registerErr error

	migrationsCalls int
	invariantsCalls int
	initCalls       int
	rolloutCalls    int
}

var _ store.ExtensionRegistry = (*p50FakeRegistry)(nil)

func (r *p50FakeRegistry) Register(d model.EntityDescriptor) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.registerErr != nil {
		return r.registerErr
	}
	if r.rejectDup {
		if r.seenKinds == nil {
			r.seenKinds = make(map[model.Kind]bool)
		}
		if r.seenKinds[d.Kind] {
			return errors.New("duplicate entity kind")
		}
		r.seenKinds[d.Kind] = true
	}
	r.descriptors = append(r.descriptors, d)
	return nil
}

func (r *p50FakeRegistry) Migrations(string, fs.FS) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.migrationsCalls++
	return nil
}

func (r *p50FakeRegistry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.invariantsCalls++
	return nil
}

func (r *p50FakeRegistry) WorkspaceInitializer(store.WorkspaceInitializer) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.initCalls++
	return nil
}

func (r *p50FakeRegistry) RolloutControl(store.RolloutControl) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rolloutCalls++
	return nil
}

func TestRegisterDeclaresCursorDescriptorP50(t *testing.T) {
	reg := &p50FakeRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register returned unexpected error: %v", err)
	}
	if len(reg.descriptors) != 1 {
		t.Fatalf("expected 1 descriptor, got %d", len(reg.descriptors))
	}
	desc := reg.descriptors[0]
	if desc.Kind != CursorKind {
		t.Errorf("Kind = %q, want %q", desc.Kind, CursorKind)
	}
	if desc.Table != CursorTable {
		t.Errorf("Table = %q, want %q", desc.Table, CursorTable)
	}
	if len(desc.Fields) != 1 {
		t.Fatalf("expected 1 field, got %d", len(desc.Fields))
	}
	if desc.Fields[0].Name != ColLastForwarded || desc.Fields[0].Kind != model.KindInt {
		t.Errorf("Field[0] = %+v, want {Name:%q Kind:%v}", desc.Fields[0], ColLastForwarded, model.KindInt)
	}
	if len(desc.Indexes) != 1 {
		t.Fatalf("expected 1 index, got %d", len(desc.Indexes))
	}
	idx := desc.Indexes[0]
	if idx.Name != "siemforward_cursor_uniq" {
		t.Errorf("Index.Name = %q, want %q", idx.Name, "siemforward_cursor_uniq")
	}
	if !idx.Unique {
		t.Errorf("Index.Unique = false, want true")
	}
	if !slices.Equal(idx.Columns, []string{model.ColTenantID}) {
		t.Errorf("Index.Columns = %v, want [%q]", idx.Columns, model.ColTenantID)
	}
}

func TestRegisterDoesNotInvokeOtherRegistryHooksP50(t *testing.T) {
	reg := &p50FakeRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if reg.migrationsCalls != 0 {
		t.Errorf("unexpected Migrations calls: %d", reg.migrationsCalls)
	}
	if reg.invariantsCalls != 0 {
		t.Errorf("unexpected SchemaInvariants calls: %d", reg.invariantsCalls)
	}
	if reg.initCalls != 0 {
		t.Errorf("unexpected WorkspaceInitializer calls: %d", reg.initCalls)
	}
	if reg.rolloutCalls != 0 {
		t.Errorf("unexpected RolloutControl calls: %d", reg.rolloutCalls)
	}
}

func TestRegisterPropagatesRegistryErrorP50(t *testing.T) {
	wantErr := errors.New("p50 registry closed")
	reg := &p50FakeRegistry{registerErr: wantErr}
	err := Register(reg)
	if !errors.Is(err, wantErr) {
		t.Fatalf("Register error = %v, want %v", err, wantErr)
	}
	if len(reg.descriptors) != 0 {
		t.Fatalf("expected 0 recorded descriptors on error, got %d", len(reg.descriptors))
	}
}

func TestRegisterDuplicateRejectedByRegistryP50(t *testing.T) {
	reg := &p50FakeRegistry{rejectDup: true}
	if err := Register(reg); err != nil {
		t.Fatalf("first Register failed: %v", err)
	}
	if err := Register(reg); err == nil {
		t.Fatal("second Register succeeded, want duplicate error")
	}
	if len(reg.descriptors) != 1 {
		t.Fatalf("expected 1 descriptor after duplicate rejection, got %d", len(reg.descriptors))
	}
}

func TestRegisterConcurrentIsolatedRegistriesP50(t *testing.T) {
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			reg := &p50FakeRegistry{rejectDup: true}
			if err := Register(reg); err != nil {
				errs <- err
				return
			}
			if len(reg.descriptors) != 1 || reg.descriptors[0].Kind != CursorKind || reg.descriptors[0].Table != CursorTable {
				errs <- errors.New("unexpected descriptor shape in concurrent registration")
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent Register failed: %v", err)
	}
}
