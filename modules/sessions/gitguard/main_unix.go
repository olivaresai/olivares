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
	err = guard(context.Background(), realBin, args, env)
	fmt.Fprintln(os.Stderr, strings.TrimSuffix(err.Error(), "\n"))
	return 128
}

// execGit replaces the current process with the real git binary. Tests may swap it to
// inspect allowed invocations without replacing the test process.
var execGit = syscall.Exec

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
		person       personValues
		personLoaded bool
	)
	if !inv.remote && inv.sub != "" {
		var err error
		person, err = personConfig(ctx, realBin, env, inv.cliConfigs)
		if err != nil {
			return fmt.Errorf("fatal: %v", err)
		}
		personLoaded = true
		if err := checkGitAliasTarget(inv.sub, person); err != nil {
			return err
		}
	}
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
	var (
		explicitGitDir    string
		explicitCommonDir string
		hasExplicitGitDir bool
	)
	if !inv.remote && !found {
		explicitGitDir, explicitCommonDir, hasExplicitGitDir, err = resolveExplicitGitDir(inv, env)
		if err != nil {
			return fmt.Errorf("fatal: %v", err)
		}
		if hasExplicitGitDir {
			// When Locate returns found==false (not a valid git repository), Git's
			// read_early_config() still reads <commondir>/config when GIT_DIR,
			// --git-dir, or --bare is set. Inspect any present config file so
			// unaccepted aliases or keys in a decoy directory cannot run.
			for _, cfgPath := range []string{
				filepath.Join(explicitCommonDir, "config"),
				filepath.Join(explicitCommonDir, "config.worktree"),
				filepath.Join(explicitGitDir, "config.worktree"),
			} {
				if _, statErr := os.Lstat(cfgPath); statErr == nil || (!errors.Is(statErr, os.ErrNotExist) && !errors.Is(statErr, syscall.ENOTDIR)) {
					decoyRep := Inspect(ctx, realBin, Repo{GitDir: explicitGitDir, CommonDir: explicitCommonDir}, w)
					if !decoyRep.Runnable(ReadAccepted(os.Getenv(EnvAccepted))) {
						return errors.New(decoyRep.Refusal())
					}
					break
				}
			}
		}
	}
	if !inv.remote && inv.sub != "" {
		effective, err := effectiveConfig(ctx, realBin, env, inv.options)
		if err != nil {
			return fmt.Errorf("fatal: %v", err)
		}
		if err := checkGitAliasTarget(inv.sub, effective); err != nil {
			return err
		}
		if !found && hasExplicitGitDir {
			// Git's config builtin skips includeIf.gitdir:* when GIT_DIR is not a
			// valid git repository, but handle_alias() uses read_early_config()
			// which still evaluates includeIf.gitdir:* against explicit GIT_DIR /
			// --git-dir / --bare. Expand conditional includes fail-closed.
			extraAliases, err := earlyGitDirAliases(ctx, realBin, env, inv.cDirs, explicitGitDir, explicitCommonDir, effective)
			if err != nil {
				return fmt.Errorf("fatal: %v", err)
			}
			if len(extraAliases) > 0 {
				if err := checkGitAliasTargetCandidates(inv.sub, mergeAliasCandidates(effective, extraAliases)); err != nil {
					return err
				}
			}
		}
	}
	hooks := HooksNone
	if !w.NoHooks {
		if hooks, err = HooksFor(rep, found && len(rep.Unaccepted) > 0, cacheDir()); err != nil {
			return fmt.Errorf("fatal: the hooks of this repository cannot be prepared: %v", err)
		}
	}
	if !personLoaded {
		person, err = personConfig(ctx, realBin, env, inv.cliConfigs)
		if err != nil {
			return fmt.Errorf("fatal: %v", err)
		}
	}
	over, err := overridesFromPerson(person, env, hooks)
	if err != nil {
		return fmt.Errorf("fatal: %v", err)
	}
	execArgs := args
	if !inv.remote && inv.sub != "" && inv.subIdx > 0 && inv.subIdx < len(args) {
		execArgs = make([]string, 0, len(args)+2)
		execArgs = append(execArgs, args[:inv.subIdx]...)
		execArgs = append(execArgs, "-c", "help.autocorrect=0")
		execArgs = append(execArgs, args[inv.subIdx:]...)
	}
	err = execGit(realBin, execArgs, ApplyEnv(env, over)) // #nosec G204 -- execs the pinned real git binary after policy inspection with guarded environment overrides; no shell
	return fmt.Errorf("fatal: run %s: %w", realBin, err)
}

type gitInvocation struct {
	remote     bool
	remoteCmd  string
	remoteSub  string
	remoteArgs []string
	sub        string
	subIdx     int
	cliConfigs []string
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
	var (
		options, cliConfigs, cDirs []string
		sub                        string
		subIdx                     int
	)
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
					cliConfigs: cliConfigs,
					cDirs:      cDirs,
				}
			}
			sub = a
			subIdx = i + 1
			break
		}
		switch {
		case a == "-C":
			if i+1 < len(rest) {
				options = append(options, a, rest[i+1])
				cDirs = append(cDirs, rest[i+1])
			}
			i++
		case a == "-c":
			if i+1 < len(rest) {
				options = append(options, a, rest[i+1])
				cliConfigs = append(cliConfigs, a, rest[i+1])
			}
			i++
		case strings.HasPrefix(a, "-c="):
			options = append(options, a)
			cliConfigs = append(cliConfigs, "-c", strings.TrimPrefix(a, "-c="))
		case a == "--config-env":
			if i+1 < len(rest) {
				options = append(options, a, rest[i+1])
				cliConfigs = append(cliConfigs, a, rest[i+1])
			}
			i++
		case strings.HasPrefix(a, "--config-env="):
			options = append(options, a)
			cliConfigs = append(cliConfigs, a)
		case a == "--git-dir" || a == "--work-tree" || a == "--namespace":
			if i+1 < len(rest) {
				options = append(options, a, rest[i+1])
			}
			i++
		case a == "--bare" || strings.HasPrefix(a, "--git-dir=") || strings.HasPrefix(a, "--work-tree=") ||
			strings.HasPrefix(a, "--namespace="):
			options = append(options, a)
		case a == "--super-prefix" || a == "--attr-source":
			i++ // their value is not an option
		}
	}
	return gitInvocation{sub: sub, subIdx: subIdx, cliConfigs: cliConfigs, options: options, cDirs: cDirs}
}

// splitGitAliasTokens splits a Git alias value into argv tokens using Git's split_cmdline
// rules (ASCII whitespace ' ', '\t', '\n', '\r' only, single/double quotes, and backslash
// escapes). It returns an error on unclosed quotes or a trailing backslash.
func splitGitAliasTokens(s string) ([]string, error) {
	var (
		tokens []string
		buf    strings.Builder
		inTok  bool
		quote  byte
	)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == quote {
				quote = 0
				continue
			}
			if quote == '"' && c == '\\' {
				i++
				if i >= len(s) {
					return nil, errors.New("unterminated escape in alias")
				}
				buf.WriteByte(s[i])
				continue
			}
			buf.WriteByte(c)
			continue
		}
		switch c {
		case ' ', '\t', '\n', '\r':
			if inTok {
				tokens = append(tokens, buf.String())
				buf.Reset()
				inTok = false
			}
		case '\'', '"':
			quote = c
			inTok = true
		case '\\':
			i++
			if i >= len(s) {
				return nil, errors.New("unterminated escape in alias")
			}
			buf.WriteByte(s[i])
			inTok = true
		default:
			buf.WriteByte(c)
			inTok = true
		}
	}
	if quote != 0 {
		return nil, errors.New("unterminated quote in alias")
	}
	if inTok {
		tokens = append(tokens, buf.String())
	}
	return tokens, nil
}

const (
	maxGitAliasDepth     = 16
	maxEarlyIncludeDepth = 16
	maxEarlyIncludeFiles = 64
)

func isBlockedAliasConfigKey(kv string) bool {
	k, _, _ := strings.Cut(kv, "=")
	k = strings.ToLower(strings.TrimSpace(k))
	return strings.HasPrefix(k, "alias.") ||
		strings.HasPrefix(k, "include.") ||
		strings.HasPrefix(k, "includeif.") ||
		k == "help.autocorrect"
}

func isEarlyConditionalInclude(key string) bool {
	if !strings.HasSuffix(key, ".path") {
		return false
	}
	return strings.HasPrefix(key, "includeif.gitdir:") ||
		strings.HasPrefix(key, "includeif.gitdir/i:") ||
		strings.HasPrefix(key, "includeif.onbranch:")
}

// resolveExplicitGitDir resolves an explicit Git directory specified by --git-dir,
// GIT_DIR, or --bare (which sets GIT_DIR=. in Git) when Locate returned found==false.
func resolveExplicitGitDir(inv gitInvocation, env []string) (gitDir, commonDir string, ok bool, err error) {
	var (
		flagGitDir    string
		hasFlagGitDir bool
		bare          bool
	)
	for i := 0; i < len(inv.options); i++ {
		opt := inv.options[i]
		switch {
		case opt == "--git-dir" && i+1 < len(inv.options):
			flagGitDir = inv.options[i+1]
			hasFlagGitDir = true
			i++
		case strings.HasPrefix(opt, "--git-dir="):
			flagGitDir = strings.TrimPrefix(opt, "--git-dir=")
			hasFlagGitDir = true
		case opt == "--bare":
			bare = true
		case (opt == "-C" || opt == "-c" || opt == "--config-env" ||
			opt == "--work-tree" || opt == "--namespace") && i+1 < len(inv.options):
			i++
		}
	}
	if hasFlagGitDir {
		gitDir = flagGitDir
	} else if v, present := lookupEnv(env, "GIT_DIR"); present {
		gitDir = v
	} else if bare {
		gitDir = "."
	} else {
		return "", "", false, nil
	}
	if gitDir == "" {
		return "", "", true, errors.New("empty GIT_DIR")
	}
	wd, err := resolveCDirs(inv.cDirs)
	if err != nil {
		return "", "", true, err
	}
	if !filepath.IsAbs(gitDir) {
		gitDir = joinRaw(wd, gitDir)
	}
	gitDir = filepath.Clean(gitDir)
	commonDir = gitDir
	if v, present := lookupEnv(env, "GIT_COMMON_DIR"); present && v != "" {
		if !filepath.IsAbs(v) {
			v = joinRaw(wd, v)
		}
		commonDir = filepath.Clean(v)
	}
	return gitDir, commonDir, true, nil
}

// earlyGitDirAliases expands conditional includes (includeIf.gitdir:*, includeIf.gitdir/i:*,
// includeIf.onbranch:*) and any present config file in an explicit non-repo Git directory,
// returning all candidate alias values per alias name so no unmatched include can shadow a
// dangerous alias.
func earlyGitDirAliases(ctx context.Context, realBin string, env, cDirs []string, explicitGitDir, explicitCommonDir string, effective personValues) (map[string][]string, error) {
	type includeItem struct {
		origin  string
		rawPath string
		depth   int
	}
	var queue []includeItem
	for _, e := range effective.originEntries {
		if isEarlyConditionalInclude(e.key) {
			queue = append(queue, includeItem{origin: e.origin, rawPath: e.value, depth: 1})
		}
	}
	for _, cfgPath := range []string{
		filepath.Join(explicitCommonDir, "config"),
		filepath.Join(explicitCommonDir, "config.worktree"),
		filepath.Join(explicitGitDir, "config.worktree"),
	} {
		if info, err := os.Stat(cfgPath); err == nil && !info.IsDir() {
			queue = append(queue, includeItem{rawPath: cfgPath, depth: 1})
		}
	}
	if len(queue) == 0 {
		return nil, nil
	}

	var (
		wd       string
		wdLoaded bool
		visited  = make(map[string]bool)
		extra    = make(map[string][]string)
	)
	for len(queue) > 0 {
		item := queue[0]
		queue = queue[1:]
		if item.rawPath == "" {
			continue
		}
		if item.depth > maxEarlyIncludeDepth {
			return nil, fmt.Errorf("conditional Git configuration include depth exceeds limit (%d)", maxEarlyIncludeDepth)
		}
		var resolved string
		switch {
		case strings.HasPrefix(item.rawPath, "~"):
			var err error
			resolved, err = expandTilde(item.rawPath, env)
			if err != nil {
				return nil, err
			}
		case filepath.IsAbs(item.rawPath):
			resolved = item.rawPath
		default:
			originFile, ok := strings.CutPrefix(item.origin, "file:")
			if !ok || originFile == "" {
				// Git rejects relative include paths from command-line config.
				continue
			}
			if !filepath.IsAbs(originFile) {
				if !wdLoaded {
					var err error
					wd, err = resolveCDirs(cDirs)
					if err != nil {
						return nil, err
					}
					wdLoaded = true
				}
				originFile = joinRaw(wd, originFile)
			}
			resolved = filepath.Join(filepath.Dir(originFile), item.rawPath)
		}
		resolved = filepath.Clean(resolved)
		info, err := os.Stat(resolved)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
				continue
			}
			return nil, fmt.Errorf("read included Git configuration %s: %v", resolved, err)
		}
		if info.IsDir() {
			return nil, fmt.Errorf("read included Git configuration %s: is a directory", resolved)
		}
		canon := realOr(resolved)
		if visited[canon] {
			continue
		}
		if len(visited) >= maxEarlyIncludeFiles {
			return nil, fmt.Errorf("conditional Git configuration include count exceeds limit (%d)", maxEarlyIncludeFiles)
		}
		visited[canon] = true

		entries, originEntries, err := parseConfigFileWithIncludes(ctx, realBin, resolved, env)
		if err != nil {
			return nil, err
		}
		fileAliases := make(map[string]string)
		var fileAliasOrder []string
		for _, e := range entries {
			if name, ok := strings.CutPrefix(e.key, "alias."); ok && name != "" {
				if _, seen := fileAliases[name]; !seen {
					fileAliasOrder = append(fileAliasOrder, name)
				}
				fileAliases[name] = e.value
			}
		}
		for _, name := range fileAliasOrder {
			v := fileAliases[name]
			if !slices.Contains(extra[name], v) {
				extra[name] = append(extra[name], v)
			}
		}
		for _, e := range originEntries {
			if isEarlyConditionalInclude(e.key) {
				queue = append(queue, includeItem{origin: e.origin, rawPath: e.value, depth: item.depth + 1})
			}
		}
	}
	return extra, nil
}

func aliasCandidatesFromPerson(person personValues) map[string][]string {
	last := make(map[string]string)
	for _, e := range person.entries {
		if name, ok := strings.CutPrefix(e.key, "alias."); ok && name != "" {
			last[name] = e.value
		}
	}
	out := make(map[string][]string, len(last))
	for name, val := range last {
		out[name] = []string{val}
	}
	return out
}

func mergeAliasCandidates(person personValues, extra map[string][]string) map[string][]string {
	out := aliasCandidatesFromPerson(person)
	for name, vals := range extra {
		for _, v := range vals {
			if !slices.Contains(out[name], v) {
				out[name] = append(out[name], v)
			}
		}
	}
	return out
}

// checkGitAliasTarget resolves non-shell Git alias chains (capped at maxGitAliasDepth,
// failing closed on cycles or excessive depth) and refuses aliases that cannot be parsed
// safely, inject alias/include/config-env overrides, or resolve to a remote plumbing
// subcommand (or its dashed helper form).
func checkGitAliasTarget(sub string, person personValues) error {
	return checkGitAliasTargetCandidates(sub, aliasCandidatesFromPerson(person))
}

func checkGitAliasTargetCandidates(sub string, candidates map[string][]string) error {
	return checkGitAliasDFS(sub, sub, candidates, make(map[string]bool), 0)
}

func checkGitAliasDFS(rootSub, cur string, candidates map[string][]string, visited map[string]bool, depth int) error {
	aliasKey := strings.ToLower(cur)
	vals := candidates[aliasKey]
	if len(vals) == 0 {
		return nil
	}
	if visited[aliasKey] {
		return fmt.Errorf("fatal: git alias %q forms a cycle", rootSub)
	}
	if depth >= maxGitAliasDepth {
		return fmt.Errorf("fatal: git alias %q exceeds maximum alias depth (%d)", rootSub, maxGitAliasDepth)
	}
	visited[aliasKey] = true
	defer delete(visited, aliasKey)

	for _, val := range vals {
		if strings.HasPrefix(val, "!") {
			continue
		}
		tokens, err := splitGitAliasTokens(val)
		if err != nil {
			return fmt.Errorf("fatal: git alias %q cannot be parsed safely", cur)
		}
		nextSub := ""
		for i := 0; i < len(tokens); i++ {
			tok := tokens[i]
			if !strings.HasPrefix(tok, "-") {
				nextSub = tok
				break
			}
			switch {
			case tok == "-c":
				if i+1 >= len(tokens) {
					return fmt.Errorf("fatal: git alias %q cannot be parsed safely", cur)
				}
				if isBlockedAliasConfigKey(tokens[i+1]) {
					return fmt.Errorf("fatal: git alias %q cannot override configuration %q", cur, tokens[i+1])
				}
				i++
			case strings.HasPrefix(tok, "-c="):
				kv := strings.TrimPrefix(tok, "-c=")
				if isBlockedAliasConfigKey(kv) {
					return fmt.Errorf("fatal: git alias %q cannot override configuration %q", cur, kv)
				}
			case tok == "--config-env" || strings.HasPrefix(tok, "--config-env="):
				return fmt.Errorf("fatal: git alias %q cannot use --config-env", cur)
			case tok == "-C" || tok == "--git-dir" || tok == "--work-tree" ||
				tok == "--namespace" || tok == "--super-prefix" || tok == "--attr-source":
				if i+1 >= len(tokens) {
					return fmt.Errorf("fatal: git alias %q cannot be parsed safely", cur)
				}
				i++
			case strings.HasPrefix(tok, "--git-dir=") ||
				strings.HasPrefix(tok, "--work-tree=") ||
				strings.HasPrefix(tok, "--namespace=") ||
				strings.HasPrefix(tok, "--super-prefix=") ||
				strings.HasPrefix(tok, "--attr-source=") ||
				strings.HasPrefix(tok, "--exec-path=") ||
				tok == "--bare" || tok == "--no-pager" || tok == "-p" || tok == "--paginate" || tok == "-P" ||
				tok == "--no-replace-objects" || tok == "--no-lazy-fetch" || tok == "--no-optional-locks" ||
				tok == "--no-advice" || tok == "--literal-pathspecs" || tok == "--glob-pathspecs" ||
				tok == "--noglob-pathspecs" || tok == "--icase-pathspecs":
			default:
				return fmt.Errorf("fatal: git alias %q uses unsupported leading option %q", cur, tok)
			}
		}
		if nextSub == "" {
			continue
		}
		if isRemoteSubcommand(nextSub) || isRemoteHelper(nextSub) {
			return fmt.Errorf("fatal: git alias %q cannot invoke remote plumbing subcommand %q", rootSub, nextSub)
		}
		if err := checkGitAliasDFS(rootSub, nextSub, candidates, visited, depth+1); err != nil {
			return err
		}
	}
	return nil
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
	if !strict {
		for len(target) > 1 && target[len(target)-1] == filepath.Separator {
			target = target[:len(target)-1]
		}
		if strings.HasPrefix(target, "~") {
			var err error
			target, err = expandTilde(target, env)
			if err != nil {
				return nil, err
			}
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
	var raw []string
	if strict {
		raw = []string{target}
	} else {
		dotGit := target + string(filepath.Separator) + ".git"
		if strings.HasSuffix(target, string(filepath.Separator)) {
			dotGit = target + ".git"
		}
		raw = []string{
			dotGit,
			target,
			target + ".git" + string(filepath.Separator) + ".git",
			target + ".git",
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
