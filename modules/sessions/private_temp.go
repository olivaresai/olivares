// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// Every session and terminal runs as the engine's one user, and Landlock does not govern
// connect(2) to a socket at a path. A child on the host's network may make unix sockets (a
// terminal's tmux, ssh-agent or git over ssh need them), so a socket another session's tool made
// in its TMPDIR, or one the engine made in /tmp, is kept from it only by not being in its view. On
// a server of two or more people every confined child of one person shares that person's TMPDIR
// (childTemp), and the process init of one on the host's network covers /tmp and the root of the
// confined children's TMPDIRs with a tmpfs of its own, binds back what its launch hands it (its
// person's TMPDIR among it) and shows that TMPDIR at /tmp (privateTemp): another person's TMPDIR
// is not in its view, its own person's is. A child in a network boundary of its own makes no unix
// socket at all (its seccomp filter), and seccomp cannot judge the path a connect(2) names: it sees
// the call's registers, not the address they point to.

// privateTempEnv carries a child's private temporary directories (confine.PrivateTemp, as JSON)
// from its launch to its process init, which takes it out of the environment before it starts
// anything: the program never sees it. withPrivateProcesses drops any value a launch named itself.
const privateTempEnv = "OLIVARES_PRIVATE_TEMP_V1"

// sharedTemp is the system's temporary directory, where any process of the engine's user that is
// not a confined child (the engine's own helpers among them) may make a socket.
const sharedTemp = "/tmp"

// abstractSocketsReachable is the confinement reason of a child on the host's network where
// Landlock cannot scope abstract unix sockets: ABI 6 and later can.
const abstractSocketsReachable = "this kernel's Landlock is older than ABI 6, so the child can reach an abstract unix socket that another session bound (such a socket has no file to take out of its view)"

// childTemp is a confined child's TMPDIR, the directory it gets as HOME when its launch names
// none, and release, which runs once it has exited. A child that names its person
// (LaunchSpec.Person), on a server of one person too since its children have a private view of
// processes and a /tmp of their own, shares that person's directory (confine.PersonTempDir) with
// the person's other sessions and terminals, so a tmux server or an ssh agent one of them started is
// there for the others; its HOME is a directory of its own in it, removed when it ends. The
// person's other children may read and write that HOME while it runs (a tool's caches, what a decoy
// source plants there), as they may the whole directory: it is kept from other people, not from the
// person's other children. Any other child has a directory of its own as both, as before.
func childTemp(_ context.Context, spec LaunchSpec) (tmp, home string, release func(), err error) {
	if spec.Person == "" || spec.DedicatedTemp {
		tmp, err := confine.ChildTempDir()
		if err != nil {
			return "", "", nil, err
		}
		if envNamed(spec.Env, envUserHome) {
			return tmp, "", func() { confine.RemoveChildTemp(tmp) }, nil
		}
		return tmp, tmp, func() { confine.RemoveChildTemp(tmp) }, nil
	}
	tmp, releasePerson, err := confine.PersonTempDir(spec.Person)
	if err != nil {
		return "", "", nil, err
	}
	if envNamed(spec.Env, envUserHome) {
		return tmp, "", releasePerson, nil
	}
	home, err = os.MkdirTemp(tmp, "home-")
	if err != nil {
		releasePerson()
		return "", "", nil, err
	}
	return tmp, home, func() { confine.RemoveChildTemp(home); releasePerson() }, nil
}

// privateTemp is what a confined child on the host's network keeps of /tmp and of the directory
// that holds its own TMPDIR (env's first, pr.command's: its person's or its own), the root of every
// confined child's: an empty one of its own over each (one inside the other goes with it), with
// every path its launch hands it that lies under one bound back at its own path (launchPaths), and
// its TMPDIR shown at /tmp when nothing it keeps lies under /tmp. A directory the launch
// hands the child whole, or a path that holds it, stays the host's: it is returned in shared, for
// the child's confinement reason. nil when the child has no TMPDIR or nothing is left to cover.
func privateTemp(spec LaunchSpec, env []EnvVar) (temp *confine.PrivateTemp, shared []string) {
	tmp := ""
	for _, v := range env {
		if v.Name == "TMPDIR" {
			tmp = v.Value
			break
		}
	}
	if !filepath.IsAbs(tmp) {
		return nil, nil
	}
	var dirs []string
	for _, dir := range []string{sharedTemp, filepath.Dir(resolvedPath(tmp))} {
		dir = resolvedPath(dir)
		if info, err := os.Stat(dir); err != nil || !info.IsDir() || dir == "/" || slices.Contains(dirs, dir) {
			continue
		}
		dirs = append(dirs, dir)
	}
	var paths []string
	for _, path := range launchPaths(spec, env) {
		if filepath.IsAbs(path) {
			paths = append(paths, filepath.Clean(path), resolvedPath(path))
		}
	}
	var cover []string
	for _, dir := range dirs {
		if slices.ContainsFunc(paths, func(path string) bool { return path == dir || liesIn(dir, path) }) {
			shared = append(shared, dir)
		} else {
			cover = append(cover, dir)
		}
	}
	// One inside another is covered with it.
	cover = slices.DeleteFunc(slices.Clone(cover), func(dir string) bool {
		return slices.ContainsFunc(cover, func(other string) bool { return liesIn(dir, other) })
	})
	if len(cover) == 0 {
		return nil, shared
	}
	var keep []string
	for _, path := range paths {
		if slices.ContainsFunc(cover, func(dir string) bool { return liesIn(path, dir) }) && !slices.Contains(keep, path) {
			keep = append(keep, path)
		}
	}
	// A path inside another kept path comes back with it.
	slices.Sort(keep)
	keep = slices.DeleteFunc(slices.Clone(keep), func(path string) bool {
		return slices.ContainsFunc(keep, func(other string) bool { return liesIn(path, other) })
	})
	temp = &confine.PrivateTemp{Cover: cover, Keep: keep}
	// /tmp is the child's TMPDIR (its person's), so a program that ignores TMPDIR (tmux) puts its
	// sockets where the person's other children find them, unless something kept lies under /tmp.
	if t := resolvedPath(sharedTemp); slices.Contains(cover, t) && !slices.ContainsFunc(keep, func(path string) bool { return liesIn(path, t) }) {
		temp.Tmp = resolvedPath(tmp)
	}
	return temp, shared
}

// launchPaths are the paths a launch hands its child: its working folder and the folder it holds,
// what its confinement grants (read-write, read-only, sealed, no-delete, the read-only handles,
// the files and judged directories it checked), its program with the directories the helper grants
// for it (confine.ProgramReadDirs), the engine's own program, which re-executes itself on the way,
// and the paths its environment names: its TMPDIR, its HOME and a credential broker's locations.
func launchPaths(spec LaunchSpec, env []EnvVar) []string {
	paths := []string{spec.Dir}
	if p := spec.Confinement; p != nil {
		paths = append(append(append(paths, p.ReadWrite...), p.ReadOnly...), p.Sealed...)
	}
	paths = append(paths, spec.ConfinementNoDelete...)
	if spec.ConfinementFolder != nil {
		paths = append(paths, spec.ConfinementFolder.Name())
	}
	for _, f := range spec.ConfinementFiles {
		paths = append(paths, f.Name())
	}
	for _, f := range spec.ConfinementReadFiles {
		paths = append(paths, f.Path)
	}
	for _, d := range spec.ConfinementJudgedDirs {
		paths = append(paths, d.Path)
	}
	if program, err := exec.LookPath(spec.Program); err == nil {
		if program, err = filepath.Abs(program); err == nil {
			paths = append(append(paths, program), confine.ProgramReadDirs(program)...)
		}
	}
	if self, err := os.Executable(); err == nil {
		paths = append(paths, strings.TrimSuffix(self, " (deleted)"))
	}
	for _, v := range env {
		if v.Name == "TMPDIR" || v.Name == envUserHome || credentialEnvName(v.Name) {
			paths = append(paths, v.Value)
		}
	}
	return paths
}

// sharedTempReason is the confinement reason of a child whose launch hands it one of the
// temporary directories every child shares.
func sharedTempReason(dirs []string) string {
	return "it shares " + strings.Join(dirs, " and ") + " with the server's other sessions and terminals, because its launch hands it that directory whole"
}

// liesIn reports whether path lies strictly inside dir.
func liesIn(path, dir string) bool {
	return strings.HasPrefix(path, strings.TrimSuffix(dir, "/")+"/")
}

// withoutEnv is env without the variable name.
func withoutEnv(env []EnvVar, name string) []EnvVar {
	return slices.DeleteFunc(slices.Clone(env), func(v EnvVar) bool { return v.Name == name })
}
