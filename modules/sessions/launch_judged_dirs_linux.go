// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/sdk/gitlayout"
)

// linkedGitDirsJudged names a linked worktree's two Git directories (its entry and the
// repository's common directory, which lie outside the folder) as they are now, read for the
// folder judged at root (gitlayout.ReadReal). Each is opened with no link in any of its names,
// and the held entry must still link back to root/.git and lie in the held common directory's
// worktrees/: the identities recorded are of the directories that belong to this folder. A
// directory that cannot be held so gets an identity nothing matches, and the helper refuses
// the launch rather than grant it by name (LaunchSpec.ConfinementJudgedDirs).
func linkedGitDirsJudged(root string, layout gitlayout.Layout) []confine.ReadFile {
	unjudged := []confine.ReadFile{{Path: layout.GitDir}, {Path: layout.CommonDir}}
	entry, err := confine.OpenDirectory(layout.GitDir)
	if err != nil {
		return unjudged
	}
	defer entry.Close()
	common, err := confine.OpenDirectory(layout.CommonDir)
	if err != nil {
		return unjudged
	}
	defer common.Close()
	if !entryLinksBack(entry, layout.GitDir, filepath.Join(root, ".git")) {
		return unjudged
	}
	var up, worktrees unix.Stat_t
	if unix.Fstatat(int(entry.Fd()), "..", &up, unix.AT_SYMLINK_NOFOLLOW) != nil ||
		unix.Fstatat(int(common.Fd()), "worktrees", &worktrees, unix.AT_SYMLINK_NOFOLLOW) != nil ||
		up.Dev != worktrees.Dev || up.Ino != worktrees.Ino {
		return unjudged
	}
	entryInfo, err := entry.Stat()
	if err != nil {
		return unjudged
	}
	commonInfo, err := common.Stat()
	if err != nil {
		return unjudged
	}
	return []confine.ReadFile{confine.ReadFileOf(layout.GitDir, entryInfo), confine.ReadFileOf(layout.CommonDir, commonInfo)}
}

// entryLinksBack reports whether the worktree entry entry holds names dotgit in its gitdir
// file, read through the held entry with no link followed, as gitlayout reads it.
func entryLinksBack(entry *os.File, entryPath, dotgit string) bool {
	fd, err := unix.Openat(int(entry.Fd()), "gitdir", unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return false
	}
	f := os.NewFile(uintptr(fd), filepath.Join(entryPath, "gitdir"))
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return false
	}
	const limit = 8192
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(raw) > limit {
		return false
	}
	path := strings.TrimRight(string(raw), "\r\n")
	if path == "" || strings.ContainsAny(path, "\r\n\x00") {
		return false
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(entryPath, path)
	}
	if filepath.Clean(path) == dotgit {
		return true
	}
	resolved, err := filepath.EvalSymlinks(path)
	return err == nil && resolved == dotgit
}
