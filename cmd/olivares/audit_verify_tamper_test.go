// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// tamperReport is the part of `olivares audit verify`'s report a tamper test reads.
// The chain and checkpoint reports carry Go field names; encoding/json matches them
// without regard to case.
type tamperReport struct {
	Status string `json:"status"`
	Chain  struct {
		OK      bool
		BreakAt int64
		Reason  string
	} `json:"chain"`
	Checkpoints struct {
		Checkpoints int
	} `json:"checkpoints"`
}

// tamperFixture is a server whose ledger holds a signed checkpoint with entries on both
// sides of it, closed as a stopped service leaves it.
type tamperFixture struct {
	dir    string
	tenant model.TenantID
	head   int64
}

// seedTamperFixture boots a server in dir, records entries, anchors them with the
// engine's own checkpoint, records more and stops: the shape of a server that ran for
// a while.
func seedTamperFixture(t *testing.T, dir string) tamperFixture {
	t.Helper()
	ctx := context.Background()
	prepareCompositionTestBoot(t)
	eng, err := boot(ctx, bootConfig{DataDir: dir, Engine: "sqlite", Version: "test", Logger: discardLog(), DemoSeed: true})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	tenant := eng.demoTenant
	tamperAppend(t, eng, tenant, 12)
	if _, ok, err := eng.signer.Checkpoint(ctx, eng.store, tenant); err != nil || !ok {
		_ = eng.Close()
		t.Fatalf("checkpoint: ok=%v err=%v", ok, err)
	}
	tamperAppend(t, eng, tenant, 6)
	head := tamperHead(t, eng, tenant)
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}
	return tamperFixture{dir: dir, tenant: tenant, head: head}
}

func tamperAppend(t *testing.T, eng *engine, tenant model.TenantID, n int) {
	t.Helper()
	ctx := context.Background()
	if err := eng.store.Mutate(ctx, tenant, func(sc store.Scope) error {
		for i := 0; i < n; i++ {
			if _, err := sc.Audit().Append(ctx, model.AuditDraft{
				Actor: "user:emma", ActorKind: model.ActorUser, Action: "agent.update", TargetKind: "core.agent",
			}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("append: %v", err)
	}
}

func tamperHead(t *testing.T, eng *engine, tenant model.TenantID) int64 {
	t.Helper()
	var head int64
	if err := eng.store.View(context.Background(), tenant, func(sc store.Scope) error {
		h, ok, err := sc.Audit().Head(context.Background())
		head = h.Seq
		if err == nil && !ok {
			t.Fatal("the fixture has no head")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return head
}

// restartTamperFixture starts the server again as serve does: the checkpointer's
// startup checkpoint, a sign-in's worth of entries, and the final checkpoint of a
// graceful stop. None of it may hide what was done to the ledger while it was down.
func restartTamperFixture(t *testing.T, f tamperFixture) {
	t.Helper()
	ctx := context.Background()
	prepareCompositionTestBoot(t)
	eng, err := boot(ctx, bootConfig{DataDir: f.dir, Engine: "sqlite", Version: "test", Logger: discardLog()})
	if err != nil {
		t.Fatalf("boot after the edit: %v", err)
	}
	cp := startCheckpointer(eng.signer, eng.store, time.Hour, discardLog(), nil)
	cp.trigger()
	tamperAppend(t, eng, f.tenant, 2)
	stopCtx, cancel := context.WithTimeout(ctx, finalCheckpointBound)
	cp.stop(stopCtx)
	cancel()
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}
}

func verifyTamperFixture(t *testing.T, f tamperFixture) tamperReport {
	t.Helper()
	isolateAuditVerifyTenant(t)
	prepareCompositionTestBoot(t)
	out, err := runAuditVerifyCLI(t, "--data-dir", f.dir, "--tenant", f.tenant.String(), "--strict")
	var rep tamperReport
	if jerr := json.Unmarshal([]byte(out), &rep); jerr != nil {
		t.Fatalf("audit verify printed no report (err %v): %v\n%s", err, jerr, out)
	}
	if rep.Status != "ok" && err == nil {
		t.Fatalf("audit verify --strict answered %q with exit 0:\n%s", rep.Status, out)
	}
	return rep
}

// tamperOpen opens the ledger file as someone with write access to it would: bound to
// the tenant (the isolation guard of raw writes) and with the append-only guards lifted.
// The returned function puts the guards back, so the schema the engine opens next is
// the pristine one and the edit is the quiet kind.
func tamperOpen(t *testing.T, f tamperFixture) (*sql.DB, func()) {
	t.Helper()
	raw, err := sql.Open("sqlite", filepath.Join(f.dir, "olivares.db"))
	if err != nil {
		t.Fatal(err)
	}
	raw.SetMaxOpenConns(1)
	tamperExec(t, raw, "DELETE FROM _scope_tenant")
	tamperExec(t, raw, "INSERT INTO _scope_tenant(tenant_id) VALUES(?)", f.tenant.String())
	rows, err := raw.Query(`SELECT name, sql FROM sqlite_master
		WHERE type = 'trigger' AND tbl_name = 'audit_events' AND (name LIKE '%_no_update' OR name LIKE '%_no_delete')`)
	if err != nil {
		t.Fatal(err)
	}
	var guards [][2]string
	for rows.Next() {
		var name, ddl string
		if err := rows.Scan(&name, &ddl); err != nil {
			t.Fatal(err)
		}
		guards = append(guards, [2]string{name, ddl})
	}
	_ = rows.Close()
	if len(guards) != 2 {
		t.Fatalf("append-only guards found: %v, want the update and the delete guard", guards)
	}
	for _, g := range guards {
		tamperExec(t, raw, "DROP TRIGGER "+g[0])
	}
	return raw, func() {
		for _, g := range guards {
			tamperExec(t, raw, g[1])
		}
		_ = raw.Close()
	}
}

func tamperExec(t *testing.T, raw *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := raw.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

// The four ways to change a signed record: edit an entry, remove one, reorder two, cut
// the newest off. Each one makes `olivares audit verify` fail and name the first entry
// it no longer vouches for, on the server where it was done, after that server restarts
// (its startup checkpoint, new entries and the final checkpoint of its stop), and on a
// server restored from that one's backup, before and after it restarts.
func TestAuditVerifyNamesEveryTamperBeforeAndAfterARestartAndARestore(t *testing.T) {
	type tamper struct {
		name  string
		apply func(t *testing.T, raw *sql.DB, f tamperFixture) int64 // the first sequence verify must name
		// before is the reason verify gives on the stopped server; after, once it ran again.
		before, after []string
	}
	cases := []tamper{
		{"edited", func(t *testing.T, raw *sql.DB, f tamperFixture) int64 {
			at := f.head - 9 // under the checkpoint
			tamperExec(t, raw, "UPDATE audit_events SET action = 'agent.delete' WHERE tenant_id = ? AND seq = ?", f.tenant.String(), at)
			return at
		}, []string{"hash-mismatch"}, []string{"hash-mismatch"}},
		{"removed", func(t *testing.T, raw *sql.DB, f tamperFixture) int64 {
			at := f.head - 9
			tamperExec(t, raw, "DELETE FROM audit_events WHERE tenant_id = ? AND seq = ?", f.tenant.String(), at)
			return at
		}, []string{"seq-gap"}, []string{"seq-gap"}},
		{"reordered", func(t *testing.T, raw *sql.DB, f tamperFixture) int64 {
			at := f.head - 9
			tamperExec(t, raw, "UPDATE audit_events SET seq = 1099511627776 WHERE tenant_id = ? AND seq = ?", f.tenant.String(), at)
			tamperExec(t, raw, "UPDATE audit_events SET seq = ? WHERE tenant_id = ? AND seq = ?", at, f.tenant.String(), at+1)
			tamperExec(t, raw, "UPDATE audit_events SET seq = ? WHERE tenant_id = ? AND seq = 1099511627776", at+1, f.tenant.String())
			return at
		}, []string{"prev-mismatch", "hash-mismatch"}, []string{"prev-mismatch", "hash-mismatch"}},
		{"truncated", func(t *testing.T, raw *sql.DB, f tamperFixture) int64 {
			at := f.head - 2 // the newest entries, past the checkpoint
			tamperExec(t, raw, "DELETE FROM audit_events WHERE tenant_id = ? AND seq >= ?", f.tenant.String(), at)
			return at
		}, []string{"tail-truncated"}, []string{"seq-gap"}},
	}

	origins := map[string]func(t *testing.T) tamperFixture{
		"this server": func(t *testing.T) tamperFixture {
			return seedTamperFixture(t, seededAuditDataDir(t))
		},
		"a server restored from its backup": restoredTamperFixture,
	}
	for origin, seed := range origins {
		for _, c := range cases {
			t.Run(origin+"/"+c.name, func(t *testing.T) {
				f := seed(t)
				if rep := verifyTamperFixture(t, f); rep.Status != "ok" || rep.Checkpoints.Checkpoints == 0 {
					t.Fatalf("the untouched ledger is not attested: %+v", rep)
				}
				raw, done := tamperOpen(t, f)
				at := c.apply(t, raw, f)
				done()

				rep := verifyTamperFixture(t, f)
				if rep.Status != "corrupt" || rep.Chain.OK || rep.Chain.BreakAt != at || !slices.Contains(c.before, rep.Chain.Reason) {
					t.Fatalf("stopped server: verify = %+v, want corrupt at %d (%v)", rep, at, c.before)
				}
				restartTamperFixture(t, f)
				rep = verifyTamperFixture(t, f)
				if rep.Status != "corrupt" || rep.Chain.OK || rep.Chain.BreakAt != at || !slices.Contains(c.after, rep.Chain.Reason) {
					t.Fatalf("after a restart: verify = %+v, want corrupt at %d (%v)", rep, at, c.after)
				}
			})
		}
	}
}

// restoredTamperFixture backs up a server through its console and restores the bundle
// on a clean data directory with `olivares dr restore`, as a move to a new host does.
func restoredTamperFixture(t *testing.T) tamperFixture {
	t.Helper()
	previous := version
	version = "1.10.1" // the restore compares the bundle's engine version with the binary's
	t.Cleanup(func() { version = previous })
	ctx := context.Background()
	const passphrase = "tamper backup passphrase"
	src := seedTamperFixture(t, seededAuditDataDir(t))
	prepareCompositionTestBoot(t)
	eng, err := boot(ctx, bootConfig{DataDir: src.dir, Engine: "sqlite", Version: version, Logger: discardLog()})
	if err != nil {
		t.Fatalf("boot the source: %v", err)
	}
	if _, err := eng.authr.BootstrapSuperadmin(ctx, demoEmail, demoPassword); err != nil {
		_ = eng.Close()
		t.Fatalf("bootstrap superadmin: %v", err)
	}
	handler := eng.api.Handler()
	bundle := consoleBackupBundle(t, handler, consoleLogin(t, handler), passphrase)
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}
	bundlePath := filepath.Join(t.TempDir(), "server.drbundle")
	if err := os.WriteFile(bundlePath, bundle, 0o600); err != nil {
		t.Fatal(err)
	}
	passFile := filepath.Join(t.TempDir(), "passphrase")
	if err := os.WriteFile(passFile, []byte(passphrase), 0o600); err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	prepareCompositionTestBoot(t)
	if out, err := runCLI(t, "dr", "restore", "--in", bundlePath, "--data-dir", target, "--passphrase-file", passFile); err != nil {
		t.Fatalf("restore on a clean server: %v\n%s", err, out)
	}
	f := tamperFixture{dir: target, tenant: src.tenant}
	prepareCompositionTestBoot(t)
	eng, err = boot(ctx, bootConfig{DataDir: target, Engine: "sqlite", Version: version, Logger: discardLog()})
	if err != nil {
		t.Fatalf("boot the restored server: %v", err)
	}
	f.head = tamperHead(t, eng, f.tenant)
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}
	return f
}
