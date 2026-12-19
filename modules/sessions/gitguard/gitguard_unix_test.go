// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package gitguard

import (
	"context"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestInspectRefusesSymlinkedConfigAndFifo(t *testing.T) {
	victimDir := t.TempDir()
	victimCfg := filepath.Join(victimDir, "victim.gitconfig")
	victimBody := "[credential \"https://vault.internal\"]\n\thelper = /bin/evil\n[url \"https://secret-token@internal.corp/\"]\n\tinsteadOf = https://example.com/\n"
	if err := os.WriteFile(victimCfg, []byte(victimBody), 0o600); err != nil {
		t.Fatal(err)
	}

	assertNoVictimLeak := func(t *testing.T, label string, rep Report) {
		t.Helper()
		if !rep.Blocked || rep.Runnable(nil) || rep.Runnable([]string{rep.Digest}) {
			t.Fatalf("%s: expected blocked report, got blocked=%v runnable=%v unaccepted=%v", label, rep.Blocked, rep.Runnable(nil), rep.Unaccepted)
		}
		joined := strings.Join(rep.Unaccepted, "\n")
		for _, secret := range []string{"vault.internal", "secret-token", "insteadof"} {
			if strings.Contains(strings.ToLower(joined), secret) {
				t.Fatalf("%s: leaked outside config key %q in reasons: %v", label, secret, rep.Unaccepted)
			}
		}
		for _, data := range rep.Files {
			if strings.Contains(string(data), "vault.internal") || strings.Contains(string(data), "secret-token") {
				t.Fatalf("%s: leaked outside config bytes into Report.Files", label)
			}
		}
	}

	t.Run("ProbeA1_SymlinkedConfigWorktree", func(t *testing.T) {
		folder1, r1 := repo(t)
		if err := os.Symlink(victimCfg, filepath.Join(r1.CommonDir, "config.worktree")); err != nil {
			t.Fatal(err)
		}
		rep1Before := Inspect(context.Background(), git(t), r1, Where{Folder: folder1})
		assertNoVictimLeak(t, "symlinked config.worktree", rep1Before)

		// Mutating the outside victim file must not change the digest (proving its bytes were never hashed).
		if err := os.WriteFile(victimCfg, []byte(victimBody+"[core]\n\tpager = mutated\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		rep1After := Inspect(context.Background(), git(t), r1, Where{Folder: folder1})
		if rep1After.Digest != rep1Before.Digest {
			t.Fatalf("symlinked config.worktree digest depended on outside file bytes: before=%s after=%s", rep1Before.Digest, rep1After.Digest)
		}
	})

	t.Run("ProbeA2_SymlinkedConfig", func(t *testing.T) {
		folder2, r2 := repo(t)
		cfgPath := filepath.Join(r2.CommonDir, "config")
		if err := os.Remove(cfgPath); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(victimCfg, cfgPath); err != nil {
			t.Fatal(err)
		}
		rep2 := Inspect(context.Background(), git(t), r2, Where{Folder: folder2})
		assertNoVictimLeak(t, "symlinked config", rep2)
	})

	t.Run("ProbeA3a_FifoConfigWorktree", func(t *testing.T) {
		folder3, r3 := repo(t)
		fifoPath := filepath.Join(r3.CommonDir, "config.worktree")
		if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
			t.Fatal(err)
		}
		done := make(chan Report, 1)
		go func() {
			done <- Inspect(context.Background(), git(t), r3, Where{Folder: folder3})
		}()
		select {
		case rep3 := <-done:
			if !rep3.Blocked || rep3.Runnable(nil) || rep3.Runnable([]string{rep3.Digest}) {
				t.Fatalf("FIFO config.worktree: expected blocked report, got blocked=%v unaccepted=%v", rep3.Blocked, rep3.Unaccepted)
			}
		case <-time.After(1500 * time.Millisecond):
			if w, err := os.OpenFile(fifoPath, os.O_WRONLY, 0); err == nil {
				_ = w.Close()
			}
			<-done
			t.Fatalf("Inspect blocked on FIFO at %s", fifoPath)
		}
	})

	t.Run("ProbeA3b_DevZeroConfigWorktree", func(t *testing.T) {
		if _, err := os.Stat("/dev/zero"); err != nil {
			t.Skip("no /dev/zero")
		}
		folder4, r4 := repo(t)
		if err := os.Symlink("/dev/zero", filepath.Join(r4.CommonDir, "config.worktree")); err != nil {
			t.Fatal(err)
		}
		rep4 := Inspect(context.Background(), git(t), r4, Where{Folder: folder4})
		if !rep4.Blocked || rep4.Runnable(nil) || rep4.Runnable([]string{rep4.Digest}) {
			t.Fatalf("/dev/zero config.worktree: expected blocked report, got blocked=%v unaccepted=%v", rep4.Blocked, rep4.Unaccepted)
		}
	})
}

func TestReadBoundedFileRefusesFifoNonBlocking(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "hook-fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := readBoundedFile(fifo, maxHookBytes)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("readBoundedFile accepted a FIFO")
		}
	case <-time.After(1500 * time.Millisecond):
		if w, err := os.OpenFile(fifo, os.O_WRONLY, 0); err == nil {
			_ = w.Close()
		}
		<-done
		t.Fatalf("readBoundedFile blocked on FIFO %s", fifo)
	}
}

func TestParseGitInvocationAndEnterRepoCandidates(t *testing.T) {
	base := t.TempDir()
	sub := filepath.Join(base, "a", "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	inv := parseGitInvocation([]string{"git", "--no-pager", "-C", filepath.Join(base, "a"), "-C", "sub", "-c", "a=b", "--git-dir=/clean/.git", "upload-archive", "target/"})
	if !inv.remote || inv.remoteSub != "upload-archive" {
		t.Fatalf("parseGitInvocation = %+v, want remote upload-archive", inv)
	}
	gotWD, err := resolveCDirsFrom(base, inv.cDirs)
	if err != nil {
		t.Fatalf("resolveCDirsFrom: %v", err)
	}
	realSub, _ := filepath.EvalSymlinks(sub)
	if gotWD != realSub {
		t.Fatalf("resolveCDirsFrom = %q, want %q", gotWD, realSub)
	}

	// Sequential -C across a symlink followed by -C .. must resolve physically, not lexically.
	plantedInner := filepath.Join(base, "planted", "inner")
	if err := os.MkdirAll(plantedInner, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "..", "planted", "inner"), filepath.Join(sub, "link")); err != nil {
		t.Fatal(err)
	}
	physWD, err := resolveCDirsFrom(base, []string{filepath.Join("a", "sub", "link"), ".."})
	if err != nil {
		t.Fatalf("resolveCDirsFrom(symlink, ..): %v", err)
	}
	realPlanted, _ := filepath.EvalSymlinks(filepath.Join(base, "planted"))
	if physWD != realPlanted {
		t.Fatalf("resolveCDirsFrom(symlink, ..) = %q, want %q", physWD, realPlanted)
	}
	// Non-directory -C must fail closed.
	regFile := filepath.Join(base, "file.txt")
	if err := os.WriteFile(regFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveCDirsFrom(base, []string{"file.txt"}); err == nil {
		t.Fatal("resolveCDirsFrom accepted a regular file")
	}

	cands, err := enterRepoCandidates("target/", "/srv/a/sub", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/srv/a/sub/target/.git", "/srv/a/sub/target", "/srv/a/sub/target.git/.git", "/srv/a/sub/target.git"}
	if strings.Join(cands, ",") != strings.Join(want, ",") {
		t.Fatalf("enterRepoCandidates = %v, want %v", cands, want)
	}
	strictCands, err := enterRepoCandidates("target/", "/srv/a/sub", true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(strictCands) != 1 || strictCands[0] != "/srv/a/sub/target/" {
		t.Fatalf("strict enterRepoCandidates = %v, want [/srv/a/sub/target/]", strictCands)
	}

	// enterRepoCandidates must NOT collapse symlink/.. lexically.
	symCands, err := enterRepoCandidates("sub/link/..", "/srv/work", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if symCands[0] != "/srv/work/sub/link/../.git" || symCands[1] != "/srv/work/sub/link/.." {
		t.Fatalf("enterRepoCandidates collapsed symlink/.. lexically: %v", symCands)
	}

	// Tilde expansion when !strict, literal under --strict, and fail closed when unresolvable.
	homeEnv := []string{"HOME=/srv/home/alice"}
	tildeCands, err := enterRepoCandidates("~/repo", "/srv/work", false, homeEnv)
	if err != nil {
		t.Fatalf("enterRepoCandidates(~/repo): %v", err)
	}
	if tildeCands[0] != "/srv/home/alice/repo/.git" || tildeCands[1] != "/srv/home/alice/repo" {
		t.Fatalf("enterRepoCandidates(~/repo) = %v, want /srv/home/alice/repo...", tildeCands)
	}
	strictTilde, err := enterRepoCandidates("~/repo", "/srv/work", true, homeEnv)
	if err != nil {
		t.Fatalf("strict enterRepoCandidates(~/repo): %v", err)
	}
	if len(strictTilde) != 1 || strictTilde[0] != "/srv/work/~/repo" {
		t.Fatalf("strict enterRepoCandidates(~/repo) = %v, want [/srv/work/~/repo]", strictTilde)
	}
	if _, err := enterRepoCandidates("~/repo", "/srv/work", false, nil); err == nil {
		t.Fatal("enterRepoCandidates(~/repo) without HOME should fail closed")
	}
	if _, err := enterRepoCandidates("~no_such_user_olivares_xyz/repo", "/srv/work", false, homeEnv); err == nil {
		t.Fatal("enterRepoCandidates(~unknown/repo) should fail closed")
	}
	if cur, err := user.Current(); err == nil && cur.Username != "" && cur.HomeDir != "" {
		userCands, err := enterRepoCandidates("~"+cur.Username+"/repo", "/srv/work", false, homeEnv)
		if err != nil {
			t.Fatalf("enterRepoCandidates(~%s/repo): %v", cur.Username, err)
		}
		if userCands[1] != cur.HomeDir+"/repo" {
			t.Fatalf("enterRepoCandidates(~%s/repo) = %v, want %s/repo", cur.Username, userCands, cur.HomeDir)
		}
	}
}

func TestRemoteHelperArgsParsesTrailingAndAbbreviatedFlags(t *testing.T) {
	for _, tc := range []struct {
		sub        string
		args       []string
		wantDir    string
		wantStrict bool
		wantOK     bool
	}{
		{"upload-pack", []string{"--advertise-refs", "target", "--strict"}, "target", true, true},
		{"upload-pack", []string{"--advertise-refs", "target", "--str"}, "target", true, true},
		{"upload-pack", []string{"--strict", "target", "--no-strict"}, "target", false, true},
		{"upload-pack", []string{"--strict", "target", "--no-str"}, "target", false, true},
		{"upload-pack", []string{"--t", "10", "--adv", "target"}, "target", false, true},
		{"upload-pack", []string{"target", "--timeout=5", "--stateless-rpc"}, "target", false, true},
		{"upload-pack", []string{"--strict", "--", "-weird-repo"}, "-weird-repo", true, true},
		{"upload-pack", []string{"target", "--", "--strict"}, "", false, false}, // 2 positionals
		{"upload-pack", []string{"--st", "target"}, "", false, false},           // ambiguous prefix
		{"upload-pack", []string{"--unknown", "target"}, "", false, false},      // unknown flag
		{"upload-pack", []string{"--timeout"}, "", false, false},                // missing value
		{"upload-pack", []string{"--strict=1", "target"}, "", false, false},     // bool with value
		{"upload-pack", []string{"a", "b"}, "", false, false},                   // 2 positionals
		{"receive-pack", []string{"-q", "target", "--advertise-refs"}, "target", false, true},
		{"receive-pack", []string{"target", "--strict"}, "", false, false}, // not a receive-pack flag
		{"receive-pack", []string{"-x", "target"}, "", false, false},       // unknown short flag
		{"upload-archive", []string{"target"}, "target", false, true},
		{"upload-archive", []string{"-weird-repo"}, "-weird-repo", false, true},
		{"upload-archive", []string{"--strict", "target"}, "", false, false}, // upload-archive takes 1 arg
		{"upload-archive", []string{"-h"}, "", false, false},
		{"upload-archive--writer", []string{"target"}, "target", false, true},
	} {
		dir, strict, ok := remoteHelperArgs(tc.sub, tc.args)
		if ok != tc.wantOK || dir != tc.wantDir || strict != tc.wantStrict {
			t.Errorf("remoteHelperArgs(%q, %v) = (%q, %v, %v), want (%q, %v, %v)",
				tc.sub, tc.args, dir, strict, ok, tc.wantDir, tc.wantStrict, tc.wantOK)
		}
	}
}
