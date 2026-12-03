// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package gitpublish

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// otherRepository is another repository beside the session's: a clone of the same remote
// with one commit of its own, which the session's repository does not hold.
func otherRepository(t *testing.T, s *sessionFixture) (dir, commit string) {
	t.Helper()
	dir = filepath.Join(t.TempDir(), "other")
	run(t, filepath.Dir(dir), "clone", "-q", s.server, dir)
	writeFile(t, filepath.Join(dir, "theirs.txt"), "another person's\n")
	run(t, dir, "add", "theirs.txt")
	run(t, dir, "commit", "-q", "-m", "their change")
	return dir, run(t, dir, "rev-parse", "HEAD")
}

// The session repository's Git directory is held, and then the repository's name is swapped
// for a link to another repository. The fetch feeds the commit of the repository that is
// held, and a commit only the other repository has is not fed.
func TestFetchHeldReadsTheRepositoryThatIsHeld(t *testing.T) {
	s := newSessionFixture(t)
	ctx := context.Background()
	other, theirs := otherRepository(t, s)
	common, err := os.OpenRoot(filepath.Join(s.main, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	defer common.Close()
	if err := os.Rename(s.main, s.main+".real"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, s.main); err != nil {
		t.Fatal(err)
	}
	if err := s.x.FetchHeld(ctx, s.managed, common, theirs); !errors.Is(err, ErrContent) {
		t.Errorf("a commit only the other repository has: err = %v, want ErrContent", err)
	}
	if _, err := s.x.CommitTree(ctx, s.managed, theirs); !errors.Is(err, ErrContent) {
		t.Errorf("the managed repository holds the other repository's commit (%v)", err)
	}
	if err := s.x.FetchHeld(ctx, s.managed, common, s.commit); err != nil {
		t.Fatalf("the held repository's commit: %v", err)
	}
	if tree, err := s.x.CommitTree(ctx, s.managed, s.commit); err != nil || tree != s.tree {
		t.Fatalf("after the fetch: tree = %q, %v, want %q", tree, err, s.tree)
	}
}

// A held repository that redirects its objects is refused, as the path fetch refuses it.
func TestFetchHeldRefusesARedirectingRepository(t *testing.T) {
	s := newSessionFixture(t)
	other, _ := otherRepository(t, s)
	writeFile(t, filepath.Join(s.main, ".git", "objects", "info", "alternates"), filepath.Join(other, ".git", "objects")+"\n")
	common, err := os.OpenRoot(filepath.Join(s.main, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	defer common.Close()
	if err := s.x.FetchHeld(context.Background(), s.managed, common, s.commit); !errors.Is(err, ErrSource) {
		t.Fatalf("a held repository with alternates: err = %v, want ErrSource", err)
	}
}
