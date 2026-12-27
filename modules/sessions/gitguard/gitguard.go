// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package gitguard decides whether Git may run in a repository on a person's behalf.
//
// Git runs programs a repository's own files name: a filter driver, a diff driver, an
// alias, a pager, an editor, an ssh command, a credential helper, a hook, fsmonitor. It
// sends credentials where they say (a URL rewrite, a proxy). Git's own defense is
// ownership (safe.directory): it refuses a repository another user owns. On the server
// every person's processes and every session run as the same user, so that defense never
// fires, and an agent that writes a repository anywhere in a folder (a nested one, a
// submodule's Git directory) would run its program in the next Git the person types.
//
// The guard supplies what ownership cannot. A repository whose configuration holds only
// keys that cannot name a program or a destination (Allowed) runs untouched, whoever made
// it. Any other is unaccepted: Git is refused there, whole, until the person accepts that
// configuration exactly as it is now (a digest of it, Report.Digest, in the person's
// acceptance file, which the engine alone writes). A later change by anyone makes it
// unaccepted again.
//
// The same check serves the guard program that stands for git in a person's processes
// and in the engine's own Git callers (Main), so there is one implementation.
package gitguard

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

// The launch of a process the guard serves tells it where things are.
const (
	// EnvReal names the real git: the file the launch bound it onto, inside the guard's
	// directory, when the launch has a mount namespace; empty (unbound) otherwise.
	EnvReal = "OLIVARES_GIT_REAL"
	// EnvExecPath is Git's own exec path (git --exec-path), where the real git and its
	// helpers are.
	EnvExecPath = "OLIVARES_GIT_EXEC_PATH"
	// EnvFolder is the registered folder the process runs in: core.worktree must stay in it.
	EnvFolder = "OLIVARES_GIT_FOLDER"
	// EnvFolders are every registered folder, one per line (Where.Folders).
	EnvFolders = "OLIVARES_GIT_FOLDERS"
	// EnvAccepted is the person's acceptance file, which the engine alone writes.
	EnvAccepted = "OLIVARES_GIT_ACCEPTED"
	// EnvHooks is "none" where Git runs no hook at all (a folder other people may write).
	EnvHooks = "OLIVARES_GIT_HOOKS"
	// EnvCache is the directory of the guard's copies of accepted hooks.
	EnvCache = "OLIVARES_GIT_CACHE"
	// EnvGuard makes the engine's binary the guard whatever its name: the engine's own git
	// starts it so (Run).
	EnvGuard = "OLIVARES_GIT_GUARD"
)

// Repo is where Git keeps a repository: its own Git directory (index, HEAD,
// config.worktree of a linked worktree), the common one (config, hooks, objects), and
// its working tree top level (empty for a bare repository or inside a Git directory).
type Repo struct {
	GitDir    string
	CommonDir string
	TopLevel  string
}

// Report is what the guard found in a repository.
type Report struct {
	Repo Repo
	// Unaccepted names each reason the repository is not runnable as it is: a key outside
	// the allowlist (with the file it is in), a hook, a configuration Git cannot read. Empty
	// is a repository that runs untouched.
	Unaccepted []string
	// Digest identifies the configuration exactly as it is now: the common directory's
	// path, every configuration file Git reads for it and every hook.
	Digest string
	// Blocked is a configuration no acceptance can make runnable: one that includes another
	// file, whose bytes Git would read at a moment the guard did not.
	Blocked bool
	// Files are the bytes of each configuration file as the guard read and judged them, by
	// path (an absent file is not here). The real git reads the repository's live files on
	// exec, with command-scope overrides (Overrides) pinning single-valued program keys.
	Files map[string][]byte
	// Unreadable are the files Git could not parse as configuration: Inspect fails closed
	// on any such file and blocks acceptance until it is readable.
	Unreadable map[string]bool
	// HooksDir is where the repository's hooks are (its hooks directory, or the accepted
	// core.hooksPath), and Hooks their files' bytes by path relative to it.
	HooksDir string
	Hooks    map[string]hookFile
}

type hookFile struct {
	data []byte
	mode fs.FileMode
}

// Runnable reports whether the repository runs untouched or has been accepted by the
// person whose acceptance file accepted is (nil: no acceptance).
func (r Report) Runnable(accepted []string) bool {
	return len(r.Unaccepted) == 0 || (!r.Blocked && slices.Contains(accepted, r.Digest))
}

// Refusal is the message a refused Git prints, as Git prints its own refusal of a
// repository of dubious ownership.
func (r Report) Refusal() string {
	var b strings.Builder
	first := "it cannot be read"
	if len(r.Unaccepted) > 0 {
		first = r.Unaccepted[0]
		if n := len(r.Unaccepted) - 1; n > 0 {
			first += fmt.Sprintf(", and %d more", n)
		}
	}
	// The first line names a reason: a caller that shows one line (the engine's own git) says why.
	fmt.Fprintf(&b, "fatal: the repository at '%s' is not accepted on this server: its git configuration or hooks can run a program or send credentials elsewhere (%s)\n", r.Repo.CommonDir, first)
	b.WriteString("Nobody has accepted them as they are now (an agent or another person may have written them):\n")
	for _, why := range r.Unaccepted {
		fmt.Fprintf(&b, "\t%s\n", why)
	}
	b.WriteString("Read them, and if you trust them, accept the repository from your own computer or the console:\n")
	fmt.Fprintf(&b, "\tolivares git trust '%s'\n", r.Repo.CommonDir)
	return b.String()
}

// Allowed reports whether key (lower case, as git config --list prints it) with value may
// stand in a repository's own configuration without its acceptance, and folder is the
// registered folder the Git runs in (core.worktree must stay inside it; "" refuses it).
// Each entry names a format, an identity, a reference or a flag: none names a program,
// and none sends a request or a credential to a place the remote URLs do not already
// name, which are themselves checked (remoteURL).
func Allowed(key, value, gitDir, folder string) bool {
	section, name := key, ""
	if i := strings.LastIndexByte(key, '.'); i >= 0 {
		section, name = key[:i], key[i+1:]
	}
	if fixed[key] {
		return true
	}
	switch {
	case key == "core.worktree":
		return insideFolder(value, gitDir, folder)
	case strings.HasPrefix(section, "branch."):
		// Which remote and ref a branch follows; the remote is checked by its own keys.
		return slices.Contains([]string{"remote", "merge", "rebase", "pushremote", "description", "vscode-merge-base"}, name)
	case strings.HasPrefix(section, "remote."):
		switch name {
		case "url", "pushurl":
			return remoteURL(value)
		case "fetch", "push", "tagopt", "prune", "prunetags", "mirror", "skipdefaultupdate", "skipfetchall", "promisor", "partialclonefilter", "gh-resolved":
			// Refspecs and flags; promisor and partialclonefilter only choose what is fetched
			// from the remote the URL names, and gh-resolved is the GitHub CLI's note of the
			// remote it uses, which Git does not read.
			return true
		}
		return false
	case strings.HasPrefix(section, "submodule."):
		switch name {
		case "url":
			return remoteURL(value)
		case "active", "branch", "shallow", "fetchrecursesubmodules", "ignore":
			return true
		case "update":
			// "!command" runs a program; the named modes do not.
			return slices.Contains([]string{"checkout", "rebase", "merge", "none"}, value)
		}
		return false
	case section == "filter.lfs":
		// What `git lfs install --local` writes, byte for byte: git-lfs from the person's own
		// PATH, the program the person installed. Anything else names another program.
		return lfsFilter[name] == value
	}
	return false
}

// fixed are the keys allowed with any value.
var fixed = map[string]bool{
	// Repository format and the working tree's file handling.
	"core.repositoryformatversion": true, "core.filemode": true, "core.bare": true, "core.logallrefupdates": true,
	"core.ignorecase": true, "core.precomposeunicode": true, "core.symlinks": true, "core.autocrlf": true,
	"core.eol": true, "core.safecrlf": true, "core.quotepath": true, "core.sparsecheckout": true,
	"core.sparsecheckoutcone": true, "core.untrackedcache": true, "core.splitindex": true, "core.abbrev": true,
	"core.commentchar": true, "core.commentstring": true, "core.checkstat": true, "core.trustctime": true,
	"core.longpaths": true, "core.protectntfs": true, "core.protecthfs": true, "index.version": true,
	"index.skiphash": true, "index.sparse": true, "feature.manyfiles": true,
	// Format extensions git itself writes (worktree configuration, the object format, the
	// reference backend). extensions.partialclone is not here: it fetches through a remote it names.
	"extensions.worktreeconfig": true, "extensions.objectformat": true, "extensions.refstorage": true,
	"extensions.preciousobjects": true, "extensions.compatobjectformat": true,
	// Who commits.
	"user.name": true, "user.email": true, "user.signingkey": true, "author.name": true, "author.email": true,
	"committer.name": true, "committer.email": true,
	// Flags and numbers of ordinary commands.
	"submodule.active": true, "submodule.recurse": true, "pull.rebase": true, "pull.ff": true, "merge.ff": true,
	"fetch.prune": true, "fetch.prunetags": true, "push.default": true, "push.autosetupremote": true,
	"init.defaultbranch": true, "gc.auto": true, "maintenance.auto": true, "rerere.enabled": true,
	"commit.gpgsign": true, "tag.gpgsign": true, "rebase.autostash": true, "rebase.autosquash": true,
	"status.showuntrackedfiles": true, "diff.renames": true, "advice.detachedhead": true,
	"lfs.repositoryformatversion": true, "diff.algorithm": true, "merge.conflictstyle": true, "push.followtags": true,
	"fetch.recursesubmodules": true, "fetch.writecommitgraph": true, "core.preloadindex": true,
	"core.commitgraph": true, "core.multipackindex": true,
	// The signature's format: the program of each format is the person's own (Overrides).
	"gpg.format": true,
}

// lfsFilter is the filter `git lfs install --local` writes.
var lfsFilter = map[string]string{
	"clean": "git-lfs clean -- %f", "smudge": "git-lfs smudge -- %f",
	"process": "git-lfs filter-process", "required": "true",
}

// remoteURL reports whether a remote URL only names a server Git reaches by one of its
// network protocols, or a repository on this host by its path, read as Git reads it
// (connect.c): "scheme://..." is a URL; otherwise a value with a ':' before any '/' is
// scp-like, [user@]host:path, reached over ssh; anything else is a local path. Refused:
// a transport helper ("<transport>::<address>": ext:: runs a command), any other scheme
// (an unknown one runs a git-remote-<scheme> program; a repository on this host is named
// by its plain path, never file://), and a value, host or path that starts with '-', which
// ssh would take for an option.
func remoteURL(u string) bool {
	if u == "" || strings.HasPrefix(u, "-") || strings.Contains(u, "::") || strings.ContainsAny(u, "\x00\n\r") {
		return false
	}
	if scheme, rest, ok := strings.Cut(u, "://"); ok && isScheme(scheme) {
		low := strings.ToLower(scheme)
		switch low {
		case "http", "https", "ssh", "git", "git+ssh", "ssh+git":
		default:
			return false
		}
		if rest == "" || strings.HasPrefix(rest, "-") {
			return false
		}
		authority, path, hasSlash := strings.Cut(rest, "/")
		if authority == "" {
			return false
		}
		host := authority
		if at := strings.LastIndexByte(authority, '@'); at >= 0 {
			user := authority[:at]
			if strings.HasPrefix(user, "-") {
				return false
			}
			host = authority[at+1:]
		}
		if strings.HasPrefix(host, "[") {
			end := strings.IndexByte(host, ']')
			if end <= 1 {
				return false
			}
			host = host[1:end]
		}
		if host == "" || strings.HasPrefix(host, "-") {
			return false
		}
		if hasSlash && (low == "ssh" || low == "git+ssh" || low == "ssh+git") {
			if strings.HasPrefix(path, "-") || strings.HasPrefix(strings.TrimPrefix(path, "/"), "-") {
				return false
			}
		}
		return true
	}
	colon, slash := strings.IndexByte(u, ':'), strings.IndexByte(u, '/')
	if colon < 0 || (slash >= 0 && slash < colon) {
		// A repository on this host: no credential travels, and the git that serves it
		// (git-upload-pack) meets the guard itself.
		return true
	}
	host, path := u[:colon], u[colon+1:]
	if strings.HasPrefix(u, "[") {
		end := strings.Index(u, "]:")
		if end < 0 {
			return false
		}
		host, path = u[1:end], u[end+2:]
	}
	if at := strings.LastIndexByte(host, '@'); at >= 0 {
		if strings.HasPrefix(host[:at], "-") {
			return false
		}
		host = host[at+1:]
	}
	return host != "" && !strings.HasPrefix(host, "-") && !strings.HasPrefix(path, "-")
}

// isScheme reports whether s is a URL scheme as Git's is_url reads one.
func isScheme(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		valid := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '+' || c == '.' || c == '-'
		if !valid {
			return false
		}
	}
	return true
}

// lfsOutsideFolders reports whether git-lfs, found on w.PATH as the shell finds it, is a
// file outside every registered folder (anyone who can write a folder could put one there),
// and where it found it. A relative PATH entry before it is refused: it names a directory of
// wherever Git stands. No git-lfs at all runs nothing.
func lfsOutsideFolders(w Where) (string, bool) {
	for _, dir := range filepath.SplitList(w.PATH) {
		if !filepath.IsAbs(dir) {
			return fmt.Sprintf("searched in the relative PATH entry %q", dir), false
		}
		p := filepath.Join(dir, "git-lfs")
		info, err := os.Stat(p)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
			continue
		}
		resolved := realOr(p)
		for _, folder := range append([]string{w.Folder}, w.Folders...) {
			if folder == "" {
				continue
			}
			if rel, err := filepath.Rel(realOr(folder), resolved); err == nil && (rel == "." || filepath.IsLocal(rel)) {
				return resolved, false
			}
		}
		return resolved, true
	}
	return "", true
}

func insideFolder(value, gitDir, folder string) bool {
	if folder == "" || value == "" {
		return false
	}
	p := value
	if !filepath.IsAbs(p) {
		p = filepath.Join(gitDir, p)
	}
	p = filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		p = resolved
	}
	rel, err := filepath.Rel(folder, p)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}

// Locate asks the real git where the repository that git args would use is, as git
// itself finds it (from dir, -C, --git-dir, --work-tree, GIT_DIR and the rest of env).
// globals are the global options of the invocation (before its command). It reports
// found false when the invocation uses no repository, and an error when git cannot say
// (a configuration it cannot read): the guard refuses then. git rev-parse reads the
// repository's configuration and runs nothing it names (measured with a planted filter,
// fsmonitor and hooks on Git 2.47 and 2.52).
func Locate(ctx context.Context, git, dir string, globals, env []string) (repo Repo, found bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	args := append(slices.Clone(globals), "rev-parse", "--path-format=absolute", "--git-dir", "--git-common-dir", "--is-inside-work-tree")
	cmd := exec.CommandContext(ctx, git, args...) // #nosec G204 -- pinned real git binary running rev-parse to locate the repository; no shell
	cmd.Dir = dir
	cmd.Env = append(slices.Clone(env), "LC_ALL=C")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := runGit(ctx, cmd); err != nil {
		msg := errb.String()
		if strings.Contains(msg, "not a git repository") || strings.Contains(msg, "dubious ownership") {
			// No repository, or one Git itself refuses: the git that runs next says so.
			return Repo{}, false, nil
		}
		return Repo{}, false, fmt.Errorf("git cannot tell which repository this is: %s", firstLine(strings.TrimSpace(msg), err.Error()))
	}
	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	if len(lines) != 3 || !filepath.IsAbs(lines[0]) || !filepath.IsAbs(lines[1]) {
		// git --version, git --help and the like print something else and use no repository.
		return Repo{}, false, nil
	}
	repo = Repo{GitDir: realOr(lines[0]), CommonDir: realOr(lines[1])}
	if lines[2] == "true" {
		topArgs := append(slices.Clone(globals), "rev-parse", "--path-format=absolute", "--show-toplevel")
		topCmd := exec.CommandContext(ctx, git, topArgs...) // #nosec G204 -- pinned real git binary running rev-parse --show-toplevel; no shell
		topCmd.Dir = dir
		topCmd.Env = append(slices.Clone(env), "LC_ALL=C")
		var topOut bytes.Buffer
		topCmd.Stdout = &topOut
		if runGit(ctx, topCmd) == nil {
			if top := strings.TrimSpace(topOut.String()); filepath.IsAbs(top) {
				repo.TopLevel = realOr(top)
			}
		}
	}
	return repo, true, nil
}

type confinedKey struct{}

// Confined makes every git this package starts under ctx pass through confine before it starts.
// The engine uses it when it asks about a repository a session wrote; the guard itself (Main)
// already runs in the domain of the process it serves.
func Confined(ctx context.Context, confine func(*exec.Cmd) error) context.Context {
	return context.WithValue(ctx, confinedKey{}, confine)
}

// runGit runs a git of this package, confined where ctx says how (Confined).
func runGit(ctx context.Context, cmd *exec.Cmd) error {
	if confine, ok := ctx.Value(confinedKey{}).(func(*exec.Cmd) error); ok {
		if err := confine(cmd); err != nil {
			return err
		}
	}
	return cmd.Run()
}

func withinDir(path, dir string) bool {
	if dir == "" || path == "" {
		return false
	}
	rel, err := filepath.Rel(dir, path)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}

func realOr(p string) string {
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return resolved
	}
	return filepath.Clean(p)
}

// Limits on files the guard reads from a repository.
const (
	maxConfigBytes = 1 << 20
	maxHookFiles   = 256
	maxHookBytes   = 16 << 20
)

// Where is what the guard knows of the process Git runs for.
type Where struct {
	// Folder is the registered folder it runs in; core.worktree must stay in it.
	Folder string
	// Folders are every registered folder of the server, and PATH the process's own: the
	// LFS filter is allowed only where git-lfs on that PATH is a file outside all of them.
	Folders []string
	PATH    string
	// NoHooks is a git that runs no hook at all (core.hooksPath=/dev/null at command scope:
	// a folder other people may write, the engine's own git): a hook, or core.hooksPath,
	// needs no acceptance there, since it never runs.
	NoHooks bool
}

// Inspect reads the repository's own configuration and hooks without running anything
// they name. git is the real git, used only as git config --file --no-includes --list,
// which parses one file exactly as Git does and runs nothing (measured as Locate).
func Inspect(ctx context.Context, git string, r Repo, w Where) Report {
	rep := Report{Repo: r, Files: map[string][]byte{}, Unreadable: map[string]bool{}, Hooks: map[string]hookFile{}}
	h := sha256.New()
	fmt.Fprintf(h, "olivares git guard 1\x00%s\x00", r.CommonDir)
	folderReal := ""
	if w.Folder != "" {
		folderReal = realOr(w.Folder)
	}
	commonReal := realOr(r.CommonDir)
	gitReal := realOr(r.GitDir)
	topReal := ""
	if r.TopLevel != "" {
		topReal = realOr(r.TopLevel)
	}
	configAllowed := func(resolved string) bool {
		if withinDir(resolved, commonReal) || withinDir(resolved, gitReal) {
			return true
		}
		if folderReal != "" {
			return withinDir(resolved, folderReal)
		}
		if topReal != "" {
			return withinDir(resolved, topReal)
		}
		return false
	}
	files := []string{filepath.Join(r.CommonDir, "config"), filepath.Join(r.CommonDir, "config.worktree")}
	if r.GitDir != r.CommonDir {
		files = append(files, filepath.Join(r.GitDir, "config.worktree"))
	}
	hooksPath, lfs := "", ""
	for _, f := range files {
		data, absent, hashTag, reason := readConfigFile(f, configAllowed)
		fmt.Fprintf(h, "file\x00%s\x00", f)
		if absent {
			h.Write([]byte("absent\x00"))
			continue
		}
		if reason != "" {
			fmt.Fprintf(h, "%s\x00", hashTag)
			rep.Unaccepted = append(rep.Unaccepted, reason)
			rep.Blocked = true
			continue
		}
		fmt.Fprintf(h, "%d\x00", len(data))
		h.Write(data)
		rep.Files[f] = data
		keys, err := parseConfig(ctx, git, data)
		if err != nil {
			rep.Unreadable[f] = true
			rep.Unaccepted = append(rep.Unaccepted, fmt.Sprintf("%s cannot be parsed (%v)", f, err))
			rep.Blocked = true
			continue
		}
		for _, kv := range keys {
			switch {
			case isInclude(kv.key):
				rep.Unaccepted = append(rep.Unaccepted, fmt.Sprintf("%s in %s (it includes another file, which cannot be accepted: copy what it holds into this file)", kv.key, f))
				rep.Blocked = true
			case kv.key == "core.hookspath":
				hooksPath = kv.value
				if !w.NoHooks {
					rep.Unaccepted = append(rep.Unaccepted, fmt.Sprintf("%s in %s", kv.key, f))
				}
			case !Allowed(kv.key, kv.value, r.GitDir, w.Folder):
				rep.Unaccepted = append(rep.Unaccepted, fmt.Sprintf("%s in %s", kv.key, f))
			case strings.HasPrefix(kv.key, "filter.lfs."):
				lfs = f
			}
		}
	}
	if lfs != "" {
		if at, ok := lfsOutsideFolders(w); !ok {
			rep.Unaccepted = append(rep.Unaccepted, fmt.Sprintf("filter.lfs in %s (git-lfs on PATH is %s, inside a folder)", lfs, at))
		}
	}
	rep.HooksDir = filepath.Join(r.CommonDir, "hooks")
	if hooksPath != "" {
		rep.HooksDir = hooksDirOf(hooksPath, r.CommonDir, folderReal)
		if rep.HooksDir == "" && !w.NoHooks {
			rep.Unaccepted = append(rep.Unaccepted, fmt.Sprintf("core.hooksPath %q cannot be resolved", hooksPath))
			rep.Blocked = true
		}
	}
	if rep.HooksDir != "" {
		readHooks(&rep, h, !w.NoHooks, folderReal, hooksPath == "", commonReal)
	}
	sort.Strings(rep.Unaccepted)
	rep.Unaccepted = slices.Compact(rep.Unaccepted)
	rep.Digest = hex.EncodeToString(h.Sum(nil))
	return rep
}

// hooksDirOf resolves core.hooksPath as Git does: ~ and ~/ against HOME (refused when
// bounded to a folder, since HOME differs between engine and terminal and lies outside the
// folder), ~user/... refused (another account's home), and a relative path against the
// working tree of a repository whose Git directory is its .git.
func hooksDirOf(value, commonDir, folder string) string {
	switch {
	case value == "~" || strings.HasPrefix(value, "~/"):
		if folder != "" {
			return ""
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		if value == "~" {
			return filepath.Clean(home)
		}
		return filepath.Join(home, value[2:])
	case strings.HasPrefix(value, "~"):
		return ""
	case filepath.IsAbs(value):
		return filepath.Clean(value)
	case filepath.Base(commonDir) == ".git":
		return filepath.Join(filepath.Dir(commonDir), value)
	}
	return ""
}

// readHooks reads the hooks (every file but Git's *.sample) into rep, each one a reason the
// repository is unaccepted, and adds them to the digest. Symlinks are resolved and bounded
// inside the folder; target bytes are hashed and materialized as regular files so mutating a
// symlink target invalidates the digest.
//
// Where Git runs no hook (count false), they still go into the digest, so an acceptance
// reads the same everywhere, but are no reason, and hooks it cannot read block nothing.
func readHooks(rep *Report, h interface{ Write([]byte) (int, error) }, count bool, folderReal string, defaultHooks bool, commonReal string) {
	allowed := func(resolved string) bool {
		if folderReal == "" {
			return true
		}
		if withinDir(resolved, folderReal) {
			return true
		}
		return defaultHooks && withinDir(resolved, commonReal)
	}
	if !allowed(filepath.Clean(rep.HooksDir)) {
		fmt.Fprintf(h, "hooks outside folder\x00")
		if count {
			rep.Unaccepted = append(rep.Unaccepted, "the hooks directory points outside the folder")
			rep.Blocked = true
		}
		return
	}
	if _, err := os.Lstat(rep.HooksDir); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return
		}
		if count {
			rep.Unaccepted = append(rep.Unaccepted, fmt.Sprintf("the hooks in %s cannot be read whole (%v)", rep.HooksDir, err))
			rep.Blocked = true
		} else {
			fmt.Fprintf(h, "hooks unreadable\x00")
		}
		return
	}
	realHooksDir, err := filepath.EvalSymlinks(rep.HooksDir)
	if err != nil {
		if count {
			rep.Unaccepted = append(rep.Unaccepted, fmt.Sprintf("the hooks in %s cannot be read whole (%v)", rep.HooksDir, err))
			rep.Blocked = true
		} else {
			fmt.Fprintf(h, "hooks unreadable\x00")
		}
		return
	}
	if !allowed(realHooksDir) {
		fmt.Fprintf(h, "hooks outside folder\x00")
		if count {
			rep.Unaccepted = append(rep.Unaccepted, "the hooks directory points outside the folder")
			rep.Blocked = true
		}
		return
	}
	if sinfo, err := os.Stat(realHooksDir); err != nil || !sinfo.IsDir() {
		if count {
			rep.Unaccepted = append(rep.Unaccepted, fmt.Sprintf("the hooks in %s cannot be read whole (not a directory)", rep.HooksDir))
			rep.Blocked = true
		} else {
			fmt.Fprintf(h, "hooks unreadable\x00")
		}
		return
	}
	total, files := 0, 0
	err = filepath.WalkDir(realHooksDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == realHooksDir && errors.Is(err, fs.ErrNotExist) {
				return fs.SkipAll
			}
			return err
		}
		rel, _ := filepath.Rel(realHooksDir, p)
		if p == realHooksDir || d.IsDir() {
			return nil
		}
		if filepath.Dir(rel) == "." && strings.HasSuffix(d.Name(), ".sample") {
			return nil
		}
		files++
		if files > maxHookFiles {
			return fmt.Errorf("more than %d files", maxHookFiles)
		}
		filePath := p
		var info fs.FileInfo
		if d.Type()&fs.ModeSymlink != 0 {
			target, err := filepath.EvalSymlinks(p)
			if err != nil {
				return err
			}
			if !allowed(target) {
				return fmt.Errorf("%s links outside the folder", rel)
			}
			info, err = os.Stat(target)
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf("%s is not a regular file", rel)
			}
			filePath = target
		} else {
			info, err = d.Info()
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf("%s is not a file", rel)
			}
		}
		data, err := readBoundedFile(filePath, maxHookBytes-total)
		if err != nil {
			return err
		}
		total += len(data)
		hf := hookFile{data: data, mode: info.Mode()}
		rep.Hooks[rel] = hf
		if count && filepath.Dir(rel) == "." {
			rep.Unaccepted = append(rep.Unaccepted, "hook "+filepath.Join(rep.HooksDir, rel))
		}
		fmt.Fprintf(h, "hook\x00%s\x00%o\x00%d\x00", rel, hf.mode.Perm(), len(hf.data))
		_, _ = h.Write(hf.data)
		return nil
	})
	switch {
	case err != nil && count:
		rep.Unaccepted = append(rep.Unaccepted, fmt.Sprintf("the hooks in %s cannot be read whole (%v)", rep.HooksDir, err))
		rep.Blocked = true
	case err != nil:
		fmt.Fprintf(h, "hooks unreadable\x00")
	}
}

func readConfigFile(f string, allowed func(string) bool) (data []byte, absent bool, hashTag, reason string) {
	linfo, err := os.Lstat(f)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, true, "", ""
		}
		return nil, false, "blocked", fmt.Sprintf("%s cannot be read", f)
	}
	openPath := f
	if linfo.Mode()&fs.ModeSymlink != 0 {
		resolved, err := filepath.EvalSymlinks(f)
		if err != nil {
			return nil, false, "blocked", fmt.Sprintf("%s points to an unreadable target", f)
		}
		if !allowed(resolved) {
			return nil, false, "outside", fmt.Sprintf("%s points outside the folder", f)
		}
		openPath = resolved
	} else if !linfo.Mode().IsRegular() {
		return nil, false, "blocked", fmt.Sprintf("%s is not a regular file", f)
	}
	data, err = readBoundedRegularFile(openPath, maxConfigBytes, maxConfigBytes)
	if err != nil {
		return nil, false, "blocked", fmt.Sprintf("%s cannot be read (%v)", f, err)
	}
	return data, false, "", ""
}

// ValidateConfigFile checks that a repository configuration file (config or config.worktree),
// if present, resolves within allowedDirs, is a regular file (opened non-blocking without
// following a final symlink), and does not exceed maxConfigBytes.
func ValidateConfigFile(path string, allowedDirs []string) error {
	allowed := func(resolved string) bool {
		for _, d := range allowedDirs {
			if d != "" && withinDir(resolved, realOr(d)) {
				return true
			}
		}
		return false
	}
	linfo, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return errors.New("this Git repository's configuration cannot be read")
	}
	openPath := path
	if linfo.Mode()&fs.ModeSymlink != 0 {
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil || !allowed(resolved) {
			return errors.New("this Git repository's configuration points outside the folder")
		}
		openPath = resolved
	} else if !linfo.Mode().IsRegular() {
		return errors.New("this Git repository's configuration is not a regular file")
	}
	f, info, err := openRegularNoBlock(openPath)
	if err != nil {
		return errors.New("this Git repository's configuration cannot be read")
	}
	defer f.Close()
	if info.Size() > maxConfigBytes {
		return errors.New("this Git repository's configuration is too large")
	}
	return nil
}

// ReadSmallRegularFile opens path without blocking or following a final symlink, verifies it
// is a regular file, and reads at most maxBytes bytes.
func ReadSmallRegularFile(path string, maxBytes int) ([]byte, error) {
	return readBoundedRegularFile(path, maxBytes, maxBytes)
}

func readBoundedFile(path string, remaining int) ([]byte, error) {
	return readBoundedRegularFile(path, remaining, maxHookBytes)
}

func readBoundedRegularFile(path string, remaining, limit int) ([]byte, error) {
	f, info, err := openRegularNoBlock(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info.Size() > int64(remaining) {
		return nil, fmt.Errorf("more than %d bytes", limit)
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(remaining)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > remaining {
		return nil, fmt.Errorf("more than %d bytes", limit)
	}
	return data, nil
}

func isInclude(key string) bool {
	return key == "include.path" || (strings.HasPrefix(key, "includeif.") && strings.HasSuffix(key, ".path"))
}

type keyValue struct{ key, value string }

// parseConfig is git config --file - --no-includes --null --list over data, the bytes
// the guard read: Git's own parser, run on exactly those bytes. Each entry is
// "key\nvalue\x00" (a key with no value has no "\n").
func parseConfig(ctx context.Context, git string, data []byte) ([]keyValue, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, git, "config", "--file", "-", "--no-includes", "--null", "--list")
	cmd.Dir = "/"
	cmd.Env = Env()
	cmd.Stdin = bytes.NewReader(data)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := runGit(ctx, cmd); err != nil {
		return nil, fmt.Errorf("%s", strings.TrimSpace(firstLine(errb.String(), err.Error())))
	}
	var kvs []keyValue
	for _, entry := range strings.Split(out.String(), "\x00") {
		if entry == "" {
			continue
		}
		k, v, _ := strings.Cut(entry, "\n")
		kvs = append(kvs, keyValue{strings.ToLower(k), v})
	}
	return kvs, nil
}

func firstLine(s, fallback string) string {
	if s == "" {
		return fallback
	}
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// Env is the environment of the guard's own git calls: no system or global
// configuration, no prompt, and nothing of the caller's.
func Env() []string {
	return []string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0", "HOME=/nonexistent"}
}

// ReadAccepted reads a person's acceptance file: one accepted digest per line, then a tab
// and the repository it was given for. A missing file accepts nothing.
func ReadAccepted(path string) []string {
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []string
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		digest, _, _ := strings.Cut(sc.Text(), "\t")
		if len(digest) == sha256.Size*2 {
			out = append(out, digest)
		}
	}
	return out
}
