// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func TestAuditConnectionUsesUsesActionTimeIndexAndPagination(t *testing.T) {
	ctx := context.Background()
	day1 := time.Date(2026, 11, 10, 10, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	clk := &tickClock{t: day1}

	st, err := Open(ctx, store.Config{
		Engine: store.EngineSQLite,
		DSN:    filepath.Join(t.TempDir(), "audit-conn.db"),
		Clock:  clk,
	}, func(reg store.ExtensionRegistry) error {
		return reg.Register(model.EntityDescriptor{
			Kind:  custodyRunKind,
			Table: custodyRunTable,
			WorkspaceLineage: model.WorkspaceLineageSpec{
				Column:   custodyRunLineageColumn,
				Encoding: model.WorkspaceLineageID,
				Unset:    model.WorkspaceUnsetHidden,
			},
			Fields: []model.FieldSpec{
				{Name: custodyRunRefColumn, Kind: model.KindText},
				{Name: custodyRunLineageColumn, Kind: model.KindUUID, Nullable: true},
			},
			Indexes: []model.IndexSpec{
				{Name: "sessions_run_ref_uniq", Columns: []string{model.ColTenantID, custodyRunRefColumn}, Unique: true},
			},
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	tenant := provisionTenant(t, st, "acme-conn")
	var wsEng, wsFin model.ID
	if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
		for _, target := range []struct {
			id   *model.ID
			slug string
		}{
			{&wsEng, "eng"},
			{&wsFin, "fin"},
		} {
			ws, err := sc.Workspaces().Create(ctx, model.Workspace{Name: target.slug, Slug: target.slug, Status: model.StatusActive})
			if err != nil {
				return err
			}
			*target.id = ws.ID
		}
		runs, err := sc.Ext(custodyRunKind)
		if err != nil {
			return err
		}
		for _, row := range []struct {
			ref string
			ws  model.ID
		}{
			{"run-old", wsEng},
			{"run-eng-1", wsEng},
			{"run-eng-2", wsEng},
			{"run-fin-1", wsFin},
		} {
			if _, err := runs.Create(ctx, model.Record{
				custodyRunRefColumn:     row.ref,
				custodyRunLineageColumn: row.ws.String(),
			}); err != nil {
				return err
			}
		}
		// Seed 1,500 older audit records before day2.
		for i := 0; i < 1500; i++ {
			draft := model.AuditDraft{
				Actor:      "user:alice",
				ActorKind:  model.ActorUser,
				Action:     "sessions.run.started",
				TargetKind: "sessions.run",
				Meta:       map[string]any{"run_ref": "run-old", "i": i},
			}
			if i%5 == 0 {
				draft.Action = auditConnectionUseAction
				draft.TargetKind = "sessions.connection"
				draft.Meta = map[string]any{"connection": "legacy-db", "run_ref": "run-old"}
			}
			if _, err := sc.Audit().Append(ctx, draft); err != nil {
				return err
			}
			clk.advance(time.Second)
		}
		clk.t = day2
		for _, ev := range []struct {
			runRef, conn string
		}{
			{"run-eng-1", "billing-api"},
			{"run-fin-1", "warehouse-db"},
			{"run-eng-2", "support-crm"},
		} {
			if _, err := sc.Audit().Append(ctx, model.AuditDraft{
				Actor:      "user:alice",
				ActorKind:  model.ActorUser,
				Action:     auditConnectionUseAction,
				TargetKind: "sessions.connection",
				Meta:       map[string]any{"connection": ev.conn, "run_ref": ev.runRef, "secret": "never-returned"},
			}); err != nil {
				return err
			}
			clk.advance(time.Second)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	since := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	until := time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC)

	// Verify SQLite query planner uses the composite (tenant_id, action, occurred_at, seq) index.
	db := st.(*sqlStore).db
	planRows, err := db.QueryContext(ctx,
		`EXPLAIN QUERY PLAN SELECT seq, occurred_at, meta FROM audit_events WHERE tenant_id = ? AND action = ? AND occurred_at >= ? AND occurred_at < ? ORDER BY occurred_at ASC, seq ASC LIMIT ?`,
		tenant.String(), auditConnectionUseAction, model.NewTimestamp(since).String(), model.NewTimestamp(until).String(), 1000)
	if err != nil {
		t.Fatal(err)
	}
	var plans []string
	for planRows.Next() {
		var id, parent, notused int
		var detail string
		if err := planRows.Scan(&id, &parent, &notused, &detail); err != nil {
			planRows.Close()
			t.Fatal(err)
		}
		plans = append(plans, detail)
	}
	planRows.Close()
	joined := strings.Join(plans, "\n")
	if !strings.Contains(joined, "audit_events_action_occurred_idx") || strings.Contains(joined, "SCAN") {
		t.Fatalf("query plan did not seek audit_events_action_occurred_idx:\n%s", joined)
	}

	// Verify paginated ReadConnectionUses returns only the 3 in-window events.
	if err := st.View(ctx, tenant, func(sc store.Scope) error {
		reader := sc.Audit().(store.ConnectionUseReader)
		p1, err := reader.ReadConnectionUses(ctx, store.ConnectionUseQuery{Since: &since, Until: &until, Limit: 2})
		if err != nil {
			return err
		}
		if len(p1.Items) != 2 || !p1.HasMore || p1.NextOccurredAt == nil {
			t.Fatalf("page 1 = %+v, want 2 items with HasMore", p1)
		}
		p2, err := reader.ReadConnectionUses(ctx, store.ConnectionUseQuery{
			Since: &since, Until: &until, AfterOccurredAt: p1.NextOccurredAt, AfterSeq: p1.NextSeq, Limit: 2,
		})
		if err != nil {
			return err
		}
		if len(p2.Items) != 1 || p2.HasMore {
			t.Fatalf("page 2 = %+v, want 1 item and HasMore=false", p2)
		}
		all := append(p1.Items, p2.Items...)
		want := []string{"billing-api", "warehouse-db", "support-crm"}
		for i, item := range all {
			if item.Connection != want[i] {
				t.Fatalf("item[%d] = %+v, want %q", i, item, want[i])
			}
		}

		// Confined scope reads ONLY runs belonging to wsEng.
		confinedScope, err := store.ConfineWorkspace(ctx, sc, wsEng)
		if err != nil {
			return err
		}
		confinedPage, err := confinedScope.Audit().(store.ConnectionUseReader).ReadConnectionUses(ctx, store.ConnectionUseQuery{
			Since: &since, Until: &until, Limit: 10,
		})
		if err != nil {
			return err
		}
		if len(confinedPage.Items) != 2 || confinedPage.Items[0].Connection != "billing-api" || confinedPage.Items[1].Connection != "support-crm" {
			t.Fatalf("confined page = %+v, want only wsEng billing-api and support-crm", confinedPage)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Without sessions.run registered, confined ReadWorkspaceConnectionUses fails closed.
	plain := openSQLiteTest(t, nil)
	plainTenant := provisionTenant(t, plain, "no-runs")
	if err := plain.View(ctx, plainTenant, func(sc store.Scope) error {
		_, err := sc.Audit().(store.WorkspaceConnectionUseReader).ReadWorkspaceConnectionUses(ctx, wsEng, store.ConnectionUseQuery{Limit: 10})
		if !errors.Is(err, store.ErrAuditFilterUnavailable) {
			t.Fatalf("err = %v, want ErrAuditFilterUnavailable", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
