// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package webui

import (
	"errors"
	"io/fs"
	"slices"
	"sync"
	"testing"
)

func p50CollectFiles(t *testing.T, fsys fs.FS) ([]string, map[string]int) {
	t.Helper()
	var paths []string
	sizes := make(map[string]int)
	err := fs.WalkDir(fsys, ".", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		data, err := fs.ReadFile(fsys, path)
		if err != nil {
			return err
		}
		paths = append(paths, path)
		sizes[path] = len(data)
		return nil
	})
	if err != nil {
		t.Fatalf("WalkDir failed: %v", err)
	}
	slices.Sort(paths)
	return paths, sizes
}

func TestFSReturnsUsableRootP50(t *testing.T) {
	fsys := FS()
	if fsys == nil {
		t.Fatal("FS() returned nil")
	}
	info, err := fs.Stat(fsys, ".")
	if err != nil {
		t.Fatalf("fs.Stat(\".\") failed: %v", err)
	}
	if !info.IsDir() {
		t.Fatalf("root entry is not a directory")
	}
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		t.Fatalf("fs.ReadDir(\".\") failed: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("expected at least one embedded entry in webui FS")
	}
}

func TestFSStripsDistPrefixP50(t *testing.T) {
	fsys := FS()
	rawEntries, err := fs.ReadDir(distFS, "dist")
	if err != nil {
		t.Fatalf("fs.ReadDir(distFS, \"dist\") failed: %v", err)
	}
	subEntries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		t.Fatalf("fs.ReadDir(FS(), \".\") failed: %v", err)
	}
	if len(rawEntries) != len(subEntries) {
		t.Fatalf("entry count mismatch: distFS/dist=%d, FS()=%d", len(rawEntries), len(subEntries))
	}
	for i := range rawEntries {
		if rawEntries[i].Name() != subEntries[i].Name() {
			t.Fatalf("entry %d name mismatch: got %q, want %q", i, subEntries[i].Name(), rawEntries[i].Name())
		}
	}
	if _, err := fs.Stat(fsys, "dist"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expected dist prefix to be stripped, got err=%v", err)
	}
}

func TestFSRejectsMissingAndInvalidPathsP50(t *testing.T) {
	fsys := FS()
	if _, err := fsys.Open("nonexistent-p50-asset.js"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing file: got err=%v, want fs.ErrNotExist", err)
	}
	for _, invalid := range []string{"", "/index.html", "../embed.go", "a/../b"} {
		if _, err := fsys.Open(invalid); !errors.Is(err, fs.ErrInvalid) {
			t.Fatalf("invalid path %q: got err=%v, want fs.ErrInvalid", invalid, err)
		}
	}
}

func TestFSEntriesReadableAndDeterministicP50(t *testing.T) {
	paths1, sizes1 := p50CollectFiles(t, FS())
	paths2, sizes2 := p50CollectFiles(t, FS())
	if len(paths1) == 0 {
		t.Fatal("expected at least one readable file in FS()")
	}
	if !slices.Equal(paths1, paths2) {
		t.Fatalf("FS() paths differed across calls: %v vs %v", paths1, paths2)
	}
	for _, p := range paths1 {
		if sizes1[p] != sizes2[p] {
			t.Fatalf("size mismatch for %q: %d vs %d", p, sizes1[p], sizes2[p])
		}
	}
}

func TestFSConcurrentReadsP50(t *testing.T) {
	baselinePaths, baselineSizes := p50CollectFiles(t, FS())

	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fsys := FS()
			var gotPaths []string
			err := fs.WalkDir(fsys, ".", func(path string, d fs.DirEntry, walkErr error) error {
				if walkErr != nil {
					return walkErr
				}
				if d.IsDir() {
					return nil
				}
				b, err := fs.ReadFile(fsys, path)
				if err != nil {
					return err
				}
				if len(b) != baselineSizes[path] {
					return errors.New("size mismatch during concurrent read")
				}
				gotPaths = append(gotPaths, path)
				return nil
			})
			if err != nil {
				errs <- err
				return
			}
			slices.Sort(gotPaths)
			if !slices.Equal(gotPaths, baselinePaths) {
				errs <- errors.New("path list mismatch during concurrent read")
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent FS read failed: %v", err)
	}
}
