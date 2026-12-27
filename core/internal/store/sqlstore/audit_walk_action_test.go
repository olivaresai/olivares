// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// TestWalkActionReadsOneActionOfOneLedger: WalkAction gives what the full canonical walk
// gives for that exact action, metadata included, and nothing of another action, also one
// that starts with the same words, or of another tenant.
func TestWalkActionReadsOneActionOfOneLedger(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	t.Run("sqlite", func(t *testing.T) {
		clk := &tickClock{t: start}
		st, err := Open(context.Background(), store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Clock: clk}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		tenant := walkActionSuite(t, st, clk)

		// Every start reads the key transitions this way, on a ledger of any length.
		rows, err := st.(*sqlStore).db.QueryContext(context.Background(),
			"EXPLAIN QUERY PLAN SELECT "+columnList(auditColumns)+" FROM audit_events WHERE tenant_id = ? AND action = ? ORDER BY occurred_at ASC, seq ASC",
			tenant.String(), "deploy.started")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		var plan []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, detail)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if joined := strings.Join(plan, "\n"); !strings.Contains(joined, "audit_events_action_occurred_idx") ||
			strings.Contains(joined, "SCAN") || strings.Contains(joined, "TEMP B-TREE") {
			t.Fatalf("the read of one action does not seek its index:\n%s", joined)
		}
	})
	t.Run("postgres", func(t *testing.T) {
		clk := &tickClock{t: start}
		pg := isolatedPG(t)
		st, err := Open(context.Background(), store.Config{
			Engine: store.EnginePostgres, DSN: pg.App, OwnerDSN: pg.Owner, AdminDSN: pg.Admin, Clock: clk,
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		walkActionSuite(t, st, clk)
	})
}

func walkActionSuite(t *testing.T, st store.Store, clk *tickClock) model.TenantID {
	t.Helper()
	ctx := context.Background()
	tenant, other := provisionTenant(t, st, "walk-action"), provisionTenant(t, st, "walk-other")
	for _, owner := range []model.TenantID{tenant, other} {
		if err := st.Mutate(ctx, owner, func(sc store.Scope) error {
			for i, action := range []string{"deploy.started", "deploy.started.again", "deploy", "deploy.started", "deploy.started"} {
				if _, err := sc.Audit().Append(ctx, model.AuditDraft{
					Actor: "user:alice", ActorKind: model.ActorUser, Action: action, TargetKind: "core.session",
					Meta: map[string]any{"z": i, "a": owner.String(), "nested": map[string]any{"b": "<&>", "a": 1}},
				}); err != nil {
					return err
				}
				clk.advance(time.Second)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}

	type entry struct {
		Event model.AuditEvent
		Meta  string
	}
	stop := errors.New("stop here")
	if err := st.View(ctx, tenant, func(sc store.Scope) error {
		var want, got []entry
		if err := sc.Audit().(store.CanonicalWalker).WalkCanonical(ctx, 1, func(ev model.AuditEvent, meta string, _ []byte) error {
			if ev.Action == "deploy.started" {
				want = append(want, entry{ev, meta})
			}
			return nil
		}); err != nil {
			return err
		}
		walker := sc.Audit().(store.ActionWalker)
		if err := walker.WalkAction(ctx, "deploy.started", func(ev model.AuditEvent, meta string) error {
			got = append(got, entry{ev, meta})
			return nil
		}); err != nil {
			return err
		}
		if len(want) != 3 || !reflect.DeepEqual(got, want) {
			t.Errorf("WalkAction = %+v\nwant the 3 of the full walk: %+v", got, want)
		}
		seen := 0
		if err := walker.WalkAction(ctx, "deploy.started", func(model.AuditEvent, string) error { seen++; return stop }); !errors.Is(err, stop) || seen != 1 {
			t.Errorf("a walk its caller stops = %v after %d entries, want that error after 1", err, seen)
		}
		return walker.WalkAction(ctx, "deploy.finished", func(ev model.AuditEvent, _ string) error {
			t.Errorf("an action this ledger never recorded gives entry %d (%s)", ev.Seq, ev.Action)
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	return tenant
}
