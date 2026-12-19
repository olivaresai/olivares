// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package notify

import (
	"encoding/json"
	"errors"
	"io/fs"
	"reflect"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type p47NotifyRegistry struct {
	descriptors []model.EntityDescriptor
	failAt      int
	failErr     error
}

func (r *p47NotifyRegistry) Register(d model.EntityDescriptor) error {
	if r.failAt > 0 && len(r.descriptors)+1 == r.failAt {
		return r.failErr
	}
	r.descriptors = append(r.descriptors, d)
	return nil
}

func (r *p47NotifyRegistry) Migrations(string, fs.FS) error { return nil }
func (r *p47NotifyRegistry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}
func (r *p47NotifyRegistry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }
func (r *p47NotifyRegistry) RolloutControl(store.RolloutControl) error             { return nil }

func TestRegisterDeclaresNotifyEntitiesAndAppendOnlyFlagsP47(t *testing.T) {
	reg := &p47NotifyRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() error: %v", err)
	}
	if len(reg.descriptors) != 4 {
		t.Fatalf("len(descriptors) = %d, want 4", len(reg.descriptors))
	}

	want := []struct {
		kind       model.Kind
		table      string
		appendOnly bool
	}{
		{RouteRevisionKind, RouteRevisionTable, true},
		{RouteKind, RouteTable, false},
		{DeliveryKind, DeliveryTable, true},
		{OutboxKind, OutboxTable, false},
	}

	for i, w := range want {
		got := reg.descriptors[i]
		if got.Kind != w.kind || got.Table != w.table || got.AppendOnly != w.appendOnly {
			t.Fatalf("descriptor[%d] = (%q, %q, appendOnly=%v), want (%q, %q, appendOnly=%v)",
				i, got.Kind, got.Table, got.AppendOnly, w.kind, w.table, w.appendOnly)
		}
		if !got.Kind.Valid() || got.Kind.Namespace() != "notify" {
			t.Fatalf("descriptor[%d] kind %q invalid or wrong namespace", i, got.Kind)
		}
		if len(got.Table) > 40 {
			t.Fatalf("descriptor[%d] table %q exceeds 40-char cap", i, got.Table)
		}
	}
}

func TestRouteRevisionDescriptorFieldsAndImmutabilityP47(t *testing.T) {
	desc := RouteRevisionDescriptor()
	if desc.Kind != RouteRevisionKind || desc.Table != RouteRevisionTable {
		t.Fatalf("RouteRevisionDescriptor() = (%q, %q), want (%q, %q)", desc.Kind, desc.Table, RouteRevisionKind, RouteRevisionTable)
	}
	if !desc.AppendOnly {
		t.Fatal("RouteRevisionDescriptor() must be AppendOnly")
	}

	wantCols := []string{ColRevSubject, ColRevOp, ColRevSnapshot, ColRevActor, ColRevActorK}
	if len(desc.Fields) != len(wantCols) {
		t.Fatalf("len(Fields) = %d, want %d", len(desc.Fields), len(wantCols))
	}
	for i, col := range wantCols {
		if desc.Fields[i].Name != col {
			t.Fatalf("field[%d].Name = %q, want %q", i, desc.Fields[i].Name, col)
		}
	}
	if !desc.Fields[0].Indexed {
		t.Fatalf("field %q must be indexed", ColRevSubject)
	}
}

func TestRouteDTOJSONRoundTripAndOmitemptyP47(t *testing.T) {
	in := RouteDTO{
		ID:                    "route-1",
		Name:                  "pager-critical",
		Enabled:               true,
		MatchTypes:            []string{"finding.reported"},
		MatchKinds:            []string{"security_*"},
		MinSeverity:           "high",
		MatchSources:          []string{"health"},
		MatchSubjectKinds:     []string{"agent"},
		Destination:           "ops-webhook",
		DedupWindowSeconds:    300,
		ThrottleWindowSeconds: 60,
		Priority:              10,
		OwnerActor:            "user:u1",
		CreatedAt:             "2026-12-15T00:00:00Z",
	}

	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("json.Marshal(RouteDTO) error: %v", err)
	}
	var out RouteDTO
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("json.Unmarshal(RouteDTO) error: %v", err)
	}
	if !reflect.DeepEqual(out, in) {
		t.Fatalf("round-trip mismatch:\ngot  %+v\nwant %+v", out, in)
	}

	minimalRaw, err := json.Marshal(RouteDTO{ID: "r2", Name: "default", Destination: "slack"})
	if err != nil {
		t.Fatalf("json.Marshal minimal error: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(minimalRaw, &m); err != nil {
		t.Fatalf("unmarshal minimal map: %v", err)
	}
	for _, omitted := range []string{"min_severity", "owner_actor", "created_at"} {
		if _, exists := m[omitted]; exists {
			t.Fatalf("expected optional field %q to be omitted when empty", omitted)
		}
	}
}

func TestNotifyColumnsAvoidReservedBaseColumnsAndOutboxStatusesUniqueP47(t *testing.T) {
	reg := &p47NotifyRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() error: %v", err)
	}

	for _, d := range reg.descriptors {
		seen := make(map[string]bool, len(d.Fields))
		for _, f := range d.Fields {
			if model.IsReservedColumn(f.Name) {
				t.Fatalf("descriptor %q uses reserved column %q", d.Kind, f.Name)
			}
			if seen[f.Name] {
				t.Fatalf("descriptor %q duplicates column %q", d.Kind, f.Name)
			}
			seen[f.Name] = true
		}
		for _, idx := range d.Indexes {
			if idx.Unique && (len(idx.Columns) < 2 || idx.Columns[0] != model.ColTenantID) {
				t.Fatalf("descriptor %q unique index %q must lead with %q", d.Kind, idx.Name, model.ColTenantID)
			}
		}
	}

	statuses := []string{ObStatusQueued, ObStatusDelivering, ObStatusDelivered, ObStatusDead}
	seenStatus := make(map[string]bool, len(statuses))
	for _, st := range statuses {
		if st == "" || seenStatus[st] {
			t.Fatalf("invalid or duplicate outbox status %q", st)
		}
		seenStatus[st] = true
	}
}

func TestRegisterPropagatesRegistryErrorAtEveryStepP47(t *testing.T) {
	sentinel := errors.New("p47 notify register failure")
	for step := 1; step <= 4; step++ {
		reg := &p47NotifyRegistry{failAt: step, failErr: sentinel}
		err := Register(reg)
		if !errors.Is(err, sentinel) {
			t.Fatalf("step %d: Register() error = %v, want %v", step, err, sentinel)
		}
		if len(reg.descriptors) != step-1 {
			t.Fatalf("step %d: registered %d descriptors before failing, want %d", step, len(reg.descriptors), step-1)
		}
	}
}
