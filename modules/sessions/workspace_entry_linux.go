// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func renameNoReplace(fromDir int, from string, toDir int, to string) error {
	return unix.Renameat2(fromDir, from, toDir, to, unix.RENAME_NOREPLACE)
}

// dirIs reports whether the open directory dir is the one at resolved now (errRootChanged
// otherwise), by the path the kernel gives it. A folder that takes two spellings for one name
// may know it by the other: then resolved must lead to it with no link on the way, which the
// kernel answers in one step, so a name swapped for a link and back is never taken for it.
func dirIs(dir *os.File, resolved string) error {
	at, err := openedPath(dir)
	if err != nil || at == resolved {
		return err
	}
	fd, err := unix.Openat2(unix.AT_FDCWD, resolved, &unix.OpenHow{Flags: unix.O_PATH | unix.O_DIRECTORY | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return errRootChanged
	}
	defer unix.Close(fd)
	var now, held unix.Stat_t
	if unix.Fstat(fd, &now) != nil || unix.Fstat(int(dir.Fd()), &held) != nil || statID(&now) != statID(&held) {
		return errRootChanged
	}
	return nil
}

// mountTable is the server's mounts by their ID: which part (root) of which file system
// (dev) stands at point. The device is the file system's, as mountinfo gives it; a stat of
// a Btrfs subvolume gives another.
type mountTable map[string]mountPoint

type mountPoint struct{ dev, root, point string }

func readMounts() (mountTable, error) {
	raw, err := os.ReadFile(mountinfoPath)
	if err != nil {
		return nil, err
	}
	table := mountTable{}
	for line := range strings.Lines(string(raw)) {
		if f := strings.Fields(line); len(f) > 4 {
			table[f[0]] = mountPoint{dev: f[2], root: unescapeMount(f[3]), point: unescapeMount(f[4])}
		}
	}
	return table, nil
}

// unescapeMount undoes the octal escapes of a mountinfo path (space, tab, newline, \).
func unescapeMount(s string) string {
	return strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(s)
}

// place is where dir, open at the path at, is in its own file system: the same place
// whatever mount it was reached through.
func (t mountTable) place(dir *os.File, at string) (fsPlace, error) {
	id, err := mountID(dir)
	if err != nil {
		return fsPlace{}, err
	}
	mp, ok := t[id]
	if !ok || !within(mp.point, at) {
		return fsPlace{}, fmt.Errorf("mount %s of %s is not among the server's mounts", id, at)
	}
	rel, err := filepath.Rel(mp.point, at)
	return fsPlace{dev: mp.dev, path: filepath.Join(mp.root, rel)}, err
}

// showsBelow reports whether a mount below the path at shows a part of the place p, or p a
// part of it.
func (t mountTable) showsBelow(at string, p fsPlace) bool {
	for _, mp := range t {
		if mp.point != at && within(at, mp.point) && mp.dev == p.dev && (within(mp.root, p.path) || within(p.path, mp.root)) {
			return true
		}
	}
	return false
}

// shows reports whether what stands at the path at is a mount of the place p or of a part of
// it. A single file can be mounted too, and such a file is written in place.
func (t mountTable) shows(at string, p fsPlace) bool {
	for _, mp := range t {
		if mp.point == at && mp.dev == p.dev && within(p.path, mp.root) {
			return true
		}
	}
	return false
}

// mountID is the ID of the mount dir was opened through, as the kernel tells it.
func mountID(dir *os.File) (string, error) {
	raw, err := os.ReadFile("/proc/self/fdinfo/" + strconv.Itoa(int(dir.Fd())))
	if err != nil {
		return "", err
	}
	_, id, ok := strings.Cut(string(raw), "mnt_id:")
	if !ok {
		return "", fmt.Errorf("the kernel does not tell the mount of an open folder")
	}
	id, _, _ = strings.Cut(id, "\n")
	return strings.TrimSpace(id), nil
}

// sameMount reports whether two open directories were reached through one mount.
func sameMount(a, b *os.File) (bool, error) {
	at, err := mountID(a)
	if err != nil {
		return false, err
	}
	bt, err := mountID(b)
	return at == bt, err
}
