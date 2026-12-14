// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitguard

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Git reads a repository's configuration before the command line's (git -c, and its
// environment form GIT_CONFIG_COUNT): a key set at command scope beats the repository's
// own. So beside the check, every git the guard runs gets, at command scope, the person's
// own value (system, global and command line, as Git resolves it outside any repository)
// of each key that names a program or a destination by itself, or the value Git uses when
// none is set. Whatever a repository's file says of those keys, at any moment, git runs
// the person's. Keys inside a named subsection (a filter driver, an alias, a URL rewrite,
// a remote's upload-pack) cannot be named this way; the check refuses them.

// singleKeys are those keys, with what stands for "not set" (measured on Git 2.39 to 2.52:
// Git runs nothing for it, and behaves as with the key unset). fromVar is the git var that
// resolves the key with its environment and defaults. A key with noUnset has no such value
// (diff.external="" makes every diff fail): it is set only to the person's own, and where
// the person set none, the check alone keeps it out.
var singleKeys = []struct {
	key, unset string
	fromVar    string
	noUnset    bool
}{
	{key: "core.fsmonitor", unset: "false"},
	{key: "core.pager", fromVar: "GIT_PAGER"},
	{key: "core.editor", fromVar: "GIT_EDITOR"},
	{key: "sequence.editor", fromVar: "GIT_SEQUENCE_EDITOR"},
	{key: "core.sshcommand"},
	{key: "core.askpass"},
	{key: "core.alternaterefscommand"},
	{key: "diff.external", noUnset: true},
	{key: "interactive.difffilter"},
	{key: "gpg.openpgp.program", unset: "gpg"},
	{key: "gpg.x509.program", unset: "gpgsm"},
	{key: "gpg.ssh.program", unset: "ssh-keygen"},
	{key: "gpg.ssh.defaultkeycommand"},
	{key: "http.proxy"},
	{key: "protocol.ext.allow", unset: "never"},
}

// listKeys are multi-valued keys: an empty value at command scope empties the list, then
// the person's own values follow.
var listKeys = []string{"credential.helper", "http.extraheader"}

// Hooks says which hooks a git runs: none (shared folders keep /dev/null), or a directory.
type Hooks string

// HooksNone runs no hook, the value a folder other people may write has always had.
const HooksNone Hooks = "/dev/null"

// Overrides are the environment entries a git with env runs with, appended to env: the
// command-scope values above, and core.hooksPath set to hooks. git is the real git.
func Overrides(ctx context.Context, git string, env []string, hooks Hooks) ([]string, error) {
	person, err := personConfig(ctx, git, env)
	if err != nil {
		return nil, err
	}
	var keys, values []string
	set := func(k, v string) { keys, values = append(keys, k), append(values, v) }
	for _, k := range singleKeys {
		switch v, ok := person.last(k.key); {
		case ok:
			set(k.key, v)
		case k.fromVar != "":
			set(k.key, person.vars[k.fromVar])
		case k.noUnset:
		default:
			set(k.key, unsetValue(k.key, k.unset, env))
		}
	}
	for _, k := range listKeys {
		set(k, "")
		for _, v := range person.all(k) {
			set(k, v)
		}
	}
	set("core.hookspath", string(hooks))
	n := 0
	if v, ok := lookupEnv(env, "GIT_CONFIG_COUNT"); ok {
		if n, err = strconv.Atoi(v); err != nil || n < 0 {
			return nil, fmt.Errorf("GIT_CONFIG_COUNT is %q, not a count", v)
		}
	}
	out := []string{"GIT_CONFIG_COUNT=" + strconv.Itoa(n+len(keys))}
	for i := range keys {
		out = append(out, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", n+i, keys[i]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", n+i, values[i]))
	}
	return out, nil
}

// ApplyEnv merges over into env, replacing any existing variable with the same name so
// syscall.Exec passes each variable once (glibc getenv reads the first entry).
func ApplyEnv(env, over []string) []string {
	replace := make(map[string]bool, len(over))
	for _, e := range over {
		if k, _, ok := strings.Cut(e, "="); ok {
			replace[k] = true
		}
	}
	out := make([]string, 0, len(env)+len(over))
	for _, e := range env {
		if k, _, ok := strings.Cut(e, "="); ok && replace[k] {
			continue
		}
		out = append(out, e)
	}
	return append(out, over...)
}

// unsetValue is what a key stands at when the person set none: the environment variable
// Git reads after it, where there is one, else Git's own behavior without it.
func unsetValue(key, unset string, env []string) string {
	switch key {
	case "core.sshcommand":
		// GIT_SSH_COMMAND beats the key; GIT_SSH comes after it (a program, not a command).
		if v, ok := lookupEnv(env, "GIT_SSH"); ok && v != "" {
			return shellQuote(v)
		}
		return "ssh"
	case "core.askpass":
		// GIT_ASKPASS beats it; SSH_ASKPASS comes after it, and "" asks on the terminal.
		v, _ := lookupEnv(env, "SSH_ASKPASS")
		return v
	}
	return unset
}

type personValues struct {
	entries []keyValue
	vars    map[string]string
}

func (p personValues) last(key string) (string, bool) {
	for i := len(p.entries) - 1; i >= 0; i-- {
		if p.entries[i].key == key {
			return p.entries[i].value, true
		}
	}
	return "", false
}

func (p personValues) all(key string) []string {
	var out []string
	for _, e := range p.entries {
		if e.key == key {
			if e.value == "" {
				out = out[:0]
				continue
			}
			out = append(out, e.value)
		}
	}
	return out
}

// repoEnv are the variables that make git use a repository: personConfig drops them, so
// it reads the person's configuration alone.
var repoEnv = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY",
	"GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE", "GIT_PREFIX", "GIT_IMPLICIT_WORK_TREE", "GIT_CEILING_DIRECTORIES"}

// stripEnv returns a copy of env with any variable named in names removed.
func stripEnv(env, names []string) []string {
	clean := make([]string, 0, len(env))
	for _, e := range env {
		name, _, _ := strings.Cut(e, "=")
		if !slices.Contains(names, name) {
			clean = append(clean, e)
		}
	}
	return clean
}

// personConfig is the configuration git resolves outside any repository from env (system,
// global, command line) and the vars it resolves with it, from git var -l run in /. A
// value of the person's own that spans lines is read as its first line.
func personConfig(ctx context.Context, git string, env []string) (personValues, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	clean := stripEnv(env, repoEnv)
	list := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, git, args...) // #nosec G204 -- pinned real git binary running fixed "var -l" in / with repo env stripped; no shell
		cmd.Dir = "/"
		cmd.Env = clean
		var out, errb bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errb
		if err := cmd.Run(); err != nil {
			return "", fmt.Errorf("read your Git configuration: %s", firstLine(strings.TrimSpace(errb.String()), err.Error()))
		}
		return out.String(), nil
	}
	// One run: git var -l prints the configuration as key=value lines (a key always has a
	// '.'), then its variables (GIT_*, never with a '.').
	out, err := list("var", "-l")
	if err != nil {
		return personValues{}, err
	}
	p := personValues{vars: map[string]string{}}
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(line, "=")
		switch {
		case !ok:
		case strings.Contains(k, "."):
			p.entries = append(p.entries, keyValue{strings.ToLower(k), v})
		case strings.HasPrefix(k, "GIT_"):
			p.vars[k] = v
		}
	}
	if _, ok := p.vars["GIT_SEQUENCE_EDITOR"]; !ok {
		p.vars["GIT_SEQUENCE_EDITOR"] = p.vars["GIT_EDITOR"]
	}
	return p, nil
}

func lookupEnv(env []string, name string) (string, bool) {
	for i := len(env) - 1; i >= 0; i-- {
		if k, v, ok := strings.Cut(env[i], "="); ok && k == name {
			return v, true
		}
	}
	return "", false
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// HooksFor is the hooks a runnable repository's git runs: a private copy of the hooks the
// guard judged, kept under cache by the digest, for an accepted repository that has
// hooks; an empty directory otherwise. A copy that no longer matches is made again.
func HooksFor(rep Report, accepted bool, cache string) (Hooks, error) {
	if cache == "" {
		return "", errors.New("no directory for the guard's hooks")
	}
	if err := os.MkdirAll(cache, 0o700); err != nil {
		return "", err
	}
	if !accepted || len(rep.Hooks) == 0 {
		dir := filepath.Join(cache, "empty")
		if entries, err := os.ReadDir(dir); err == nil && len(entries) == 0 {
			return Hooks(dir), nil
		}
		_ = os.RemoveAll(dir)
		if err := os.Mkdir(dir, 0o700); err != nil {
			return "", err
		}
		return Hooks(dir), nil
	}
	dir := filepath.Join(cache, rep.Digest)
	if hooksMatch(dir, rep.Hooks) {
		return Hooks(dir), nil
	}
	tmp, err := os.MkdirTemp(cache, ".new-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	for rel, hf := range rep.Hooks {
		p := filepath.Join(tmp, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return "", err
		}
		if err := os.WriteFile(p, hf.data, hf.mode.Perm()&0o700|0o400); err != nil {
			return "", err
		}
	}
	_ = os.RemoveAll(dir)
	if err := os.Rename(tmp, dir); err != nil {
		return "", err
	}
	return Hooks(dir), nil
}

// hooksMatch reports whether dir holds exactly hooks.
func hooksMatch(dir string, hooks map[string]hookFile) bool {
	seen := 0
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == dir || d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		hf, ok := hooks[rel]
		if !ok {
			return fs.ErrNotExist
		}
		seen++
		if d.Type()&fs.ModeSymlink != 0 {
			return fs.ErrNotExist
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o100 != hf.mode.Perm()&0o100 {
			return fs.ErrNotExist
		}
		data, err := os.ReadFile(p)
		if err != nil || !bytes.Equal(data, hf.data) {
			return fs.ErrNotExist
		}
		return nil
	})
	return err == nil && seen == len(hooks)
}
