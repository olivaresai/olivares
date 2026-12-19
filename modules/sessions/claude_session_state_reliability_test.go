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
	"testing"
	"time"
)

// A file rewritten in place with the exact same inode, size, AND restored
// modification time between plan and write must still be refused via its
// planned SHA-256 content hash.
func TestClaudeStateCopy_DetectsSameMtimeSameSizeInPlaceRewrite(t *testing.T) {
	t.Parallel()

	srcHome, dstHome := t.TempDir(), t.TempDir()
	const sid = "sess-hash-check"
	rel := "projects/-proj/" + sid + ".jsonl"
	srcPath := filepath.Join(srcHome, rel)
	if err := os.MkdirAll(filepath.Dir(srcPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(srcPath, []byte("original-content\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fixedTime := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	if err := os.Chtimes(srcPath, fixedTime, fixedTime); err != nil {
		t.Fatal(err)
	}

	src, err := os.OpenRoot(srcHome)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	dst, err := os.OpenRoot(dstHome)
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()

	ctx := context.Background()
	plan, err := planClaudeStateCopy(ctx, src, dst, sid)
	if err != nil {
		t.Fatalf("planClaudeStateCopy: %v", err)
	}
	if len(plan) != 1 || !plan[0].hasHash {
		t.Fatalf("plan = %+v, want 1 entry with content hash", plan)
	}

	// Rewrite in place keeping the same inode, exact byte length, and exact mtime.
	f, err := os.OpenFile(srcPath, os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("tampered-content\n"); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(srcPath, fixedTime, fixedTime); err != nil {
		t.Fatal(err)
	}

	if err := writeClaudeStateFile(ctx, src, dst, plan[0]); !errors.Is(err, errClaudeStateChanged) {
		t.Fatalf("writeClaudeStateFile err = %v, want errClaudeStateChanged", err)
	}
	if files := filesUnder(t, dstHome); len(files) != 0 {
		t.Fatalf("refused copy left files in target: %v", files)
	}
}

func TestSweepClaudeStateOrphans_RemovesOnlyStale0600TempFiles(t *testing.T) {
	t.Parallel()

	dstHome := t.TempDir()
	outside := t.TempDir()
	now := time.Date(2026, 12, 14, 18, 0, 0, 0, time.UTC)
	stale := now.Add(-time.Hour)
	fresh := now.Add(-2 * time.Minute)

	proj := filepath.Join(dstHome, "projects", "-proj")
	sub := filepath.Join(proj, "sess-1", "subagents")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}

	writeAged := func(p string, mode fs.FileMode, mt time.Time) {
		t.Helper()
		if err := os.WriteFile(p, []byte("x"), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatal(err)
		}
	}

	staleTop := filepath.Join(proj, "sess-1.jsonl.olv-move-0123456789abcdef")
	staleSub := filepath.Join(sub, "agent.jsonl.olv-move-fedcba9876543210")
	freshTmp := filepath.Join(proj, "sess-1.jsonl.olv-move-1111222233334444")
	wrongMode := filepath.Join(proj, "sess-1.jsonl.olv-move-aaaabbbbccccdddd")
	wrongSuffix := filepath.Join(proj, "sess-1.jsonl.olv-move-nothex")
	realTranscript := filepath.Join(proj, "sess-1.jsonl")
	outsideTarget := filepath.Join(outside, "keep.txt")

	writeAged(staleTop, 0o600, stale)
	writeAged(staleSub, 0o600, stale)
	writeAged(freshTmp, 0o600, fresh)
	writeAged(wrongMode, 0o644, stale)
	writeAged(wrongSuffix, 0o600, stale)
	writeAged(realTranscript, 0o600, stale)
	writeAged(outsideTarget, 0o600, stale)

	symTmp := filepath.Join(proj, "sess-1.jsonl.olv-move-deadbeefcafebabe")
	if err := os.Symlink(outsideTarget, symTmp); err != nil {
		t.Fatal(err)
	}

	root, err := os.OpenRoot(dstHome)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	removed := sweepClaudeStateOrphans(root, claudeStateTmpMaxAge, now)
	if removed != 2 {
		t.Fatalf("removed = %d, want 2 stale temp files", removed)
	}

	for _, gone := range []string{staleTop, staleSub} {
		if _, err := os.Stat(gone); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("stale temp file %s still exists: %v", gone, err)
		}
	}
	for _, kept := range []string{freshTmp, wrongMode, wrongSuffix, realTranscript, outsideTarget} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("protected file %s was removed: %v", kept, err)
		}
	}
	if _, err := os.Lstat(symTmp); err != nil {
		t.Errorf("symlink %s was removed: %v", symTmp, err)
	}
}

func TestCopyClaudeSessionState_SweepsStaleOrphansInDestination(t *testing.T) {
	t.Parallel()

	srcHome, dstHome := t.TempDir(), t.TempDir()
	const sid = "sess-orphan-sweep"
	srcPath := filepath.Join(srcHome, "projects", "-proj", sid+".jsonl")
	if err := os.MkdirAll(filepath.Dir(srcPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(srcPath, []byte(`{"type":"user"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Pre-populate dst with an orphan temp file from a prior crashed copy.
	orphan := filepath.Join(dstHome, "projects", "-proj", sid+".jsonl.olv-move-0011223344556677")
	if err := os.MkdirAll(filepath.Dir(orphan), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(orphan, []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(orphan, old, old); err != nil {
		t.Fatal(err)
	}

	copied, err := copyClaudeSessionState(context.Background(), srcHome, dstHome, sid)
	if err != nil {
		t.Fatalf("copyClaudeSessionState: %v", err)
	}
	if copied.Files != 1 {
		t.Fatalf("copied.Files = %d, want 1", copied.Files)
	}
	if _, err := os.Stat(orphan); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("orphan temp file was not swept: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dstHome, "projects", "-proj", sid+".jsonl")); err != nil {
		t.Fatalf("copied transcript missing: %v", err)
	}
}
