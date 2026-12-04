// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/store"
)

// TestListOrgsVisiblePostgresRejectsRevokedAdminWithTenantPreset is the real-RLS
// regression for the dangerous partial-inventory shape. The AdminDSN was valid at
// boot, then loses BYPASSRLS while inheriting a tenant GUC. Without the live posture
// check its query can return one tenant and look like a complete estate. It must
// instead return no rows, no authoritative witness, and the typed refusal a global
// readiness consumer propagates as UNKNOWN/OFF.
func TestListOrgsVisiblePostgresRejectsRevokedAdminWithTenantPreset(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), postgresBootBudget)
	defer cancel()
	pg := isolatedPG(t)
	raw, err := Open(ctx, store.Config{
		Engine: store.EnginePostgres,
		DSN:    pg.App, AdminDSN: pg.Admin, MaxConns: 4,
	}, registerWidget)
	if err != nil {
		t.Fatalf("open PostgreSQL store: %v", err)
	}
	defer raw.Close() //nolint:errcheck

	tenant := provisionTenant(t, raw, "system-admin-revoked-"+uniqueSuffix())
	provisionTenant(t, raw, "system-admin-hidden-"+uniqueSuffix())
	ss := raw.(*sqlStore)
	adminRole := ss.directoryAdminRole.Role
	if !ss.directoryAdminRole.Known || adminRole != pg.Result.AdminPosture.Role {
		t.Fatalf("boot AdminDSN identity = %+v, want exact %q",
			ss.directoryAdminRole, pg.Result.AdminPosture.Role)
	}

	super, err := sql.Open("pgx", pg.Superuser)
	if err != nil {
		t.Fatalf("open PostgreSQL superuser: %v", err)
	}
	defer super.Close() //nolint:errcheck
	// Restore both role properties before pgtest tears down its temporary role,
	// including when an assertion below fails.
	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		if _, cleanupErr := super.ExecContext(
			cleanupCtx, "ALTER ROLE "+quoteIdent(adminRole)+" BYPASSRLS",
		); cleanupErr != nil {
			t.Errorf("restore AdminDSN BYPASSRLS: %v", cleanupErr)
		}
		if _, cleanupErr := super.ExecContext(
			cleanupCtx,
			"ALTER ROLE "+quoteIdent(adminRole)+" IN DATABASE "+
				quoteIdent(pg.Database)+" RESET app.tenant_id",
		); cleanupErr != nil {
			t.Errorf("reset AdminDSN tenant preset: %v", cleanupErr)
		}
	}()

	if _, err := super.ExecContext(
		ctx,
		"ALTER ROLE "+quoteIdent(adminRole)+" IN DATABASE "+quoteIdent(pg.Database)+
			" SET app.tenant_id TO "+systemAdminTestQuoteLiteral(tenant.String()),
	); err != nil {
		t.Fatalf("preset AdminDSN tenant identity: %v", err)
	}
	if _, err := super.ExecContext(
		ctx, "ALTER ROLE "+quoteIdent(adminRole)+" NOBYPASSRLS",
	); err != nil {
		t.Fatalf("revoke AdminDSN BYPASSRLS: %v", err)
	}

	// Role/database defaults apply on login, so use a fresh one-connection pool
	// and prove the hostile preset is really present before exercising the API.
	hostileAdmin, err := openPGPinnedToEngineSchema(pg.Admin, 1)
	if err != nil {
		t.Fatalf("open revoked AdminDSN pool: %v", err)
	}
	defer hostileAdmin.Close() //nolint:errcheck
	var preset string
	if err := hostileAdmin.QueryRowContext(
		ctx, "SELECT pg_catalog.current_setting('app.tenant_id', true)",
	).Scan(&preset); err != nil {
		t.Fatalf("read hostile AdminDSN tenant preset: %v", err)
	}
	if preset != tenant.String() {
		t.Fatalf("hostile AdminDSN tenant preset = %q, want %q", preset, tenant)
	}

	goodAdmin := ss.adminDB
	ss.adminDB = hostileAdmin
	defer func() { ss.adminDB = goodAdmin }()
	visible, authoritative := -1, true
	enumErr := raw.System(ctx, func(sys store.SystemScope) error {
		orgs, complete, listErr := sys.ListOrgsVisible(ctx)
		visible, authoritative = len(orgs), complete
		return listErr
	})
	if !errors.Is(enumErr, store.ErrEnumerationNotAuthoritative) {
		t.Fatalf("revoked AdminDSN enumeration error = %v, want ErrEnumerationNotAuthoritative", enumErr)
	}
	if authoritative || visible != 0 {
		t.Fatalf("revoked AdminDSN enumeration = (%d,%t), want (0,false)",
			visible, authoritative)
	}
}

// TestListOrgsVisiblePostgresRejectsExactPinnedAdminFromForeignDatabase proves
// role equality is not database identity. The foreign AdminDSN is the exact role
// pinned by this Open and passes the live posture check; only the app↔admin
// database challenge can refuse it before foreign rows are certified as complete.
func TestListOrgsVisiblePostgresRejectsExactPinnedAdminFromForeignDatabase(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*postgresBootBudget)
	defer cancel()
	primary := isolatedPG(t)
	foreign := isolatedPG(t)

	// Give each isolated database the same registered schema before deliberately
	// crossing the primary application DSN with the foreign administrative DSN.
	primaryStore, err := Open(ctx, store.Config{
		Engine: store.EnginePostgres,
		DSN:    primary.App, AdminDSN: primary.Admin, MaxConns: 4,
	}, registerWidget)
	if err != nil {
		t.Fatalf("open primary PostgreSQL store: %v", err)
	}
	if err := primaryStore.Close(); err != nil {
		t.Fatalf("close primary PostgreSQL store: %v", err)
	}
	foreignStore, err := Open(ctx, store.Config{
		Engine: store.EnginePostgres,
		DSN:    foreign.App, AdminDSN: foreign.Admin, MaxConns: 4,
	}, registerWidget)
	if err != nil {
		t.Fatalf("open foreign PostgreSQL store: %v", err)
	}
	defer foreignStore.Close() //nolint:errcheck

	// ⛔ RECORD — THIS TEST CHANGED POINT, NOT SUBJECT. It answers the comment
	// above, which stays there on purpose because it stated the original intent.
	//
	// The previous wording required this Open to SUCCEED and only the
	// app↔admin challenge to refuse, late and typed, in ListOrgsVisible. The cut
	// of the cross-session work kernel moved the check to startup: the
	// directory-epoch reconciler enumerates cross-tenant during Open
	// (directoryepoch.go, called from store.go), and with a FOREIGN administrative
	// DSN that enumeration cannot be authoritative, so the boot refuses.
	//
	// WHY THE CHANGE IS ACCEPTED INSTEAD OF REVERTED, and this is what the comment above
	// is entitled to have answered:
	//
	//   · The trunk's INTEREST was DISTINGUISHABILITY, not lateness. Its
	//     wording asked for a TYPED refusal so the caller would not confuse it
	//     with any ordinary failure — and that is kept WHOLE: the Open error
	//     satisfies errors.Is(err, store.ErrEnumerationNotAuthoritative), measured,
	//     because the whole wrapping chain uses %w up to closeOnErr.
	//   · An administrative DSN that points at ANOTHER database is not an absent
	//     capability: it is an actively WRONG wiring. An absent pool degrades with an
	//     incomplete witness (directoryepoch.go does so and keeps doing so); a
	//     foreign one is rejected early. The two postures coexist because the facts are
	//     different.
	//   · The alternative —degrading the foreign case too— was built and MEASURED
	//     in a separate test: it makes the old wording pass and
	//     breaks THREE tests that the cut itself wrote to pin the early rejection.
	//     Choosing it would not have aligned anything: it would have switched sides.
	//
	// WHAT IS LOST, AND SAID: with the boot refusing, the administrative role pin
	// and the enumeration result are no longer observable from
	// here. It is the deliberate consequence of the fail-fast, not an oversight of this
	// rewrite.
	_, err = Open(ctx, store.Config{
		Engine: store.EnginePostgres,
		DSN:    primary.App, AdminDSN: foreign.Admin, MaxConns: 4,
	}, registerWidget)
	if err == nil {
		t.Fatal("the boot accepted an AdminDSN addressing a foreign database")
	}
	if !errors.Is(err, store.ErrEnumerationNotAuthoritative) {
		t.Fatalf("foreign exact-role AdminDSN error = %v, want the typed refusal "+
			"store.ErrEnumerationNotAuthoritative — a boot that refuses without its "+
			"type is indistinguishable from any other startup failure", err)
	}
	if !strings.Contains(err.Error(), "does not address the owner database") {
		t.Fatalf("the refusal does not name the measured cause: %v", err)
	}
}

func systemAdminTestQuoteLiteral(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}
