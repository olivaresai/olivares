// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// A LINK IN A SESSION'S FOLDER, WHERE SELINUX CONFINES THE ENGINE (olivaresai/olivares).
// The policy lets the engine look at a symbolic link there and remove it, and neither read, make
// nor rename one: one permission both reads a link's text and follows the link, and a link a
// tool left must never lead the engine anywhere. But a checkpoint keeps a link's text, a Ship
// compares it, a rewind puts the link back, and the path of a file a person opens may hold one
// (evalLinks).
//
// So a small system program does that one step, readlink or ln. At its exec the policy moves
// it to the domain of the programs the engine runs, which may read and make links in a
// session's folder and reaches none of the engine's own files. It starts in the directory that
// holds the link, through the engine's handle on it, and is given a plain name: it resolves no
// path. Everywhere else the engine does the step itself. It also does so here when the program
// could not, and the error is then the kernel's answer to the engine.

const (
	// heldLinksAtOnce is how many names one readlink is given: at most 256 KB of arguments.
	heldLinksAtOnce = 1000
	// linksInAPath is how many links one path may go through, and pathMax how long it may be,
	// both as in the kernel.
	linksInAPath = 40
	pathMax      = 4096
)

// readHeldLink is root.Readlink(name).
func readHeldLink(ctx context.Context, root *os.Root, name string) (string, error) {
	if texts := readLinksApart(ctx, root, path.Dir(name), path.Base(name)); len(texts) == 1 {
		return texts[0], nil
	}
	return root.Readlink(name)
}

// readLinksApart is what readlink says of the links names in the directory dir of root, in
// their order. It is nil unless the program read every one, and where it is not needed.
func readLinksApart(ctx context.Context, root *os.Root, dir string, names ...string) []string {
	if !selinuxEngineConfined() {
		return nil
	}
	at, err := root.Open(dir)
	if err != nil {
		return nil
	}
	defer at.Close()
	out, ok := linkProgram(ctx, at, "readlink", append([]string{"-z", "--"}, names...)...)
	texts := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	if !ok || len(texts) != len(names) {
		return nil
	}
	return texts
}

// putLink puts a link that leads to to at the name, replacing what is there. Where SELinux
// confines the engine it cannot give a link another name, so what stands there goes first, as
// any removal does, and the link is made at its own name, which must be free by then.
func (e *namedEntry) putLink(to string) error {
	if !selinuxEngineConfined() {
		tmp := asideName()
		if err := unix.Symlinkat(to, int(e.dir.Fd()), tmp); err != nil {
			return err
		}
		return e.putStaged(tmp, false)
	}
	if e.exists {
		if err := e.remove(false); err != nil {
			return err
		}
	}
	// A rewind that has begun goes on when its request ends.
	if _, ok := linkProgram(context.Background(), e.dir, "ln", "-s", "-T", "--", to, e.base); ok {
		return nil
	}
	return unix.Symlinkat(to, int(e.dir.Fd()), e.base)
}

// evalLinks is filepath.EvalSymlinks(p) for an absolute path p. Where SELinux confines the
// engine it looks up one name after the other and reads the text of each link with
// readHeldLink, so the engine follows no link. The answer is a path, which the caller judges.
func evalLinks(p string) (string, error) {
	if !selinuxEngineConfined() {
		return filepath.EvalSymlinks(p)
	}
	at, links := "/", 0
	for p != "" {
		var name string
		name, p, _ = strings.Cut(p, "/")
		switch name {
		case "", ".":
			continue
		case "..":
			at = filepath.Dir(at)
			continue
		}
		info, err := os.Lstat(filepath.Join(at, name))
		switch {
		case err != nil:
			return "", err
		case info.Mode()&fs.ModeSymlink == 0:
			if p != "" && !info.IsDir() {
				return "", syscall.ENOTDIR
			}
			at = filepath.Join(at, name)
			continue
		case links == linksInAPath:
			return "", syscall.ELOOP
		}
		links++
		dir, err := os.OpenRoot(at)
		if err != nil {
			return "", err
		}
		to, err := readHeldLink(context.Background(), dir, name)
		_ = dir.Close()
		if err != nil {
			return "", err
		}
		if filepath.IsAbs(to) {
			at = "/"
		}
		p = to + "/" + p
	}
	return at, nil
}

// existingAncestor is deepestExistingAncestor(abs) where SELinux confines the engine. It goes
// from the top and looks up each name where the ones before it lead, so the text of a link is
// read once, and not again for every folder that is still to be made.
func existingAncestor(abs string) (string, error) {
	dir := filepath.Dir(abs)
	if len(dir) >= pathMax {
		return "", syscall.ENAMETOOLONG
	}
	found, at := "/", "/"
	for name := range strings.SplitSeq(dir[1:], "/") {
		at = filepath.Join(at, name)
		info, err := os.Lstat(at)
		if errors.Is(err, fs.ErrNotExist) {
			return found, nil
		}
		if err == nil && info.Mode()&fs.ModeSymlink != 0 {
			at, err = evalLinks(at)
		}
		if err != nil {
			return "", err
		}
		found = filepath.Join(found, name)
	}
	return found, nil
}

// linkProgram runs a system program in the directory at and reports whether it did all it was
// asked.
func linkProgram(ctx context.Context, at *os.File, program string, args ...string) (string, bool) {
	file, err := exec.LookPath(program)
	if err != nil {
		return "", false
	}
	ctx, cancel := context.WithTimeout(ctx, worktreeGitTimeout)
	defer cancel()
	// #nosec G204 -- readlink or ln, found in PATH and run without a shell; what the folder names follows "--".
	cmd := exec.CommandContext(ctx, file, args...)
	// The program's own copy of the handle: the directory held, whatever its name leads to now.
	cmd.Dir = "/proc/self/fd/" + strconv.Itoa(int(at.Fd()))
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C"}
	cmd.WaitDelay = worktreeGitWaitDelay
	out, err := cmd.Output()
	return string(out), err == nil
}
