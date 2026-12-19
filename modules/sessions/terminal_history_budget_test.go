// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

func seedHistoryFile(t *testing.T, root string, tenant model.TenantID, id string, size int, modTime time.Time) string {
	t.Helper()
	dir := filepath.Join(root, tenant.String())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, id)
	header := `{"folder_ref":"ws-1","actor":"user:u1","kind":"user","base":0}` + "\n"
	bodyLen := max(0, size-len(header))
	content := append([]byte(header), bytes.Repeat([]byte("a"), bodyLen)...)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, modTime, modTime); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPruneTerminalHistoryDisk_EnforcesHostWideCapAcrossTenants(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	outside := t.TempDir()
	tenantA := model.NewTenantID()
	tenantB := model.NewTenantID()
	now := time.Now()

	// Seed 4 history files (10 KiB each = 40 KiB total) across two tenants.
	newest := seedHistoryFile(t, root, tenantA, fmt.Sprintf("%032x", 1), 10<<10, now.Add(-1*time.Minute))
	second := seedHistoryFile(t, root, tenantB, fmt.Sprintf("%032x", 2), 10<<10, now.Add(-2*time.Minute))
	third := seedHistoryFile(t, root, tenantA, fmt.Sprintf("%032x", 3), 10<<10, now.Add(-3*time.Minute))
	oldest := seedHistoryFile(t, root, tenantB, fmt.Sprintf("%032x", 4), 10<<10, now.Add(-4*time.Minute))

	// Unrelated files, in-flight .tmp files, and symlinks must never be touched.
	tmpFile := filepath.Join(root, tenantA.String(), fmt.Sprintf("%032x", 5)+".1234.tmp")
	if err := os.WriteFile(tmpFile, bytes.Repeat([]byte("t"), 20<<10), 0o600); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(outside, "target")
	if err := os.WriteFile(outsideFile, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	symHistory := filepath.Join(root, tenantA.String(), fmt.Sprintf("%032x", 6))
	if err := os.Symlink(outsideFile, symHistory); err != nil {
		t.Fatal(err)
	}

	// Cap at 25 KiB: keeps newest + second (20 KiB), prunes third + oldest.
	removed, keptBytes, err := pruneTerminalHistoryDisk(root, 25<<10, "")
	if err != nil {
		t.Fatalf("pruneTerminalHistoryDisk: %v", err)
	}
	if removed != 2 {
		t.Fatalf("removed = %d, want 2", removed)
	}
	if keptBytes > 25<<10 {
		t.Fatalf("keptBytes = %d, exceeds cap %d", keptBytes, 25<<10)
	}

	for _, kept := range []string{newest, second, tmpFile, outsideFile} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("expected %s to remain: %v", kept, err)
		}
	}
	if _, err := os.Lstat(symHistory); err != nil {
		t.Errorf("expected symlink %s to remain untouched: %v", symHistory, err)
	}
	for _, gone := range []string{third, oldest} {
		if _, err := os.Stat(gone); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("expected older history %s to be pruned, stat err = %v", gone, err)
		}
	}
}

func TestWriteTerminalHistory_PrunesOlderFilesPastDiskCap(t *testing.T) {
	// Not parallel: temporarily overrides package-level terminalHistoryDiskCap.
	origCap := terminalHistoryDiskCap
	terminalHistoryDiskCap = 25 << 10
	t.Cleanup(func() { terminalHistoryDiskCap = origCap })

	root := t.TempDir()
	tenantA := model.NewTenantID()
	tenantB := model.NewTenantID()
	hdr := terminalHistoryHeader{FolderRef: "ws-1", Actor: "user:u1", Kind: "user", Started: time.Now()}
	payload := bytes.Repeat([]byte("x"), 10<<10)

	// Write three ~10 KiB histories; distinct mtimes guarantee deterministic eviction order.
	id1 := fmt.Sprintf("%032x", 11)
	id2 := fmt.Sprintf("%032x", 12)
	id3 := fmt.Sprintf("%032x", 13)

	if err := writeTerminalHistory(root, tenantA, id1, hdr, payload); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-10 * time.Minute)
	if err := os.Chtimes(filepath.Join(root, tenantA.String(), id1), old, old); err != nil {
		t.Fatal(err)
	}

	if err := writeTerminalHistory(root, tenantB, id2, hdr, payload); err != nil {
		t.Fatal(err)
	}
	mid := time.Now().Add(-5 * time.Minute)
	if err := os.Chtimes(filepath.Join(root, tenantB.String(), id2), mid, mid); err != nil {
		t.Fatal(err)
	}

	// Third write pushes total (~30 KiB) past 25 KiB cap and must prune id1 while keeping id2 and id3.
	if err := writeTerminalHistory(root, tenantA, id3, hdr, payload); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(root, tenantA.String(), id1)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("oldest history %s was not pruned on write: %v", id1, err)
	}
	for _, kept := range []string{
		filepath.Join(root, tenantB.String(), id2),
		filepath.Join(root, tenantA.String(), id3),
	} {
		if _, err := os.Stat(kept); err != nil {
			t.Fatalf("recent history %s missing: %v", kept, err)
		}
	}
}

func TestRestoreTerminals_EnforcesHostWideDiskCapAcrossRestarts(t *testing.T) {
	// Not parallel: temporarily overrides package-level terminalHistoryDiskCap.
	origCap := terminalHistoryDiskCap
	terminalHistoryDiskCap = 25 << 10
	t.Cleanup(func() { terminalHistoryDiskCap = origCap })

	root := t.TempDir()
	tenantA := model.NewTenantID()
	tenantB := model.NewTenantID()
	now := time.Now()

	p1 := seedHistoryFile(t, root, tenantA, fmt.Sprintf("%032x", 21), 10<<10, now.Add(-1*time.Minute))
	p2 := seedHistoryFile(t, root, tenantB, fmt.Sprintf("%032x", 22), 10<<10, now.Add(-2*time.Minute))
	p3 := seedHistoryFile(t, root, tenantA, fmt.Sprintf("%032x", 23), 10<<10, now.Add(-3*time.Minute))
	p4 := seedHistoryFile(t, root, tenantB, fmt.Sprintf("%032x", 24), 10<<10, now.Add(-4*time.Minute))

	m := New(WithTerminalHistoryRoot(root))
	t.Cleanup(func() {
		m.terminals.closeAll("shutdown")
	})
	m.restoreTerminals()

	// Newest two remain on disk and are restored; older two beyond disk cap are deleted from disk.
	for _, kept := range []string{p1, p2} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("expected newest history %s to stay on disk: %v", kept, err)
		}
	}
	for _, gone := range []string{p3, p4} {
		if _, err := os.Stat(gone); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("expected excess history %s to be deleted on restore, stat err = %v", gone, err)
		}
	}
	if m.terminals.get(fmt.Sprintf("%032x", 21)) == nil || m.terminals.get(fmt.Sprintf("%032x", 22)) == nil {
		t.Fatal("newest histories within disk cap were not restored")
	}
	if m.terminals.get(fmt.Sprintf("%032x", 23)) != nil || m.terminals.get(fmt.Sprintf("%032x", 24)) != nil {
		t.Fatal("pruned histories past disk cap were unexpectedly restored")
	}
}
