// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package knowledge

import (
	"encoding/json"
	"errors"
	"io/fs"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type p48KnowledgeFakeRegistry struct {
	descriptors []model.EntityDescriptor
	failAt      int // 1-based call index to fail on; 0 disables failure
	failErr     error
}

func (f *p48KnowledgeFakeRegistry) Register(d model.EntityDescriptor) error {
	if f.failAt > 0 && len(f.descriptors)+1 == f.failAt {
		return f.failErr
	}
	f.descriptors = append(f.descriptors, d)
	return nil
}

func (f *p48KnowledgeFakeRegistry) Migrations(string, fs.FS) error { return nil }
func (f *p48KnowledgeFakeRegistry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}
func (f *p48KnowledgeFakeRegistry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }
func (f *p48KnowledgeFakeRegistry) RolloutControl(store.RolloutControl) error             { return nil }

func TestRegisterDeclaresAllEighteenEntitiesP48(t *testing.T) {
	reg := &p48KnowledgeFakeRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	want := []struct {
		kind  model.Kind
		table string
	}{
		{BaseKind, BaseTable},
		{DocumentKind, DocumentTable},
		{ChunkKind, ChunkTable},
		{PromptKind, PromptTable},
		{RevisionKind, RevisionTable},
		{MemoryKind, MemoryTable},
		{ScopedMemoryKind, ScopedMemoryTable},
		{CtxPolicyKind, CtxPolicyTable},
		{LineageKind, LineageTable},
		{LabelKind, LabelTable},
		{PIIScanKind, PIIScanTable},
		{DLPRuleKind, DLPRuleTable},
		{DLPEventKind, DLPEventTable},
		{SyncStateKind, SyncStateTable},
		{ExtLabelKind, ExtLabelTable},
		{DataProductKind, DataProductTable},
		{DataContractKind, DataContractTable},
		{DPEventKind, DPEventTable},
		{MemoryProposalKind, MemoryProposalTable},
		{AccessHistoryKind, AccessHistoryTable},
		{GroupClearanceKind, GroupClearanceTable},
	}

	if len(reg.descriptors) != len(want) {
		t.Fatalf("registered %d entities, want %d", len(reg.descriptors), len(want))
	}
	seenKinds := make(map[model.Kind]struct{}, len(want))
	seenTables := make(map[string]struct{}, len(want))
	for i, w := range want {
		got := reg.descriptors[i]
		if got.Kind != w.kind || got.Table != w.table {
			t.Errorf("descriptor[%d] = (%q, %q), want (%q, %q)", i, got.Kind, got.Table, w.kind, w.table)
		}
		if len(got.Table) > 40 {
			t.Errorf("table %q exceeds 40-char cap (len=%d)", got.Table, len(got.Table))
		}
		if _, dup := seenKinds[got.Kind]; dup {
			t.Errorf("duplicate entity kind %q", got.Kind)
		}
		if _, dup := seenTables[got.Table]; dup {
			t.Errorf("duplicate table %q", got.Table)
		}
		seenKinds[got.Kind] = struct{}{}
		seenTables[got.Table] = struct{}{}
	}
}

func TestRegisterFieldPrincipalsAndNoReservedColumnsP48(t *testing.T) {
	reg := &p48KnowledgeFakeRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	for _, d := range reg.descriptors {
		if len(d.Fields) == 0 {
			t.Errorf("descriptor %q declared zero fields", d.Kind)
		}
		seenFields := make(map[string]struct{}, len(d.Fields))
		for _, f := range d.Fields {
			if f.Name == "" {
				t.Errorf("descriptor %q has empty field name", d.Kind)
			}
			if model.IsReservedColumn(f.Name) {
				t.Errorf("descriptor %q declares reserved base column %q", d.Kind, f.Name)
			}
			if _, dup := seenFields[f.Name]; dup {
				t.Errorf("descriptor %q declares duplicate field %q", d.Kind, f.Name)
			}
			seenFields[f.Name] = struct{}{}

			switch f.Kind {
			case model.KindText, model.KindJSON, model.KindBytes, model.KindUUID:
				if f.Principal == nil {
					t.Errorf("descriptor %q field %q (%s) missing Principal declaration", d.Kind, f.Name, f.Kind)
				}
			}
		}
	}
}

func TestRegisterAppendOnlyAndTenantUniqueIndexesP48(t *testing.T) {
	reg := &p48KnowledgeFakeRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	wantAppendOnly := map[model.Kind]bool{
		RevisionKind: true,
		LineageKind:  true,
		PIIScanKind:  true,
		DLPEventKind: true,
		DPEventKind:  true,
	}

	for _, d := range reg.descriptors {
		if d.AppendOnly != wantAppendOnly[d.Kind] {
			t.Errorf("descriptor %q AppendOnly = %v, want %v", d.Kind, d.AppendOnly, wantAppendOnly[d.Kind])
		}
		for _, idx := range d.Indexes {
			if idx.Name == "" || len(idx.Columns) == 0 {
				t.Errorf("descriptor %q has malformed index %+v", d.Kind, idx)
				continue
			}
			if idx.Unique && idx.Columns[0] != model.ColTenantID {
				t.Errorf("descriptor %q unique index %q must lead with %q, got %v", d.Kind, idx.Name, model.ColTenantID, idx.Columns)
			}
		}
	}
}

func TestRegisterPropagatesErrorAndStopsEarlyP48(t *testing.T) {
	sentinel := errors.New("registry rejected descriptor")
	for _, failAt := range []int{1, 9, 18} {
		reg := &p48KnowledgeFakeRegistry{failAt: failAt, failErr: sentinel}
		err := Register(reg)
		if !errors.Is(err, sentinel) {
			t.Fatalf("failAt=%d: err = %v, want sentinel", failAt, err)
		}
		if len(reg.descriptors) != failAt-1 {
			t.Fatalf("failAt=%d: registered %d descriptors before stopping, want %d", failAt, len(reg.descriptors), failAt-1)
		}
	}
}

func TestHoldRefAndContextPolicyContractsAndConcurrentRegisterP48(t *testing.T) {
	ref := HoldRef{ID: "hold-1", MatterRef: "matter-9", ScopeKind: "session"}
	raw, err := json.Marshal(ref)
	if err != nil {
		t.Fatalf("marshal HoldRef: %v", err)
	}
	var decoded HoldRef
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal HoldRef: %v", err)
	}
	if decoded != ref {
		t.Fatalf("HoldRef round-trip = %+v, want %+v", decoded, ref)
	}

	q := HoldQuery{SubjectKind: "user", SubjectRef: "u-1", DataClass: "memory"}
	v := HoldVerdict{Held: true, Holds: []HoldRef{ref}}
	if !v.Held || len(v.Holds) != 1 || q.DataClass != "memory" {
		t.Fatalf("unexpected HoldQuery/HoldVerdict state: %+v %+v", q, v)
	}

	cpq := ContextPolicyQuery{SessionRef: "s-1", AgentRef: "a-1", KBRef: "kb-1", WorkspaceRef: "ws-1", Model: "m-1"}
	ep := EffectivePolicy{Deny: true, DenyReason: "restricted", MaxContextTokens: 4096, Strategy: "truncate", RedactionRequired: true, ExcludedSources: []string{"ext"}, WinningScope: "workspace"}
	if cpq.WorkspaceRef != "ws-1" || !ep.Deny || ep.MaxContextTokens != 4096 {
		t.Fatalf("unexpected ContextPolicy types: %+v %+v", cpq, ep)
	}

	const workers = 6
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			reg := &p48KnowledgeFakeRegistry{}
			if err := Register(reg); err != nil {
				t.Errorf("concurrent Register() error = %v", err)
			}
			if len(reg.descriptors) != 21 {
				t.Errorf("concurrent Register() registered %d descriptors, want 21", len(reg.descriptors))
			}
		}()
	}
	wg.Wait()
}
