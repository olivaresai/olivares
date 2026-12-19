// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package store

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/olivaresai/olivares/core/model"
)

// PGPoolMode selects the PostgreSQL connection pooling semantics for the
// application and admin pools.
//
// In the default "session" mode every pooled connection retains its session
// state (such as AfterConnect search_path pinning and prepared statements),
// matching direct PostgreSQL connections and session-mode poolers.
//
// In "transaction" mode (e.g. PgBouncer pool_mode=transaction), server
// connections may be reassigned between transactions, so:
//   - every scoped transaction explicitly re-pins search_path transaction-locally
//     (is_local=true) alongside the tenant RLS binding;
//   - pooled connections default to an unnamed-statement execution mode unless
//     explicitly overridden in the DSN; and
//   - session-locked control paths (leader election advisory locks, migrations,
//     DR publication coordination, and disposition barriers) MUST route over
//     DirectDSN (or OwnerDSN for migrations) directly to the PostgreSQL primary.
type PGPoolMode string

const (
	// PGPoolModeSession is the default, 100% backward-compatible mode for direct
	// PostgreSQL connections and session-mode connection poolers.
	PGPoolModeSession PGPoolMode = "session"
	// PGPoolModeTransaction enables PgBouncer transaction-pooling safety:
	// tx-local search_path re-pinning and mandatory DirectDSN separation for
	// session-locked control operations.
	PGPoolModeTransaction PGPoolMode = "transaction"
)

var (
	// ErrInvalidPGPoolMode is returned when an unrecognized PostgreSQL pool mode
	// is configured. Unknown modes always fail closed rather than silently
	// falling back to a default.
	ErrInvalidPGPoolMode = errors.New("store: invalid PostgreSQL pool mode")
	// ErrPGDirectDSNRequired is returned when PGPoolModeTransaction is requested
	// without a direct primary DSN (OLIVARES_PG_DIRECT_DSN). Running session-level
	// advisory locks or migrations through a transaction pooler risks split-brain
	// and leaked locks, so startup fails closed.
	ErrPGDirectDSNRequired = errors.New("store: PostgreSQL direct DSN required for transaction pool mode")
)

// PGPoolModes lists every accepted PostgreSQL pool mode value in declaration order.
func PGPoolModes() []PGPoolMode {
	return []PGPoolMode{PGPoolModeSession, PGPoolModeTransaction}
}

// Resolve maps the empty zero value onto the default session mode.
func (m PGPoolMode) Resolve() PGPoolMode {
	if m == "" {
		return PGPoolModeSession
	}
	return m
}

// Valid reports whether m is empty (resolving to session) or a recognized pool mode.
func (m PGPoolMode) Valid() bool {
	resolved := m.Resolve()
	for _, known := range PGPoolModes() {
		if resolved == known {
			return true
		}
	}
	return false
}

// IsTransaction reports whether m resolves to PostgreSQL transaction pooling mode.
func (m PGPoolMode) IsTransaction() bool {
	return m.Resolve() == PGPoolModeTransaction
}

// ParsePGPoolMode parses an operator-supplied OLIVARES_PG_POOL_MODE value.
// Empty input resolves to PGPoolModeSession. Any unrecognized value fails closed.
func ParsePGPoolMode(raw string) (PGPoolMode, error) {
	switch normalized := strings.ToLower(strings.TrimSpace(raw)); normalized {
	case "", string(PGPoolModeSession):
		return PGPoolModeSession, nil
	case string(PGPoolModeTransaction):
		return PGPoolModeTransaction, nil
	default:
		return "", fmt.Errorf("%w: got %q, want %q or %q",
			ErrInvalidPGPoolMode, strings.TrimSpace(raw), PGPoolModeSession, PGPoolModeTransaction)
	}
}

// ValidatePGPoolConfig checks PostgreSQL pool-mode invariants fail-closed:
//   - any unknown PoolMode is rejected on every engine; and
//   - transaction pool mode requires a non-empty DirectDSN so session-locked
//     leader election, migrations, DR coordination, and disposition barriers
//     never traverse a transaction pooler.
func (c Config) ValidatePGPoolConfig() error {
	if !c.PoolMode.Valid() {
		return fmt.Errorf("%w: got %q, want %q or %q",
			ErrInvalidPGPoolMode, c.PoolMode, PGPoolModeSession, PGPoolModeTransaction)
	}
	if c.Engine != EngineSQLite && c.PoolMode.IsTransaction() && strings.TrimSpace(c.DirectDSN) == "" {
		return fmt.Errorf("%w: OLIVARES_PG_POOL_MODE=%q requires OLIVARES_PG_DIRECT_DSN (refusing to run session-level pg_advisory_lock, migrations, DR coordination, or disposition barriers over a transaction pooler)",
			ErrPGDirectDSNRequired, PGPoolModeTransaction)
	}
	return nil
}

// PGPoolRoute identifies which logical PostgreSQL connection class is being dialed.
type PGPoolRoute string

const (
	// PGPoolRouteApp is the regular tenant-scoped RLS application pool.
	PGPoolRouteApp PGPoolRoute = "app"
	// PGPoolRouteAdmin is the dedicated cross-tenant BYPASSRLS read pool.
	PGPoolRouteAdmin PGPoolRoute = "admin"
	// PGPoolRouteLeader is the session-advisory-lock leader election pool.
	PGPoolRouteLeader PGPoolRoute = "leader"
	// PGPoolRouteMigration is the DDL/migration and migration-advisory-lock pool.
	PGPoolRouteMigration PGPoolRoute = "migration"
	// PGPoolRouteDRCoordination is the session-advisory-lock DR publication fence pool.
	PGPoolRouteDRCoordination PGPoolRoute = "dr_coordination"
	// PGPoolRouteDispositionBarrier is the long-lived disposition barrier lock pool.
	PGPoolRouteDispositionBarrier PGPoolRoute = "disposition_barrier"
)

// PooledAppDSN returns the trimmed application-role DSN (pooled behind PgBouncer
// when transaction pooling is active).
func (c Config) PooledAppDSN() string {
	return strings.TrimSpace(c.DSN)
}

// DirectControlDSN returns the direct primary DSN for session-locked control
// operations (leader election, DR publication coordination, disposition barriers).
// When DirectDSN is configured it is always preferred; otherwise it falls back
// to DSN (preserving 100% backward compatibility in session mode).
func (c Config) DirectControlDSN() string {
	if direct := strings.TrimSpace(c.DirectDSN); direct != "" {
		return direct
	}
	return strings.TrimSpace(c.DSN)
}

// MigrationDSN returns the DSN used for DDL/migrations and the migration
// advisory lock. A dedicated OwnerDSN takes precedence; otherwise it routes
// through DirectControlDSN (DirectDSN when configured, else DSN).
func (c Config) MigrationDSN() string {
	if owner := strings.TrimSpace(c.OwnerDSN); owner != "" {
		return owner
	}
	return c.DirectControlDSN()
}

// RoutePGDSN selects the configured DSN for the requested PostgreSQL pool class.
func (c Config) RoutePGDSN(route PGPoolRoute) string {
	switch route {
	case PGPoolRouteApp:
		return c.PooledAppDSN()
	case PGPoolRouteAdmin:
		return strings.TrimSpace(c.AdminDSN)
	case PGPoolRouteLeader, PGPoolRouteDRCoordination, PGPoolRouteDispositionBarrier:
		return c.DirectControlDSN()
	case PGPoolRouteMigration:
		return c.MigrationDSN()
	default:
		return ""
	}
}

// pgSafeSchemaIdentRE restricts schema names interpolated into SET LOCAL
// statements or pinned as search_path values to plain unquoted PostgreSQL
// lowercase identifiers.
var pgSafeSchemaIdentRE = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)

func validatePGSchemaIdent(schema string) error {
	if !pgSafeSchemaIdentRE.MatchString(schema) {
		return fmt.Errorf("store: invalid PostgreSQL schema identifier %q", schema)
	}
	return nil
}

// PGSetLocalSearchPathSQL returns a transaction-local `SET LOCAL search_path`
// statement for schema, failing closed if schema is not a plain identifier.
func PGSetLocalSearchPathSQL(schema string) (string, error) {
	if err := validatePGSchemaIdent(schema); err != nil {
		return "", err
	}
	return "SET LOCAL search_path = " + schema, nil
}

// PGTxLocalSearchPathSQL returns a schema-qualified transaction-local
// set_config('search_path', $1, true) query and parameter slice for pinning
// search_path inside a PostgreSQL transaction without leaking session state.
func PGTxLocalSearchPathSQL(schema string) (string, []any, error) {
	if err := validatePGSchemaIdent(schema); err != nil {
		return "", nil, err
	}
	return "SELECT pg_catalog.set_config('search_path', $1, true)", []any{schema}, nil
}

// PGScopeBindSQL builds the transaction-entry SQL statement and arguments that
// bind tenant RLS (is_local=true) and, in transaction pool mode, atomically
// re-pin search_path transaction-locally (is_local=true) in a single round-trip.
func PGScopeBindSQL(mode PGPoolMode, schema string, tenant model.TenantID) (string, []any, error) {
	if !mode.Valid() {
		return "", nil, fmt.Errorf("%w: got %q, want %q or %q",
			ErrInvalidPGPoolMode, mode, PGPoolModeSession, PGPoolModeTransaction)
	}
	if tenant.IsZero() {
		return "", nil, ErrNoTenant
	}
	if mode.IsTransaction() {
		if err := validatePGSchemaIdent(schema); err != nil {
			return "", nil, err
		}
		return "SELECT pg_catalog.set_config('search_path', $1, true), pg_catalog.set_config('app.tenant_id', $2, true)",
			[]any{schema, tenant.String()}, nil
	}
	return "SELECT pg_catalog.set_config('app.tenant_id', $1, true)",
		[]any{tenant.String()}, nil
}

// PGScopeClearSQL builds the transaction-entry SQL statement and arguments that
// clear tenant RLS (is_local=true) for a cross-tenant System transaction and, in
// transaction pool mode, atomically re-pin search_path transaction-locally
// (is_local=true) in a single round-trip.
func PGScopeClearSQL(mode PGPoolMode, schema string) (string, []any, error) {
	if !mode.Valid() {
		return "", nil, fmt.Errorf("%w: got %q, want %q or %q",
			ErrInvalidPGPoolMode, mode, PGPoolModeSession, PGPoolModeTransaction)
	}
	if mode.IsTransaction() {
		if err := validatePGSchemaIdent(schema); err != nil {
			return "", nil, err
		}
		return "SELECT pg_catalog.set_config('search_path', $1, true), pg_catalog.set_config('app.tenant_id', '', true)",
			[]any{schema}, nil
	}
	return "SELECT pg_catalog.set_config('app.tenant_id', '', true)", nil, nil
}

// PGDSNHasQueryExecMode reports whether dsn explicitly sets pgx's
// default_query_exec_mode parameter in either URL or keyword/value form.
func PGDSNHasQueryExecMode(dsn string) bool {
	trimmed := strings.TrimSpace(dsn)
	if u, err := url.Parse(trimmed); err == nil && strings.Contains(trimmed, "://") {
		for k := range u.Query() {
			if strings.EqualFold(k, "default_query_exec_mode") {
				return true
			}
		}
		return false
	}
	return pgKeywordValueDSNHasKey(trimmed, "default_query_exec_mode")
}

// pgKeywordValueDSNHasKey scans a libpq keyword/value connection string and
// reports whether target appears as a top-level keyword. Single-quoted values
// (including escaped quotes/backslashes) and backslash-escaped spaces inside
// unquoted values are consumed as part of their value so substrings such as
// options='-c search_path=public default_query_exec_mode=exec' do not match.
func pgKeywordValueDSNHasKey(s, target string) bool {
	i, n := 0, len(s)
	isSpace := func(b byte) bool {
		return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\v' || b == '\f'
	}
	for i < n {
		for i < n && isSpace(s[i]) {
			i++
		}
		if i >= n {
			break
		}
		keyStart := i
		for i < n && s[i] != '=' && !isSpace(s[i]) {
			i++
		}
		key := s[keyStart:i]
		for i < n && isSpace(s[i]) {
			i++
		}
		if i >= n || s[i] != '=' {
			for i < n && !isSpace(s[i]) {
				i++
			}
			continue
		}
		i++ // consume '='
		for i < n && isSpace(s[i]) {
			i++
		}
		if strings.EqualFold(key, target) {
			return true
		}
		if i < n && s[i] == '\'' {
			i++ // opening quote
			for i < n {
				if s[i] == '\\' && i+1 < n {
					i += 2
					continue
				}
				if s[i] == '\'' {
					i++ // closing quote
					break
				}
				i++
			}
		} else {
			for i < n && !isSpace(s[i]) {
				if s[i] == '\\' && i+1 < n {
					i += 2
					continue
				}
				i++
			}
		}
	}
	return false
}
