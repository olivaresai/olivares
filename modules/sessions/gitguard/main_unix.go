// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package gitguard

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/olivaresai/olivares/core/runtime/confine"
)

// Invoked reports whether the program, with args as its argv, was started as git, or as one
// of Git's dashed programs (git-upload-pack, which Git starts for a repository on this host):
// the engine's binary stands for git in the processes the guard serves. The engine's own git
// is this binary with EnvGuard set, which the confinement helper it is started through
// (confine.HelperArg) passes on to it: the helper itself is not git.
func Invoked(args []string) bool {
	if len(args) == 0 {
		return false
	}
	base := filepath.Base(args[0])
	if base == "git" || strings.HasPrefix(base, "git-") {
		return true
	}
	return os.Getenv(EnvGuard) != "" && (len(args) < 2 || args[1] != confine.HelperArg)
}

// Main is the guard. In a repository whose configuration runs nothing, or that the person
// accepted as it is now, it runs the real git with args, with the person's own value of
// every key that names a program at command scope (Overrides) and the hooks it judged;
// any other repository is refused, whole, as Git refuses one of dubious ownership. It
// returns the exit status when git does not run.
func Main(args []string) int {
	realBin, err := realGit()
	if err != nil {
		fmt.Fprintf(os.Stderr, "fatal: %v\n", err)
		return 128
	}
	env := os.Environ()
	if os.Getenv(EnvGuard) != "" {
		// The engine's own git: started by the engine's name, it is git, and the real git
		// it becomes is not the guard.
		args = append([]string{"git"}, args[1:]...)
		env = slices.DeleteFunc(env, func(e string) bool { return strings.HasPrefix(e, EnvGuard+"=") })
	}
	if err := guard(context.Background(), realBin, args, env); err != nil {
		fmt.Fprintln(os.Stderr, strings.TrimSuffix(err.Error(), "\n"))
	}
	return 128
}

// guard checks, then becomes the real git. It returns only when git does not run. A
// dashed program (git-receive-pack, which Git starts to push to a repository on this host
// and which runs that repository's hooks) runs as the real git under its own name, the
// way Git's builtins are dispatched, on the repository its last operand names.
func guard(ctx context.Context, realBin string, args, env []string) error {
	w := Where{Folder: os.Getenv(EnvFolder), PATH: os.Getenv("PATH"), NoHooks: os.Getenv(EnvHooks) == "none"}
	for _, f := range strings.Split(os.Getenv(EnvFolders), "\n") {
		if f != "" {
			w.Folders = append(w.Folders, f)
		}
	}
	inv := parseGitInvocation(args)
	var (
		repo  Repo
		found bool
		err   error
	)
	if inv.remote {
		target, strict, ok := remoteHelperArgs(inv.remoteSub, inv.remoteArgs)
		if !ok {
			return fmt.Errorf("fatal: %s requires a repository directory", inv.remoteCmd)
		}
		wd, err := resolveCDirs(inv.cDirs)
		if err != nil {
			return fmt.Errorf("fatal: %v", err)
		}
		repo, found, err = locateRemoteHelperRepo(ctx, realBin, target, wd, strict, env)
		if err != nil {
			return fmt.Errorf("fatal: %v", err)
		}
		if !found {
			return fmt.Errorf("fatal: '%s' does not appear to be a git repository", target)
		}
	} else {
		repo, found, err = Locate(ctx, realBin, "", inv.options, env)
		if err != nil {
			return fmt.Errorf("fatal: %v", err)
		}
	}
	var rep Report
	if found {
		rep = Inspect(ctx, realBin, repo, w)
		if !rep.Runnable(ReadAccepted(os.Getenv(EnvAccepted))) {
			return errors.New(rep.Refusal())
		}
	}
	hooks := HooksNone
	if !w.NoHooks {
		if hooks, err = HooksFor(rep, found && len(rep.Unaccepted) > 0, cacheDir()); err != nil {
			return fmt.Errorf("fatal: the hooks of this repository cannot be prepared: %v", err)
		}
	}
	over, err := Overrides(ctx, realBin, env, hooks)
	if err != nil {
		return fmt.Errorf("fatal: %v", err)
	}
	err = syscall.Exec(realBin, args, ApplyEnv(env, over)) // #nosec G204 -- execs the pinned real git binary after policy inspection with guarded environment overrides; no shell
	return fmt.Errorf("fatal: run %s: %v", realBin, err)
}

type gitInvocation struct {
	remote     bool
	remoteCmd  string
	remoteSub  string
	remoteArgs []string
	cDirs      []string
	options    []string
}

func isRemoteSubcommand(name string) bool {
	switch name {
	case "upload-pack", "receive-pack", "upload-archive", "upload-archive--writer":
		return true
	}
	return false
}

func isRemoteHelper(base string) bool {
	sub, ok := strings.CutPrefix(base, "git-")
	return ok && isRemoteSubcommand(sub)
}

// parseGitInvocation classifies args as either a remote helper (dashed git-upload-pack /
// git-receive-pack / git-upload-archive or space-separated git [global-opts] <subcommand>)
// or an ordinary git / dashed builtin command.
func parseGitInvocation(args []string) gitInvocation {
	if len(args) == 0 {
		return gitInvocation{}
	}
	base := filepath.Base(args[0])
	if isRemoteHelper(base) {
		return gitInvocation{
			remote:     true,
			remoteCmd:  base,
			remoteSub:  strings.TrimPrefix(base, "git-"),
			remoteArgs: args[1:],
		}
	}
	if base != "git" {
		// Other dashed builtins (git-diff, git-status, etc.) operate on cwd / GIT_DIR.
		return gitInvocation{}
	}
	var options, cDirs []string
	rest := args[1:]
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		if !strings.HasPrefix(a, "-") {
			if isRemoteSubcommand(a) {
				return gitInvocation{
					remote:     true,
					remoteCmd:  "git " + a,
					remoteSub:  a,
					remoteArgs: rest[i+1:],
					cDirs:      cDirs,
				}
			}
			break
		}
		switch {
		case a == "-C":
			if i+1 < len(rest) {
				options = append(options, a, rest[i+1])
				cDirs = append(cDirs, rest[i+1])
			}
			i++
		case a == "-c" || a == "--git-dir" || a == "--work-tree" || a == "--namespace" || a == "--config-env":
			if i+1 < len(rest) {
				options = append(options, a, rest[i+1])
			}
			i++
		case a == "--bare" || strings.HasPrefix(a, "--git-dir=") || strings.HasPrefix(a, "--work-tree=") ||
			strings.HasPrefix(a, "--namespace=") || strings.HasPrefix(a, "--config-env="):
			options = append(options, a)
		case a == "--super-prefix" || a == "--attr-source":
			i++ // their value is not an option
		}
	}
	return gitInvocation{options: options, cDirs: cDirs}
}

// resolveCDirs resolves sequential git -C directories starting from the current working
// directory using physical symlink traversal (matching sequential chdir calls rather than
// lexical path cleaning).
func resolveCDirs(cDirs []string) (string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return resolveCDirsFrom(wd, cDirs)
}

func resolveCDirsFrom(startDir string, cDirs []string) (string, error) {
	wd := startDir
	if wd == "" {
		var err error
		wd, err = os.Getwd()
		if err != nil {
			return "", err
		}
	}
	if len(cDirs) == 0 {
		return wd, nil
	}
	resolvedWD, err := filepath.EvalSymlinks(wd)
	if err != nil {
		return "", fmt.Errorf("cannot change to '%s': %v", wd, err)
	}
	wd = resolvedWD
	for _, c := range cDirs {
		if c == "" {
			continue
		}
		next := joinRaw(wd, c)
		resolved, err := filepath.EvalSymlinks(next)
		if err != nil {
			return "", fmt.Errorf("cannot change to '%s': %v", c, err)
		}
		info, err := os.Stat(resolved)
		if err != nil {
			return "", fmt.Errorf("cannot change to '%s': %v", c, err)
		}
		if !info.IsDir() {
			return "", fmt.Errorf("cannot change to '%s': not a directory", c)
		}
		wd = resolved
	}
	return wd, nil
}

// joinRaw joins base and rel without lexical cleaning so kernel traversal resolves any
// symlink components before "..".
func joinRaw(base, rel string) string {
	if filepath.IsAbs(rel) || base == "" {
		return rel
	}
	if strings.HasSuffix(base, string(filepath.Separator)) {
		return base + rel
	}
	return base + string(filepath.Separator) + rel
}

// matchLongOption resolves a Git parse_options long option name (without leading "--" or
// "no-") against known option names, matching Git's unambiguous-prefix rules.
func matchLongOption(name string, known []string) (string, bool) {
	if name == "" {
		return "", false
	}
	var matched string
	for _, opt := range known {
		if opt == name {
			return opt, true
		}
		if strings.HasPrefix(opt, name) {
			if matched != "" {
				return "", false
			}
			matched = opt
		}
	}
	return matched, matched != ""
}

var (
	uploadPackOptions = []string{
		"stateless-rpc",
		"http-backend-info-refs",
		"advertise-refs",
		"strict",
		"timeout",
	}
	receivePackOptions = []string{
		"quiet",
		"stateless-rpc",
		"http-backend-info-refs",
		"advertise-refs",
		"skip-connectivity-check",
		"reject-thin-pack-for-testing",
	}
)

// remoteHelperArgs extracts the single repository directory operand and --strict state from
// a remote daemon command (upload-pack, receive-pack, upload-archive,
// upload-archive--writer). It scans all arguments (matching Git's parse_options permutation
// and unambiguous-prefix rules) and fails closed on unknown/ambiguous options or when the
// positional operand count is not exactly one.
func remoteHelperArgs(sub string, args []string) (dir string, strict bool, ok bool) {
	switch sub {
	case "upload-archive", "upload-archive--writer":
		if len(args) != 1 || args[0] == "" || args[0] == "-h" {
			return "", false, false
		}
		return args[0], false, true
	case "upload-pack":
		endOpts := false
		var positionals []string
		for i := 0; i < len(args); i++ {
			a := args[i]
			if !endOpts {
				if a == "--" {
					endOpts = true
					continue
				}
				if strings.HasPrefix(a, "--") {
					name, _, hasEq := strings.Cut(a[2:], "=")
					neg := false
					if rest, cut := strings.CutPrefix(name, "no-"); cut {
						neg = true
						name = rest
					}
					opt, matched := matchLongOption(name, uploadPackOptions)
					if !matched {
						return "", false, false
					}
					switch opt {
					case "strict":
						if hasEq {
							return "", false, false
						}
						strict = !neg
					case "timeout":
						if neg {
							if hasEq {
								return "", false, false
							}
						} else if !hasEq {
							i++
							if i >= len(args) {
								return "", false, false
							}
						}
					default:
						if hasEq {
							return "", false, false
						}
					}
					continue
				}
				if strings.HasPrefix(a, "-") && a != "-" {
					return "", false, false
				}
			}
			positionals = append(positionals, a)
		}
		if len(positionals) != 1 || positionals[0] == "" {
			return "", false, false
		}
		return positionals[0], strict, true
	case "receive-pack":
		endOpts := false
		var positionals []string
		for i := 0; i < len(args); i++ {
			a := args[i]
			if !endOpts {
				if a == "--" {
					endOpts = true
					continue
				}
				if strings.HasPrefix(a, "--") {
					name, _, hasEq := strings.Cut(a[2:], "=")
					if rest, cut := strings.CutPrefix(name, "no-"); cut {
						name = rest
					}
					if hasEq {
						return "", false, false
					}
					if _, matched := matchLongOption(name, receivePackOptions); !matched {
						return "", false, false
					}
					continue
				}
				if strings.HasPrefix(a, "-") && a != "-" {
					if strings.Trim(a[1:], "q") != "" {
						return "", false, false
					}
					continue
				}
			}
			positionals = append(positionals, a)
		}
		if len(positionals) != 1 || positionals[0] == "" {
			return "", false, false
		}
		return positionals[0], false, true
	default:
		return "", false, false
	}
}

// remoteHelperDir extracts the repository directory operand from an upload-pack command.
func remoteHelperDir(args []string) (string, bool) {
	dir, _, ok := remoteHelperArgs("upload-pack", args)
	return dir, ok
}

func envLookup(env []string, key string) (string, bool) {
	prefix := key + "="
	for _, e := range env {
		if val, ok := strings.CutPrefix(e, prefix); ok {
			return val, true
		}
	}
	return "", false
}

// expandTilde expands leading ~ / ~/... via HOME from env and ~user / ~user/... via
// user.Lookup, matching Git's enter_repo() interpolate_path() when not --strict.
func expandTilde(target string, env []string) (string, error) {
	if !strings.HasPrefix(target, "~") {
		return target, nil
	}
	if len(target) == 1 || target[1] == filepath.Separator {
		home, ok := envLookup(env, "HOME")
		if !ok || home == "" {
			return "", errors.New("HOME is not set for '~' repository path")
		}
		return home + target[1:], nil
	}
	rest := target[1:]
	username, suffix, hasSlash := strings.Cut(rest, string(filepath.Separator))
	u, err := user.Lookup(username)
	if err != nil || u == nil || u.HomeDir == "" {
		return "", fmt.Errorf("cannot resolve user home for '~%s'", username)
	}
	if hasSlash {
		return u.HomeDir + string(filepath.Separator) + suffix, nil
	}
	return u.HomeDir, nil
}

// enterRepoCandidates returns the exact candidate paths Git's enter_repo(target) tries in
// order (dir/.git, dir, dir.git/.git, dir.git; or dir alone under --strict), resolved
// against baseDir (from -C) and the current working directory without lexical ".."
// collapse so kernel traversal resolves symlinks before "..".
func enterRepoCandidates(target, baseDir string, strict bool, env []string) ([]string, error) {
	if target == "" {
		return nil, errors.New("empty repository path")
	}
	if !strict && strings.HasPrefix(target, "~") {
		var err error
		target, err = expandTilde(target, env)
		if err != nil {
			return nil, err
		}
	}
	wd := baseDir
	if wd == "" {
		var err error
		wd, err = os.Getwd()
		if err != nil {
			return nil, err
		}
	} else if !filepath.IsAbs(wd) {
		cwd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		wd = joinRaw(cwd, wd)
	}
	trimmed := target
	for len(trimmed) > 1 && trimmed[len(trimmed)-1] == filepath.Separator {
		trimmed = trimmed[:len(trimmed)-1]
	}
	var raw []string
	if strict {
		raw = []string{trimmed}
	} else {
		dotGit := trimmed + string(filepath.Separator) + ".git"
		if trimmed == string(filepath.Separator) {
			dotGit = string(filepath.Separator) + ".git"
		}
		raw = []string{
			dotGit,
			trimmed,
			trimmed + ".git" + string(filepath.Separator) + ".git",
			trimmed + ".git",
		}
	}
	out := make([]string, 0, len(raw))
	for _, c := range raw {
		out = append(out, joinRaw(wd, c))
	}
	return out, nil
}

// locateRemoteHelperRepo locates the exact repository a remote helper enters using Git's
// enter_repo candidate order, stripping repoEnv so GIT_DIR cannot shadow the target and
// passing --git-dir on each candidate so Git never walks up into parent repositories.
func locateRemoteHelperRepo(ctx context.Context, realBin, target, baseDir string, strict bool, env []string) (Repo, bool, error) {
	candidates, err := enterRepoCandidates(target, baseDir, strict, env)
	if err != nil {
		return Repo{}, false, err
	}
	cleanEnv := stripEnv(env, repoEnv)
	for _, cand := range candidates {
		repo, found, err := Locate(ctx, realBin, "/", []string{"--git-dir=" + cand}, cleanEnv)
		if err != nil {
			return Repo{}, false, err
		}
		if found {
			return repo, true, nil
		}
	}
	return Repo{}, false, nil
}

func cacheDir() string {
	if d := os.Getenv(EnvCache); d != "" {
		return d
	}
	if d, err := os.UserCacheDir(); err == nil {
		return filepath.Join(d, "olivares", "git-hooks")
	}
	return ""
}

// realGit is the real git: the one bound onto EnvReal, else the exec path's, and never
// this program itself.
func realGit() (string, error) {
	self, _ := os.Stat("/proc/self/exe")
	for _, candidate := range []string{os.Getenv(EnvReal), filepath.Join(os.Getenv(EnvExecPath), "git")} {
		if candidate == "" || candidate == "git" {
			continue
		}
		info, err := os.Stat(candidate)
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Mode().Perm()&0o111 == 0 {
			continue
		}
		if self != nil && os.SameFile(self, info) {
			continue
		}
		return candidate, nil
	}
	return "", fmt.Errorf("the real git cannot be found (%s and %s name none)", EnvReal, EnvExecPath)
}
