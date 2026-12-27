// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/olivaresai/olivares/connectors/redact"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

const (
	workspaceDriftGitTimeout        = 3 * time.Second
	workspaceDriftMaxGitOutputBytes = 8 << 20

	// workspaceDriftMaxGitRunEntries bounds the hooks and submodule directories of one repository.
	workspaceDriftMaxGitRunEntries = 65_536

	// workspaceDriftClockTick is the coarsest step of the times a filesystem with sub-second times
	// keeps: two changes closer than it can carry the same time.
	workspaceDriftClockTick = 20 * time.Millisecond
)

// driftGeneratedDirs are directories tools fill and rewrite on their own while an approval waits.
// Their contents are not covered, in a Git repository or not. A name that can be source (vendor, dist,
// build, target) is not here: Git's own ignore rules decide it.
var driftGeneratedDirs = map[string]bool{
	"node_modules": true, "bower_components": true, ".venv": true, "__pycache__": true, ".tox": true, ".nox": true,
	".mypy_cache": true, ".pytest_cache": true, ".ruff_cache": true, ".gradle": true, ".next": true, ".nuxt": true,
	".turbo": true, ".parcel-cache": true, ".terraform": true,
}

// driftMAC accumulates length-prefixed parts under a snapshot's salt.
type driftMAC struct{ hash.Hash }

func newDriftMAC(salt []byte) driftMAC { return driftMAC{hmac.New(sha256.New, salt)} }

func (m driftMAC) part(parts ...string) {
	for _, p := range parts {
		_, _ = fmt.Fprintf(m, "%d:%s\n", len(p), p)
	}
}

func (m driftMAC) hex() string { return hex.EncodeToString(m.Sum(nil)) }

// driftFolderState records the state of workspaceDir under salt. With tree it covers every entry and
// fails with ErrWorkspaceSnapshotLimitExceeded past the limits of the walk; without, only the Git state.
func driftFolderState(ctx context.Context, workspaceDir string, salt []byte, tree bool) (*WorkspaceTreeSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return nil, wrapDriftContextError(err)
	}
	dir, err := canonicalizeWorkspaceDir(workspaceDir)
	if err != nil {
		return nil, err
	}
	snap := &WorkspaceTreeSnapshot{
		Version: workspaceDriftSnapshotVersion, Coverage: DriftCoverageTree, HashSalt: hex.EncodeToString(salt),
		WorkspaceDir: dir, WorkspaceDirHMAC: workspaceDirBindingHMAC(salt, dir),
	}
	repo, isRepo := findDriftGitDir(dir)
	if snap.IsGitRepo = isRepo; isRepo {
		if snap.GitRunsDigest, err = gitRunsDigest(ctx, dir, repo, salt); err != nil {
			return nil, wrapDriftContextError(err)
		}
		snap.HeadCommit, snap.GitStateDigest = gitStateDigest(ctx, dir, repo, salt)
	}
	switch {
	case tree:
		var ignored map[string]bool
		if isRepo {
			ignored = gitIgnoredDirs(ctx, dir, repo)
		}
		if snap.Entries, snap.EntryCount, err = driftFolderEntries(ctx, dir, ignored, salt, workspaceDriftMaxEntries); err != nil {
			return nil, wrapDriftContextError(err)
		}
	case isRepo:
		snap.Coverage = DriftCoverageGitOnly
	default:
		snap.Coverage = DriftCoverageNone
	}
	if err := ctx.Err(); err != nil {
		return nil, wrapDriftContextError(err) // a Git answer the deadline cut short says nothing
	}
	mac := newDriftMAC(salt)
	mac.part(snap.Coverage, snap.WorkspaceDirHMAC, fmt.Sprint(isRepo), snap.HeadCommit, snap.GitRunsDigest, snap.GitStateDigest)
	names := make([]string, 0, len(snap.Entries))
	for name := range snap.Entries {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		mac.part(name, snap.Entries[name])
	}
	snap.Digest = mac.hex()
	return snap, nil
}

// driftFolderEntries digests every entry of dir by top-level name, outside its Git directory, the directories
// in ignored and driftGeneratedDirs.
func driftFolderEntries(ctx context.Context, dir string, ignored map[string]bool, salt []byte, maxEntries int) (map[string]string, int, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, 0, fmt.Errorf("%w: open workspace root", ErrWorkspaceSnapshotInvalid)
	}
	defer func() { _ = root.Close() }()
	walkCtx, cancel := context.WithTimeout(ctx, workspaceDriftWalkBudget)
	defer cancel()
	count := 0
	var walk func(mac driftMAC, rel string) error
	entry := func(mac driftMAC, rel string, e os.DirEntry, readAt time.Time) error {
		if count++; count > maxEntries || walkCtx.Err() != nil {
			if err := ctx.Err(); err != nil {
				return err
			}
			return fmt.Errorf("%w: the folder is larger than the walk covers", ErrWorkspaceSnapshotLimitExceeded)
		}
		mac.part(rel)
		driftEntryState(mac, root, rel, e, readAt)
		if !e.IsDir() {
			return nil
		}
		if e.Name() == ".git" { // a repository inside the folder: what Git would run there, not its objects
			return gitDirFiles(mac, filepath.Join(dir, filepath.FromSlash(rel)), new(int))
		}
		return walk(mac, rel)
	}
	list := func(rel string) (entries []os.DirEntry, readAt time.Time, ok bool) {
		readAt = time.Now()
		f, err := openDriftDir(root, rel)
		if err != nil {
			return nil, readAt, false
		}
		defer func() { _ = f.Close() }()
		if entries, err = f.ReadDir(-1); err != nil {
			return nil, readAt, false
		}
		entries = slices.DeleteFunc(entries, func(e os.DirEntry) bool {
			return e.IsDir() && (driftGeneratedDirs[e.Name()] || ignored[path.Join(rel, e.Name())] || rel == "." && e.Name() == ".git")
		})
		slices.SortFunc(entries, func(a, b os.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
		return entries, readAt, true
	}
	walk = func(mac driftMAC, rel string) error {
		entries, readAt, ok := list(rel)
		if !ok {
			mac.part("unreadable")
			return nil
		}
		for _, e := range entries {
			if err := entry(mac, path.Join(rel, e.Name()), e, readAt); err != nil {
				return err
			}
		}
		mac.part("end")
		return nil
	}

	top, readAt, ok := list(".")
	if !ok {
		return nil, 0, fmt.Errorf("%w: cannot read workspace directory", ErrWorkspaceSnapshotInvalid)
	}
	out := make(map[string]string, min(len(top), workspaceDriftMaxTopEntries))
	rest := newDriftMAC(salt)
	for i, e := range top {
		mac := newDriftMAC(salt)
		if i >= workspaceDriftMaxTopEntries-1 {
			mac = rest
		}
		if err := entry(mac, e.Name(), e, readAt); err != nil {
			return nil, 0, err
		}
		name := "*" // the entries past the ones a snapshot names
		if i < workspaceDriftMaxTopEntries-1 {
			if name = redact.Clean(strings.ToValidUTF8(e.Name(), "?")); e.IsDir() {
				name += "/"
			}
			for out[name] != "" {
				name += "'" // two names that read the same once cleaned
			}
		}
		out[name] = mac.hex()
	}
	return out, count, nil
}

// driftEntryState adds what the filesystem says of one entry, listed at readAt. A change of a file moves
// its change time, which no process can set back. The times of a directory are left out: its entries are
// covered one by one, and they move when a tool creates and removes a temporary file.
func driftEntryState(mac driftMAC, root *os.Root, rel string, e os.DirEntry, readAt time.Time) {
	info, err := e.Info()
	if err != nil {
		mac.part("gone")
		return
	}
	name := filepath.FromSlash(rel)
	info = driftSettled(info, readAt, func() (os.FileInfo, error) { return root.Lstat(name) })
	driftInfoState(mac, info)
	if info.Mode()&fs.ModeSymlink != 0 {
		target, err := root.Readlink(name)
		mac.part(target, fmt.Sprint(err != nil))
	}
}

func driftInfoState(mac driftMAC, info os.FileInfo) {
	mac.part(info.Mode().String())
	if !info.IsDir() {
		mac.part(fmt.Sprintf("%d.%d", info.Size(), info.ModTime().UnixNano()), fileChangeStamp(info))
	}
}

// driftSettled is info, read at readAt, or for a file changed just before, what again says once a later
// change of it can no longer carry the same time.
func driftSettled(info os.FileInfo, readAt time.Time, again func() (os.FileInfo, error)) os.FileInfo {
	if info.IsDir() {
		return info
	}
	changed := info.ModTime()
	sec, rest, _ := strings.Cut(fileChangeStamp(info), ".")
	nsec, _, _ := strings.Cut(rest, ":")
	if s, err := strconv.ParseInt(sec, 10, 64); err == nil {
		n, _ := strconv.ParseInt(nsec, 10, 64)
		if at := time.Unix(s, n); at.After(changed) {
			changed = at
		}
	}
	tick := workspaceDriftClockTick
	if changed.Nanosecond() == 0 {
		tick = time.Second // a filesystem that keeps whole seconds
	}
	if changed.Before(readAt.Add(-tick)) || changed.After(time.Now()) {
		return info
	}
	time.Sleep(time.Until(changed.Add(tick)))
	if now, err := again(); err == nil {
		return now
	}
	return info
}

// driftGitDir is the repository of a folder: its Git directory and, for a linked worktree, the one it
// shares its configuration and hooks with.
type driftGitDir struct{ dir, common string }

// findDriftGitDir resolves dir/.git, a directory or the file a worktree or submodule has in its place.
func findDriftGitDir(dir string) (driftGitDir, bool) {
	gitDir := filepath.Join(dir, ".git")
	info, err := os.Stat(gitDir)
	if err != nil {
		return driftGitDir{}, false
	}
	if !info.IsDir() {
		target, ok := strings.CutPrefix(readDriftLine(gitDir), "gitdir:")
		if !ok {
			return driftGitDir{}, false
		}
		if gitDir = strings.TrimSpace(target); !filepath.IsAbs(gitDir) {
			gitDir = filepath.Join(dir, gitDir)
		}
	}
	if gitDir, err = filepath.EvalSymlinks(gitDir); err != nil {
		return driftGitDir{}, false
	}
	if _, err := os.Lstat(filepath.Join(gitDir, "HEAD")); err != nil {
		return driftGitDir{}, false // Git does not take it for a repository either
	}
	repo := driftGitDir{dir: gitDir, common: gitDir}
	if common := readDriftLine(filepath.Join(gitDir, "commondir")); common != "" {
		if !filepath.IsAbs(common) {
			common = filepath.Join(gitDir, common)
		}
		if common, err = filepath.EvalSymlinks(common); err == nil {
			repo.common = common
		}
	}
	return repo, true
}

// readDriftLine is the text of a small regular file, or "".
func readDriftLine(name string) string {
	f, err := os.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0) // #nosec G304 -- a Git pointer file of the session's folder; only its text is used
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	raw, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil || len(raw) > 4096 {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// gitRunsDigest covers what decides which programs Git runs in dir: every configuration value it reads
// there, its includes among them, and the hooks, wherever core.hooksPath or a link puts them. A
// repository is never refused for where it keeps its hooks. A hooks directory under the home of the
// session's person (~) is covered by its name only.
func gitRunsDigest(ctx context.Context, dir string, repo driftGitDir, salt []byte) (string, error) {
	mac := newDriftMAC(salt)
	count := 0
	config, err := driftGit(ctx, dir, repo, workspaceDriftMaxGitOutputBytes, "config", "--includes", "--show-origin", "--list", "-z")
	hooks := ""
	if err == nil {
		hooks = driftGitConfig(mac, config)
	} else { // no Git here, or a configuration Git does not read either
		mac.part("config unread")
		for _, name := range []string{filepath.Join(repo.common, "config"), filepath.Join(repo.common, "config.worktree"), filepath.Join(repo.dir, "config.worktree")} {
			driftFileState(mac, name)
		}
	}
	if err := gitDirRuns(mac, repo.common, &count); err != nil {
		return "", err
	}
	if hooks != "" && !strings.HasPrefix(hooks, "~") && !strings.HasPrefix(hooks, "%(") {
		if !filepath.IsAbs(hooks) {
			hooks = filepath.Join(dir, hooks)
		}
		mac.part("core.hooksPath")
		if err := driftHooks(mac, hooks, 0, &count); err != nil {
			return "", err
		}
	}
	driftFileState(mac, filepath.Join(dir, ".gitmodules"))
	return mac.hex(), nil
}

// driftGitConfig adds every value of `git config --show-origin --list -z` (origin and "key\nvalue"
// alternate) and returns core.hooksPath, whose last value counts. Which branch follows which is left
// out, unless it names an address: a session makes branches as it works, and none runs a program.
func driftGitConfig(mac driftMAC, config []byte) (hooks string) {
	fields := strings.Split(string(config), "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		key, value, _ := strings.Cut(fields[i+1], "\n")
		if key == "core.hookspath" {
			hooks = value
		}
		if !strings.HasPrefix(key, "branch.") || strings.Contains(value, ":") {
			mac.part("config", fields[i], fields[i+1])
		}
	}
	return hooks
}

// gitDirFiles adds the configuration files of a Git directory and gitDirRuns of it.
func gitDirFiles(mac driftMAC, gitDir string, count *int) error {
	for _, name := range []string{"config", "config.worktree"} {
		driftFileState(mac, filepath.Join(gitDir, name))
	}
	return gitDirRuns(mac, gitDir, count)
}

// gitDirRuns adds the hooks of a Git directory, its attributes and exclusions, and its submodules.
func gitDirRuns(mac driftMAC, gitDir string, count *int) error {
	if err := driftHooks(mac, filepath.Join(gitDir, "hooks"), 4, count); err != nil {
		return err
	}
	for _, name := range []string{"attributes", "exclude", "sparse-checkout", "grafts"} { // not info/refs, which gc writes
		driftFileState(mac, filepath.Join(gitDir, "info", name))
	}
	var modules func(dir string, depth int) error
	modules = func(dir string, depth int) error {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			if *count++; *count > workspaceDriftMaxGitRunEntries {
				return fmt.Errorf("%w: too many hooks or submodules", ErrWorkspaceSnapshotLimitExceeded)
			}
			sub := filepath.Join(dir, e.Name())
			mac.part("module", e.Name())
			if _, err := os.Lstat(filepath.Join(sub, "HEAD")); err == nil {
				if err := gitDirFiles(mac, sub, count); err != nil {
					return err
				}
			} else if depth < 8 { // a submodule named a/b
				if err := modules(sub, depth+1); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return modules(filepath.Join(gitDir, "modules"), 0)
}

// driftHooks adds the entries of a directory Git runs hooks from, following links as Git does, and the
// directories under it down to depth.
func driftHooks(mac driftMAC, dir string, depth int, count *int) error {
	f, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_NONBLOCK, 0) // #nosec G304 -- the hooks directory Git would use; only names and stat data are read
	if err != nil {
		mac.part("absent")
		return nil
	}
	entries, err := f.ReadDir(-1)
	_ = f.Close()
	if err != nil {
		mac.part("not a directory")
		return nil
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		mac.part(resolved)
	}
	slices.SortFunc(entries, func(a, b os.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	for _, e := range entries {
		if *count++; *count > workspaceDriftMaxGitRunEntries {
			return fmt.Errorf("%w: too many hooks or submodules", ErrWorkspaceSnapshotLimitExceeded)
		}
		name := filepath.Join(dir, e.Name())
		mac.part(e.Name())
		driftFileState(mac, name)
		if e.IsDir() && depth > 0 && !driftGeneratedDirs[e.Name()] {
			if err := driftHooks(mac, name, depth-1, count); err != nil {
				return err
			}
		}
	}
	mac.part("end")
	return nil
}

// driftFileState adds what the filesystem says of name and, for a link, of the file it leads to.
func driftFileState(mac driftMAC, name string) {
	stat := func(read func(string) (os.FileInfo, error)) os.FileInfo {
		readAt := time.Now()
		info, err := read(name)
		if err != nil {
			mac.part("absent")
			return nil
		}
		info = driftSettled(info, readAt, func() (os.FileInfo, error) { return read(name) })
		driftInfoState(mac, info)
		return info
	}
	if info := stat(os.Lstat); info != nil && info.Mode()&fs.ModeSymlink != 0 {
		target, _ := os.Readlink(name)
		mac.part(target)
		stat(os.Stat)
	}
}

// gitStateDigest is the commit of HEAD ("" on a branch without one) and a digest of HEAD and the staged
// tree. The index is read through Git: any `git status` rewrites the file and changes nothing in it.
func gitStateDigest(ctx context.Context, dir string, repo driftGitDir, salt []byte) (head, digest string) {
	mac := newDriftMAC(salt)
	mac.part(readDriftLine(filepath.Join(repo.dir, "HEAD")))
	if out, err := driftGit(ctx, dir, repo, 256, "rev-parse", "--verify", "-q", "HEAD"); err == nil {
		if oid := strings.TrimSpace(string(out)); validDriftHexID(oid, 40, 64) {
			head = oid
		}
	}
	index := newDriftMAC(salt)
	if err := driftGitTo(ctx, index, dir, repo, "ls-files", "--stage", "-z"); err != nil {
		mac.part("index unread")
		driftFileState(mac, filepath.Join(repo.dir, "index"))
	} else {
		mac.part(index.hex())
	}
	return head, mac.hex()
}

// gitIgnoredDirs are the directories of dir Git ignores whole. nil when Git does not say: then only
// driftGeneratedDirs are left out.
func gitIgnoredDirs(ctx context.Context, dir string, repo driftGitDir) map[string]bool {
	args := []string{"ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory", "--no-empty-directory"}
	for name := range driftGeneratedDirs {
		args = append(args, "-x", name+"/")
	}
	out, err := driftGit(ctx, dir, repo, workspaceDriftMaxGitOutputBytes, args...)
	if err != nil {
		return nil
	}
	ignored := map[string]bool{}
	for _, name := range strings.Split(string(out), "\x00") {
		if name, isDir := strings.CutSuffix(name, "/"); isDir {
			ignored[name] = true
		}
	}
	return ignored
}

// driftGit is the output of a Git command that only reads, up to limit bytes.
func driftGit(ctx context.Context, dir string, repo driftGitDir, limit int, args ...string) ([]byte, error) {
	out := &driftLimitedBuffer{limit: limit}
	if err := driftGitTo(ctx, out, dir, repo, args...); err != nil {
		return nil, err
	}
	if out.overflow {
		return nil, errors.New("git answered more than expected")
	}
	return out.buf.Bytes(), nil
}

// driftGitTo runs a Git command that only reads: it runs no hook, filter, monitor or transport, writes
// no index, and takes no configuration but the repository's own. It is confined to reading the folder and,
// for a linked worktree, the Git directories that link back to it (linkedGitDirs): repo is what the folder
// names, and a session writes that. Git answers nothing of a repository that is elsewhere, nor of a
// configuration that includes a file from elsewhere, and a session's Git does not run with either
// (gitlayout.Read, gitguard.Inspect).
func driftGitTo(ctx context.Context, out io.Writer, dir string, repo driftGitDir, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, workspaceDriftGitTimeout)
	defer cancel()
	if args[0] != "config" { // which must answer what the repository says, not this
		args = append([]string{"--no-replace-objects", "-c", "core.fsmonitor=false", "-c", "core.untrackedCache=false", "-c", "core.hooksPath=/dev/null", "-c", "protocol.allow=never"}, args...)
	}
	cmd := exec.CommandContext(ctx, "git", args...) // #nosec G204 -- fixed git binary with read-only plumbing and no shell
	if err := confine.EngineCommand(cmd, confine.Policy{ReadOnly: append(linkedGitDirs(dir), dir)}, false); err != nil {
		return err
	}
	cmd.Dir = dir
	cmd.WaitDelay = time.Second
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"), "LC_ALL=C", "HOME=/nonexistent", "XDG_CONFIG_HOME=/nonexistent",
		"GIT_DIR=" + repo.dir, "GIT_WORK_TREE=" + dir, "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1",
	}
	cmd.Stdout = out
	return cmd.Run()
}

type driftLimitedBuffer struct {
	buf      bytes.Buffer
	limit    int
	overflow bool
}

func (b *driftLimitedBuffer) Write(p []byte) (int, error) {
	keep := min(len(p), b.limit-b.buf.Len())
	_, _ = b.buf.Write(p[:keep])
	b.overflow = b.overflow || keep < len(p)
	return len(p), nil
}
