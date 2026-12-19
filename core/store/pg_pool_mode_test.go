// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package store_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func TestParsePGPoolMode(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		raw     string
		want    store.PGPoolMode
		wantErr error
	}{
		{
			name: "empty defaults to session",
			raw:  "",
			want: store.PGPoolModeSession,
		},
		{
			name: "whitespace defaults to session",
			raw:  "   \t\n ",
			want: store.PGPoolModeSession,
		},
		{
			name: "explicit session",
			raw:  "session",
			want: store.PGPoolModeSession,
		},
		{
			name: "case insensitive session with padding",
			raw:  "  SESSION ",
			want: store.PGPoolModeSession,
		},
		{
			name: "explicit transaction",
			raw:  "transaction",
			want: store.PGPoolModeTransaction,
		},
		{
			name: "case insensitive transaction with padding",
			raw:  "  TrAnSaCtIoN\t",
			want: store.PGPoolModeTransaction,
		},
		{
			name:    "unknown mode direct fails closed",
			raw:     "direct",
			wantErr: store.ErrInvalidPGPoolMode,
		},
		{
			name:    "unknown mode statement fails closed",
			raw:     "statement",
			wantErr: store.ErrInvalidPGPoolMode,
		},
		{
			name:    "unknown mode pgbouncer fails closed",
			raw:     "pgbouncer",
			wantErr: store.ErrInvalidPGPoolMode,
		},
		{
			name:    "boolean literal fails closed",
			raw:     "true",
			wantErr: store.ErrInvalidPGPoolMode,
		},
		{
			name:    "typo fails closed",
			raw:     "transacton",
			wantErr: store.ErrInvalidPGPoolMode,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := store.ParsePGPoolMode(tc.raw)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("ParsePGPoolMode(%q) error = %v, want errors.Is(_, %v)", tc.raw, err, tc.wantErr)
				}
				if got != "" {
					t.Fatalf("ParsePGPoolMode(%q) = %q on error, want empty", tc.raw, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParsePGPoolMode(%q) unexpected error: %v", tc.raw, err)
			}
			if got != tc.want {
				t.Fatalf("ParsePGPoolMode(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestPGPoolModeMethods(t *testing.T) {
	t.Parallel()

	modes := store.PGPoolModes()
	wantModes := []store.PGPoolMode{store.PGPoolModeSession, store.PGPoolModeTransaction}
	if !reflect.DeepEqual(modes, wantModes) {
		t.Fatalf("PGPoolModes() = %v, want %v", modes, wantModes)
	}

	tests := []struct {
		mode        store.PGPoolMode
		wantResolve store.PGPoolMode
		wantValid   bool
		wantTx      bool
	}{
		{"", store.PGPoolModeSession, true, false},
		{store.PGPoolModeSession, store.PGPoolModeSession, true, false},
		{store.PGPoolModeTransaction, store.PGPoolModeTransaction, true, true},
		{store.PGPoolMode("statement"), store.PGPoolMode("statement"), false, false},
		{store.PGPoolMode("SESSION"), store.PGPoolMode("SESSION"), false, false},
	}

	for _, tc := range tests {
		if got := tc.mode.Resolve(); got != tc.wantResolve {
			t.Errorf("PGPoolMode(%q).Resolve() = %q, want %q", tc.mode, got, tc.wantResolve)
		}
		if got := tc.mode.Valid(); got != tc.wantValid {
			t.Errorf("PGPoolMode(%q).Valid() = %t, want %t", tc.mode, got, tc.wantValid)
		}
		if got := tc.mode.IsTransaction(); got != tc.wantTx {
			t.Errorf("PGPoolMode(%q).IsTransaction() = %t, want %t", tc.mode, got, tc.wantTx)
		}
	}
}

func TestConfigValidatePGPoolConfig(t *testing.T) {
	t.Parallel()

	const (
		pooledDSN = "postgres://olivares_app@pgbouncer:6432/olivares?sslmode=require"
		directDSN = "postgres://olivares_app@pg-primary:5432/olivares?sslmode=require"
		ownerDSN  = "postgres://olivares_owner@pg-primary:5432/olivares?sslmode=require"
	)

	tests := []struct {
		name    string
		cfg     store.Config
		wantErr error
	}{
		{
			name: "default empty pool mode on postgres stays backward compatible without direct DSN",
			cfg: store.Config{
				Engine: store.EnginePostgres,
				DSN:    pooledDSN,
			},
		},
		{
			name: "explicit session mode on postgres without direct DSN is valid",
			cfg: store.Config{
				Engine:   store.EnginePostgres,
				DSN:      pooledDSN,
				PoolMode: store.PGPoolModeSession,
			},
		},
		{
			name: "explicit session mode on postgres with optional direct DSN is valid",
			cfg: store.Config{
				Engine:    store.EnginePostgres,
				DSN:       pooledDSN,
				DirectDSN: directDSN,
				PoolMode:  store.PGPoolModeSession,
			},
		},
		{
			name: "transaction mode on postgres without direct DSN fails closed",
			cfg: store.Config{
				Engine:   store.EnginePostgres,
				DSN:      pooledDSN,
				PoolMode: store.PGPoolModeTransaction,
			},
			wantErr: store.ErrPGDirectDSNRequired,
		},
		{
			name: "transaction mode on postgres with whitespace-only direct DSN fails closed",
			cfg: store.Config{
				Engine:    store.EnginePostgres,
				DSN:       pooledDSN,
				DirectDSN: "   \t  ",
				PoolMode:  store.PGPoolModeTransaction,
			},
			wantErr: store.ErrPGDirectDSNRequired,
		},
		{
			name: "transaction mode on postgres with only owner DSN still fails closed without direct DSN",
			cfg: store.Config{
				Engine:   store.EnginePostgres,
				DSN:      pooledDSN,
				OwnerDSN: ownerDSN,
				PoolMode: store.PGPoolModeTransaction,
			},
			wantErr: store.ErrPGDirectDSNRequired,
		},
		{
			name: "transaction mode with unset engine and no direct DSN fails closed",
			cfg: store.Config{
				DSN:      pooledDSN,
				PoolMode: store.PGPoolModeTransaction,
			},
			wantErr: store.ErrPGDirectDSNRequired,
		},
		{
			name: "transaction mode on postgres with direct DSN succeeds",
			cfg: store.Config{
				Engine:    store.EnginePostgres,
				DSN:       pooledDSN,
				DirectDSN: directDSN,
				PoolMode:  store.PGPoolModeTransaction,
			},
		},
		{
			name: "unknown pool mode on postgres fails closed",
			cfg: store.Config{
				Engine:    store.EnginePostgres,
				DSN:       pooledDSN,
				DirectDSN: directDSN,
				PoolMode:  store.PGPoolMode("statement"),
			},
			wantErr: store.ErrInvalidPGPoolMode,
		},
		{
			name: "unknown pool mode on sqlite fails closed",
			cfg: store.Config{
				Engine:   store.EngineSQLite,
				DSN:      ":memory:",
				PoolMode: store.PGPoolMode("bogus"),
			},
			wantErr: store.ErrInvalidPGPoolMode,
		},
		{
			name: "default empty pool mode on sqlite is valid",
			cfg: store.Config{
				Engine: store.EngineSQLite,
				DSN:    ":memory:",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.cfg.ValidatePGPoolConfig()
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("ValidatePGPoolConfig() error = %v, want errors.Is(_, %v)", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ValidatePGPoolConfig() unexpected error: %v", err)
			}
		})
	}
}

func TestConfigPGPoolRouting(t *testing.T) {
	t.Parallel()

	const (
		pooledAppDSN   = "postgres://olivares_app@pgbouncer:6432/olivares"
		pooledAdminDSN = "postgres://olivares_admin@pgbouncer:6432/olivares_admin"
		directAppDSN   = "postgres://olivares_app@pg-primary:5432/olivares"
		directOwnerDSN = "postgres://olivares_owner@pg-primary:5432/olivares"
	)

	tests := []struct {
		name              string
		cfg               store.Config
		wantApp           string
		wantAdmin         string
		wantLeader        string
		wantMigration     string
		wantDRCoord       string
		wantDispBarrier   string
		wantUnknownRoutes string
	}{
		{
			name: "default session single-role falls back every control path to DSN",
			cfg: store.Config{
				Engine: store.EnginePostgres,
				DSN:    directAppDSN,
			},
			wantApp:         directAppDSN,
			wantAdmin:       "",
			wantLeader:      directAppDSN,
			wantMigration:   directAppDSN,
			wantDRCoord:     directAppDSN,
			wantDispBarrier: directAppDSN,
		},
		{
			name: "session split-role uses OwnerDSN for migrations and DSN for app and locks",
			cfg: store.Config{
				Engine:   store.EnginePostgres,
				DSN:      directAppDSN,
				AdminDSN: pooledAdminDSN,
				OwnerDSN: directOwnerDSN,
				PoolMode: store.PGPoolModeSession,
			},
			wantApp:         directAppDSN,
			wantAdmin:       pooledAdminDSN,
			wantLeader:      directAppDSN,
			wantMigration:   directOwnerDSN,
			wantDRCoord:     directAppDSN,
			wantDispBarrier: directAppDSN,
		},
		{
			name: "transaction single-role routes migrations and all session locks to DirectDSN while keeping app pooled",
			cfg: store.Config{
				Engine:    store.EnginePostgres,
				DSN:       pooledAppDSN,
				DirectDSN: directAppDSN,
				PoolMode:  store.PGPoolModeTransaction,
			},
			wantApp:         pooledAppDSN,
			wantAdmin:       "",
			wantLeader:      directAppDSN,
			wantMigration:   directAppDSN,
			wantDRCoord:     directAppDSN,
			wantDispBarrier: directAppDSN,
		},
		{
			name: "transaction full HA split-role separates pooled app/admin from direct locks and owner migrations",
			cfg: store.Config{
				Engine:    store.EnginePostgres,
				DSN:       "  " + pooledAppDSN + "  ",
				AdminDSN:  "  " + pooledAdminDSN + "  ",
				OwnerDSN:  "  " + directOwnerDSN + "  ",
				DirectDSN: "  " + directAppDSN + "  ",
				PoolMode:  store.PGPoolModeTransaction,
			},
			wantApp:         pooledAppDSN,
			wantAdmin:       pooledAdminDSN,
			wantLeader:      directAppDSN,
			wantMigration:   directOwnerDSN,
			wantDRCoord:     directAppDSN,
			wantDispBarrier: directAppDSN,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.cfg.PooledAppDSN(); got != tc.wantApp {
				t.Errorf("PooledAppDSN() = %q, want %q", got, tc.wantApp)
			}
			if got := tc.cfg.DirectControlDSN(); got != tc.wantLeader {
				t.Errorf("DirectControlDSN() = %q, want %q", got, tc.wantLeader)
			}
			if got := tc.cfg.MigrationDSN(); got != tc.wantMigration {
				t.Errorf("MigrationDSN() = %q, want %q", got, tc.wantMigration)
			}

			routeChecks := []struct {
				route store.PGPoolRoute
				want  string
			}{
				{store.PGPoolRouteApp, tc.wantApp},
				{store.PGPoolRouteAdmin, tc.wantAdmin},
				{store.PGPoolRouteLeader, tc.wantLeader},
				{store.PGPoolRouteMigration, tc.wantMigration},
				{store.PGPoolRouteDRCoordination, tc.wantDRCoord},
				{store.PGPoolRouteDispositionBarrier, tc.wantDispBarrier},
				{store.PGPoolRoute("unknown"), tc.wantUnknownRoutes},
			}
			for _, rc := range routeChecks {
				if got := tc.cfg.RoutePGDSN(rc.route); got != rc.want {
					t.Errorf("RoutePGDSN(%q) = %q, want %q", rc.route, got, rc.want)
				}
			}
		})
	}
}

func TestPGSetLocalAndTxLocalSearchPathSQL(t *testing.T) {
	t.Parallel()

	validSchemas := []string{"public", "olivares_engine", "_internal_1"}
	for _, schema := range validSchemas {
		t.Run("valid_"+schema, func(t *testing.T) {
			t.Parallel()
			setLocal, err := store.PGSetLocalSearchPathSQL(schema)
			if err != nil {
				t.Fatalf("PGSetLocalSearchPathSQL(%q) unexpected error: %v", schema, err)
			}
			wantSetLocal := "SET LOCAL search_path = " + schema
			if setLocal != wantSetLocal {
				t.Fatalf("PGSetLocalSearchPathSQL(%q) = %q, want %q", schema, setLocal, wantSetLocal)
			}

			cfgSQL, args, err := store.PGTxLocalSearchPathSQL(schema)
			if err != nil {
				t.Fatalf("PGTxLocalSearchPathSQL(%q) unexpected error: %v", schema, err)
			}
			const wantCfgSQL = "SELECT pg_catalog.set_config('search_path', $1, true)"
			if cfgSQL != wantCfgSQL {
				t.Fatalf("PGTxLocalSearchPathSQL(%q) SQL = %q, want %q", schema, cfgSQL, wantCfgSQL)
			}
			if !reflect.DeepEqual(args, []any{schema}) {
				t.Fatalf("PGTxLocalSearchPathSQL(%q) args = %#v, want %#v", schema, args, []any{schema})
			}
		})
	}

	invalidSchemas := []string{
		"",
		"   ",
		"Public",
		"123schema",
		"public, attacker",
		"public; DROP TABLE audit_events",
		`"public"`,
		"public-schema",
		"$user",
	}
	for _, schema := range invalidSchemas {
		t.Run("invalid_"+schema, func(t *testing.T) {
			t.Parallel()
			if stmt, err := store.PGSetLocalSearchPathSQL(schema); err == nil {
				t.Fatalf("PGSetLocalSearchPathSQL(%q) = %q, want error", schema, stmt)
			}
			if stmt, _, err := store.PGTxLocalSearchPathSQL(schema); err == nil {
				t.Fatalf("PGTxLocalSearchPathSQL(%q) = %q, want error", schema, stmt)
			}
		})
	}
}

func TestPGScopeBindAndClearSQL(t *testing.T) {
	t.Parallel()

	tenant := model.TenantID("tenant-alpha-01")

	t.Run("BindSQL", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name     string
			mode     store.PGPoolMode
			schema   string
			tenant   model.TenantID
			wantSQL  string
			wantArgs []any
			wantErr  error
			anyErr   bool
		}{
			{
				name:     "empty mode defaults to session single tenant bind",
				mode:     "",
				schema:   "public",
				tenant:   tenant,
				wantSQL:  "SELECT pg_catalog.set_config('app.tenant_id', $1, true)",
				wantArgs: []any{tenant.String()},
			},
			{
				name:     "session mode binds tenant only with is_local true",
				mode:     store.PGPoolModeSession,
				schema:   "public",
				tenant:   tenant,
				wantSQL:  "SELECT pg_catalog.set_config('app.tenant_id', $1, true)",
				wantArgs: []any{tenant.String()},
			},
			{
				name:     "transaction mode pins search_path and tenant both is_local true in one round-trip",
				mode:     store.PGPoolModeTransaction,
				schema:   "public",
				tenant:   tenant,
				wantSQL:  "SELECT pg_catalog.set_config('search_path', $1, true), pg_catalog.set_config('app.tenant_id', $2, true)",
				wantArgs: []any{"public", tenant.String()},
			},
			{
				name:    "zero tenant fails closed",
				mode:    store.PGPoolModeTransaction,
				schema:  "public",
				tenant:  "",
				wantErr: store.ErrNoTenant,
			},
			{
				name:    "invalid pool mode fails closed",
				mode:    store.PGPoolMode("statement"),
				schema:  "public",
				tenant:  tenant,
				wantErr: store.ErrInvalidPGPoolMode,
			},
			{
				name:   "unsafe schema in transaction mode fails closed",
				mode:   store.PGPoolModeTransaction,
				schema: "public; SELECT 1",
				tenant: tenant,
				anyErr: true,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				gotSQL, gotArgs, err := store.PGScopeBindSQL(tc.mode, tc.schema, tc.tenant)
				if tc.wantErr != nil {
					if !errors.Is(err, tc.wantErr) {
						t.Fatalf("PGScopeBindSQL() error = %v, want %v", err, tc.wantErr)
					}
					return
				}
				if tc.anyErr {
					if err == nil {
						t.Fatalf("PGScopeBindSQL() = %q, want error", gotSQL)
					}
					return
				}
				if err != nil {
					t.Fatalf("PGScopeBindSQL() unexpected error: %v", err)
				}
				if gotSQL != tc.wantSQL {
					t.Fatalf("PGScopeBindSQL() SQL = %q, want %q", gotSQL, tc.wantSQL)
				}
				if !reflect.DeepEqual(gotArgs, tc.wantArgs) {
					t.Fatalf("PGScopeBindSQL() args = %#v, want %#v", gotArgs, tc.wantArgs)
				}
				if strings.Contains(gotSQL, "false") {
					t.Fatalf("PGScopeBindSQL() must never emit session-scoped is_local=false: %q", gotSQL)
				}
			})
		}
	})

	t.Run("ClearSQL", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name     string
			mode     store.PGPoolMode
			schema   string
			wantSQL  string
			wantArgs []any
			wantErr  error
			anyErr   bool
		}{
			{
				name:     "empty mode defaults to session clear",
				mode:     "",
				schema:   "public",
				wantSQL:  "SELECT pg_catalog.set_config('app.tenant_id', '', true)",
				wantArgs: nil,
			},
			{
				name:     "session mode clears tenant with is_local true",
				mode:     store.PGPoolModeSession,
				schema:   "public",
				wantSQL:  "SELECT pg_catalog.set_config('app.tenant_id', '', true)",
				wantArgs: nil,
			},
			{
				name:     "transaction mode pins search_path and clears tenant with is_local true",
				mode:     store.PGPoolModeTransaction,
				schema:   "public",
				wantSQL:  "SELECT pg_catalog.set_config('search_path', $1, true), pg_catalog.set_config('app.tenant_id', '', true)",
				wantArgs: []any{"public"},
			},
			{
				name:    "invalid pool mode fails closed",
				mode:    store.PGPoolMode("direct"),
				schema:  "public",
				wantErr: store.ErrInvalidPGPoolMode,
			},
			{
				name:   "unsafe schema in transaction mode fails closed",
				mode:   store.PGPoolModeTransaction,
				schema: "public, evil",
				anyErr: true,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				gotSQL, gotArgs, err := store.PGScopeClearSQL(tc.mode, tc.schema)
				if tc.wantErr != nil {
					if !errors.Is(err, tc.wantErr) {
						t.Fatalf("PGScopeClearSQL() error = %v, want %v", err, tc.wantErr)
					}
					return
				}
				if tc.anyErr {
					if err == nil {
						t.Fatalf("PGScopeClearSQL() = %q, want error", gotSQL)
					}
					return
				}
				if err != nil {
					t.Fatalf("PGScopeClearSQL() unexpected error: %v", err)
				}
				if gotSQL != tc.wantSQL {
					t.Fatalf("PGScopeClearSQL() SQL = %q, want %q", gotSQL, tc.wantSQL)
				}
				if !reflect.DeepEqual(gotArgs, tc.wantArgs) {
					t.Fatalf("PGScopeClearSQL() args = %#v, want %#v", gotArgs, tc.wantArgs)
				}
				if strings.Contains(gotSQL, "false") {
					t.Fatalf("PGScopeClearSQL() must never emit session-scoped is_local=false: %q", gotSQL)
				}
			})
		}
	})
}

func TestPGDSNHasQueryExecMode(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		dsn  string
		want bool
	}{
		{
			name: "url without query exec mode",
			dsn:  "postgres://user:pass@pgbouncer:6432/olivares?sslmode=require",
			want: false,
		},
		{
			name: "url with explicit query exec mode",
			dsn:  "postgres://user:pass@pgbouncer:6432/olivares?default_query_exec_mode=simple_protocol",
			want: true,
		},
		{
			name: "url with query exec mode inside options value does not match",
			dsn:  "postgres://user:pass@pgbouncer:6432/olivares?options=-c%20default_query_exec_mode=simple_protocol",
			want: false,
		},
		{
			name: "keyword value with top-level default_query_exec_mode",
			dsn:  "host=pgbouncer port=6432 dbname=olivares default_query_exec_mode=simple_protocol",
			want: true,
		},
		{
			name: "keyword value with spaces around equals",
			dsn:  "host=pgbouncer default_query_exec_mode = cache_describe",
			want: true,
		},
		{
			name: "keyword value with quoted options containing default_query_exec_mode does not match",
			dsn:  "host=pgbouncer port=6432 options='-c search_path=public default_query_exec_mode=simple_protocol'",
			want: false,
		},
		{
			name: "keyword value with escaped single quote inside options does not match",
			dsn:  `host=pgbouncer options='it\'s default_query_exec_mode=exec' dbname=olivares`,
			want: false,
		},
		{
			name: "keyword value with quoted options followed by real top-level key",
			dsn:  "host=pgbouncer options='-c statement_timeout=5000' default_query_exec_mode='simple_protocol'",
			want: true,
		},
		{
			name: "keyword value with escaped space in unquoted value does not match",
			dsn:  `host=pgbouncer password=foo\ default_query_exec_mode=exec dbname=olivares`,
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := store.PGDSNHasQueryExecMode(tc.dsn); got != tc.want {
				t.Fatalf("PGDSNHasQueryExecMode(%q) = %v, want %v", tc.dsn, got, tc.want)
			}
		})
	}
}
