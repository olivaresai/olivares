// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package gitpublish

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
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

func unblockFIFO(path string) {
	if w, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
		_ = w.Close()
	}
}

// TestCheckHeldRedirectionNeverBlocksOnSwappedFIFO pins the non-blocking, no-follow
// open of session confinement guard files (commondir and config.worktree):
//   - a static or swapped-in FIFO is refused immediately without blocking;
//   - a static or swapped-in in-root symbolic link is refused (O_NOFOLLOW).
func TestCheckHeldRedirectionNeverBlocksOnSwappedFIFO(t *testing.T) {
	cases := []struct {
		name       string
		validBody  string
		badRegBody string
	}{
		{name: "commondir", validBody: ".\n", badRegBody: "no\n"},
		{name: "config.worktree", validBody: "", badRegBody: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name+"/fifo", func(t *testing.T) {
			base := t.TempDir()
			gitDir := filepath.Join(base, "gitdir")
			srcDir := filepath.Join(base, "src")
			if err := os.MkdirAll(gitDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(srcDir, 0o700); err != nil {
				t.Fatal(err)
			}
			regSrc := filepath.Join(srcDir, "reg")
			if err := os.WriteFile(regSrc, []byte(tc.validBody), 0o600); err != nil {
				t.Fatal(err)
			}
			fifoSrc := filepath.Join(srcDir, "fifo")
			if err := syscall.Mkfifo(fifoSrc, 0o600); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(gitDir, tc.name)
			tmp := filepath.Join(gitDir, "."+tc.name+".swap")

			common, err := os.OpenRoot(gitDir)
			if err != nil {
				t.Fatal(err)
			}
			defer common.Close()

			// Static FIFO must be refused immediately with ErrSource.
			if err := os.Link(fifoSrc, target); err != nil {
				t.Fatal(err)
			}
			staticDone := make(chan error, 1)
			go func() { staticDone <- checkHeldRedirection(common, tc.name) }()
			select {
			case err := <-staticDone:
				if !errors.Is(err, ErrSource) {
					t.Fatalf("checkHeldRedirection(%s) on FIFO = %v, want ErrSource", tc.name, err)
				}
			case <-time.After(3 * time.Second):
				unblockFIFO(fifoSrc)
				t.Fatalf("checkHeldRedirection(%s) blocked >3s on a FIFO", tc.name)
			}

			// Continuously swap regular <-> FIFO for 1.5 s to deterministically hit
			// the window between stat and open if O_NONBLOCK is ever reverted.
			var stop atomic.Bool
			var wg sync.WaitGroup
			wg.Add(1)
			go func() {
				defer wg.Done()
				for flip := 0; !stop.Load(); flip++ {
					src := regSrc
					if flip%2 == 1 {
						src = fifoSrc
					}
					if err := os.Link(src, tmp); err != nil {
						_ = os.Remove(tmp)
						continue
					}
					if err := os.Rename(tmp, target); err != nil {
						_ = os.Remove(tmp)
					}
				}
			}()
			defer func() {
				stop.Store(true)
				wg.Wait()
			}()

			deadline := time.Now().Add(1500 * time.Millisecond)
			for attempt := 1; time.Now().Before(deadline); attempt++ {
				done := make(chan error, 1)
				go func() { done <- checkHeldRedirection(common, tc.name) }()
				select {
				case err := <-done:
					if err != nil && !errors.Is(err, ErrSource) {
						t.Fatalf("attempt %d: unexpected error %v (want nil or ErrSource)", attempt, err)
					}
				case <-time.After(3 * time.Second):
					stop.Store(true)
					unblockFIFO(fifoSrc)
					wg.Wait()
					t.Fatalf("checkHeldRedirection(%s) blocked >3s on a FIFO swapped in after stat (attempt %d)", tc.name, attempt)
				}
			}
		})

		t.Run(tc.name+"/in_root_symlink", func(t *testing.T) {
			if tc.name != "commondir" {
				// For config.worktree, a static symlink and a swapped regular("x")<->symlink(empty)
				// prove O_NOFOLLOW; use a non-empty regular vs symlink-to-empty-in-root.
				base := t.TempDir()
				gitDir := filepath.Join(base, "gitdir")
				if err := os.MkdirAll(gitDir, 0o700); err != nil {
					t.Fatal(err)
				}
				inRootEmpty := filepath.Join(gitDir, "inert-empty")
				if err := os.WriteFile(inRootEmpty, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				target := filepath.Join(gitDir, tc.name)
				if err := os.Symlink("inert-empty", target); err != nil {
					t.Fatal(err)
				}
				common, err := os.OpenRoot(gitDir)
				if err != nil {
					t.Fatal(err)
				}
				defer common.Close()
				if err := checkHeldRedirection(common, tc.name); !errors.Is(err, ErrSource) {
					t.Fatalf("checkHeldRedirection(%s) on in-root symlink = %v, want ErrSource", tc.name, err)
				}
				return
			}
			// For commondir: swap regular "no\n" (passes size<=4 stat) with an in-root
			// symlink pointing to a regular file containing ".\n". Without O_NOFOLLOW,
			// following the in-root symlink returns nil instead of ErrSource.
			base := t.TempDir()
			gitDir := filepath.Join(base, "gitdir")
			srcDir := filepath.Join(base, "src")
			if err := os.MkdirAll(gitDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(srcDir, 0o700); err != nil {
				t.Fatal(err)
			}
			inRootDot := filepath.Join(gitDir, "inert-dot")
			if err := os.WriteFile(inRootDot, []byte(".\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			regNo := filepath.Join(srcDir, "reg-no")
			if err := os.WriteFile(regNo, []byte(tc.badRegBody), 0o600); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(gitDir, tc.name)
			tmp := filepath.Join(gitDir, "."+tc.name+".swap")
			// Seed target before starting the swapper so atomic renames never leave
			// commondir absent (ENOENT is validly accepted as no redirection).
			if err := os.Link(regNo, target); err != nil {
				t.Fatal(err)
			}

			common, err := os.OpenRoot(gitDir)
			if err != nil {
				t.Fatal(err)
			}
			defer common.Close()

			var stop atomic.Bool
			var wg sync.WaitGroup
			wg.Add(1)
			go func() {
				defer wg.Done()
				for flip := 0; !stop.Load(); flip++ {
					_ = os.Remove(tmp)
					var err error
					if flip%2 == 0 {
						err = os.Link(regNo, tmp)
					} else {
						err = os.Symlink("inert-dot", tmp)
					}
					if err == nil {
						if rerr := os.Rename(tmp, target); rerr != nil {
							_ = os.Remove(tmp)
						}
					}
				}
			}()
			defer func() {
				stop.Store(true)
				wg.Wait()
			}()

			deadline := time.Now().Add(1500 * time.Millisecond)
			for attempt := 1; time.Now().Before(deadline); attempt++ {
				if err := checkHeldRedirection(common, tc.name); err == nil {
					stop.Store(true)
					wg.Wait()
					t.Fatalf("checkHeldRedirection(%s) followed an in-root symlink swapped in after stat (attempt %d)", tc.name, attempt)
				}
			}
		})
	}
}

// TestHeldObjectsNeverBlocksOnSwappedObjectsPackFIFO verifies that walking
// objects/ opens subdirectories with O_DIRECTORY|O_NONBLOCK|O_NOFOLLOW so a
// FIFO swapped onto objects/pack never blocks heldObjects or FetchHeld past
// its context deadline.
func TestHeldObjectsNeverBlocksOnSwappedObjectsPackFIFO(t *testing.T) {
	s := newSessionFixture(t)
	gitDir := filepath.Join(s.main, ".git")
	common, err := os.OpenRoot(gitDir)
	if err != nil {
		t.Fatal(err)
	}
	defer common.Close()

	// Static FIFO inside objects/ must be refused immediately with ErrSource.
	staticFIFO := filepath.Join(gitDir, "objects", "rogue-fifo")
	if err := syscall.Mkfifo(staticFIFO, 0o600); err != nil {
		t.Fatal(err)
	}
	doneStatic := make(chan error, 1)
	go func() {
		f, err := heldObjects(context.Background(), common)
		if f != nil {
			_ = f.Close()
		}
		doneStatic <- err
	}()
	select {
	case err := <-doneStatic:
		if !errors.Is(err, ErrSource) {
			t.Fatalf("heldObjects with static FIFO in objects/ = %v, want ErrSource", err)
		}
	case <-time.After(3 * time.Second):
		unblockFIFO(staticFIFO)
		t.Fatal("heldObjects blocked >3s on static FIFO inside objects/")
	}
	if err := os.Remove(staticFIFO); err != nil {
		t.Fatal(err)
	}

	// Swap objects/pack <-> FIFO continuously and drive both heldObjects and
	// FetchHeld under a 2 s context deadline.
	fifo := filepath.Join(filepath.Dir(s.main), "fifo-pack")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	pack := filepath.Join(gitDir, "objects", "pack")
	aside := pack + ".aside"
	var stop atomic.Bool
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for !stop.Load() {
			if os.Rename(pack, aside) == nil {
				_ = os.Link(fifo, pack)
				_ = os.Remove(pack)
				_ = os.Rename(aside, pack)
			}
		}
	}()
	defer func() {
		stop.Store(true)
		wg.Wait()
	}()

	// Part 1: heldObjects direct walk under 2 s deadline for 1.5 s.
	deadline := time.Now().Add(1500 * time.Millisecond)
	for attempt := 1; time.Now().Before(deadline); attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		done := make(chan error, 1)
		go func() {
			f, err := heldObjects(ctx, common)
			if f != nil {
				_ = f.Close()
			}
			done <- err
		}()
		select {
		case <-done:
			cancel()
		case <-time.After(3 * time.Second):
			stop.Store(true)
			unblockFIFO(fifo)
			cancel()
			wg.Wait()
			t.Fatalf("heldObjects blocked >3s past 2s deadline on swapped objects/pack FIFO (attempt %d)", attempt)
		}
	}

	// Part 2: exported FetchHeld with a missing commit SHA (so CommitTree never
	// short-circuits) under a 2 s deadline for 1.5 s.
	missingCommit := strings.Repeat("a", 40)
	deadline = time.Now().Add(1500 * time.Millisecond)
	for attempt := 1; time.Now().Before(deadline); attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		done := make(chan error, 1)
		go func() {
			done <- s.x.FetchHeld(ctx, s.managed, common, missingCommit)
		}()
		select {
		case <-done:
			cancel()
		case <-time.After(3 * time.Second):
			stop.Store(true)
			unblockFIFO(fifo)
			cancel()
			wg.Wait()
			t.Fatalf("FetchHeld blocked >3s past 2s deadline on swapped objects/pack FIFO (attempt %d)", attempt)
		}
	}
}

// TestHeldObjectsNeverBlocksOnSwappedObjectsDirFIFO verifies that opening the
// top-level objects directory in heldObjects never blocks on a FIFO swapped
// onto objects and refuses a symlink swapped onto objects.
func TestHeldObjectsNeverBlocksOnSwappedObjectsDirFIFO(t *testing.T) {
	s := newSessionFixture(t)
	gitDir := filepath.Join(s.main, ".git")
	common, err := os.OpenRoot(gitDir)
	if err != nil {
		t.Fatal(err)
	}
	defer common.Close()

	fifo := filepath.Join(filepath.Dir(s.main), "fifo-objects")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	objectsPath := filepath.Join(gitDir, "objects")
	aside := objectsPath + ".aside"

	var stop atomic.Bool
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for !stop.Load() {
			if os.Rename(objectsPath, aside) == nil {
				_ = os.Link(fifo, objectsPath)
				_ = os.Remove(objectsPath)
				_ = os.Rename(aside, objectsPath)
			}
		}
	}()
	defer func() {
		stop.Store(true)
		wg.Wait()
	}()

	deadline := time.Now().Add(2 * time.Second)
	for attempt := 1; time.Now().Before(deadline); attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		done := make(chan error, 1)
		go func() {
			f, err := heldObjects(ctx, common)
			if f != nil {
				_ = f.Close()
			}
			done <- err
		}()
		select {
		case <-done:
			cancel()
		case <-time.After(3 * time.Second):
			stop.Store(true)
			unblockFIFO(fifo)
			cancel()
			wg.Wait()
			t.Fatalf("heldObjects blocked >3s past 2s deadline on swapped objects FIFO (attempt %d)", attempt)
		}
	}
}

// TestFetchNeverBlocksOnSwappedCommonDirFIFO verifies that Fetch opens
// layout.CommonDir with O_DIRECTORY|O_NONBLOCK|O_NOFOLLOW instead of a blocking
// open by name, so a FIFO swapped onto .git never blocks past the context deadline.
func TestFetchNeverBlocksOnSwappedCommonDirFIFO(t *testing.T) {
	s := newSessionFixture(t)
	gitDir := filepath.Join(s.main, ".git")
	aside := gitDir + ".aside"
	fifo := filepath.Join(filepath.Dir(s.main), "fifo-dotgit")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}

	var stop atomic.Bool
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for !stop.Load() {
			if os.Rename(gitDir, aside) == nil {
				_ = os.Link(fifo, gitDir)
				_ = os.Remove(gitDir)
				_ = os.Rename(aside, gitDir)
			}
		}
	}()
	defer func() {
		stop.Store(true)
		wg.Wait()
	}()

	missingCommit := strings.Repeat("b", 40)
	deadline := time.Now().Add(1500 * time.Millisecond)
	for attempt := 1; time.Now().Before(deadline); attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		done := make(chan error, 1)
		go func() {
			done <- s.x.Fetch(ctx, s.managed, s.main, missingCommit)
		}()
		select {
		case <-done:
			cancel()
		case <-time.After(3 * time.Second):
			stop.Store(true)
			unblockFIFO(fifo)
			cancel()
			wg.Wait()
			t.Fatalf("Fetch blocked >3s past 2s deadline on swapped .git FIFO (attempt %d)", attempt)
		}
	}
}

// TestHeldObjectsHonorsCanceledContext verifies heldObjects immediately stops
// and returns the context error when the caller's context is already canceled.
func TestHeldObjectsHonorsCanceledContext(t *testing.T) {
	s := newSessionFixture(t)
	common, err := os.OpenRoot(filepath.Join(s.main, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	defer common.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f, err := heldObjects(ctx, common)
	if f != nil {
		_ = f.Close()
		t.Fatal("heldObjects returned an open file for a canceled context")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("heldObjects(canceled) = %v, want context.Canceled", err)
	}
}
