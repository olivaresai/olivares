// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

func seedGitReadFile(t *testing.T, path string, mode fs.FileMode, modTime time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("username=x-access-token\npassword=tok\n"), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, modTime, modTime); err != nil {
		t.Fatal(err)
	}
}

func TestSweepStaleGitReadFiles_RemovesOnlyStaleOwned0600Orphans(t *testing.T) {
	t.Parallel()

	dataDir := t.TempDir()
	now := time.Date(2026, 12, 14, 18, 0, 0, 0, time.UTC)
	staleTime := now.Add(-2 * time.Hour)
	freshTime := now.Add(-10 * time.Minute)

	staleRun := string(model.NewID())
	activeRun := string(model.NewID())
	mixedRun := string(model.NewID())
	outsideDir := t.TempDir()

	staleCred := filepath.Join(dataDir, "run", staleRun, "git-credential-stale1")
	activeCred := filepath.Join(dataDir, "run", activeRun, "git-credential-active1")
	freshCred := filepath.Join(dataDir, "run", mixedRun, "git-credential-fresh1")
	wrongPrefix := filepath.Join(dataDir, "run", mixedRun, "pep-settings.json")
	wrongMode := filepath.Join(dataDir, "run", mixedRun, "git-credential-mode0644")
	nonRunDirCred := filepath.Join(dataDir, "run", "keep-me", "git-credential-stale2")
	outsideTarget := filepath.Join(outsideDir, "git-credential-outside")

	seedGitReadFile(t, staleCred, 0o600, staleTime)
	seedGitReadFile(t, activeCred, 0o600, staleTime)
	seedGitReadFile(t, freshCred, 0o600, freshTime)
	seedGitReadFile(t, wrongPrefix, 0o600, staleTime)
	seedGitReadFile(t, wrongMode, 0o644, staleTime)
	seedGitReadFile(t, nonRunDirCred, 0o600, staleTime)
	seedGitReadFile(t, outsideTarget, 0o600, staleTime)

	// Symlink inside a run directory pointing outside must never be followed or deleted.
	symlinkCred := filepath.Join(dataDir, "run", mixedRun, "git-credential-link")
	if err := os.Symlink(outsideTarget, symlinkCred); err != nil {
		t.Fatal(err)
	}
	// Symlinked run directory pointing outside must never be traversed.
	symlinkRun := filepath.Join(dataDir, "run", string(model.NewID()))
	if err := os.Symlink(outsideDir, symlinkRun); err != nil {
		t.Fatal(err)
	}

	removed, err := sweepStaleGitReadFilesIn(dataDir, gitReadOrphanMaxAge, now, func(ref string) bool {
		return ref == activeRun
	})
	if err != nil {
		t.Fatalf("sweepStaleGitReadFilesIn: %v", err)
	}
	if removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}

	// Stale orphaned credential file and its now-empty run directory are gone.
	if _, err := os.Stat(staleCred); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("stale credential still present: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(staleCred)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("empty stale run dir was not removed: %v", err)
	}

	// Active run, fresh file, non-matching prefix, non-0600 file, non-run dir,
	// symlink, and external symlink target must all stay intact.
	for _, kept := range []string{activeCred, freshCred, wrongPrefix, wrongMode, nonRunDirCred, outsideTarget} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("protected file %s was removed: %v", kept, err)
		}
	}
	if _, err := os.Lstat(symlinkCred); err != nil {
		t.Errorf("symlink file %s was removed: %v", symlinkCred, err)
	}
}

func TestSweepStaleGitReadFiles_RefusesSymlinkRootAndForeignOwner(t *testing.T) {
	// Not parallel: overrides package-level ownership hook for deterministic testing.
	dataDir := t.TempDir()
	outside := t.TempDir()
	outsideRun := string(model.NewID())
	outsideCred := filepath.Join(outside, outsideRun, "git-credential-outside")
	now := time.Date(2026, 12, 14, 18, 0, 0, 0, time.UTC)
	seedGitReadFile(t, outsideCred, 0o600, now.Add(-2*time.Hour))

	if err := os.Symlink(outside, filepath.Join(dataDir, "run")); err != nil {
		t.Fatal(err)
	}
	removed, err := sweepStaleGitReadFilesIn(dataDir, time.Hour, now, nil)
	if err == nil || removed != 0 {
		t.Fatalf("symlink run root: removed=%d err=%v, want 0 and error", removed, err)
	}
	if _, statErr := os.Stat(outsideCred); statErr != nil {
		t.Fatalf("symlink target was touched: %v", statErr)
	}

	// Foreign-owned file is left untouched.
	ownedDir := t.TempDir()
	foreignCred := filepath.Join(ownedDir, "run", string(model.NewID()), "git-credential-foreign")
	seedGitReadFile(t, foreignCred, 0o600, now.Add(-2*time.Hour))

	origOwned := gitReadFileOwned
	t.Cleanup(func() { gitReadFileOwned = origOwned })
	gitReadFileOwned = func(fi fs.FileInfo) bool {
		// Root dir is owned; credential file reports foreign ownership.
		return fi.IsDir()
	}

	removed, err = sweepStaleGitReadFilesIn(ownedDir, time.Hour, now, nil)
	if err != nil {
		t.Fatalf("foreign owner sweep err: %v", err)
	}
	if removed != 0 {
		t.Fatalf("removed = %d, want 0 for foreign-owned file", removed)
	}
	if _, statErr := os.Stat(foreignCred); statErr != nil {
		t.Fatalf("foreign-owned credential file was removed: %v", statErr)
	}
}

func TestRemoveGitReadFile_ScrubsRegularAndRefusesSymlink(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path, err := writeGitReadFile(dir, "ghs_secret_cleanup_test")
	if err != nil {
		t.Fatalf("writeGitReadFile: %v", err)
	}
	if err := removeGitReadFile(path); err != nil {
		t.Fatalf("removeGitReadFile: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("credential file still exists after removal: %v", err)
	}
	// Idempotent on already-removed file.
	if err := removeGitReadFile(path); err != nil {
		t.Fatalf("second removeGitReadFile: %v", err)
	}

	// Refuses symlinks without touching the target.
	target := filepath.Join(dir, "real-file")
	if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "git-credential-symlink")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := removeGitReadFile(link); err == nil {
		t.Fatal("removeGitReadFile accepted a symlink")
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != "keep" {
		t.Fatalf("symlink target modified: %q %v", got, err)
	}
}

type countingGitReadSource struct {
	cred     GitReadCredential
	mints    atomic.Int32
	releases atomic.Int32
	onMint   func()
}

func (s *countingGitReadSource) MintSessionGitRead(context.Context, model.TenantID, model.ID, string) (GitReadCredential, error) {
	s.mints.Add(1)
	if s.onMint != nil {
		s.onMint()
	}
	cred := s.cred
	cred.Release = func(context.Context) error {
		s.releases.Add(1)
		return nil
	}
	return cred, nil
}

func TestConfigureGitRead_ErrorAndCanceledPathsRevokeOnceAndLeaveNoFiles(t *testing.T) {
	t.Parallel()

	// 1. Pre-canceled runCtx never mints a token or creates a file.
	m, tenant, _, _, _, dataDir := gitReadHarness(t, "https://github.com/acme/widgets.git")
	ctx := context.Background()
	dto, err := createProfiledTestRun(t, m, ctx, tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative, PermissionMode: "default",
		Actor: actorU, ActorKind: actorKindU,
	})
	if err != nil {
		t.Fatal(err)
	}
	src := &countingGitReadSource{
		cred: GitReadCredential{
			RepoURL:   "https://github.com/acme/widgets.git",
			Token:     "ghs_cancel_test_tok",
			ExpiresAt: gitReadExpiry,
		},
	}
	m.GitRead = src
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	p := gitReadParams(true)
	spec := &LaunchSpec{}
	if err := m.configureGitRead(ctx, canceledCtx, tenant, dto.RunRef, &p, spec); err == nil {
		t.Fatal("expected error for already-canceled runCtx")
	}
	if src.mints.Load() != 0 {
		t.Fatalf("mints = %d, want 0 for already-canceled runCtx", src.mints.Load())
	}

	// 2. runCtx canceled during mint revokes exactly once and writes no file.
	midCtx, midCancel := context.WithCancel(ctx)
	src.onMint = midCancel
	p2 := gitReadParams(true)
	spec2 := &LaunchSpec{}
	if err := m.configureGitRead(ctx, midCtx, tenant, dto.RunRef, &p2, spec2); err == nil {
		t.Fatal("expected error when runCtx canceled during mint")
	}
	if src.mints.Load() != 1 || src.releases.Load() != 1 {
		t.Fatalf("mints=%d releases=%d, want 1 and 1", src.mints.Load(), src.releases.Load())
	}
	matches, _ := filepath.Glob(filepath.Join(dataDir, "run", dto.RunRef, "git-credential-*"))
	if len(matches) != 0 {
		t.Fatalf("left credential files behind on canceled mint: %v", matches)
	}

	// 3. Malformed credential from custody revokes exactly once and writes no file.
	srcBad := &countingGitReadSource{
		cred: GitReadCredential{
			RepoURL:   "https://user:pass@github.com/acme/widgets.git",
			Token:     "ghs_malformed_test_tok",
			ExpiresAt: gitReadExpiry,
		},
	}
	m.GitRead = srcBad
	p3 := gitReadParams(true)
	spec3 := &LaunchSpec{}
	if err := m.configureGitRead(ctx, ctx, tenant, dto.RunRef, &p3, spec3); err == nil {
		t.Fatal("expected error for malformed custody credential")
	}
	if srcBad.releases.Load() != 1 {
		t.Fatalf("releases = %d, want 1 on malformed credential", srcBad.releases.Load())
	}
	matches, _ = filepath.Glob(filepath.Join(dataDir, "run", dto.RunRef, "git-credential-*"))
	if len(matches) != 0 {
		t.Fatalf("left credential files behind on malformed credential: %v", matches)
	}

	// 4. Successful configure writes 0600 file; canceling runCtx removes file and revokes once.
	srcGood := &countingGitReadSource{
		cred: GitReadCredential{
			RepoURL:   "https://github.com/acme/widgets.git",
			Token:     "ghs_close_cleanup_tok",
			ExpiresAt: gitReadExpiry,
		},
	}
	m.GitRead = srcGood
	liveCtx, liveCancel := context.WithCancel(ctx)
	p4 := gitReadParams(true)
	spec4 := &LaunchSpec{}
	if err := m.configureGitRead(ctx, liveCtx, tenant, dto.RunRef, &p4, spec4); err != nil {
		t.Fatalf("configureGitRead(good): %v", err)
	}
	matches, _ = filepath.Glob(filepath.Join(dataDir, "run", dto.RunRef, "git-credential-*"))
	if len(matches) != 1 {
		t.Fatalf("expected 1 credential file before close, got %v", matches)
	}
	liveCancel()
	waitFor(t, "credential file removed and token revoked", func() bool {
		_, err := os.Stat(matches[0])
		return errors.Is(err, fs.ErrNotExist) && srcGood.releases.Load() == 1
	})
}
