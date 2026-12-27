// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// seedHistoryFile keeps a history of size bytes of a terminal opened in a folder named like it.
func seedHistoryFile(t *testing.T, root string, tenant model.TenantID, id string, size int, modTime time.Time) string {
	t.Helper()
	dir := filepath.Join(root, tenant.String())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, id)
	header := `{"folder_ref":"` + id + `","actor":"user:u1","kind":"user","base":0}` + "\n"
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
	removed, past, err := New(WithTerminalHistoryRoot(root)).pruneTerminalHistoryDisk(context.Background(), 25<<10, "")
	if err != nil {
		t.Fatalf("pruneTerminalHistoryDisk: %v", err)
	}
	if removed != 2 {
		t.Fatalf("removed = %d, want 2", removed)
	}
	if len(past) != 0 {
		t.Fatalf("%d histories stay past the cap, want none: %v", len(past), past)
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

func TestFlushEvery_PrunesOlderFilesPastDiskCap(t *testing.T) {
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

	// The periodic write of a third terminal pushes total (~30 KiB) past 25 KiB cap and must prune id1
	// while keeping id2 and id3.
	term := &terminal{m: New(WithTerminalHistoryRoot(root)), id: id3, tenant: tenantA, changed: make(chan struct{})}
	term.append(payload)
	stop := term.flushEvery(time.Millisecond)
	for end := time.Now().Add(testHangBound); time.Now().Before(end); time.Sleep(time.Millisecond) {
		if _, err := os.Stat(filepath.Join(root, tenantA.String(), id1)); errors.Is(err, fs.ErrNotExist) {
			break
		}
	}
	stop()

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

// stubHolds answers a question about the legal holds with check, and is the store's disposition
// barrier it is asked under.
type stubHolds struct {
	api.ModuleData
	check func(ctx context.Context, tenant model.TenantID, ref string) (held bool, err error)
}

func (h stubHolds) Check(ctx context.Context, tenant model.TenantID, _, ref string) (bool, error) {
	return h.check(ctx, tenant, ref)
}

func (h stubHolds) WithDispositionBarrier(ctx context.Context, _ model.TenantID, _ func(store.Scope) error, destroy func(context.Context) error) error {
	return destroy(ctx)
}

// historiesPastTheCap keeps n histories of 10 KiB, one minute apart and the newest first, for a
// server that asks check about the holds.
func historiesPastTheCap(t *testing.T, n int, check func(ctx context.Context, tenant model.TenantID, ref string) (bool, error)) (m *Module, paths []string) {
	t.Helper()
	root, tenant, holds := t.TempDir(), model.NewTenantID(), stubHolds{check: check}
	for i := range n {
		paths = append(paths, seedHistoryFile(t, root, tenant, fmt.Sprintf("%032x", i+1), 10<<10, time.Now().Add(-time.Duration(i+1)*time.Minute)))
	}
	m = New(WithTerminalHistoryRoot(root), WithHoldGate(holds))
	m.UseData(holds)
	return m, paths
}

// historiesLeft returns which of paths, by position, are still on the disk.
func historiesLeft(paths []string) (at []int) {
	for i, path := range paths {
		if _, err := os.Stat(path); err == nil {
			at = append(at, i)
		}
	}
	return at
}

// A pass comes after every periodic write of every terminal. What it keeps past the cap is asked
// about once an hour, and logged as often, and what no hold covers goes at once, also when it is
// older than a history that stays.
func TestPruneTerminalHistoryDisk_AsksOnceAnHourAboutWhatItKeeps(t *testing.T) {
	t.Parallel()

	const heldAt, damagedAt = 1, 2
	heldRef, held, asked := fmt.Sprintf("%032x", heldAt+1), true, 0
	m, paths := historiesPastTheCap(t, 4, func(_ context.Context, _ model.TenantID, ref string) (bool, error) {
		if ref != heldRef {
			return false, nil
		}
		asked++
		return held, nil
	})
	if err := os.WriteFile(paths[damagedAt], []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	ended := time.Now().Add(-(damagedAt + 1) * time.Minute)
	if err := os.Chtimes(paths[damagedAt], ended, ended); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	m.log = slog.New(slog.NewTextHandler(&log, nil))
	prune := func() {
		t.Helper()
		if _, _, err := m.pruneTerminalHistoryDisk(context.Background(), 10<<10, ""); err != nil {
			t.Fatal(err)
		}
	}

	for range 3 {
		prune()
	}
	if got := historiesLeft(paths); fmt.Sprint(got) != "[0 1 2]" {
		t.Errorf("histories left = %v, want the newest, the held one and the one that cannot be read", got)
	}
	if asked != 1 {
		t.Errorf("the holds were asked %d times in three passes, want once", asked)
	}
	if n := strings.Count(log.String(), "stay past the host disk budget"); n != 1 {
		t.Errorf("the log says %d times that the budget is exceeded, want once:\n%s", n, log.String())
	}

	// The hold is released. An hour after the question the history is asked about again, and goes.
	held = false
	prune()
	if got := historiesLeft(paths); fmt.Sprint(got) != "[0 1 2]" {
		t.Errorf("histories left within the hour = %v, want the same", got)
	}
	m.terminals.past[paths[heldAt]] = time.Now().Add(-terminalHistoryKeptRecheck)
	prune()
	if got := historiesLeft(paths); fmt.Sprint(got) != "[0 2]" {
		t.Errorf("histories left after the release = %v, want the newest and the one that cannot be read", got)
	}
}

// An organization whose holds cannot be read is asked about once, not for each of its histories past
// the cap, and it keeps no history of another one.
func TestPruneTerminalHistoryDisk_StopsAskingWhenTheHoldsCannotBeRead(t *testing.T) {
	t.Parallel()

	asked, other := 0, model.NewTenantID()
	m, paths := historiesPastTheCap(t, 4, func(_ context.Context, tenant model.TenantID, _ string) (bool, error) {
		if tenant == other {
			return false, nil
		}
		asked++
		return false, errors.New("the holds cannot be read")
	})
	older := seedHistoryFile(t, m.terminals.root, other, fmt.Sprintf("%032x", 9), 10<<10, time.Now().Add(-time.Hour))
	for pass, want := range []int{1, 0} {
		if removed, past, err := m.pruneTerminalHistoryDisk(context.Background(), 10<<10, ""); err != nil || removed != want || len(past) != 3 {
			t.Errorf("pass %d removed %d and kept %d past the cap, err %v; want %d and 3", pass+1, removed, len(past), err, want)
		}
	}
	if got := historiesLeft(paths); len(got) != 4 || asked != 1 {
		t.Errorf("histories left = %v and %d questions, want all four and one question", got, asked)
	}
	if len(historiesLeft([]string{older})) != 0 {
		t.Error("the older history of another organization stayed past the cap with them")
	}
}

// The end of a terminal does not wait for the holds of somebody else's history.
func TestFlushEvery_StopDoesNotWaitForTheHolds(t *testing.T) {
	// Not parallel: temporarily overrides package-level terminalHistoryDiskCap.
	origCap := terminalHistoryDiskCap
	terminalHistoryDiskCap = 10 << 10
	t.Cleanup(func() { terminalHistoryDiskCap = origCap })

	asking, ended := make(chan struct{}), make(chan error, 1)
	var once sync.Once
	m, paths := historiesPastTheCap(t, 2, func(ctx context.Context, _ model.TenantID, _ string) (bool, error) {
		once.Do(func() { close(asking) })
		<-ctx.Done()
		ended <- ctx.Err()
		return false, ctx.Err()
	})
	term := &terminal{m: m, id: fmt.Sprintf("%032x", 9), tenant: model.NewTenantID(), changed: make(chan struct{})}
	term.append([]byte("make test\n"))
	stop := term.flushEvery(time.Millisecond)
	select {
	case <-asking:
	case <-time.After(testHangBound):
		t.Fatal("the periodic write asked about no history past the cap")
	}
	stop()
	if err := <-ended; !errors.Is(err, context.Canceled) {
		t.Errorf("the question ended with %v, want it canceled with the terminal", err)
	}
	if got := historiesLeft(paths); len(got) != 2 {
		t.Errorf("histories left = %v, want both", got)
	}
}
