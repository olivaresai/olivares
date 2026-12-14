// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package confine

import (
	"bufio"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
)

// PathTools is what a confined child is granted, read and execute only, so that the tools on
// its PATH run when they live outside the system directories: a person's toolchain under the
// home (~/.nvm/versions/node/<version>/bin, ~/.local/bin, ~/.cargo/bin) or under another folder
// (/home/<user>/opt/<tool>/bin). Nothing here is ever writable.
type PathTools struct {
	// Dirs are the directories granted, each the real path of a directory and its identity
	// when it was judged, so that the grant is made only while the name still leads, with no
	// link, to that directory (CommandWithJudgedDirs). Each is also in ReadOnly.
	Dirs []ReadFile
	// Files are files granted the same way: rustup's settings, which its proxies read to choose
	// the toolchain they run.
	Files []ReadFile
	// RustupHome is rustup's home when a rustup proxy (cargo, rustc) is on the PATH and its
	// toolchains were granted; the child needs it named (RUSTUP_HOME) when its own HOME is not
	// the one rustup was installed in. Empty otherwise.
	RustupHome string
	// Refused names each folder a tool on the PATH needs that is not granted, and why: the home
	// folder, a folder above it, the root, or one that holds or lies in a secret path. The
	// tools that need it cannot run in the session.
	Refused []string
}

// ReadOnly are the paths of Dirs, for the policy's ReadOnly.
func (t PathTools) ReadOnly() []string {
	paths := make([]string, 0, len(t.Dirs))
	for _, d := range t.Dirs {
		paths = append(paths, d.Path)
	}
	return paths
}

// Reason is one line naming every refusal, or "".
func (t PathTools) Reason() string {
	if len(t.Refused) == 0 {
		return ""
	}
	return "tools on the session's PATH that need a folder it is not granted cannot run: " + strings.Join(t.Refused, "; ")
}

// homeSecretPaths are the paths of a home that hold logins, keys and credentials. A grant is
// refused when it is one of them, lies inside one or holds one: ~/.local holds the keyrings, so
// ~/.local is never granted for a tool in ~/.local/bin; ~/.cargo holds Cargo's registry token, so
// ~/.cargo is never granted for a tool in ~/.cargo/bin.
var homeSecretPaths = []string{
	".ssh", ".gnupg", ".pki", ".aws", ".azure", ".kube", ".docker", ".config", ".password-store",
	".local/share/keyrings", ".local/share/opencode", ".netrc", ".git-credentials", ".npmrc", ".yarnrc",
	".yarnrc.yml", ".pypirc", ".gem/credentials", ".cargo/credentials", ".cargo/credentials.toml",
	".m2", ".gradle/gradle.properties", ".terraform.d", ".vault-token", ".claude", ".claude.json",
	".codex", ".gemini", ".grok", ".olivares", ".olivares-secrets", ".secrets",
}

// pathToolHomes are the homes of the engine's user: $HOME and the account's, when they differ.
// A test replaces it.
var pathToolHomes = func() []string {
	var homes []string
	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
		homes = append(homes, filepath.Clean(home))
	}
	if u, err := user.Current(); err == nil && filepath.IsAbs(u.HomeDir) {
		homes = append(homes, filepath.Clean(u.HomeDir))
	}
	return homes
}

// HomeSecretOverlap reports whether path (as written or at its real path) is,
// holds or lies inside any secret path (homeSecretPaths) under the engine user's
// home directory.
func HomeSecretOverlap(path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	var judgedHomes []string
	for _, home := range pathToolHomes() {
		for _, h := range uniq(home, realPath(home)) {
			if !slices.Contains(judgedHomes, h) {
				judgedHomes = append(judgedHomes, h)
			}
		}
	}
	for _, candidate := range uniq(filepath.Clean(path), realPath(path)) {
		for _, home := range judgedHomes {
			for _, secret := range homeSecretPaths {
				s := filepath.Join(home, secret)
				for _, q := range uniq(s, realPath(s)) {
					if contains(q, candidate) || contains(candidate, q) {
						return true
					}
				}
			}
		}
	}
	return false
}

// PathToolsFor is what a confined child whose PATH is path needs to run the tools on it, under
// policy (and the no-delete folders of its launch). For each absolute directory on the PATH
// that the system directories and the policy do not already give it, the child is granted the
// directory itself and, for each program in it, what running the program needs
// (ProgramReadDirs of its real path: its real directory, the node_modules tree it belongs to,
// its lib/<program>), the Python environment it or its interpreter belongs to, and, for a
// rustup proxy, rustup's installed toolchains. A program in a system directory that is a link
// to somewhere else is followed the same way. env reads trusted host toolchain variables
// (RUSTUP_HOME); forbidden names additional restricted roots (such as roots of people's homes,
// profile homes, or registered folders) that may never be granted or held by a grant.
//
// Every folder is judged where it really is, its links followed. One that is the root, a home
// of the engine's user or a folder above one, that is or lies in a secret path of a home
// (homeSecretPaths), a protected path of the policy, or a restricted root in forbidden, or that
// holds one, is never granted, nor anything wider: it is named in Refused. The parent of a bin
// directory is granted only as a Python environment's root or a rustup toolchain, never by the
// name bin alone.
func PathToolsFor(path string, env func(string) string, policy Policy, noDelete []string, forbidden ...string) PathTools {
	homes := pathToolHomes()
	j := pathJudge{homes: homes, protect: policy.Protect, forbidden: forbidden, seen: map[string]bool{}}
	// The homes and their secret paths are judged both as written and where they really are:
	// a home reached through a link (/home a link to /var/home) or a secret folder that is a
	// link (a dotfiles manager's ~/.config) is refused at its real place, where every folder
	// is judged.
	for _, home := range homes {
		for _, h := range uniq(home, realPath(home)) {
			if !slices.Contains(j.judgedHomes, h) {
				j.judgedHomes = append(j.judgedHomes, h)
			}
		}
	}
	for _, home := range j.judgedHomes {
		for _, secret := range homeSecretPaths {
			s := filepath.Join(home, secret)
			for _, q := range uniq(s, realPath(s)) {
				if !slices.Contains(j.secrets, q) {
					j.secrets = append(j.secrets, q)
				}
			}
		}
	}
	for _, granted := range [][]string{policy.ReadWrite, policy.ReadOnly, policy.Sealed, noDelete} {
		for _, p := range granted {
			if filepath.IsAbs(p) {
				j.covered = append(j.covered, realPath(p))
			}
		}
	}
	for _, dir := range filepath.SplitList(path) {
		if dir == "" || !filepath.IsAbs(dir) {
			// A relative entry names the child's own folder, granted or not by the policy.
			continue
		}
		j.pathDir(filepath.Clean(dir), env)
	}
	return j.out
}

type pathJudge struct {
	homes, protect, forbidden, covered []string
	// judgedHomes are the homes as written and at their real paths; secrets are the secret
	// paths of every one of them, as written and at their real paths.
	judgedHomes, secrets []string
	seen                 map[string]bool
	rustup               bool
	out                  PathTools
}

// pathDir judges one directory of the PATH and the programs in it.
func (j *pathJudge) pathDir(dir string, env func(string) string) {
	realDir := realPath(dir)
	info, err := os.Stat(realDir)
	if err != nil || !info.IsDir() {
		return
	}
	system := j.system(realDir)
	if !system {
		if j.within(realDir) {
			// A folder the launch grants already (the session's folder, a tool this server
			// installed): its grants stay exactly what the launch made them.
			return
		}
		if !j.grantDir(realDir, dir) {
			return
		}
	}
	entries, err := os.ReadDir(realDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if system && entry.Type()&os.ModeSymlink == 0 {
			// A program the system directories hold is readable already; only a link out of
			// them leads to a toolchain somewhere else.
			continue
		}
		program := filepath.Join(realDir, entry.Name())
		target := realPath(program)
		if system && j.system(target) {
			continue
		}
		fi, err := os.Stat(target)
		if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o111 == 0 {
			continue
		}
		for _, need := range ProgramReadDirs(program) {
			j.grantDir(realPath(need), program)
		}
		j.environment(target, program)
		if interpreter := scriptInterpreter(target); interpreter != "" {
			j.grantDir(filepath.Dir(realPath(interpreter)), program)
			if !j.environment(interpreter, program) {
				j.environment(realPath(interpreter), program)
			}
		}
		if j.rustupProxy(realDir, program, target) {
			j.rustupToolchains(env, program)
		}
	}
}

// environment grants the Python environment that holds path when it is one, a bin directory
// beside a pyvenv.cfg (a venv, a pipx tool), and reports whether it is.
func (j *pathJudge) environment(path, program string) bool {
	bin := filepath.Dir(path)
	if filepath.Base(bin) != "bin" {
		return false
	}
	root := realPath(filepath.Dir(bin))
	if fi, err := os.Lstat(filepath.Join(root, "pyvenv.cfg")); err != nil || !fi.Mode().IsRegular() {
		return false
	}
	j.grantDir(root, program)
	return true
}

// rustupProxy reports whether program, in the PATH directory dir, is rustup or one of its
// proxies (cargo, rustc, rustfmt…): rustup installs them as links to itself, hard or symbolic.
func (j *pathJudge) rustupProxy(dir, program, target string) bool {
	if base := filepath.Base(target); base == "rustup" || base == "rustup-init" {
		return true
	}
	rustup := filepath.Join(dir, "rustup")
	if program == rustup {
		return false
	}
	a, err := os.Stat(program)
	if err != nil {
		return false
	}
	b, err := os.Stat(rustup)
	return err == nil && os.SameFile(a, b)
}

// rustupToolchains grants rustup's installed toolchains, each where it really is (a linked
// toolchain is judged at its own place), and rustup's settings, once: a proxy runs the
// toolchain the folder (rust-toolchain.toml), an override or the default names, which only the
// proxy knows when it runs. rustup's home is the child's RUSTUP_HOME, else the engine's, else
// ~/.rustup of the engine's user. Nothing there is writable: a proxy that would install a
// toolchain is refused by the kernel.
func (j *pathJudge) rustupToolchains(env func(string) string, program string) {
	if j.rustup {
		return
	}
	j.rustup = true
	home := ""
	var candidates []string
	if env != nil {
		candidates = append(candidates, env("RUSTUP_HOME"))
	}
	candidates = append(candidates, os.Getenv("RUSTUP_HOME"))
	for _, value := range candidates {
		if filepath.IsAbs(value) {
			home = filepath.Clean(value)
			break
		}
	}
	if home == "" && len(j.homes) > 0 {
		home = filepath.Join(j.homes[0], ".rustup")
	}
	if home == "" {
		return
	}
	realHome := realPath(home)
	if !j.allowed(realHome, program) {
		return
	}
	toolchains := filepath.Join(realHome, "toolchains")
	entries, err := os.ReadDir(toolchains)
	if err != nil {
		return
	}
	granted := false
	for _, entry := range entries {
		toolchain := realPath(filepath.Join(toolchains, entry.Name()))
		if fi, err := os.Stat(toolchain); err == nil && fi.IsDir() && j.grantDir(toolchain, program) {
			granted = true
		}
	}
	if !granted {
		return
	}
	settings := filepath.Join(realHome, "settings.toml")
	if fi, err := os.Lstat(settings); err == nil && fi.Mode().IsRegular() && j.allowed(settings, program) {
		j.out.Files = append(j.out.Files, ReadFileOf(settings, fi))
	}
	j.out.RustupHome = home
}

// grantDir grants dir, a real directory, for what (a PATH directory or a program on it), unless
// the system directories or the policy give it already or it may not be granted (allowed).
// It reports whether dir is readable by the child after it.
func (j *pathJudge) grantDir(dir, what string) bool {
	if j.system(dir) || j.within(dir) {
		return true
	}
	if done, ok := j.seen[dir]; ok {
		if !done {
			// Refused before for another tool: this one is named too.
			j.allowed(dir, what)
		}
		return done
	}
	if !j.allowed(dir, what) {
		j.seen[dir] = false
		return false
	}
	fi, err := os.Lstat(dir)
	if err != nil || !fi.IsDir() {
		j.seen[dir] = false
		return false
	}
	j.seen[dir] = true
	j.out.Dirs = append(j.out.Dirs, ReadFileOf(dir, fi))
	return true
}

// allowed reports whether path may be granted for what, and names it in Refused when not.
func (j *pathJudge) allowed(path, what string) bool {
	why := j.refusal(path)
	if why == "" {
		return true
	}
	line := fmt.Sprintf("%s (for %s) %s", path, what, why)
	if !slices.Contains(j.out.Refused, line) {
		j.out.Refused = append(j.out.Refused, line)
	}
	return false
}

// refusal says why path may not be granted, or "".
func (j *pathJudge) refusal(path string) string {
	if path == "/" {
		return "is the root folder"
	}
	for _, home := range j.judgedHomes {
		if path == home {
			return "is the home folder"
		}
		if contains(path, home) {
			return "holds the home folder " + home
		}
	}
	for _, s := range j.secrets {
		if contains(s, path) {
			return "is in " + s + ", which holds logins or keys"
		}
		if contains(path, s) {
			return "holds " + s + ", which holds logins or keys"
		}
	}
	for _, p := range j.protect {
		if !filepath.IsAbs(p) {
			continue
		}
		for _, q := range uniq(filepath.Clean(p), realPath(p)) {
			if contains(q, path) || contains(path, q) {
				return "is or holds the engine's protected path " + q
			}
		}
	}
	for _, p := range j.forbidden {
		if !filepath.IsAbs(p) {
			continue
		}
		for _, q := range uniq(filepath.Clean(p), realPath(p)) {
			if contains(q, path) || contains(path, q) {
				return "is or holds a restricted path"
			}
		}
	}
	return ""
}

// system reports whether path lies in a system directory every child may read.
func (j *pathJudge) system(path string) bool {
	return slices.ContainsFunc(systemReadOnly, func(dir string) bool { return contains(dir, path) })
}

// within reports whether path lies in a grant the policy already makes.
func (j *pathJudge) within(path string) bool {
	return slices.ContainsFunc(j.covered, func(dir string) bool { return contains(dir, path) })
}

// scriptInterpreter is the absolute interpreter a script names on its first line (#!), or "".
// An interpreter found through env is found on the PATH, which is judged on its own.
func scriptInterpreter(path string) string {
	f, err := os.Open(path) // #nosec G304 -- a program on the child's PATH, read for its first line only
	if err != nil {
		return ""
	}
	defer f.Close()
	line, err := bufio.NewReaderSize(f, 256).ReadSlice('\n')
	if err != nil && len(line) == 0 {
		return ""
	}
	rest, ok := strings.CutPrefix(string(line), "#!")
	if !ok {
		return ""
	}
	fields := strings.Fields(rest)
	if len(fields) == 0 || !filepath.IsAbs(fields[0]) || filepath.Base(fields[0]) == "env" {
		return ""
	}
	return filepath.Clean(fields[0])
}

func uniq(a, b string) []string {
	if a == b {
		return []string{a}
	}
	return []string{a, b}
}
