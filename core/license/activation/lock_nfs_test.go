// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package activation

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// likeNFS makes flock(2) answer as it does on NFS: an exclusive lock is for a descriptor open for
// writing only.
func likeNFS(t *testing.T) {
	t.Helper()
	flockCall = func(fd, how int) error {
		flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
		if err != nil {
			return err
		}
		if how&syscall.LOCK_EX != 0 && flags&unix.O_ACCMODE == unix.O_RDONLY {
			return syscall.EBADF
		}
		return syscall.Flock(fd, how)
	}
	t.Cleanup(func() { flockCall = syscall.Flock })
}

// Servers that share a data directory have it on NFS. The license is renewed there, one writer keeps
// every other one out, and a reader (the edition switcher) takes its lock.
func TestALicenseIsRenewedOnNFS(t *testing.T) {
	likeNFS(t)
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	dir, before, _ := activatedServer(t, priv, now.Add(-time.Hour))
	r := &Refresher{
		DataDir: dir,
		Client: func() (RefreshClient, error) {
			return fakeRefreshClient{fn: func(context.Context, RefreshRequest) (Refreshed, error) {
				return Refreshed{License: signTestCred(t, priv, "inst_0123456789abcdef01234567", now, 72*time.Hour), RefreshAfter: now.Add(12 * time.Hour)}, nil
			}}, nil
		},
		Fingerprint: func() (string, error) { return strings.Repeat("f", 64), nil },
		TrustedKeys: func() []ed25519.PublicKey { return []ed25519.PublicKey{pub} },
		Now:         func() time.Time { return now },
	}
	if res, err := r.RefreshOnce(context.Background(), true, 0); err != nil || res.Outcome != RefreshOutcomeRenewed {
		t.Fatalf("the renewal: %+v, %v", res, err)
	}
	if after, err := os.ReadFile(filepath.Join(dir, "license.key")); err != nil || strings.TrimSpace(string(after)) == before {
		t.Fatalf("the renewed license was not stored (%v)", err)
	}

	release, err := Serialize(context.Background(), dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	orig := RequestWait
	t.Cleanup(func() { RequestWait = orig })
	RequestWait = 100 * time.Millisecond
	if _, err := Serialize(context.Background(), dir, nil); !errors.Is(err, ErrActivationInProgress) {
		t.Fatalf("a second writer while the first one works: %v, want ErrActivationInProgress", err)
	}
	if err := ReadLocked(dir, func() error { return nil }); err != nil {
		t.Fatalf("a reader: %v", err)
	}
}

// An account that may only read a lock file takes the lock on a local file system. On NFS it cannot, and
// the refusal has the command that repairs the file.
func TestALockFileThatMayOnlyBeReadOnNFSNamesItsRepair(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root opens every file for writing")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, ActivationLockFile)
	if err := os.WriteFile(path, nil, 0o444); err != nil {
		t.Fatal(err)
	}
	unlock, err := lockActivation(dir, true, false)
	if err != nil {
		t.Fatalf("on a local file system: %v", err)
	}
	unlock()

	likeNFS(t)
	if _, err = lockActivation(dir, true, false); !errors.Is(err, fs.ErrPermission) ||
		!strings.HasPrefix(err.Error(), "cannot open "+path) || !strings.Contains(err.Error(), "Repair with: sudo chown ") {
		t.Fatalf("on NFS: %v", err)
	}
}
