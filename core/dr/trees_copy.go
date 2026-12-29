// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"archive/tar"
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// A folder copy puts what a backup holds of one registered folder into a new subfolder of
// that folder, and touches nothing else: the files that are there stay as they are. It is
// what a person uses to get back a file they deleted yesterday. RestoreSingleFolderAtomic,
// by contrast, replaces the whole folder and is an operator's.
//
// The folder may be in use while the copy is written (a session of the same system account
// can swap a directory for a link at any moment), so every step goes through a held os.Root
// and none through a path.

const (
	// folderCopyPrefix names a copy after the day it was made: restored-20260102.
	folderCopyPrefix = "restored-"
	// folderCopyStaging names the unfinished copy, beside its destination.
	folderCopyStaging = ".olivares-restore-"
	// maxFolderCopyLinks bounds the links a report names; LinksLeftOut counts them all.
	maxFolderCopyLinks = 100
	// maxFolderCopiesADay bounds the search for a free restored-<day>-<n>.
	maxFolderCopiesADay = 1000
)

// ErrFolderCopyExists refuses a copy whose destination is already there: a copy is never
// written on top of anything.
var ErrFolderCopyExists = errors.New("the destination already exists")

// ErrFolderCopyDestination refuses a destination that is not a path inside the folder.
var ErrFolderCopyDestination = errors.New("the destination must be a new subfolder inside the folder")

// FolderCopyLink is a symbolic link the backup holds and the copy left out.
type FolderCopyLink struct {
	Path   string `json:"path"`
	Target string `json:"target"`
}

// FolderCopyReport is what a folder copy wrote.
type FolderCopyReport struct {
	// Dest is the new subfolder, slash separated, relative to the folder.
	Dest  string `json:"dest"`
	Files int    `json:"files"`
	Bytes int64  `json:"bytes"`
	// LinksLeftOut counts the symbolic links the backup holds: a copy makes none. Links
	// names the first of them.
	LinksLeftOut int              `json:"links_left_out"`
	Links        []FolderCopyLink `json:"links,omitempty"`
	// EntriesLeftOut counts the files and folders the caller did not admit.
	EntriesLeftOut int `json:"entries_left_out,omitempty"`
}

// PlanFolderCopy returns the new subfolder a copy goes into, relative to folder and slash
// separated. An empty to is restored-<YYYYMMDD> (now's day in UTC) in parent, or the first
// free restored-<YYYYMMDD>-<n>; any other to must not exist. Nothing is written.
func PlanFolderCopy(folder *os.Root, parent, to string, now time.Time) (string, error) {
	if to != "" {
		dest, err := folderCopyPath(to)
		if err != nil {
			return "", err
		}
		free, err := folderNameFree(folder, dest)
		if err != nil {
			return "", err
		}
		if !free {
			return "", fmt.Errorf("%s: %w", dest, ErrFolderCopyExists)
		}
		return dest, nil
	}
	base := folderCopyPrefix + now.UTC().Format("20060102")
	if parent != "" && parent != "." {
		clean, err := folderCopyPath(parent)
		if err != nil {
			return "", err
		}
		base = path.Join(clean, base)
	}
	for n := 1; n <= maxFolderCopiesADay; n++ {
		dest := base
		if n > 1 {
			dest = fmt.Sprintf("%s-%d", base, n)
		}
		free, err := folderNameFree(folder, dest)
		if err != nil {
			return "", err
		}
		if free {
			return dest, nil
		}
	}
	return "", fmt.Errorf("%s: %w", base, ErrFolderCopyExists)
}

// folderCopyPath is p as a clean path below the folder: never the folder itself, never
// absolute, never with a ".." or a backslash in it.
func folderCopyPath(p string) (string, error) {
	p = strings.TrimSuffix(p, "/")
	if p == "" || hasTraversalSegment(p) || strings.ContainsAny(p, "\\\n\r") || path.IsAbs(p) {
		return "", ErrFolderCopyDestination
	}
	clean := path.Clean(p)
	if clean == "." || !filepath.IsLocal(filepath.FromSlash(clean)) {
		return "", ErrFolderCopyDestination
	}
	return clean, nil
}

func folderNameFree(folder *os.Root, name string) (bool, error) {
	_, err := folder.Lstat(filepath.FromSlash(name))
	switch {
	case err == nil:
		return false, nil
	case errors.Is(err, fs.ErrNotExist):
		return true, nil
	default:
		return false, fmt.Errorf("%w: %w", ErrFolderCopyDestination, err)
	}
}

// RestoreFolderCopy opens the sealed folder tree t of work, an opened bundle that
// VerifyBundleIntegrity accepted, and writes it into dest, a new subfolder of folder that
// PlanFolderCopy gave. Each file is checked against the manifest's digest as it lands, and
// the whole tree before the copy gets its name: a copy that fails leaves nothing behind.
//
// The copy holds folders and regular files only. A symbolic link is left out and named in the
// report, and an entry the archive puts below one, or outside the folder, refuses the copy.
// admit, when set, says which entries the copy may hold, by their slash path in the tree; the
// others are left out and counted. Modes keep their permission bits (never setuid or
// setgid) and times are kept; a folder the backup has no entry for, and one made on the way
// to dest, gets the permission bits of the folder itself. When this process is root, the copy
// belongs to the owner of the folder it lies in.
func RestoreFolderCopy(c *KeyCipher, work string, t Tree, folder *os.Root, dest string, admit func(name string) bool) (rep FolderCopyReport, err error) {
	if c == nil {
		return rep, errors.New("dr: a folder copy requires a KEK")
	}
	if t.Kind != TreeKindFolder {
		return rep, fmt.Errorf("dr: a folder copy takes a registered folder, not %q", t.Kind)
	}
	dest, err = folderCopyPath(dest)
	if err != nil {
		return rep, err
	}
	in, err := OpenTreeMember(work, t)
	if err != nil {
		return rep, err
	}
	defer func() { _ = in.Close() }()

	like, err := folderCopyLookOf(folder)
	if err != nil {
		return rep, err
	}
	above, made, err := openFolderCopyParent(folder, path.Dir(dest), like)
	if err != nil {
		return rep, err
	}
	defer func() {
		_ = above.Close()
		if err != nil {
			removeFolderCopyParents(folder, made)
		}
	}()
	name := path.Base(dest)
	if free, err := folderNameFree(above, name); err != nil {
		return rep, err
	} else if !free {
		return rep, fmt.Errorf("%s: %w", dest, ErrFolderCopyExists)
	}

	staging := folderCopyStaging + rand.Text()
	if err := above.Mkdir(staging, 0o700); err != nil {
		return rep, fmt.Errorf("make the copy's folder: %w", err)
	}
	into, err := above.OpenRoot(staging)
	if err != nil {
		_ = above.Remove(staging)
		return rep, fmt.Errorf("open the copy's folder: %w", err)
	}
	named := false
	defer func() {
		if !named {
			removeFolderCopy(into, above, staging)
		}
		_ = into.Close()
	}()

	w := folderCopyWriter{into: into, admit: admit, links: map[string]bool{}, like: like, dirs: map[string]*tar.Header{".": nil}}
	if err := w.unpack(c, in, t); err != nil {
		return rep, fmt.Errorf("copy %s: %w", t.ID, err)
	}
	if free, err := folderNameFree(above, name); err != nil {
		return rep, err
	} else if !free {
		return rep, fmt.Errorf("%s: %w", dest, ErrFolderCopyExists)
	}
	if err := above.Rename(staging, name); err != nil {
		return rep, fmt.Errorf("name the copy %s: %w", dest, err)
	}
	named = true
	if d, err := above.Open("."); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	w.rep.Dest = dest
	return w.rep, nil
}

// folderCopyLook is the owner and the permission bits of the folder a copy lies in.
type folderCopyLook struct {
	uid, gid int // -1 when this process is not root, and leaves the owner as it is
	mode     fs.FileMode
}

func folderCopyLookOf(folder *os.Root) (folderCopyLook, error) {
	look := folderCopyLook{uid: -1, gid: -1}
	info, err := folder.Stat(".")
	if err != nil {
		return look, err
	}
	look.mode = info.Mode().Perm()
	if treeRestoreAsRoot() {
		if uid, gid, ok := treeOwnerOf(info); ok {
			look.uid, look.gid = uid, gid
		}
	}
	return look, nil
}

// give gives an entry the folder's owner, and mode, through its open handle: by name, an
// entry swapped for a link meanwhile would hand them to another file.
func (l folderCopyLook) give(f *os.File, name string, mode fs.FileMode) error {
	if l.uid >= 0 {
		if err := treeFchown(f, l.uid, l.gid); err != nil {
			return fmt.Errorf("give %s to the folder's owner: %w", name, err)
		}
	}
	return f.Chmod(mode)
}

// openFolderCopyParent opens dir below folder and makes what is missing of it, like the
// folder itself. made names what it made, the highest first; a refusal leaves none of it.
func openFolderCopyParent(folder *os.Root, dir string, like folderCopyLook) (above *os.Root, made []string, err error) {
	defer func() {
		if err != nil {
			removeFolderCopyParents(folder, made)
			err = fmt.Errorf("%w: %w", ErrFolderCopyDestination, err)
		}
	}()
	if dir != "." {
		at := ""
		for step := range strings.SplitSeq(dir, "/") {
			at = path.Join(at, step)
			err := folder.Mkdir(filepath.FromSlash(at), 0o700)
			if errors.Is(err, fs.ErrExist) {
				continue
			}
			if err != nil {
				return nil, made, err
			}
			made = append(made, at)
			if err := giveMadeFolder(folder, at, like); err != nil {
				return nil, made, err
			}
		}
	}
	above, err = folder.OpenRoot(filepath.FromSlash(dir))
	return above, made, err
}

// giveMadeFolder gives the folder just made at name the look of the folder it lies in. A link
// put in its place meanwhile is refused: it could lead to a folder that is someone else's.
func giveMadeFolder(folder *os.Root, name string, like folderCopyLook) error {
	local := filepath.FromSlash(name)
	dir, err := folder.OpenRoot(local) // a folder or nothing: opening a pipe would wait for its writer
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	f, err := dir.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	opened, err := f.Stat()
	if err != nil {
		return err
	}
	there, err := folder.Lstat(local)
	if err != nil {
		return err
	}
	if !there.IsDir() || !os.SameFile(opened, there) {
		return fmt.Errorf("%s changed while it was being made", name)
	}
	return like.give(f, name, like.mode)
}

// removeFolderCopyParents removes the folders a failed copy made on the way to its
// destination, the deepest first. One that holds something by now stays.
func removeFolderCopyParents(folder *os.Root, made []string) {
	for _, name := range slices.Backward(made) {
		local := filepath.FromSlash(name)
		if info, err := folder.Lstat(local); err == nil && info.IsDir() {
			_ = folder.Remove(local)
		}
	}
}

// removeFolderCopy removes an unfinished copy, folders it made read-only included.
func removeFolderCopy(into, above *os.Root, staging string) {
	_ = fs.WalkDir(into.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = into.Chmod(filepath.FromSlash(p), 0o700)
		}
		return nil
	})
	_ = above.RemoveAll(staging)
}

type folderCopyWriter struct {
	into  *os.Root
	admit func(string) bool
	links map[string]bool
	like  folderCopyLook
	// dirs are the folders of the copy, itself included as ".", with the archive's entry of
	// each: nil for one it has no entry for.
	dirs map[string]*tar.Header
	rep  FolderCopyReport
}

func (w *folderCopyWriter) unpack(c *KeyCipher, in io.Reader, t Tree) error {
	pr, pw := io.Pipe()
	go func() { _ = pw.CloseWithError(c.openStream(pw, in)) }()
	defer func() { _ = pr.Close() }()
	sum, size := sha256.New(), &countingWriter{}
	stream := io.TeeReader(pr, io.MultiWriter(sum, size))

	want := make(map[string][]TreeFile, len(t.Files)) // by recordedName: more than one may share it
	for _, f := range t.Files {
		name := recordedName(f.Path)
		want[name] = append(want[name], f)
	}
	seen, given := 0, tarNames{}
	for tr := tar.NewReader(stream); ; {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		name := strings.TrimSuffix(hdr.Name, "/")
		if was, again := given[name]; again {
			files, err := readTreeEntryAgain(tr, hdr, was.kind, name, want)
			if err != nil {
				return err
			}
			given.cameAgain(name)
			seen += files
			continue
		}
		given.add(name, hdr.Typeflag)
		if name == "." && hdr.Typeflag == tar.TypeDir {
			w.dirs[name] = hdr
			continue
		}
		if _, err := joinTreeEntry(string(os.PathSeparator), name); err != nil {
			return err
		}
		if link, below := w.belowLink(name); below {
			return fmt.Errorf("the tar holds %q below %q, which it says is a link", name, link)
		}
		admitted := w.admit == nil || w.admit(name)
		switch hdr.Typeflag {
		case tar.TypeSymlink:
			w.links[name] = true
			w.rep.LinksLeftOut++
			if admitted && len(w.rep.Links) < maxFolderCopyLinks {
				w.rep.Links = append(w.rep.Links, FolderCopyLink{Path: name, Target: hdr.Linkname})
			}
		case tar.TypeDir:
			if !admitted {
				w.rep.EntriesLeftOut++
				continue
			}
			if err := w.makeDir(name); err != nil {
				return err
			}
			w.dirs[path.Clean(name)] = hdr
		case tar.TypeReg:
			recorded := recordedName(name)
			if len(want[recorded]) == 0 {
				return fmt.Errorf("the tar holds %q, which the manifest does not list", name)
			}
			mixed := false
			if db := given.databaseOfAnotherPass(name); db != "" && admitted {
				if mixed, err = w.isSQLiteFile(db); err != nil {
					return err
				}
			}
			is := 0
			if admitted && !mixed {
				is, err = w.file(tr, name, hdr, want[recorded])
			} else {
				if !admitted {
					w.rep.EntriesLeftOut++
				}
				is, _, err = readTreeFile(io.Discard, tr, name, want[recorded])
			}
			if err != nil {
				return err
			}
			want[recorded] = slices.Delete(want[recorded], is, is+1) // each stands for one file of the tar
			seen++
		default:
			return fmt.Errorf("entry %q has unsupported type %q", hdr.Name, string(hdr.Typeflag))
		}
	}
	if _, err := io.Copy(io.Discard, stream); err != nil {
		return err
	}
	if seen != len(t.Files) {
		return fmt.Errorf("the manifest lists %d files and the tar holds %d", len(t.Files), seen)
	}
	if size.n != t.SizeBytes || hex.EncodeToString(sum.Sum(nil)) != t.SHA256 {
		return errors.New("the opened tree does not match its manifest digest")
	}
	// Folders last, the deepest first: writing in one changes its time, and one that is
	// read-only takes no more files.
	deepestFirst := func(a, b string) int { return cmp.Compare(folderCopyDepth(b), folderCopyDepth(a)) }
	for _, name := range slices.SortedFunc(maps.Keys(w.dirs), deepestFirst) {
		if err := w.folder(name, w.dirs[name]); err != nil {
			return err
		}
	}
	return nil
}

// isSQLiteFile says whether the copy holds a SQLite database as name.
func (w *folderCopyWriter) isSQLiteFile(name string) (bool, error) {
	f, err := w.into.Open(filepath.FromSlash(name))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil // left out
	} else if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	return startsAsSQLite(f)
}

func folderCopyDepth(name string) int {
	if name == "." {
		return 0
	}
	return strings.Count(name, "/") + 1
}

// makeDir makes the folder name of the copy and what is missing above it, and remembers each.
func (w *folderCopyWriter) makeDir(name string) error {
	if err := w.into.MkdirAll(filepath.FromSlash(name), 0o700); err != nil {
		return err
	}
	for at := path.Clean(name); at != "."; at = path.Dir(at) {
		if _, known := w.dirs[at]; !known {
			w.dirs[at] = nil
		}
	}
	return nil
}

func (w *folderCopyWriter) belowLink(name string) (string, bool) {
	for at := name; at != "."; at = path.Dir(at) {
		if w.links[at] {
			return at, true
		}
	}
	return "", false
}

// readTreeFile copies the archive's file name from r to w. want are the manifest's files recorded under
// that name; is is the one with the size and digest of what was read.
func readTreeFile(w io.Writer, r io.Reader, name string, want []TreeFile) (is int, size int64, err error) {
	sum := sha256.New()
	size, err = io.Copy(io.MultiWriter(w, sum), r)
	if err != nil {
		return 0, size, err
	}
	digest := hex.EncodeToString(sum.Sum(nil))
	is = slices.IndexFunc(want, func(f TreeFile) bool { return f.SizeBytes == size && f.SHA256 == digest })
	if is < 0 {
		return 0, size, fmt.Errorf("%q does not match its manifest digest", name)
	}
	return is, size, nil
}

// file writes the archive's next file as name, and gives which of want it is (readTreeFile).
func (w *folderCopyWriter) file(r io.Reader, name string, hdr *tar.Header, want []TreeFile) (is int, err error) {
	local := filepath.FromSlash(name)
	if err := w.makeDir(path.Dir(name)); err != nil {
		return 0, err
	}
	f, err := w.into.OpenFile(local, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return 0, err
	}
	is, n, err := readTreeFile(f, r, name, want)
	if err == nil {
		err = w.like.give(f, name, fs.FileMode(hdr.Mode).Perm())
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return 0, err
	}
	w.rep.Files++
	w.rep.Bytes += n
	return is, w.into.Chtimes(local, hdr.ModTime, hdr.ModTime)
}

// folder gives a finished folder of the copy its owner, permission bits and time; one the
// archive has no entry for (hdr nil) gets the permission bits of the folder it lies in.
func (w *folderCopyWriter) folder(name string, hdr *tar.Header) error {
	local := filepath.FromSlash(name)
	f, err := w.into.Open(local)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if hdr == nil {
		return w.like.give(f, name, w.like.mode)
	}
	if err := w.into.Chtimes(local, hdr.ModTime, hdr.ModTime); err != nil {
		return err
	}
	return w.like.give(f, name, fs.FileMode(hdr.Mode).Perm())
}
