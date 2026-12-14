// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package main

import (
	"bytes"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// A restore onto a PostgreSQL server makes the same checks before it writes anything, for the data
// directory it writes its keys and files into and for the registered folders it restores: each must
// have room for what lands on it and must not lie under a mount point the system declares with
// nothing mounted there. Each refusal is exit 5, before pg_restore runs: the target database holds no
// table afterwards, and the data directory and the folder's place are as they were. With room, and
// with the disks mounted, the same restore completes: the estate is in the database and the folder's
// file is back.
func TestAPostgresRestoreChecksRoomAndMountsBeforeItWrites(t *testing.T) {
	asRootOfAMountNamespace(t, func(t *testing.T) {
		stampVersion(t)
		base, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		src := newPGSplitFixture(t, "src", false)
		srcDir := t.TempDir()
		src.seed(t, srcDir)
		srv := filepath.Join(base, "srv")
		folder := filepath.Join(srv, "docs")
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
		body := make([]byte, 2<<20)
		if _, err := rand.Read(body); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, "big.bin"), body, 0o640); err != nil {
			t.Fatal(err)
		}
		registerFolderIn(t, bootConfig{DataDir: srcDir, Engine: "postgres", DSN: src.appDSN, OwnerDSN: src.ownerDSN,
			AdminDSN: src.adminDSN, Version: "test"}, "docs", folder, "rw", nil)
		bundle := filepath.Join(t.TempDir(), "b.drbundle")
		pf := passphraseFile(t)
		args := append([]string{"backup", "--data-dir", srcDir}, src.drArgs()...)
		args = append(args, "--pg-dump", src.bin("pg_dump"), "--out", bundle, "--passphrase-file", pf)
		if out, err := runDR(t, args...); err != nil {
			t.Fatalf("dr backup: %v\n%s", err, out)
		}
		// The second machine: the folder's place is empty.
		if err := os.RemoveAll(srv); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(srv, 0o755); err != nil {
			t.Fatal(err)
		}

		dst := newPGSplitFixture(t, "dst", false)
		restore := func(dataDir string) (string, error) {
			rargs := append([]string{"restore", "--data-dir", dataDir}, dst.drArgs()...)
			return runDR(t, append(rargs, "--pg-restore", dst.bin("pg_restore"), "--in", bundle, "--passphrase-file", pf)...)
		}
		noTables := func(leg string) {
			t.Helper()
			if n := dst.superScalar(t, `SELECT count(*) FROM pg_catalog.pg_class c
			   JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
			  WHERE n.nspname = 'public' AND c.relkind IN ('r','p')`); n != 0 {
				t.Fatalf("%s: a refused restore wrote %d tables into the PostgreSQL target", leg, n)
			}
		}

		// The data directory without room: on a filesystem of 1 MiB.
		small := filepath.Join(base, "small")
		if err := os.Mkdir(small, 0o700); err != nil {
			t.Fatal(err)
		}
		mountTmpfs(t, small, 0, "1m")
		t.Cleanup(func() { _ = unix.Unmount(small, unix.MNT_DETACH) })
		before := dataDirState(t, small)
		out, err := restore(small)
		refusedUnchanged(t, small, before, err, out, "nothing was restored", "the filesystem mounted at "+small+":", "bytes are free")
		noTables("data directory without room")
		emptyDir(t, srv)

		// The data directory's mount missing: a mount point /etc/fstab declares, with nothing mounted.
		disk := filepath.Join(base, "disk")
		if err := os.Mkdir(disk, 0o700); err != nil {
			t.Fatal(err)
		}
		fstab := filepath.Join(t.TempDir(), "fstab")
		if err := os.WriteFile(fstab, []byte("tmpfs "+disk+" tmpfs size=64m,nofail 0 0\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := unix.Mount(fstab, "/etc/fstab", "", unix.MS_BIND, ""); err != nil {
			t.Skipf("no /etc/fstab to stand in for here: %v", err)
		}
		before = dataDirState(t, disk)
		out, err = restore(disk)
		refusedUnchanged(t, disk, before, err, out, "nothing was restored",
			"the data directory ("+disk+"): "+disk+" is a mount point in /etc/fstab and is not mounted",
			"mount it, then run this restore again: sudo mount "+disk)
		noTables("data directory's mount missing")
		emptyDir(t, srv)
		mountTmpfs(t, disk, 0, "64m")
		t.Cleanup(func() { _ = unix.Unmount(disk, unix.MNT_DETACH) })

		// The folder without room: its place on a filesystem of 256 KiB, for a file of 2 MiB.
		mountTmpfs(t, srv, 0, "256k")
		before = dataDirState(t, disk)
		out, err = restore(disk)
		refusedUnchanged(t, disk, before, err, out, "nothing was restored", "the filesystem mounted at "+srv+":",
			"bytes are free", "folder docs ("+folder+")")
		noTables("folder without room")
		emptyDir(t, srv)
		if err := unix.Unmount(srv, unix.MNT_DETACH); err != nil {
			t.Fatal(err)
		}

		// The folder's mount missing: /etc/fstab declares srv too, and nothing is mounted there.
		if err := os.WriteFile(fstab, []byte("tmpfs "+disk+" tmpfs size=64m,nofail 0 0\ntmpfs "+srv+" tmpfs size=16m,nofail 0 0\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		out, err = restore(disk)
		refusedUnchanged(t, disk, before, err, out, "nothing was restored",
			"folder docs ("+folder+"): "+srv+" is a mount point in /etc/fstab and is not mounted",
			"mount it, then run this restore again: sudo mount "+srv)
		noTables("folder's mount missing")
		emptyDir(t, srv)

		// The ways out: the disks mounted, with room. The same restore completes.
		mountTmpfs(t, srv, 0, "16m")
		t.Cleanup(func() { _ = unix.Unmount(srv, unix.MNT_DETACH) })
		if out, err := restore(disk); err != nil {
			t.Fatalf("the restore with the disks mounted and room: %v\n%s", err, out)
		}
		if n := dst.superScalar(t, `SELECT count(*) FROM pg_catalog.pg_class c
		   JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
		  WHERE n.nspname = 'public' AND c.relkind IN ('r','p')`); n == 0 {
			t.Fatal("the restore reported success and the PostgreSQL target holds no table")
		}
		if got, err := os.ReadFile(filepath.Join(folder, "big.bin")); err != nil || !bytes.Equal(got, body) {
			t.Fatalf("the folder's file after the restore: %d bytes, err=%v", len(got), err)
		}
	})
}
