// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// targetTree is every entry under dir as a restore could change it: its path, type, mode, size and
// the SHA-256 of a file's bytes. An absent dir is one entry that says so.
func targetTree(t *testing.T, dir string) []string {
	t.Helper()
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		return []string{"<absent>"}
	}
	var out []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		line := fmt.Sprintf("%s %s %d", rel, info.Mode(), info.Size())
		if info.Mode().IsRegular() {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			line += fmt.Sprintf(" %x", sha256.Sum256(b))
		}
		out = append(out, line)
		return nil
	})
	if err != nil {
		t.Fatalf("read the target %s: %v", dir, err)
	}
	return out
}

func treeDiff(before, after []string) string {
	var b strings.Builder
	for _, s := range before {
		if !slices.Contains(after, s) {
			b.WriteString("  - " + s + "\n")
		}
	}
	for _, s := range after {
		if !slices.Contains(before, s) {
			b.WriteString("  + " + s + "\n")
		}
	}
	return b.String()
}

// A restore refused over a server's own estate leaves that estate byte for byte as it was: its checks
// read the target store, and that read made neither a -wal nor a -shm beside it.
func TestARefusedRestoreLeavesTheSeededTargetByteForByte(t *testing.T) {
	pf := drLicenseSetup(t)
	bundle, _ := backupLicensed(t, pf)
	onServer(t, drAnotherServer)
	dst := t.TempDir()
	seedDataDir(t, dst)
	before := targetTree(t, dst)
	out, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite",
		"--passphrase-file", pf, "--operator", "alice@x.io", "--reason", "INC-42")
	if err == nil {
		t.Fatalf("a restore without --force over a seeded estate was not refused:\n%s", out)
	}
	if after := targetTree(t, dst); !slices.Equal(after, before) {
		t.Fatalf("the refused restore (%v) changed the target:\n%s", err, treeDiff(before, after))
	}
}

// A restore a full disk stops is refused in words that say which disk is full and what to do, and it
// leaves the target byte for byte as it was: into an empty target on a disk with no room, into an empty
// target on a disk with room for the keys and not for the store copy, and with --force over an estate
// on a full disk. Each case runs in a user namespace on a small tmpfs (as the reviewer measured); a
// system that does not allow one skips it.
func TestARestoreAFullDiskStopsLeavesTheTargetAsItWas(t *testing.T) {
	if c := os.Getenv("OLV_TEST_FULLDISK_CASE"); c != "" {
		fullDiskChild(t, c)
		return
	}
	if err := exec.Command("unshare", "-rm", "true").Run(); err != nil {
		t.Skipf("no unprivileged user namespace here (unshare -rm: %v): the full-disk cases need one for their tmpfs", err)
	}
	pf := drLicenseSetup(t)
	bundle, _ := backupLicensed(t, pf)
	for _, c := range []string{"empty-target-no-room", "empty-target-room-for-the-keys", "force-over-an-estate"} {
		t.Run(c, func(t *testing.T) {
			mnt := t.TempDir()
			cmd := exec.Command("unshare", "-rm", "sh", "-c",
				`mount -t tmpfs -o size=64m tmpfs "$OLV_TEST_FULLDISK_MNT" && exec "$0" -test.run='^TestARestoreAFullDiskStopsLeavesTheTargetAsItWas$' -test.v -test.count=1`,
				os.Args[0])
			cmd.Env = append(os.Environ(), "OLV_TEST_FULLDISK_CASE="+c, "OLV_TEST_FULLDISK_MNT="+mnt,
				"OLV_TEST_FULLDISK_BUNDLE="+bundle, "OLV_TEST_FULLDISK_PASS="+pf)
			out, err := cmd.CombinedOutput()
			if err != nil || !strings.Contains(string(out), "--- PASS: TestARestoreAFullDiskStopsLeavesTheTargetAsItWas") {
				t.Fatalf("case %s: %v\n%s", c, err, out)
			}
			t.Logf("%s", out)
		})
	}
}

// fullDiskChild is one full-disk case, run as root of a user namespace over its own tmpfs.
func fullDiskChild(t *testing.T, c string) {
	mnt, bundle, pf := os.Getenv("OLV_TEST_FULLDISK_MNT"), os.Getenv("OLV_TEST_FULLDISK_BUNDLE"), os.Getenv("OLV_TEST_FULLDISK_PASS")
	drLicenseSetup(t)
	onServer(t, drAnotherServer)
	dst := filepath.Join(mnt, "olivares")
	args := []string{"restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf}
	if c == "force-over-an-estate" {
		if err := os.Mkdir(dst, 0o700); err != nil {
			t.Fatal(err)
		}
		seedDataDir(t, dst)
		args = append(args, "--force", "--operator", "alice@x.io", "--reason", "INC-42")
	}
	free := func() int64 {
		var st syscall.Statfs_t
		if err := syscall.Statfs(mnt, &st); err != nil {
			t.Fatal(err)
		}
		return int64(st.Bavail) * int64(st.Bsize)
	}
	// Fill the disk, then give back what the case leaves free.
	filler := filepath.Join(mnt, "filler")
	f, err := os.OpenFile(filler, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	chunk := make([]byte, 1<<20)
	for {
		if _, err := f.Write(chunk); err != nil {
			if !errors.Is(err, syscall.ENOSPC) {
				t.Fatal(err)
			}
			break
		}
	}
	_ = f.Close()
	if c == "empty-target-room-for-the-keys" {
		const leave = 256 << 10
		info, err := os.Stat(filler)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(filler, info.Size()-leave); err != nil {
			t.Fatal(err)
		}
		// The case's own precondition: the keys and the VCS exclusion fit, the store copy does not.
		storeSize, keys := bundleSizes(t, bundle, pf)
		if room := free(); room < int64(keys+2)*4096 || room >= storeSize {
			t.Fatalf("precondition: %d bytes free, want room for %d keys and less than the store's %d bytes", room, keys, storeSize)
		}
	}
	t.Logf("case %s: %d bytes free", c, free())
	before := targetTree(t, dst)
	out, rerr := runDR(t, args...)
	t.Logf("restore output:\n%s\nerror: %v", out, rerr)
	if rerr == nil {
		t.Fatal("a restore on a full disk was not refused")
	}
	for _, want := range []string{"nothing was restored: a filesystem this restore writes to has no room for what it writes there", "bytes are free", "free that much space there, then run this restore again"} {
		if !strings.Contains(rerr.Error(), want) {
			t.Errorf("the full-disk refusal does not say %q: %v", want, rerr)
		}
	}
	if after := targetTree(t, dst); !slices.Equal(after, before) {
		t.Fatalf("the refused restore changed the target:\n%s", treeDiff(before, after))
	}
}

// bundleSizes is the bundle's store size and how many keys it carries, from its manifest.
func bundleSizes(t *testing.T, bundle, _ string) (store int64, keys int) {
	t.Helper()
	m, _, err := openAndCheckBundle(bundle, t.TempDir())
	if err != nil {
		t.Fatalf("open the bundle: %v", err)
	}
	return m.Store.SizeBytes, len(m.Keys)
}
