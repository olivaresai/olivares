// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// verifyTenant is the structural verdict of one tenant's chain.
func verifyTenant(t *testing.T, st store.Store, tenant model.TenantID) store.VerifyReport {
	t.Helper()
	var rep store.VerifyReport
	if err := st.System(context.Background(), func(sys store.SystemScope) error {
		var err error
		rep, err = sys.Verify(context.Background(), tenant, 1)
		return err
	}); err != nil {
		t.Fatalf("verify: %v", err)
	}
	return rep
}

// The newest entries deleted under a live head: the next write (any sign-in, the
// checkpoint an engine writes when it starts) used to join the chain after the last
// surviving row and move the recorded head down to it, which erased the one record of
// the cut, and verify answered ok. It now continues from the recorded head, so the cut
// stays where it was made, a gap every later verify names.
func TestAuditAppendAfterATailCutKeepsTheCutVisible(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "audit.db")
	st := openFileStore(t, dsn)
	tenant := provisionTenant(t, st, "acme") // seq 1
	appendN(t, st, tenant, 5)                // seq 2..6
	_ = st.Close()

	raw, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec("DROP TRIGGER audit_events_no_delete"); err != nil {
		t.Fatalf("drop trigger: %v", err)
	}
	if _, err := raw.Exec("DELETE FROM audit_events WHERE tenant_id = ? AND seq >= 5", tenant.String()); err != nil {
		t.Fatalf("cut the tail: %v", err)
	}
	_ = raw.Close()

	st = openFileStore(t, dsn)
	defer st.Close()
	if rep := verifyTenant(t, st, tenant); rep.OK || rep.Reason != "tail-truncated" || rep.BreakAt != 5 {
		t.Fatalf("before the next write: verify = %+v, want tail-truncated at 5", rep)
	}
	appendN(t, st, tenant, 2)
	if rep := verifyTenant(t, st, tenant); rep.OK || rep.Reason != "seq-gap" || rep.BreakAt != 5 {
		t.Fatalf("after the next write: verify = %+v, want seq-gap at 5 (the cut, still visible)", rep)
	}
	var head store.HeadRef
	if err := st.View(context.Background(), tenant, func(sc store.Scope) error {
		var ok bool
		head, ok, err = sc.Audit().Head(context.Background())
		if !ok && err == nil {
			t.Fatal("no head after the writes")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if head.Seq != 8 {
		t.Fatalf("the writes after the cut landed at %d, want 7 and 8: after the recorded head 6", head.Seq)
	}
}

// The same on PostgreSQL: the cut is made by a superuser with the ledger's guards off,
// the shape a database administrator's DELETE leaves.
func TestAuditAppendAfterATailCutKeepsTheCutVisiblePostgres(t *testing.T) {
	dsns := isolatedPG(t)
	ctx := context.Background()
	st, err := Open(ctx, store.Config{Engine: store.EnginePostgres, DSN: dsns.App, OwnerDSN: dsns.Owner, AdminDSN: dsns.Admin, MaxConns: 4}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	tenant := provisionTenant(t, st, "cut-"+uniqueSuffix())
	appendN(t, st, tenant, 5)
	head := verifyTenant(t, st, tenant).Checked // seq 1..head, no gap yet
	if head < 6 {
		t.Fatalf("fixture head %d, want at least 6", head)
	}

	super := guardPGProbe(t, dsns.Superuser)
	tx, err := super.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		"ALTER TABLE public.audit_events DISABLE TRIGGER USER",
		"DELETE FROM public.audit_events WHERE tenant_id = $1 AND seq >= $2",
		"ALTER TABLE public.audit_events ENABLE TRIGGER USER",
	} {
		args := []any{}
		if stmt[0] == 'D' {
			args = []any{tenant.String(), head - 1}
		}
		if _, err := tx.ExecContext(ctx, stmt, args...); err != nil {
			_ = tx.Rollback()
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	if rep := verifyTenant(t, st, tenant); rep.OK || rep.Reason != "tail-truncated" || rep.BreakAt != head-1 {
		t.Fatalf("before the next write: verify = %+v, want tail-truncated at %d", rep, head-1)
	}
	appendN(t, st, tenant, 2)
	if rep := verifyTenant(t, st, tenant); rep.OK || rep.Reason != "seq-gap" || rep.BreakAt != head-1 {
		t.Fatalf("after the next write: verify = %+v, want seq-gap at %d", rep, head-1)
	}
}
