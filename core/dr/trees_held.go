// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// A restore works in folders it holds open (heldDir), each opened from the one above it, and never a link.
// What it makes, renames, removes, or gives an owner, a mode, an ACL or a time is an entry of a folder it
// holds, and not what a path leads to: an account that may write on the way can put a link there at any
// moment, also between a look at a path and its use. An undo works the same way (RestoredFolders).

// errNotPlainDir says that there is something else, a link for example, where a restore needs a folder.
var errNotPlainDir = errors.New("is not a plain directory; the entry would be written through it")

// errNotPlainFile says that there is something else, a link for example, where a file is to be read.
var errNotPlainFile = errors.New("is not a file")

// RestoredEntry is what a look at a path finds: its type and mode, its time, and what it points to when it
// is a link.
type RestoredEntry struct {
	Mode    fs.FileMode
	ModTime time.Time
	Link    string
}

// DirMode is the mode of e, a folder at path; false when it is none.
func (e RestoredEntry) DirMode(path string) (TreeDirMode, bool) {
	return TreeDirMode{Path: path, Mode: e.Mode & treeDirModeBits}, e.Mode.IsDir()
}

// at is the path of the entry name of d, for the messages and the report.
func (d heldDir) at(name string) string { return filepath.Join(d.path, name) }

// enter opens the folder rel of d, one name at a time. With rep it makes what is missing, with mode 0700,
// and notes it in rep.Wrote. The caller closes the folder it returns.
func (d heldDir) enter(rel string, rep *TreeRestoreReport) (heldDir, error) {
	in, err := d.again()
	for _, name := range splitRelSegments(rel) {
		if err != nil {
			break
		}
		above := in
		in, err = above.openDir(name)
		if rep != nil && errors.Is(err, fs.ErrNotExist) {
			if err = above.mkdir(name); err == nil {
				rep.Wrote = append(rep.Wrote, above.at(name))
				in, err = above.openDir(name)
			}
		}
		above.close()
	}
	return in, err
}

// TreeDest is a destination of a restore: the path it was given, and that path without the links on the
// way, as the restore reached it (TreeTarget.Real).
type TreeDest struct {
	Dest string `json:"dest"`
	Real string `json:"real"`
}

// ErrFolderReplaced is fs.ErrNotExist for an entry of a restored folder that has something else in its place.
var ErrFolderReplaced = fmt.Errorf("something else is in the place of its folder: %w", fs.ErrNotExist)

// RestoredFolders reaches the entries of the folders that a restore into Dests writes in, to note what is there
// first and to take back what it wrote: each folder by the way the restore goes, and through no link. By its
// path an undo would remove and rename the files of the same names where a link leads that was put there since.
// Where something else is in the place of the folder of an entry, or of one above it, nothing is found or done
// (ErrFolderReplaced), and Left names the folder. Close it after use.
type RestoredFolders struct {
	Dests []TreeDest
	in    heldDir         // the folder of the last entry, held while the next one is in it too
	inWay string          // the way it was opened by
	left  map[string]bool // the folders with something else in their place
}

// Lstat is what is at p.
func (r *RestoredFolders) Lstat(p string) (RestoredEntry, error) {
	in, err := r.hold(p)
	if err != nil {
		return RestoredEntry{}, err
	}
	return in.lstat(filepath.Base(p))
}

// IsSQLiteFile reports whether the file at p is a SQLite database. One this account may not read is not: no
// program of its own keeps a log beside it.
func (r *RestoredFolders) IsSQLiteFile(p string) (bool, error) {
	in, err := r.hold(p)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return isSQLiteFile(in, filepath.Base(p))
}

// Remove removes the file, the link or the empty folder at p.
func (r *RestoredFolders) Remove(p string) error {
	in, err := r.hold(p)
	if err != nil {
		return err
	}
	return in.remove(filepath.Base(p))
}

// Rename renames the entry at from, which is in the folder of to.
func (r *RestoredFolders) Rename(from, to string) error {
	in, err := r.hold(to)
	if err != nil {
		return err
	}
	return in.rename(filepath.Base(from), filepath.Base(to))
}

// Reopen gives the folders a restore found (before) their modes again, and lets this account write in those
// it made, outermost first: the backup's modes may not let it take back what the restore wrote in them. A
// folder noted twice was in two trees of the restore, and the first mode is the one it had. One that has
// something else in its place, or in that of a folder above it, is left. A mode it cannot set is not an
// error here: the restore could not set it either, or the step that needs it says so.
func (r *RestoredFolders) Reopen(before []TreeDirMode, made []string) {
	want := make(map[string]fs.FileMode, len(before))
	var paths []string
	for _, d := range before {
		if _, noted := want[d.Path]; !noted {
			want[d.Path] = d.Mode
			paths = append(paths, d.Path)
		}
	}
	for _, p := range made {
		delete(want, p) // a later tree of the restore found it as an earlier one had made it
	}
	paths = append(paths, made...)
	slices.SortStableFunc(paths, func(a, b string) int { return len(a) - len(b) })
	for _, p := range paths {
		there, _ := r.Lstat(p)
		now, is := there.DirMode(p)
		if !is {
			continue
		}
		mode, found := want[p]
		if !found {
			mode = now.Mode | 0o700
		}
		if now.Mode == mode {
			continue
		}
		if in, err := r.hold(p); err == nil {
			_ = in.chmodDir(filepath.Base(p), mode)
		}
	}
}

// Left names the folders with something else in their place, but for those in one it names.
func (r *RestoredFolders) Left() error {
	var errs []error
	for _, dir := range slices.Sorted(maps.Keys(r.left)) {
		if !r.left[filepath.Dir(dir)] {
			errs = append(errs, fmt.Errorf("what the restore wrote in %s is not taken back: something else, such as a link, is in the place of that folder, or of one above it", dir))
		}
	}
	return errors.Join(errs...)
}

// Close closes the folder it holds.
func (r *RestoredFolders) Close() {
	r.in.close()
	r.in = heldDir{}
}

// hold opens the folder of the entry at p.
func (r *RestoredFolders) hold(p string) (heldDir, error) {
	dir, way := filepath.Dir(p), r.way(p)
	if r.in.path == dir && r.inWay == way {
		return r.in, nil
	}
	r.Close()
	in, err := openTreeWay(dir, way)
	if errors.Is(err, errNotPlainDir) {
		if r.left == nil {
			r.left = map[string]bool{}
		}
		r.left[dir] = true
		err = &fs.PathError{Op: "open", Path: dir, Err: ErrFolderReplaced}
	}
	if err != nil {
		return heldDir{}, err
	}
	r.in, r.inWay = in, way
	return in, nil
}

// way is the path without links by which the restore reached the folder of the entry at p: a folder of a
// destination, or the one above it where the restore made p on the way there. "" when it is neither, or the
// restore did not note its destinations: the folder is then reached as its path leads.
func (r *RestoredFolders) way(p string) string {
	dir, way, nearest := filepath.Dir(p), "", 0
	for _, d := range r.Dests {
		if d.Real == "" {
			continue
		}
		if rel, err := filepath.Rel(d.Dest, dir); err == nil && filepath.IsLocal(rel) && len(d.Dest) > nearest {
			way, nearest = filepath.Join(d.Real, rel), len(d.Dest)
		}
		// p is this destination or above it: what the restore made there, and all it made from there down, is
		// no link, so both paths end in the same names.
		if rel, err := filepath.Rel(p, d.Dest); err == nil && filepath.IsLocal(rel) && nearest == 0 {
			if above, ok := strings.CutSuffix(d.Real, string(filepath.Separator)+filepath.Join(filepath.Base(p), rel)); ok {
				way = above
			}
		}
	}
	return way
}
