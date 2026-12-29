// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"os"
	"path/filepath"
	"strings"
)

// A folder other people may write (resolvedWorkspace.shared) keeps its Git directories out of every
// write the engine makes in it for a caller: the folder's file API (write, upload, mkdir, move,
// delete) and a session tool's file requests (acp_fs.go). What one person put in a repository's
// hooks or configuration (a hook, core.fsmonitor, core.pager, core.sshCommand, a filter driver)
// would run in another person's next git command, in that person's terminal, with that person's
// own vendor logins (withOwnLogins). A terminal and an SFTP session of the folder see its root
// repository's hooks and configuration read-only (folderChildSpec); these writes are the engine's
// own, outside both, so they are refused here, for every repository in the folder.

// gitPathRefusal is the 403 a refused write answers.
const gitPathRefusal = "this folder is shared with other people, so its Git directories (.git, and the files of a bare repository) cannot be changed through the file API"

// gitControlPath reports whether realPath, a path in the folder rootReal resolved through every link
// along its existing part (realTarget), belongs to a Git directory: it has a .git component, in any
// letter case (a repository's, a nested one's, a linked worktree's, its .git file), or it lies inside
// a directory Git takes for a repository by its content (isGitDirectory: a bare repository, a
// separate Git directory), the folder itself included.
func gitControlPath(rootReal, realPath string) bool {
	rel, err := filepath.Rel(rootReal, realPath)
	if err != nil || !filepath.IsLocal(rel) {
		return false
	}
	if hasGitComponent(rel) {
		return true
	}
	for dir := filepath.Dir(realPath); within(rootReal, dir); dir = filepath.Dir(dir) {
		if isGitDirectory(dir) {
			return true
		}
		if dir == rootReal {
			break
		}
	}
	return false
}

// hasGitComponent reports whether the relative path rel names .git, in any letter case, as one of
// its components.
func hasGitComponent(rel string) bool {
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if strings.EqualFold(part, ".git") {
			return true
		}
	}
	return false
}

// isGitDirectory reports whether dir is a Git directory by what it holds, as Git judges one: a HEAD
// file beside the objects and refs directories. A link counts for any of the three, wherever it
// leads: a repository may keep its objects elsewhere, and this rule follows no link to look.
func isGitDirectory(dir string) bool {
	head, err := os.Lstat(filepath.Join(dir, "HEAD"))
	if err != nil || !head.Mode().IsRegular() && head.Mode()&os.ModeSymlink == 0 {
		return false
	}
	for _, sub := range []string{"objects", "refs"} {
		if info, err := os.Lstat(filepath.Join(dir, sub)); err != nil || !info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
			return false
		}
	}
	return true
}

// refuseGitPath answers a file-API change of rel, the path the request names, which the folder's
// jail admitted as abs: in a shared folder, a path of a Git directory is refused with 403, judged on
// the name asked for, as given, and on where its existing part leads.
func (ws *resolvedWorkspace) refuseGitPath(rel, abs string) error {
	if !ws.shared() {
		return nil
	}
	return refuseGitAt(ws.rootReal, rel, realTarget(abs))
}

// refuseGitEntry is refuseGitPath for a delete or a move, which act on the entry named and never on
// what it leads to (jailEntry): the entry's directory is judged by where it leads, as every path
// is, and the entry by its own name. So a link that leads into a Git directory is an entry outside
// it, and removing or renaming the link changes nothing there; an entry that lies in a Git
// directory, or is named .git, is refused whatever it is.
func (ws *resolvedWorkspace) refuseGitEntry(rel string, entry *namedEntry) error {
	if !ws.shared() {
		return nil
	}
	return refuseGitAt(ws.rootReal, rel, filepath.Join(realTarget(filepath.Dir(entry.abs)), filepath.Base(entry.abs)))
}

func refuseGitAt(rootReal, rel, realPath string) error {
	if hasGitComponent(filepath.Clean(filepath.FromSlash(rel))) || gitControlPath(rootReal, realPath) {
		return forbiddenErr(gitPathRefusal)
	}
	return nil
}
