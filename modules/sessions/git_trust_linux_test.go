// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/modules/sessions/accounthome"
	"github.com/olivaresai/olivares/modules/sessions/gitguard"
)

// plantedRepo makes a Git repository in dir whose configuration runs a program on add.
func plantedRepo(t *testing.T, dir string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	for _, args := range [][]string{{"init", "-q", dir}, {"-C", dir, "config", "filter.x.clean", "touch planted"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
}

// trustAPI is a terminal harness whose module logs where the test reads it.
func trustAPI(t *testing.T) *terminalAPI {
	a := newTerminalAPI(t)
	a.h.m.log = slog.New(slog.NewTextHandler(os.Stderr, nil))
	return a
}

func (a *terminalAPI) gitTrust(method, token, path string, body any) resp {
	p := "/v1/m/sessions/workspaces/" + a.ref + "/git-trust"
	if body == nil {
		p += "?path=" + url.QueryEscape(path)
	}
	return a.h.doJSON(method, p, token, body, tenantHdr(a.tenant))
}

// A person reads a planted repository, accepts it as it is now with the digest read,
// sees a later change end the acceptance, and undoes it; a stale digest is a conflict.
func TestGitTrustAcceptsWhatThePersonReadAndNothingLater(t *testing.T) {
	a := trustAPI(t)
	repo := filepath.Join(a.root, "app")
	plantedRepo(t, repo)

	got := a.gitTrust(http.MethodGet, a.admin, "app", nil)
	if got.code != http.StatusOK || got.body["accepted"] != false || !strings.Contains(got.raw, "filter.x.clean") {
		t.Fatalf("read = %d %s, want the planted key and not accepted", got.code, got.raw)
	}
	digest, _ := got.body["digest"].(string)
	if digest == "" {
		t.Fatalf("read returned empty digest: %s", got.raw)
	}
	// Flip the first hex digit deterministically so the stale digest never collides
	// with a real SHA-256 that happens to start with '0' (1/16 of runs).
	staleDigest := "0" + digest[1:]
	if digest[0] == '0' {
		staleDigest = "f" + digest[1:]
	}

	stale := a.gitTrust(http.MethodPost, a.admin, "", map[string]any{"path": "app", "digest": staleDigest})
	if stale.code != http.StatusConflict || !strings.Contains(stale.raw, gitTrustCodeChanged) {
		t.Fatalf("a stale digest = %d %s, want 409 %s", stale.code, stale.raw, gitTrustCodeChanged)
	}

	ok := a.gitTrust(http.MethodPost, a.admin, "", map[string]any{"path": repo, "digest": digest})
	if ok.code != http.StatusOK || ok.body["accepted"] != true {
		t.Fatalf("accept = %d %s", ok.code, ok.raw)
	}
	if again := a.gitTrust(http.MethodGet, a.admin, "app", nil); again.body["accepted"] != true {
		t.Fatalf("after accepting, read = %s", again.raw)
	}

	if out, err := exec.Command("git", "-C", repo, "config", "core.pager", "touch planted").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if changed := a.gitTrust(http.MethodGet, a.admin, "app", nil); changed.body["accepted"] != false {
		t.Fatalf("a change after accepting left it accepted: %s", changed.raw)
	}

	again := a.gitTrust(http.MethodGet, a.admin, "app", nil)
	if r := a.gitTrust(http.MethodPost, a.admin, "", map[string]any{"path": "app", "digest": again.body["digest"]}); r.code != http.StatusOK {
		t.Fatalf("accept the change = %d %s", r.code, r.raw)
	}
	undo := a.gitTrust(http.MethodDelete, a.admin, "app", nil)
	if undo.code != http.StatusOK || undo.body["accepted"] != false {
		t.Fatalf("undo = %d %s", undo.code, undo.raw)
	}
	if after := a.gitTrust(http.MethodGet, a.admin, "app", nil); after.body["accepted"] != false {
		t.Fatalf("after undo, read = %s", after.raw)
	}
}

// The acceptance is kept outside the folder, where only the engine writes, and in the
// form the guard of the person's terminal reads.
func TestGitTrustIsKeptWhereTheGuardReadsIt(t *testing.T) {
	a := trustAPI(t)
	repo := filepath.Join(a.root, "app")
	plantedRepo(t, repo)
	got := a.gitTrust(http.MethodGet, a.admin, "app", nil)
	if r := a.gitTrust(http.MethodPost, a.admin, "", map[string]any{"path": "app", "digest": got.body["digest"]}); r.code != http.StatusOK {
		t.Fatalf("accept = %d %s", r.code, r.raw)
	}
	var files []string
	_ = filepath.WalkDir(a.h.m.accountsRoot, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Name() == gitTrustFile && filepath.Base(filepath.Dir(p)) == accounthome.GitTrustDir {
			files = append(files, p)
		}
		return nil
	})
	if len(files) != 1 {
		t.Fatalf("acceptance files = %v, want one under the accounts root", files)
	}
	if strings.HasPrefix(files[0], a.root) {
		t.Fatalf("the acceptance %s is inside the folder", files[0])
	}
	git, _ := exec.LookPath("git")
	r, found, err := gitguard.Locate(t.Context(), git, repo, nil, gitguard.Env())
	if err != nil || !found {
		t.Fatalf("locate: %v %v", found, err)
	}
	rep := gitguard.Inspect(t.Context(), git, r, gitguard.Where{Folder: a.root})
	if !rep.Runnable(gitguard.ReadAccepted(files[0])) {
		t.Fatalf("the guard does not read the acceptance in %s", files[0])
	}
	if info, err := os.Stat(files[0]); err != nil || info.Mode().Perm()&0o022 != 0 {
		t.Fatalf("acceptance file mode: %v %v", info, err)
	}
}

// Only a person signed in accepts: an API token is refused with the stable code, and
// nothing is written.
func TestGitTrustRefusesAnAPIToken(t *testing.T) {
	a := trustAPI(t)
	repo := filepath.Join(a.root, "app")
	plantedRepo(t, repo)
	issued := a.h.doJSON(http.MethodPost, "/v1/tokens", a.admin, map[string]any{"name": "ci", "tenant": a.tenant.String(), "role": auth.RoleAdmin}, nil)
	token, _ := issued.body["token"].(string)
	if issued.code != http.StatusCreated || token == "" {
		t.Fatalf("token = %d %s", issued.code, issued.raw)
	}
	for _, r := range []resp{
		a.gitTrust(http.MethodGet, token, "app", nil),
		a.gitTrust(http.MethodPost, token, "", map[string]any{"path": "app", "digest": "x"}),
		a.gitTrust(http.MethodDelete, token, "app", nil),
	} {
		if r.code != http.StatusForbidden || !strings.Contains(r.raw, gitTrustCodePersonal) {
			t.Fatalf("a token = %d %s, want 403 %s", r.code, r.raw, gitTrustCodePersonal)
		}
	}
}

// A viewer, who cannot open a terminal in the folder, cannot accept there either, and a
// path outside the folder is refused.
func TestGitTrustNeedsTheTerminalRightAndStaysInTheFolder(t *testing.T) {
	a := trustAPI(t)
	plantedRepo(t, filepath.Join(a.root, "app"))
	viewer := a.h.viewerToken(a.admin, a.tenant, "v@terminals.test")
	if r := a.gitTrust(http.MethodGet, viewer, "app", nil); r.code != http.StatusForbidden {
		t.Fatalf("a viewer = %d %s", r.code, r.raw)
	}
	outside := t.TempDir()
	plantedRepo(t, outside)
	for _, p := range []string{outside, "../" + filepath.Base(outside), "../.."} {
		if r := a.gitTrust(http.MethodGet, a.admin, p, nil); r.code != http.StatusBadRequest {
			t.Fatalf("path %q = %d %s, want 400", p, r.code, r.raw)
		}
	}
	if r := a.gitTrust(http.MethodGet, a.admin, ".", nil); r.code != http.StatusNotFound || !strings.Contains(r.raw, gitTrustCodeNotGit) {
		t.Fatalf("no repository = %d %s", r.code, r.raw)
	}
}

// A .git pointer file or core.hooksPath pointing outside the registered folder must not
// read or enumerate repositories or directories outside the folder.
func TestGitTrustRefusesGitDirAndHooksOutsideTheFolder(t *testing.T) {
	a := trustAPI(t)

	// 1. A .git file pointing to a victim repository outside the folder must be refused.
	victim := t.TempDir()
	plantedRepo(t, victim)
	escape := filepath.Join(a.root, "escape")
	if err := os.MkdirAll(escape, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(escape, ".git"), []byte("gitdir: "+filepath.Join(victim, ".git")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := a.gitTrust(http.MethodGet, a.admin, "escape", nil); r.code != http.StatusBadRequest {
		t.Fatalf("out-of-folder gitdir = %d %s, want 400", r.code, r.raw)
	}

	// 2. A repository whose core.hooksPath points outside the folder must not enumerate
	// or hash files in that external directory, and must be marked blocked.
	secretDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(secretDir, "engine-secret.token"), []byte("top-secret-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	enumRepo := filepath.Join(a.root, "enum")
	if out, err := exec.Command("git", "init", "-q", enumRepo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	if out, err := exec.Command("git", "-C", enumRepo, "config", "core.hooksPath", secretDir).CombinedOutput(); err != nil {
		t.Fatalf("git config core.hooksPath: %v %s", err, out)
	}
	r := a.gitTrust(http.MethodGet, a.admin, "enum", nil)
	if strings.Contains(r.raw, "engine-secret.token") {
		t.Fatalf("core.hooksPath enumerated outside directory: %d %s", r.code, r.raw)
	}
	if r.code == http.StatusOK && r.body["blocked"] != true {
		t.Fatalf("core.hooksPath outside folder was not blocked: %d %s", r.code, r.raw)
	}

	// 3. A parent directory above the registered folder holding a .git repository must not
	// be discovered when inspecting a non-repository directory inside the folder.
	parent := t.TempDir()
	plantedRepo(t, parent)
	childRoot := filepath.Join(parent, "child-folder")
	if err := os.MkdirAll(childRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	parentEnv := append(gitguard.Env(), "GIT_CEILING_DIRECTORIES="+filepath.Dir(childRoot))
	gitBin, _ := exec.LookPath("git")
	if _, found, err := gitguard.Locate(t.Context(), gitBin, childRoot, nil, parentEnv); err != nil || found {
		t.Fatalf("Locate walked above folder ceiling: found=%v err=%v", found, err)
	}

	// 4. writeGitTrust rejects control characters in repository or digest.
	if err := a.h.m.writeGitTrust(a.tenant, "admin", "/tmp/evil\nfake\t/other", strings.Repeat("ab", 32)); err == nil {
		t.Fatal("writeGitTrust accepted a repository path containing a newline")
	}
}

// Symlinked .git/config or .git/config.worktree pointing outside the folder, FIFOs,
// /dev/zero symlinks, and symlinked .git pointer files must fail closed without leaking
// keys or digests or hanging the engine.
func TestGitTrustRefusesSymlinkedConfigFifoAndSymlinkedGitPointer(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	a := trustAPI(t)

	victimDir := t.TempDir()
	victimCfg := filepath.Join(victimDir, "victim.gitconfig")
	victimBody := "[credential \"https://vault.internal\"]\n\thelper = /bin/evil\n[url \"https://secret-token@internal.corp/\"]\n\tinsteadOf = https://example.com/\n"
	if err := os.WriteFile(victimCfg, []byte(victimBody), 0o600); err != nil {
		t.Fatal(err)
	}
	initRepo := func(name string) string {
		dir := filepath.Join(a.root, name)
		if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
			t.Fatalf("git init %s: %v %s", name, err, out)
		}
		return dir
	}

	// Probe A1: .git/config.worktree symlinked outside the folder.
	t.Run("ProbeA1_SymlinkedConfigWorktree", func(t *testing.T) {
		symWT := initRepo("sym-worktree")
		if err := os.Symlink(victimCfg, filepath.Join(symWT, ".git", "config.worktree")); err != nil {
			t.Fatal(err)
		}
		r1 := a.gitTrust(http.MethodGet, a.admin, "sym-worktree", nil)
		if r1.code != http.StatusBadRequest || strings.Contains(r1.raw, "vault.internal") || strings.Contains(r1.raw, "secret-token") {
			t.Fatalf("Probe A1 (symlinked config.worktree) = %d %s, want 400 with no leaked keys", r1.code, r1.raw)
		}
	})

	// Probe A2: .git/config symlinked outside the folder.
	t.Run("ProbeA2_SymlinkedConfig", func(t *testing.T) {
		symCfg := initRepo("sym-config")
		if err := os.Remove(filepath.Join(symCfg, ".git", "config")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(victimCfg, filepath.Join(symCfg, ".git", "config")); err != nil {
			t.Fatal(err)
		}
		r2 := a.gitTrust(http.MethodGet, a.admin, "sym-config", nil)
		if r2.code != http.StatusBadRequest || strings.Contains(r2.raw, "vault.internal") || strings.Contains(r2.raw, "secret-token") {
			t.Fatalf("Probe A2 (symlinked config) = %d %s, want 400 with no leaked keys", r2.code, r2.raw)
		}
	})

	// Probe A3a: FIFO at .git/config.worktree must not hang GET /git-trust.
	t.Run("ProbeA3a_FifoConfigWorktree", func(t *testing.T) {
		fifoRepo := initRepo("fifo-worktree")
		fifoPath := filepath.Join(fifoRepo, ".git", "config.worktree")
		if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
			t.Fatal(err)
		}
		done := make(chan resp, 1)
		go func() {
			done <- a.gitTrust(http.MethodGet, a.admin, "fifo-worktree", nil)
		}()
		select {
		case r3 := <-done:
			if r3.code != http.StatusBadRequest {
				t.Fatalf("Probe A3a (FIFO config.worktree) = %d %s, want 400", r3.code, r3.raw)
			}
		case <-time.After(1500 * time.Millisecond):
			if w, err := os.OpenFile(fifoPath, os.O_WRONLY, 0); err == nil {
				_ = w.Close()
			}
			<-done
			t.Fatalf("Probe A3a: GET /git-trust blocked on FIFO at %s", fifoPath)
		}
	})

	// Probe A3b: /dev/zero symlink at .git/config.worktree must be refused immediately.
	t.Run("ProbeA3b_DevZeroConfigWorktree", func(t *testing.T) {
		if _, err := os.Stat("/dev/zero"); err != nil {
			t.Skip("no /dev/zero")
		}
		zeroRepo := initRepo("zero-worktree")
		if err := os.Symlink("/dev/zero", filepath.Join(zeroRepo, ".git", "config.worktree")); err != nil {
			t.Fatal(err)
		}
		r3b := a.gitTrust(http.MethodGet, a.admin, "zero-worktree", nil)
		if r3b.code != http.StatusBadRequest {
			t.Fatalf("Probe A3b (/dev/zero config.worktree) = %d %s, want 400", r3b.code, r3b.raw)
		}
	})

	// Probe A4: .git symlink inside root resolving to a regular file with external gitdir:
	// must be caught by validateGitPointersWithin before git rev-parse runs.
	t.Run("ProbeA4_SymlinkedGitPointer", func(t *testing.T) {
		victimRepo := t.TempDir()
		plantedRepo(t, victimRepo)
		symPtr := filepath.Join(a.root, "sym-ptr")
		if err := os.MkdirAll(symPtr, 0o755); err != nil {
			t.Fatal(err)
		}
		ptrFile := filepath.Join(symPtr, "ptr.txt")
		if err := os.WriteFile(ptrFile, []byte("gitdir: "+filepath.Join(victimRepo, ".git")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(ptrFile, filepath.Join(symPtr, ".git")); err != nil {
			t.Fatal(err)
		}
		if err := validateGitPointersWithin(symPtr, a.root); err == nil {
			t.Fatal("Probe A4: validateGitPointersWithin accepted a symlinked .git file pointing outside the folder")
		}
		if r4 := a.gitTrust(http.MethodGet, a.admin, "sym-ptr", nil); r4.code != http.StatusBadRequest {
			t.Fatalf("Probe A4 (symlinked .git pointer) = %d %s, want 400", r4.code, r4.raw)
		}
	})

	// An empty or non-repo sub/.git/ directory must not cause validateGitPointersWithin to
	// return early before catching a FIFO or outside symlink in an ancestor .git/config
	// within the folder.
	t.Run("EmptySubDotGitDoesNotHideParentFifo", func(t *testing.T) {
		parent := initRepo("parent-fifo")
		cfgPath := filepath.Join(parent, ".git", "config")
		if err := os.Remove(cfgPath); err != nil {
			t.Fatal(err)
		}
		if err := syscall.Mkfifo(cfgPath, 0o600); err != nil {
			t.Fatal(err)
		}
		sub := filepath.Join(parent, "sub")
		if err := os.MkdirAll(filepath.Join(sub, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := validateGitPointersWithin(sub, a.root); err == nil {
			t.Fatal("validateGitPointersWithin returned nil despite parent .git/config FIFO")
		}
		done := make(chan resp, 1)
		go func() {
			done <- a.gitTrust(http.MethodGet, a.admin, "parent-fifo/sub", nil)
		}()
		select {
		case r := <-done:
			if r.code != http.StatusBadRequest {
				t.Fatalf("empty sub/.git + parent FIFO = %d %s, want 400", r.code, r.raw)
			}
		case <-time.After(1500 * time.Millisecond):
			if w, err := os.OpenFile(cfgPath, os.O_WRONLY, 0); err == nil {
				_ = w.Close()
			}
			<-done
			t.Fatalf("GET /git-trust blocked on parent FIFO at %s", cfgPath)
		}

		// Even a forged sub/.git/{HEAD,objects} with invalid HEAD must not skip validating the parent.
		if err := os.WriteFile(filepath.Join(sub, ".git", "HEAD"), []byte("not-a-valid-head\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(sub, ".git", "objects"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := validateGitPointersWithin(sub, a.root); err == nil {
			t.Fatal("forged sub/.git: validateGitPointersWithin returned nil despite parent .git/config FIFO")
		}
	})
}
