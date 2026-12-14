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
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// Every session and terminal runs as the engine's one user, and Landlock does not govern
// connect(2) to a socket at a path. A child on the host's network may make unix sockets (a
// terminal's tmux, ssh-agent or git over ssh need them), so a socket another session's tool made
// in its TMPDIR, or one the engine made in /tmp, is kept from it only by not being in its view. On
// a server of two or more people every confined child of one person shares that person's TMPDIR
// (childTemp), and the process init of each covers /tmp, /var/tmp and the root of the confined
// children's TMPDIRs with a tmpfs of its own and binds back what its launch hands it (its person's
// TMPDIR among it): another person's TMPDIR is not in its view, its own person's is. At /tmp and
// /var/tmp it gets a tmpfs of that launch alone, which it may write and which goes with it
// (privateTemp): what a program writes there by name no other session or terminal sees, its
// person's included, and it is held to a size (SessionTmpMaxEnv), so it never fills the server's
// disk. A child in a network boundary of its own makes no unix socket at all (its seccomp filter),
// and seccomp cannot judge the path a connect(2) names: it sees the call's registers, not the
// address they point to; it gets the same /tmp and /var/tmp, for its files.

// privateTempEnv carries a child's private temporary directories (confine.PrivateTemp, as JSON)
// from its launch to its process init, which takes it out of the environment before it starts
// anything: the program never sees it. withPrivateProcesses drops any value a launch named itself.
const privateTempEnv = "OLIVARES_PRIVATE_TEMP_V1"

// sharedTemp is the system's temporary directory, where any process of the engine's user that is
// not a confined child (the engine's own helpers among them) may make a socket.
const sharedTemp = "/tmp"

// sharedVarTemp is the system's other temporary directory, the one kept across restarts. Programs
// write to it by name as they do to /tmp (some package managers and installers), and the host's is
// shared with every process of the engine's user as /tmp is: a confined child gets its own there too.
const sharedVarTemp = "/var/tmp"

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

// privateTemp is what a confined child with a private view of processes keeps of /tmp, of /var/tmp
// and of the directory that holds its own TMPDIR (env's first, pr.command's: its person's or its
// own), the root of every confined child's: an empty one of its own over each (one inside another
// goes with it), with every path its launch hands it that lies under one bound back at its own path
// (launchPaths). /tmp and /var/tmp, where nothing kept lies under them, are instead a tmpfs of the
// child's own that it may write (confine.OwnTemp), named spec.ownTemp, which pr.command granted
// under that name, each of size bytes and inodes files and directories. One that something kept
// lies under is returned in notOwn, for the child's confinement reason: it is not writable. A
// directory the launch hands the child whole, or a path that holds it, stays the host's: it is
// returned in shared, for the same reason. nil when the child has no TMPDIR or nothing is left to
// cover.
func privateTemp(spec LaunchSpec, env []EnvVar, size, inodes uint64) (temp *confine.PrivateTemp, shared, notOwn []string) {
	tmp := ""
	for _, v := range env {
		if v.Name == "TMPDIR" {
			tmp = v.Value
			break
		}
	}
	if !filepath.IsAbs(tmp) {
		return nil, nil, nil
	}
	var dirs []string
	for _, dir := range []string{sharedTemp, sharedVarTemp, filepath.Dir(resolvedPath(tmp))} {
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
	// One inside another is covered with it, unless a kept path inside the outer directory
	// contains the inner one and would bring it back whole (for example when TMPDIR is a
	// subdirectory of /tmp that is kept as egress.RuntimeRoot while holding the children's
	// temporary root).
	cover = slices.DeleteFunc(slices.Clone(cover), func(dir string) bool {
		return slices.ContainsFunc(cover, func(other string) bool {
			return liesIn(dir, other) && !slices.ContainsFunc(paths, func(p string) bool { return liesIn(p, other) && liesIn(dir, p) })
		})
	})
	slices.Sort(cover)
	if len(cover) == 0 {
		return nil, shared, nil
	}
	var keep []string
	for _, path := range paths {
		if slices.ContainsFunc(cover, func(dir string) bool { return liesIn(path, dir) }) && !slices.Contains(keep, path) {
			keep = append(keep, path)
		}
	}
	// A path inside another kept path comes back with it, unless a nested cover sits between
	// them and hides the outer path's subtree before binding back what lies under the nested
	// cover.
	slices.Sort(keep)
	keep = slices.DeleteFunc(slices.Clone(keep), func(path string) bool {
		return slices.ContainsFunc(keep, func(other string) bool {
			return liesIn(path, other) && !slices.ContainsFunc(cover, func(dir string) bool { return liesIn(dir, other) && liesIn(path, dir) })
		})
	})
	temp = &confine.PrivateTemp{Cover: cover, Keep: keep}
	// /tmp and /var/tmp are the child's own, so a program that ignores TMPDIR writes where it may (a
	// compiler, a package manager, a shell's here-document, curl -o /tmp/f) and nobody else sees
	// it, unless something kept lies there: what the tmpfs would hide.
	var own []string
	for _, dir := range []string{sharedTemp, sharedVarTemp} {
		dir = resolvedPath(dir)
		switch {
		case !slices.Contains(cover, dir) || slices.Contains(own, dir):
		case spec.ownTemp == "" || slices.ContainsFunc(keep, func(path string) bool { return liesIn(path, dir) }):
			notOwn = append(notOwn, dir)
		default:
			own = append(own, dir)
		}
	}
	if len(own) > 0 {
		temp.Own = &confine.OwnTemp{At: own, Source: spec.ownTemp, Size: size, Inodes: inodes}
		// The label of the person's TMPDIR, which the session's domains write where SELinux runs;
		// none where it does not.
		if label, err := readFolderLabel(tmp); err == nil {
			temp.Own.Label = strings.TrimRight(label, "\x00")
		}
	}
	return temp, shared, notOwn
}

// launchPaths are the paths a launch hands its child: its working folder and the folder it holds,
// what its confinement grants (read-write, read-only, sealed, no-delete, the read-only handles,
// the files and judged directories it checked), its program with the directories the helper grants
// for it (confine.ProgramReadDirs), the engine's own program, which re-executes itself on the way,
// the paths its environment names (its TMPDIR, its HOME and a credential broker's locations) and,
// in a network boundary of its own, where its proxy keeps its sockets, which its network helper
// dials by path (egress.RuntimeRoot: the engine's runtime directory, never /tmp under the engine).
func launchPaths(spec LaunchSpec, env []EnvVar) []string {
	paths := []string{spec.Dir}
	if p := spec.NetworkPolicy; p != nil && !p.PassThrough {
		paths = append(paths, egress.RuntimeRoot())
	}
	if p := spec.Confinement; p != nil {
		paths = append(append(append(paths, p.ReadWrite...), p.ReadOnly...), p.Sealed...)
	}
	paths = append(paths, spec.ConfinementNoDelete...)
	// What the mount layer binds, pins, hides or isolates: it places its mounts by name, after the
	// init made this view.
	m := spec.ConfinementMounts
	paths = append(append(append(append(paths, m.ReadOnly...), m.ReadOnlyFiles...), m.Pin...), m.Hide...)
	for _, iso := range m.Isolate {
		paths = append(paths, iso.Root)
	}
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
	for _, d := range spec.ConfinementJudgedHomes {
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

// notOwnTempReason is the confinement reason of a child whose /tmp or /var/tmp is not its own,
// because its launch hands it a path under it.
func notOwnTempReason(dirs []string) string {
	return "its " + strings.Join(dirs, " and ") + " is not a directory of its own, which it may write, because its launch hands it a path inside (its folder, its program or its temporary directory); it writes its temporary files in its $TMPDIR"
}

// sharedTempReason is the confinement reason of a child whose launch hands it one of the
// temporary directories every child shares.
func sharedTempReason(dirs []string) string {
	return "it shares " + strings.Join(dirs, " and ") + " with the server's other sessions and terminals, because its launch hands it that directory whole"
}

// isDir reports whether path is a directory, not reached through a link at its last name.
func isDir(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.IsDir()
}

// liesIn reports whether path lies strictly inside dir.
func liesIn(path, dir string) bool {
	return strings.HasPrefix(path, strings.TrimSuffix(dir, "/")+"/")
}

// withoutEnv is env without the variable name.
func withoutEnv(env []EnvVar, name string) []EnvVar {
	return slices.DeleteFunc(slices.Clone(env), func(v EnvVar) bool { return v.Name == name })
}
