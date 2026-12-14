// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/sdk/gitlayout"
)

// THE ENGINE'S GIT ON THE REPOSITORY IN A SESSION'S FOLDER. Making, resuming and
// removing a session's worktree and comparing its branch need git to read, and to write,
// the repository inside a registered folder: the engine cannot hand git the bytes, as it
// does for a checkpoint. Git is started in the directory the folder's resolution holds, so
// no name is resolved to reach it. But git goes to its repository once more by the path the
// kernel reports for that directory, which is a name. So the command runs in a Landlock
// domain that grants the held directory through its handle, the directories of the engine's
// own that the command writes, and what git needs to run (confine.EngineGrants): when the
// name leads elsewhere at that step, the kernel refuses what git asks there, the operation
// fails, and nothing is read or written where the name led.
//
// A node that cannot confine has no such boundary, and noticing afterwards does not undo a
// write that landed in another repository. There the engine runs no git in a folder's
// repository: the operation is refused, as every session launch is on such a node.

// engineGitConfines reports whether this node can put the engine's git in that domain. A
// test stands in for a node that cannot.
var engineGitConfines = func() bool { return confine.Probe().Mode == confine.ModeLandlock }

// engineGitUnconfined is that refusal.
var engineGitUnconfined = &runErr{http.StatusBadGateway, "this server cannot confine programs, so the engine runs no Git in a session folder's repository (a session's worktree and its compare); enable Landlock on the engine host and run olivares doctor"}

// folderGit is where and how the engine's own git runs on a held folder's repository.
type folderGit struct {
	folder *resolvedWorkspace
	// write lets git change the folder: its repository's refs, objects and worktree records.
	write bool
	// rw are directories of the engine's own that git may write (the directory session
	// worktrees are made in).
	rw []string
}

// heldGit is the engine's git on the repository of the folder ws holds. It needs a node
// that confines and the folder as a launch handle (holdFolder), and refuses a root that is
// no longer the directory held.
func (ws *resolvedWorkspace) heldGit(write bool, rw ...string) (folderGit, error) {
	if ws == nil || ws.root == nil {
		return folderGit{}, errors.New("sessions: the folder is not held")
	}
	if !engineGitConfines() {
		return folderGit{}, engineGitUnconfined
	}
	if ws.folder == nil {
		if err := ws.holdFolder(); err != nil {
			return folderGit{}, folderRootChanged
		}
	}
	return folderGit{folder: ws, write: write, rw: rw}, nil
}

type heldGitKey struct{}

// in returns ctx for git on the held folder's repository: every git command of this
// package that names the folder's root as its directory (gitRun and the helpers above it)
// is started in the held directory, in the domain, as start starts it.
func (h folderGit) in(ctx context.Context) context.Context {
	return context.WithValue(ctx, heldGitKey{}, h)
}

// heldGitFor is the held folder ctx carries when dir is that folder's root.
func heldGitFor(ctx context.Context, dir string) (folderGit, bool) {
	h, ok := ctx.Value(heldGitKey{}).(folderGit)
	return h, ok && h.folder != nil && dir == h.folder.rootReal
}

// start builds the git command (gitCommand). Like every confined child it sees no other
// person's homes (coverPeoplesHomes): the folders this process names keep, in its view, only
// what its grants lie in.
func (h folderGit) start(ctx context.Context, git string, args []string) (*exec.Cmd, func(), error) {
	policy := h.policy()
	cmd, _, err := confine.EngineCommandInFolder(ctx, policy, h.folder.folder, git, args...)
	if err != nil {
		return nil, nil, err
	}
	_, release, err := coverPeoplesHomes(ctx, cmd, LaunchSpec{}, policy, false, "the server's git in a folder")
	if err != nil {
		return nil, nil, err
	}
	return cmd, release, nil
}

// policy is what the caller grants git: the held folder, read-only unless write, and the
// engine's own directories it writes.
func (h folderGit) policy() confine.Policy {
	f := h.folder
	rw, ro := append([]string{}, h.rw...), []string{f.rootReal}
	if h.write {
		rw, ro = append(rw, f.rootReal), nil
	}
	// A folder that is a linked worktree keeps its Git directories outside it. Where they
	// are is asked of the folder's own .git file, read through the held root: what the
	// folder's name leads to by now does not say where the held folder's repository is.
	// The layout is read at the judged path (ReadReal), so its entry must link back to the
	// held folder itself, not to where the name led while it was read.
	if layout, ok := gitlayout.ReadReal(f.rootReal); ok && layout.Linked() {
		pointer, _ := heldLine(f.root, ".git")
		if dir, found := strings.CutPrefix(pointer, "gitdir: "); found {
			if !filepath.IsAbs(dir) {
				dir = filepath.Join(f.rootReal, dir)
			}
			if resolvedPath(dir) == resolvedPath(layout.GitDir) {
				if h.write {
					rw = append(rw, layout.GitDir, layout.CommonDir)
				} else {
					ro = append(ro, layout.GitDir, layout.CommonDir)
				}
			}
		}
	}
	return confine.Policy{ReadWrite: rw, ReadOnly: ro, Protect: f.protect}
}

// heldConfigInclude names the include key of the held folder's own Git configuration
// ("include.path", "includeif.path"), "" when it has none. Git follows an include before it
// does anything else, the file it names can be anywhere, and the engine's git is granted
// nothing outside the folder: git would stop on it with its own words. The engine reads the
// file through the held root and looks only for the section, to refuse by name first. A
// configuration that is there and cannot be read is an error, never «no include».
func heldConfigInclude(ws *resolvedWorkspace) (string, error) {
	raw, err := heldFile(ws.root, ".git/config", checkpointIgnoreFileMax)
	if errors.Is(err, errNotAFile) {
		return "", nil // no configuration of its own to read: git says what it finds
	}
	if err != nil {
		return "", err
	}
	switch section := configIncludeSection.FindSubmatch(raw); {
	case section == nil:
		return "", nil
	case len(section[1]) > 0:
		return "includeif.path", nil
	}
	return "include.path", nil
}

// configIncludeSection is an [include] or [includeIf …] section header of a Git
// configuration file. It may take a line that only looks like one for one: that refuses a
// repository the engine could have served, never the other way round.
var configIncludeSection = regexp.MustCompile(`(?mi)^[ \t]*\[include(if)?[ \t."\]]`)
