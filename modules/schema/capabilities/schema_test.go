// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package capabilities

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type recordingRegistry struct {
	descs  []model.EntityDescriptor
	failAt int
	err    error
}

func (r *recordingRegistry) Register(d model.EntityDescriptor) error {
	if r.err != nil && len(r.descs) == r.failAt {
		return r.err
	}
	r.descs = append(r.descs, d)
	return nil
}

func (r *recordingRegistry) Migrations(string, fs.FS) error { return nil }

func (r *recordingRegistry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}

func (r *recordingRegistry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }

func (r *recordingRegistry) RolloutControl(store.RolloutControl) error { return nil }

func TestRegisterDescriptorsAndContracts(t *testing.T) {
	reg := &recordingRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register: %v", err)
	}

	want := []struct {
		kind       model.Kind
		table      string
		appendOnly bool
		uniqCols   []string
	}{
		{ConfigKind, ConfigTable, false, []string{model.ColTenantID, ColServerRef}},
		{RevisionKind, RevisionTable, true, []string{model.ColTenantID, ColServerRef, ColRevision}},
		{WiringKind, WiringTable, false, []string{model.ColTenantID, ColOriginKind, ColOriginRef, ColCapabilityKind, ColCapabilityRef}},
		{HealthKind, HealthTable, false, []string{model.ColTenantID, ColSubjectKind, ColSubjectRef}},
	}

	if len(reg.descs) != len(want) {
		t.Fatalf("registered %d descriptors, want %d", len(reg.descs), len(want))
	}

	for i, w := range want {
		d := reg.descs[i]
		if d.Kind != w.kind || d.Table != w.table {
			t.Errorf("desc[%d] = (%q, %q), want (%q, %q)", i, d.Kind, d.Table, w.kind, w.table)
		}
		if !d.Kind.Valid() || d.Kind.Namespace() != "capabilities" {
			t.Errorf("desc[%d].Kind = %q invalid or wrong namespace", i, d.Kind)
		}
		if len(d.Table) > 40 || !strings.HasPrefix(d.Table, "capabilities_") {
			t.Errorf("desc[%d].Table = %q violates table naming bounds", i, d.Table)
		}
		if d.AppendOnly != w.appendOnly {
			t.Errorf("%s: AppendOnly = %v, want %v", d.Kind, d.AppendOnly, w.appendOnly)
		}
		for _, f := range d.Fields {
			if model.IsReservedColumn(f.Name) {
				t.Errorf("%s declares reserved column %q", d.Kind, f.Name)
			}
			if !f.Kind.Valid() {
				t.Errorf("%s.%s has invalid SQLKind %v", d.Kind, f.Name, f.Kind)
			}
			switch f.Kind {
			case model.KindText, model.KindJSON, model.KindUUID, model.KindBytes:
				if f.Principal == nil {
					t.Errorf("%s.%s (%s) missing Principal declaration", d.Kind, f.Name, f.Kind)
				}
			}
		}
		var gotUniq []string
		for _, idx := range d.Indexes {
			if idx.Unique {
				if len(idx.Columns) == 0 || idx.Columns[0] != model.ColTenantID {
					t.Errorf("%s unique index %q must lead with %s", d.Kind, idx.Name, model.ColTenantID)
				}
				gotUniq = idx.Columns
			}
		}
		if !reflect.DeepEqual(gotUniq, w.uniqCols) {
			t.Errorf("%s unique index columns = %v, want %v", d.Kind, gotUniq, w.uniqCols)
		}
	}
}

func TestRegisterErrorPropagation(t *testing.T) {
	sentinel := errors.New("register failed")
	for failAt := 0; failAt < 4; failAt++ {
		reg := &recordingRegistry{failAt: failAt, err: sentinel}
		err := Register(reg)
		if !errors.Is(err, sentinel) {
			t.Fatalf("failAt=%d: err = %v, want %v", failAt, err, sentinel)
		}
		if len(reg.descs) != failAt {
			t.Fatalf("failAt=%d: registered %d descriptors before failure, want %d", failAt, len(reg.descs), failAt)
		}
	}
}

func TestSQLiteUniqueIndexesTenantIsolationAndAppendOnly(t *testing.T) {
	ctx := context.Background()
	st, err := engine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, Register)
	if err != nil {
		t.Fatalf("engine.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var tenantA, tenantB model.TenantID
	if err := st.System(ctx, func(sys store.SystemScope) error {
		orgA, err := sys.CreateOrg(ctx, model.Org{Name: "Tenant A", Slug: "cap-a", Status: model.StatusActive})
		if err != nil {
			return err
		}
		orgB, err := sys.CreateOrg(ctx, model.Org{Name: "Tenant B", Slug: "cap-b", Status: model.StatusActive})
		if err != nil {
			return err
		}
		tenantA, tenantB = model.TenantID(orgA.ID), model.TenantID(orgB.ID)
		return nil
	}); err != nil {
		t.Fatalf("provision tenants: %v", err)
	}

	ts := model.NewTimestamp(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)).String()

	cases := []struct {
		name       string
		kind       model.Kind
		appendOnly bool
		rec        model.Record
	}{
		{
			name: "mcp_config",
			kind: ConfigKind,
			rec: model.Record{
				ColServerRef: "github-mcp", ColTransport: "streamable_http",
				ColEnabled: true, ColRevision: int64(1),
			},
		},
		{
			name:       "config_revision",
			kind:       RevisionKind,
			appendOnly: true,
			rec: model.Record{
				ColServerRef: "github-mcp", ColRevision: int64(1), ColTransport: "streamable_http",
				ColEnabled: true, ColChangeActor: "user:u1", ColChangeAction: "create", ColChangedAt: ts,
			},
		},
		{
			name: "wiring",
			kind: WiringKind,
			rec: model.Record{
				ColOriginKind: OriginAgent, ColOriginRef: "agent-1",
				ColCapabilityKind: CapMCPServer, ColCapabilityRef: "github-mcp",
				ColFirstSeen: ts, ColLastSeen: ts, ColOccurrence: int64(1),
			},
		},
		{
			name: "health",
			kind: HealthKind,
			rec: model.Record{
				ColSubjectKind: SubjMCPServer, ColSubjectRef: "github-mcp",
				ColStatus: ConnDegraded, ColStatusAt: ts, ColOccurrence: int64(1),
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var created model.Record
			if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
				repo, err := sc.Ext(tc.kind)
				if err != nil {
					return err
				}
				created, err = repo.Create(ctx, tc.rec)
				return err
			}); err != nil {
				t.Fatalf("Create in tenantA: %v", err)
			}

			if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
				repo, err := sc.Ext(tc.kind)
				if err != nil {
					return err
				}
				_, err = repo.Create(ctx, tc.rec)
				return err
			}); !errors.Is(err, store.ErrConflict) {
				t.Fatalf("duplicate Create in tenantA = %v, want ErrConflict", err)
			}

			createdID := model.ID(created.String(model.ColID))
			if err := st.Mutate(ctx, tenantB, func(sc store.Scope) error {
				repo, err := sc.Ext(tc.kind)
				if err != nil {
					return err
				}
				if _, err := repo.Get(ctx, createdID); !errors.Is(err, store.ErrNotFound) {
					t.Errorf("cross-tenant Get = %v, want ErrNotFound", err)
				}
				_, err = repo.Create(ctx, tc.rec)
				return err
			}); err != nil {
				t.Fatalf("same key in tenantB: %v", err)
			}

			if tc.appendOnly {
				if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
					repo, err := sc.Ext(tc.kind)
					if err != nil {
						return err
					}
					_, err = repo.Update(ctx, created)
					return err
				}); !errors.Is(err, store.ErrAppendOnly) {
					t.Errorf("Update append-only = %v, want ErrAppendOnly", err)
				}
				if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
					repo, err := sc.Ext(tc.kind)
					if err != nil {
						return err
					}
					return repo.Delete(ctx, createdID)
				}); !errors.Is(err, store.ErrAppendOnly) {
					t.Errorf("Delete append-only = %v, want ErrAppendOnly", err)
				}
			}
		})
	}
}

func TestSecretRefDTOAndDomainConstants(t *testing.T) {
	ref := SecretRefDTO{Name: "api_key", RefKind: "vault", Ref: "secret/mcp/github", Hint: "...9f1a"}
	raw, err := json.Marshal(ref)
	if err != nil {
		t.Fatalf("json.Marshal(SecretRefDTO): %v", err)
	}
	var got SecretRefDTO
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("json.Unmarshal(SecretRefDTO): %v", err)
	}
	if got != ref {
		t.Fatalf("SecretRefDTO round-trip = %+v, want %+v", got, ref)
	}

	for name, set := range map[string][]string{
		"origins":      {OriginSession, OriginAgent, OriginMCPServer, OriginWorkspace},
		"capabilities": {CapMCPServer, CapTool, CapSkill, CapResource, CapSubagent, CapPlugin, CapOutputStyle, CapHook},
		"subjects":     {SubjMCPServer, SubjSkill, SubjSession},
		"connections":  {ConnConnected, ConnDegraded, ConnDown, ConnUnknown},
	} {
		seen := map[string]bool{}
		for _, v := range set {
			if v == "" || seen[v] {
				t.Errorf("%s has empty or duplicate constant %q", name, v)
			}
			seen[v] = true
		}
	}
}
