// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
)

// The engine's PostgreSQL client programs reach its database and the dump in backups/, which no other generic program
// it runs may: on the Olivares Server they start in olivares_pgbackup_t, never in the engine's command domain, where its
// MCP stdio servers run and which the policy refuses the database's port (N-ENGCMD-ENGINE-DB). Every start of pg_dump
// and pg_restore names that domain: a backup's dump, the checks of its contents and of its folders, and a restore with
// its list of contents.
func TestThePostgreSQLClientsTheEngineRunsEnterTheirOwnDomain(t *testing.T) {
	type start struct{ program, arg, domain string }
	var started []start
	saved := startPgClient
	startPgClient = func(cmd *exec.Cmd, domain string) error {
		s := start{program: filepath.Base(cmd.Path), domain: domain}
		if len(cmd.Args) > 1 {
			s.arg = cmd.Args[1]
		}
		started = append(started, s)
		return cmd.Start()
	}
	t.Cleanup(func() { startPgClient = saved })

	dir := t.TempDir()
	stub := func(name string) string {
		t.Helper()
		bin := filepath.Join(dir, name)
		if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		return bin
	}
	pgDump, pgRestore := stub("pg_dump"), stub("pg_restore")
	dump := filepath.Join(dir, "snapshot.pgcustom")
	ctx := context.Background()
	const dsn = "postgres://u:p@127.0.0.1:1/db"

	if err := runPgDump(ctx, pgDump, dsn, dump); err != nil {
		t.Fatalf("backup: %v", err)
	}
	// The stand-in prints no contents: the checks refuse the dump after the program ran, which is not what is asked here.
	_ = classifyPGArchive(ctx, pgRestore, dump, &drPayloadProof{})
	_, _ = pgDumpFolders(ctx, pgRestore, dump)
	if err := runPgRestoreInto(ctx, pgRestore, dsn, dump, false); err != nil {
		t.Fatalf("restore: %v", err)
	}

	want := []start{
		{"pg_dump", "--format=custom", coreconfine.PgBackupDomain},
		{"pg_restore", "--list", coreconfine.PgBackupDomain},
		{"pg_restore", "--data-only", coreconfine.PgBackupDomain},
		{"pg_restore", "--list", coreconfine.PgBackupDomain},
		{"pg_restore", "--no-owner", coreconfine.PgBackupDomain},
	}
	if len(started) != len(want) {
		t.Fatalf("started %+v; want %+v", started, want)
	}
	for i := range want {
		if started[i] != want[i] {
			t.Errorf("start %d = %+v; want %+v", i, started[i], want[i])
		}
	}
	if coreconfine.PgBackupDomain != "olivares_pgbackup_t" {
		t.Fatalf("PgBackupDomain = %q; the policy (appliance/selinux) names olivares_pgbackup_t", coreconfine.PgBackupDomain)
	}
}
