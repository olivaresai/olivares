// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"database/sql"
	"slices"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A refusal adds one to its point's tally of the day for the organization the refused call
// named; another point, another organization, no organization and another day keep their
// own; and a flood of refusals adds to a number, never to the rows: a day holds at most one
// row per point and organization. On both engines.
func TestRefusalTallyCountsPerPointAndDayAndStaysBounded(t *testing.T) {
	for _, engine := range store.SupportedEngines() {
		t.Run(string(engine), func(t *testing.T) {
			ctx := context.Background()
			s, _, _, tenants := f2aFreshTarget(t, engine)
			orgA, orgB := tenants[0], tenants[1]
			lastMinute := time.Date(2026, 11, 18, 23, 59, 30, 0, time.UTC)
			nextDay := lastMinute.Add(time.Minute)
			count := func(point string, org model.TenantID, at time.Time, n int) {
				t.Helper()
				for i := 0; i < n; i++ {
					if err := s.AuthMutate(ctx, func(as store.AuthScope) error {
						return as.CountRefusal(ctx, point, org, model.NewTimestamp(at))
					}); err != nil {
						t.Fatal(err)
					}
				}
			}
			count("inference_proxy", orgA, lastMinute, 1000)
			count("inference_proxy", orgB, lastMinute, 5)
			count("inference_proxy", "", lastMinute, 7)
			count("a2a_gate", orgA, lastMinute, 3)
			count("inference_proxy", orgA, nextDay, 2)

			read := func(day time.Time) map[string]int64 {
				t.Helper()
				out := map[string]int64{}
				var rows int
				if err := s.AuthView(ctx, func(as store.AuthScope) error {
					tallies, err := as.RefusalTallies(ctx, model.RefusalDay(day))
					rows = len(tallies)
					for _, tally := range tallies {
						out[tally.Point+"/"+tally.Organization.String()] = tally.Refusals
					}
					return err
				}); err != nil {
					t.Fatal(err)
				}
				if rows != len(out) {
					t.Fatalf("%s holds %d rows for %d points and organizations", model.RefusalDay(day), rows, len(out))
				}
				return out
			}
			got := read(lastMinute)
			if got["inference_proxy/"+orgA.String()] != 1000 || got["inference_proxy/"+orgB.String()] != 5 ||
				got["inference_proxy/"] != 7 || got["a2a_gate/"+orgA.String()] != 3 || len(got) != 4 {
				t.Fatalf("2026-11-18 = %v, want one row each: the proxy's 1000 for A, 5 for B, 7 for no organization, the gate's 3 for A", got)
			}
			if got := read(nextDay); got["inference_proxy/"+orgA.String()] != 2 || len(got) != 1 {
				t.Fatalf("2026-11-19 = %v, want A's 2: the day rolled over", got)
			}
			if got := read(nextDay.Add(24 * time.Hour)); len(got) != 0 {
				t.Fatalf("a day without refusals = %v, want none", got)
			}
		})
	}
}

// refusalTallyObjects lists the tally's table, indexes and guard as the database holds them.
func refusalTallyObjects(t *testing.T, db *sql.DB, engine store.Engine) []string {
	t.Helper()
	query := `SELECT type || ' ' || name || ' ' || COALESCE(sql, '') FROM sqlite_master
		WHERE tbl_name = 'refusal_tallies' ORDER BY type, name`
	if engine == store.EnginePostgres {
		query = `SELECT o FROM (
			SELECT 'column ' || column_name || ' ' || data_type || ' ' || is_nullable AS o FROM information_schema.columns
				WHERE table_schema = current_schema() AND table_name = 'refusal_tallies'
			UNION ALL SELECT 'index ' || indexname || ' ' || indexdef FROM pg_indexes
				WHERE schemaname = current_schema() AND tablename = 'refusal_tallies'
			UNION ALL SELECT 'policy ' || policyname || ' ' || cmd || ' ' || COALESCE(qual, '') || ' ' || COALESCE(with_check, '')
				FROM pg_policies WHERE schemaname = current_schema() AND tablename = 'refusal_tallies'
			UNION ALL SELECT 'rls ' || relrowsecurity::text || ' force ' || relforcerowsecurity::text FROM pg_class
				WHERE oid = to_regclass('refusal_tallies')
		) objects ORDER BY o`
	}
	rows, err := db.Query(query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var o string
		if err := rows.Scan(&o); err != nil {
			t.Fatal(err)
		}
		out = append(out, o)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// An existing store without the refusal tally gains it at its next start through core v38:
// the table, its indexes and its isolation guard exactly as a fresh store holds them,
// recorded once however often the engine starts.
func TestAnExistingStoreWithoutTheRefusalTallyGainsItWithItsGuard(t *testing.T) {
	for _, engine := range store.SupportedEngines() {
		t.Run(string(engine), func(t *testing.T) {
			ctx := context.Background()
			rawOpen := func(cfg store.Config) *sql.DB {
				t.Helper()
				driver, dsn := "sqlite", cfg.DSN
				if engine == store.EnginePostgres {
					driver, dsn = "pgx", cfg.OwnerDSN
				}
				db, err := sql.Open(driver, dsn)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = db.Close() })
				return db
			}
			recorded := func(db *sql.DB) int {
				t.Helper()
				var n int
				if err := db.QueryRow("SELECT COUNT(*) FROM schema_migrations_core WHERE version=38 AND name='refusal_tally'").Scan(&n); err != nil {
					t.Fatal(err)
				}
				return n
			}
			fresh, freshCfg, _, _ := f2aFreshTarget(t, engine)
			if err := fresh.Close(); err != nil {
				t.Fatal(err)
			}
			want := refusalTallyObjects(t, rawOpen(freshCfg), engine)
			if len(want) == 0 {
				t.Fatal("a fresh store holds no refusal tally")
			}

			s, cfg, _, _ := f2aFreshTarget(t, engine)
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			owner := rawOpen(cfg)
			for _, stmt := range []string{"DROP TABLE refusal_tallies", "DELETE FROM schema_migrations_core WHERE version>=38"} {
				if _, err := owner.ExecContext(ctx, stmt); err != nil {
					t.Fatalf("%s: %v", stmt, err)
				}
			}
			for start := 1; start <= 2; start++ {
				reopened, err := Open(ctx, cfg, nil)
				if err != nil {
					t.Fatalf("start %d of an existing store without the refusal tally: %v", start, err)
				}
				guarded, err := reopened.(*sqlStore).dia.GuardedTables(ctx, reopened.(*sqlStore).db)
				if err != nil || !guarded["refusal_tallies"] {
					t.Fatalf("start %d: the refusal tally is not guarded: %v", start, err)
				}
				if err := reopened.AuthMutate(ctx, func(as store.AuthScope) error {
					return as.CountRefusal(ctx, "inference_proxy", "", model.NewTimestamp(time.Date(2026, 11, 18, 9, 0, 0, 0, time.UTC)))
				}); err != nil {
					t.Fatalf("start %d: count a refusal: %v", start, err)
				}
				if err := reopened.Close(); err != nil {
					t.Fatal(err)
				}
				if got := refusalTallyObjects(t, owner, engine); !slices.Equal(got, want) {
					t.Fatalf("start %d: the refusal tally differs from a fresh store's:\n got %q\nwant %q", start, got, want)
				}
				if n := recorded(owner); n != 1 {
					t.Fatalf("start %d: v38 recorded %d times, want once", start, n)
				}
			}
		})
	}
}
