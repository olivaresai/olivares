// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package firstparty

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"testing/fstest"
)

func TestAvailableInFiltersPlaceholderAndSubdirectoriesP29(t *testing.T) {
	fsys := fstest.MapFS{
		"bins/" + placeholderName:  {Data: []byte("placeholder")},
		"bins/subdir/nested-bin":   {Data: []byte("nested")},
		"bins/alpha-source":        {Data: []byte("bin-a")},
		"bins/beta-source":         {Data: []byte("bin-b")},
		"other/not-in-bins-source": {Data: []byte("ignored")},
	}
	got := availableIn(fsys)
	want := []string{"alpha-source", "beta-source"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("availableIn = %v, want %v", got, want)
	}

	emptyFS := fstest.MapFS{"other/file": {Data: []byte("x")}}
	if gotEmpty := availableIn(emptyFS); gotEmpty != nil {
		t.Fatalf("availableIn without bins dir = %v, want nil", gotEmpty)
	}
}

func TestExecPermForMatrixP29(t *testing.T) {
	cases := []struct {
		euid    int
		goos    string
		wantDir os.FileMode
		wantBin os.FileMode
	}{
		{0, "linux", 0o711, 0o711},
		{0, "darwin", 0o700, 0o700},
		{0, "windows", 0o700, 0o700},
		{0, "freebsd", 0o700, 0o700},
		{1000, "linux", 0o700, 0o700},
		{-1, "linux", 0o700, 0o700},
	}
	for _, tc := range cases {
		d, b := execPermFor(tc.euid, tc.goos)
		if d != tc.wantDir || b != tc.wantBin {
			t.Errorf("execPermFor(%d, %q) = (%04o, %04o), want (%04o, %04o)",
				tc.euid, tc.goos, d, b, tc.wantDir, tc.wantBin)
		}
	}
}

func TestExtractWithPermRejectsEmptyPlaceholderAndMissingP29(t *testing.T) {
	fsys := fstest.MapFS{
		"bins/" + placeholderName: {Data: []byte("placeholder")},
		"bins/real-source":        {Data: []byte("elf")},
	}
	targetDir := filepath.Join(t.TempDir(), "should-not-be-created")

	for _, name := range []string{"", placeholderName, "absent-source"} {
		if _, err := extractWithPerm(fsys, targetDir, name, 0o700, 0o700); !errors.Is(err, ErrNotEmbedded) {
			t.Errorf("extractWithPerm(%q) err = %v, want ErrNotEmbedded", name, err)
		}
	}
	if _, err := os.Stat(targetDir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("targetDir should not have been created on rejected extractions, stat err = %v", err)
	}
}

func TestExtractWithPermWritesExactBytesAndModesP29(t *testing.T) {
	payload := []byte("\x7fELF-p29-payload-bytes")
	fsys := fstest.MapFS{
		"bins/sample-source": {Data: payload},
	}
	dir := filepath.Join(t.TempDir(), "nested", "plugins")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}

	binPath, err := extractWithPerm(fsys, dir, "sample-source", 0o711, 0o711)
	if err != nil {
		t.Fatalf("extractWithPerm: %v", err)
	}
	got, err := os.ReadFile(binPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(payload) {
		t.Fatalf("extracted payload mismatch: got %q, want %q", string(got), string(payload))
	}
	if di, err := os.Stat(dir); err != nil || di.Mode().Perm() != 0o711 {
		t.Fatalf("dir perm = %v (err=%v), want 0711", di.Mode().Perm(), err)
	}
	if bi, err := os.Stat(binPath); err != nil || bi.Mode().Perm() != 0o711 {
		t.Fatalf("bin perm = %v (err=%v), want 0711", bi.Mode().Perm(), err)
	}
}

func TestExtractWithPermFailsWhenTargetDirIsAFileP29(t *testing.T) {
	fsys := fstest.MapFS{
		"bins/sample-source": {Data: []byte("elf")},
	}
	blockingFile := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blockingFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := extractWithPerm(fsys, blockingFile, "sample-source", 0o700, 0o700)
	if err == nil {
		t.Fatal("extractWithPerm succeeded when target dir is a regular file")
	}
	if errors.Is(err, ErrNotEmbedded) {
		t.Fatalf("err = %v, want filesystem error, not ErrNotEmbedded", err)
	}
}
