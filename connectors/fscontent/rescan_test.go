// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package fscontent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/contentsource"
)

func openDir(t *testing.T, dir string) *Source {
	t.Helper()
	s := New()
	if err := s.Open(context.Background(), cfg(map[string]string{fRoot: dir})); err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close(context.Background()) })
	return s
}

func put(t *testing.T, dir, rel, body string) {
	t.Helper()
	path := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func ids(refs []contentsource.DocRef) []string {
	out := make([]string, 0, len(refs))
	for _, r := range refs {
		out = append(out, r.DocID)
	}
	return out
}

// A source stays open for as long as the engine runs. Each listing names the files the
// folder holds then: the added one, the edited one with its new text and time, and not the
// deleted one.
func TestEveryListingReadsTheFolderAgain(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	put(t, dir, "expenses.md", "expenses")
	put(t, dir, "travel.md", "by train")
	s := openDir(t, dir)
	first := listAll(t, s)
	if got := ids(first); !slices.Equal(got, []string{"expenses.md", "travel.md"}) {
		t.Fatalf("first listing = %v", got)
	}

	time.Sleep(20 * time.Millisecond) // two writes in one tick of the kernel's file clock have the same time
	if err := os.Remove(filepath.Join(dir, "expenses.md")); err != nil {
		t.Fatal(err)
	}
	put(t, dir, "travel.md", "by plane")
	put(t, dir, "office/parking.md", "level two")

	second := listAll(t, s)
	if got := ids(second); !slices.Equal(got, []string{"office/parking.md", "travel.md"}) {
		t.Fatalf("listing after the changes = %v", got)
	}
	if !second[1].ModifiedAt.After(first[1].ModifiedAt) {
		t.Errorf("the edited file kept its time: %v, then %v", first[1].ModifiedAt, second[1].ModifiedAt)
	}
	for id, want := range map[string]string{"office/parking.md": "level two", "travel.md": "by plane"} {
		if doc, err := s.Fetch(ctx, id); err != nil || doc.Body != want {
			t.Errorf("fetch %s = %q, %v; want %q", id, doc.Body, err, want)
		}
	}
	if !s.ListingComplete() {
		t.Error("the listing after a deletion is complete: the deleted file is deleted")
	}
}

// A file deleted after it was listed is one the sync skips, not a failure of the source.
func TestAFileDeletedAfterTheListingIsSkipped(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "expenses.md", "expenses")
	s := openDir(t, dir)
	listAll(t, s)
	if err := os.Remove(filepath.Join(dir, "expenses.md")); err != nil {
		t.Fatal(err)
	}
	_, err := s.Fetch(context.Background(), "expenses.md")
	if !errors.Is(err, ErrDocumentNotFound) || !errors.Is(err, contentsource.ErrSkipDocument) {
		t.Fatalf("fetch of a deleted file = %v, want a skip", err)
	}
}

// A folder that is not there is an outage: the listing fails, so nothing is taken for
// deleted. When the folder is back (a new directory at the same path, as after a mount)
// the next listing reads it.
func TestAMissingFolderIsAnErrorAndTheNewOneIsRead(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "handbook")
	put(t, dir, "a.md", "one")
	s := openDir(t, dir)
	listAll(t, s)

	if err := os.Rename(dir, dir+".away"); err != nil {
		t.Fatal(err)
	}
	if refs, _, err := s.List(context.Background(), ""); err == nil {
		t.Fatalf("listing a missing folder = %v, want an error", ids(refs))
	}

	put(t, dir, "b.md", "two")
	if got := ids(listAll(t, s)); !slices.Equal(got, []string{"b.md"}) {
		t.Fatalf("listing the new folder = %v, want b.md", got)
	}
	if doc, err := s.Fetch(context.Background(), "b.md"); err != nil || doc.Body != "two" {
		t.Fatalf("fetch from the new folder = %q, %v", doc.Body, err)
	}
}

// Another sync may walk the folder while this one is between two pages. This one still
// lists every file that is there from start to end.
func TestAWalkBetweenTwoPagesLosesNoFile(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	for i := range 6 {
		put(t, dir, fmt.Sprintf("f%d.md", i), "x")
	}
	s := openDir(t, dir)
	refs, next, complete, err := s.ListPage(ctx, "", 3, 0)
	if err != nil || !complete || len(refs) != 3 || next == "" {
		t.Fatalf("page 1 = %v, %q, %v, %v", ids(refs), next, complete, err)
	}
	if err := os.Remove(filepath.Join(dir, "f0.md")); err != nil {
		t.Fatal(err)
	}
	listAll(t, s)
	rest, next, _, err := s.ListPage(ctx, next, 3, 0)
	if err != nil || next != "" || !slices.Equal(ids(rest), []string{"f3.md", "f4.md", "f5.md"}) {
		t.Fatalf("page 2 = %v, %q, %v; want f3 to f5", ids(rest), next, err)
	}
}

// A page holds at most maxItems files and stops near maxBytes, always with one file.
func TestAPageKeepsTheCeilings(t *testing.T) {
	dir := t.TempDir()
	for i := range 5 {
		put(t, dir, fmt.Sprintf("f%d.md", i), "x")
	}
	s := openDir(t, dir)
	for _, c := range []struct{ items, bytes, first int }{{2, 0, 2}, {0, 1, 1}, {0, 0, 5}} {
		var all []string
		cursor, first := "", -1
		for {
			refs, next, _, err := s.ListPage(context.Background(), cursor, c.items, c.bytes)
			if err != nil {
				t.Fatal(err)
			}
			if first < 0 {
				first = len(refs)
			}
			all = append(all, ids(refs)...)
			if cursor = next; next == "" {
				break
			}
		}
		if first != c.first || len(all) != 5 {
			t.Errorf("ceilings %+v: first page %d, all %v", c, first, all)
		}
	}
}

// Syncs of several knowledge bases share one source.
func TestConcurrentListingsAndReads(t *testing.T) {
	dir := t.TempDir()
	for i := range 20 {
		put(t, dir, fmt.Sprintf("f%02d.md", i), "x")
	}
	s := openDir(t, dir)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 5 {
				cursor, n := "", 0
				for {
					refs, next, _, err := s.ListPage(context.Background(), cursor, 7, 0)
					if err != nil {
						t.Error(err)
						return
					}
					for _, r := range refs {
						if _, err := s.Fetch(context.Background(), r.DocID); err != nil {
							t.Error(err)
						}
					}
					n += len(refs)
					if cursor = next; next == "" {
						break
					}
				}
				if n != 20 {
					t.Errorf("listed %d files, want 20", n)
				}
			}
		})
	}
	wg.Wait()
}

// A closed source is an error, not a folder without the file.
func TestAClosedSourceIsNotAnEmptyFolder(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "a.md", "x")
	s := openDir(t, dir)
	listAll(t, s)
	if err := s.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.List(context.Background(), ""); err == nil {
		t.Error("a listing of a closed source succeeded")
	}
	if _, err := s.Fetch(context.Background(), "a.md"); err == nil || errors.Is(err, contentsource.ErrSkipDocument) {
		t.Errorf("fetch from a closed source = %v, want an error that is not a skip", err)
	}
}
