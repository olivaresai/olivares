// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package voice

import (
	"errors"
	"io/fs"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type voiceSchemaFakeRegistry struct {
	descs  []model.EntityDescriptor
	failAt int
}

func (f *voiceSchemaFakeRegistry) Register(d model.EntityDescriptor) error {
	if f.failAt > 0 && len(f.descs)+1 == f.failAt {
		return errors.New("register failed")
	}
	f.descs = append(f.descs, d)
	return nil
}

func (f *voiceSchemaFakeRegistry) Migrations(string, fs.FS) error { return nil }
func (f *voiceSchemaFakeRegistry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}
func (f *voiceSchemaFakeRegistry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }
func (f *voiceSchemaFakeRegistry) RolloutControl(store.RolloutControl) error             { return nil }

func TestVoiceRegisterSchemas(t *testing.T) {
	reg := &voiceSchemaFakeRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() unexpected error: %v", err)
	}
	if len(reg.descs) != 3 {
		t.Fatalf("got %d descriptors, want 3", len(reg.descs))
	}
	wantKinds := []model.Kind{SessionKind, PolicyKind, DecisionKind}
	for i, want := range wantKinds {
		if reg.descs[i].Kind != want {
			t.Fatalf("desc[%d].Kind = %q, want %q", i, reg.descs[i].Kind, want)
		}
	}
	if !reg.descs[2].AppendOnly {
		t.Fatalf("DecisionKind descriptor must be AppendOnly")
	}
	for failAt := 1; failAt <= 3; failAt++ {
		if err := Register(&voiceSchemaFakeRegistry{failAt: failAt}); err == nil {
			t.Fatalf("Register(failAt=%d) expected error, got nil", failAt)
		}
	}
}
