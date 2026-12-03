// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

const holdStoreEnv = "OLIVARES_TEST_DR_HOLD_STORE"

// TestDRRestoreHelperHoldsTheStore is not a test: run as a child process with
// holdStoreEnv set, it is the engine of an installation, booted on that data directory
// and writing to its store until it is killed.
func TestDRRestoreHelperHoldsTheStore(t *testing.T) {
	dir := os.Getenv(holdStoreEnv)
	if dir == "" {
		t.Skip("child helper: reached only through " + holdStoreEnv + ", which TestDRRestoreMovesTheOldEstatesWALAsideWithItsDatabase sets when it runs the engine as its own process")
	}
	ctx := context.Background()
	eng, err := boot(ctx, bootConfig{DataDir: dir, Engine: "sqlite", Version: "test"})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	var tid model.TenantID
	if err := eng.store.System(ctx, func(sys store.SystemScope) error {
		o, e := sys.CreateOrg(ctx, model.Org{Name: "live", Slug: "live", Status: model.StatusActive})
		tid = o.TenantID
		return e
	}); err != nil {
		t.Fatal(err)
	}
	if err := eng.store.Mutate(ctx, tid, func(sc store.Scope) error {
		for range 8 {
			if _, err := sc.Audit().Append(ctx, model.AuditDraft{Actor: "user:x", ActorKind: "user", Action: "agent.create", TargetKind: "core.agent"}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	os.Stdout.WriteString("engine-ready\n")
	_, _ = io.Copy(io.Discard, os.Stdin) // until the parent kills it
}

// startEngineOn runs the engine of dataDir in its own process, as the service does.
func startEngineOn(t *testing.T, dataDir string) *exec.Cmd {
	t.Helper()
	child := exec.Command(os.Args[0], "-test.run=^TestDRRestoreHelperHoldsTheStore$", "-test.count=1")
	child.Env = append(os.Environ(), holdStoreEnv+"="+dataDir)
	stdin, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	child.Stderr = &stderr
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stdin.Close(); _ = child.Process.Kill(); _ = child.Wait() })
	ready := make(chan bool, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			if strings.Contains(sc.Text(), "engine-ready") {
				ready <- true
				return
			}
		}
		ready <- false
	}()
	select {
	case ok := <-ready:
		if !ok {
			t.Fatalf("the engine process ended before it was ready:\n%s", stderr.String())
		}
	case <-time.After(2 * time.Minute):
		t.Fatalf("the engine process was not ready in time:\n%s", stderr.String())
	}
	return child
}

// TestDRRestoreMovesTheOldEstatesWALAsideWithItsDatabase is journey 1's restore on S2 as
// real use ran it: the service of the package's first boot stopped without merging its
// write-ahead log (a crash, a kill, or an engine that kept writing to the database a
// restore had already replaced), so olivares.db-wal and -shm stay in the data directory.
// The restore replaced olivares.db and left them beside it; SQLite replayed the old
// estate's log into the restored database, the image was malformed, and every retry failed
// the same way.
//
// The restore now moves the old -wal and -shm aside with the old database, as
// *.pre-restore-*, and the restored store verifies.
func TestDRRestoreMovesTheOldEstatesWALAsideWithItsDatabase(t *testing.T) {
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })

	src := t.TempDir()
	seedDataDir(t, src)
	pf := filepath.Join(t.TempDir(), "pass")
	if err := os.WriteFile(pf, []byte("a strong DR passphrase\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(t.TempDir(), "s.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}

	// S2: a clean install whose engine wrote its own estate and died without merging
	// its write-ahead log.
	s2 := t.TempDir()
	engine := startEngineOn(t, s2)
	if err := engine.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	_ = engine.Wait()
	db := filepath.Join(s2, "olivares.db")
	if info, err := os.Stat(db + "-wal"); err != nil || info.Size() == 0 {
		t.Fatalf("the killed engine left no WAL to test against (%v)", err)
	}
	out, err := runDR(t, "restore", "--in", bundle, "--data-dir", s2, "--engine", "sqlite", "--passphrase-file", pf,
		"--force", "--operator", "IT", "--reason", "journey 1 restore")
	if err != nil || !strings.Contains(out, "restore verified") {
		t.Fatalf("restore beside the old estate's unmerged WAL: %v\n%s", err, out)
	}
	for _, side := range []string{"-wal", "-shm"} {
		if moved, _ := filepath.Glob(filepath.Join(s2, "olivares.db"+side+".pre-restore-*")); len(moved) != 1 {
			t.Errorf("the old estate's olivares.db%s was not kept aside with its database: %v", side, moved)
		}
	}
}
