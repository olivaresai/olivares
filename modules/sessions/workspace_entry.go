// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// workspace_entry.go is the one way the engine removes, renames, replaces or creates a file
// of a folder: the delete, move and write of the file API, an agent's write
// (acp_fs.go) and the rewind of a checkpoint. A request resolves the entry it names once,
// to its open directory and its name there (namedEntry); the legal holds and the retention
// periods are decided on that directory and on what stands at the name
// (Module.guardEntries), and the act is done on that same open directory (remove, put,
// write). No path is resolved again in between.
//
// Three rules hold in every act:
//   - what nobody judged is never destroyed: the zero recordsRule keeps everything;
//   - a name that was free is taken only while it is free;
//   - where the organization keeps files, what stands at the name is first moved aside to a
//     name nobody uses and judged there, so a file swapped in meanwhile is put back, never
//     destroyed.

var (
	// errEntryChanged: what stands at the name is not what the request was judged for.
	errEntryChanged = conflictErr("the file or folder changed while it was being changed here; list the folder again")
	// errOtherMount: a subtree to remove holds another mount.
	errOtherMount = conflictErr("a folder in it is a mount point; unmount it first. Nothing in the mount was removed")
	// errNoReplacement: the file has another hard link, and its folder or its owner does not
	// let the engine put an equal file in its place; writing in it would change the other link.
	errNoReplacement = forbiddenErr("this file has another hard link and cannot be replaced by an equal file here (its folder, owner or attributes do not allow it), so it is not changed")
	// errKeptNoRename: only a file system without an atomic rename that replaces nothing.
	errKeptNoRename = conflictErr("this folder keeps its files, and its file system cannot give a folder a new name without the risk of replacing one; nothing was moved")
)

// fileID is a file or a directory whatever its name: its device and its inode.
type fileID struct{ dev, ino uint64 }

func statID(st *unix.Stat_t) fileID { return fileID{dev: uint64(st.Dev), ino: st.Ino} }

func statMtime(st *unix.Stat_t) time.Time { return time.Unix(st.Mtim.Unix()) }

func statIsDir(st *unix.Stat_t) bool { return st.Mode&unix.S_IFMT == unix.S_IFDIR }

func statIsRegular(st *unix.Stat_t) bool { return st.Mode&unix.S_IFMT == unix.S_IFREG }

// namedEntry is the directory entry a request names, to act on the entry itself: a link is
// the link, never what it leads to. dir holds the entry's directory, where the jail resolved
// it, so the entry is reached from that directory and not through a path that can be made to
// lead elsewhere after it was judged.
type namedEntry struct {
	root   *os.Root // the folder, held by the request
	dir    *os.File // the open directory; nil when it is not there
	dirAbs string   // the canonical path the jail judged dir at
	base   string   // the entry's name in dir, as the request gave it
	abs    string   // dirAbs and base: what the guards judge
	name   string   // abs as a name below the folder's root

	// What stood at the name when it was last looked at (look), and what the organization
	// keeps there (Module.guardEntries).
	exists bool
	st     unix.Stat_t
	rule   recordsRule
	// exact: the request named the version of the file that stands (If-Match), so one changed
	// since, in place too, is not replaced (412).
	exact bool
	// noRename: a file that stands is written where it stands. Nothing may be deleted from its
	// folder, or a new file beside it is outside what may be written.
	noRename bool
	// kept are the kept folders by their directory, for a subtree that holds one; keptBelow
	// says that this entry's does.
	kept      map[fileID]recordsRule
	keptBelow bool

	// stageReader and inPlaceFile allow tests to inject mid-write I/O failures without
	// duplicating namedEntry's production write path. Nil in production.
	stageReader func([]byte) io.Reader
	inPlaceFile func(*os.File) contentFile
}

func (e *namedEntry) close() {
	if e != nil && e.dir != nil {
		_ = e.dir.Close()
	}
}

func (e *namedEntry) isDir() bool { return e.exists && statIsDir(&e.st) }

func (e *namedEntry) isRegular() bool { return e.exists && statIsRegular(&e.st) }

// look reads what stands at the name now, a link as the link.
func (e *namedEntry) look() error {
	e.exists, e.st = false, unix.Stat_t{}
	if e.dir == nil {
		return nil
	}
	err := unix.Fstatat(int(e.dir.Fd()), e.base, &e.st, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	e.exists = err == nil
	return err
}

// inPlace reports whether dir is still the directory at its name below the held folder.
func (e *namedEntry) inPlace() bool {
	now, _, err := openDirBelow(e.root, filepath.Dir(e.name), false)
	if err != nil {
		return false
	}
	defer now.Close()
	var at, held unix.Stat_t
	return unix.Fstat(int(now.Fd()), &at) == nil && unix.Fstat(int(e.dir.Fd()), &held) == nil && statID(&at) == statID(&held)
}

// again looks once more, just before an act, and reports whether the same thing still
// stands at the name. What is asked about the entry by its place (the folder's Git rule, the
// allowed subpaths) holds for that place only, so the request acts while the directory is
// there in the folder it holds, or not at all: one renamed or swapped away since is a path
// that no longer leads to the entry (errFileNotExist). The rule is of what was judged, so it
// goes when that did.
func (e *namedEntry) again() (same bool, err error) {
	if e.dir == nil || !e.inPlace() {
		return false, errFileNotExist
	}
	stood, was := e.exists, e.st
	if err := e.look(); err != nil {
		return false, err
	}
	same = e.exists == stood && statID(&e.st) == statID(&was)
	if e.exact && (!same || !sameVersion(&e.st, &was)) {
		return false, &versionErr{http.StatusPreconditionFailed, msgChanged, ""}
	}
	if !same {
		e.rule = recordsRule{}
	}
	return same, nil
}

// sameVersion reports whether two looks at one file saw the same bytes, as far as its size and
// its time of last change tell.
func sameVersion(a, b *unix.Stat_t) bool { return a.Size == b.Size && a.Mtim == b.Mtim }

// unchanged is again for a request that names a thing which must still be that thing: a
// delete, and what a move moves.
func (e *namedEntry) unchanged() error {
	same, err := e.again()
	switch {
	case err != nil:
		return err
	case !e.exists:
		return errFileNotExist
	case !same:
		return errEntryChanged
	}
	return nil
}

// asideName is a name in a folder that nobody else uses.
func asideName() string { return ".olivares-" + rand.Text() + ".tmp" }

// refuses is why the organization keeps what stands at name in the entry's directory, or a
// thing below it, or nil.
func (e *namedEntry) refuses(name string) error {
	if !e.rule.keeps() && !e.keptBelow {
		return nil
	}
	return keptIn(e.dir, name, e.rule, e.kept)
}

// remove removes what stands at the name: a file, a link (the link alone), an empty folder,
// or with recursive a folder and everything in it.
func (e *namedEntry) remove(recursive bool) error {
	if err := e.unchanged(); err != nil {
		return err
	}
	name, err := e.take()
	if err != nil {
		return err
	}
	if recursive {
		err = removeTree(e.dir, name, e.rule, e.kept)
	} else {
		err = removeName(e.dir, name, e.isDir())
	}
	return e.giveBack(name, err)
}

// take gives what stands at the name for an act that ends it there, and returns the name it
// has now. Where nothing is kept that is its own. Where something is, the thing is moved
// aside first and judged where nobody else reaches it by name: a kept one is put back.
func (e *namedEntry) take() (string, error) {
	if !e.rule.judged {
		return "", legalHoldUnavailableErr()
	}
	if !e.rule.keeps() && !e.keptBelow {
		return e.base, nil
	}
	aside, was := asideName(), statID(&e.st)
	if err := unix.Renameat(int(e.dir.Fd()), e.base, int(e.dir.Fd()), aside); err != nil {
		return "", err
	}
	err := e.refuses(aside)
	if err == nil {
		var st unix.Stat_t
		if err = unix.Fstatat(int(e.dir.Fd()), aside, &st, unix.AT_SYMLINK_NOFOLLOW); err == nil && statID(&st) != was {
			err = errEntryChanged
		}
	}
	return aside, e.giveBack(aside, err)
}

// giveBack puts what take moved aside back at its name when the act on it failed with err,
// and returns err. A name taken by somebody else meanwhile stays theirs, and the answer says
// where the thing is.
func (e *namedEntry) giveBack(aside string, err error) error {
	if err == nil || aside == e.base {
		return err
	}
	back := renameNew(e.dir, aside, e.dir, e.base)
	if errors.Is(back, errors.ErrUnsupported) && e.look() == nil && !e.exists {
		back = unix.Renameat(int(e.dir.Fd()), aside, int(e.dir.Fd()), e.base)
	}
	if back != nil && !errors.Is(back, fs.ErrNotExist) {
		return conflictErr("the file or folder could not be put back under its name, which was taken meanwhile; it is in the same folder as " + aside)
	}
	return err
}

// put gives the thing named from in fromDir the entry's name. A free name is taken only
// while it is free (EEXIST otherwise, nameTaken); with onlyNew nothing is ever replaced. What
// stands at the name is replaced as rename(2) does: a link as the link, a folder only when
// it is empty and by a folder.
func (e *namedEntry) put(fromDir *os.File, from string, onlyNew bool) error {
	if _, err := e.again(); err != nil {
		return err
	}
	rename := func() error { return unix.Renameat(int(fromDir.Fd()), from, int(e.dir.Fd()), e.base) }
	if onlyNew || !e.exists {
		err := renameNew(fromDir, from, e.dir, e.base)
		if errors.Is(err, errors.ErrUnsupported) && !onlyNew && !e.rule.keeps() {
			return rename() // nothing is kept here: as rename(2) does
		}
		return err
	}
	if !e.rule.judged {
		return unix.EEXIST // the caller has it judged
	}
	if !e.rule.keeps() && !e.keptBelow {
		return rename()
	}
	var st unix.Stat_t
	if err := unix.Fstatat(int(fromDir.Fd()), from, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if statIsDir(&st) != e.isDir() {
		return unix.ENOTDIR
	}
	aside, err := e.take()
	if err != nil {
		return err
	}
	if e.isDir() {
		if err := removeName(e.dir, aside, true); err != nil {
			return e.giveBack(aside, err)
		}
		return e.put(fromDir, from, true)
	}
	if err := renameNew(fromDir, from, e.dir, e.base); err != nil {
		return e.giveBack(aside, err)
	}
	return removeName(e.dir, aside, false)
}

// moveEntry gives what stands at src the name of dst, replacing what may go there.
func moveEntry(src, dst *namedEntry) error {
	if err := src.unchanged(); err != nil || src.abs == dst.abs {
		return err
	}
	name, err := src.take()
	if err != nil {
		return err
	}
	if name != src.base && dst.exists && statID(&dst.st) == statID(&src.st) {
		// Two spellings of one name, in a folder that takes them for the same.
		if err := dst.look(); err != nil {
			return src.giveBack(name, err)
		}
	}
	err = src.giveBack(name, dst.put(src.dir, name, false))
	if errors.Is(err, errors.ErrUnsupported) {
		return errKeptNoRename
	}
	return err
}

// write makes content what the entry's name holds. A new file is written beside it and put
// at the name, so another hard link of the old file keeps its bytes and a reader never sees
// half a file. The new file is the old one's equal: its owner, group, mode and attributes.
// Where the folder takes no rename (noRename), or the engine may write the file but not put
// an equal in its place, the file is written as it stands, as long as it has no other hard
// link.
func (e *namedEntry) write(content []byte, onlyNew bool) error {
	like := e.exists && !onlyNew
	if like && !e.isRegular() {
		return errNotRegularFile()
	}
	if like && e.noRename {
		return e.writeInPlace(content)
	}
	reader := func() io.Reader {
		if e.stageReader != nil {
			return e.stageReader(content)
		}
		return bytes.NewReader(content)
	}
	tmp := asideName()
	err := e.stage(tmp, reader(), 0o644, like)
	if err == nil {
		err = e.putStaged(tmp, onlyNew)
	}
	switch {
	case like && (errors.Is(err, fs.ErrPermission) || errors.Is(err, unix.EROFS) || errors.Is(err, unix.EBUSY)):
		return e.writeInPlace(content) // EBUSY: the file is a mount of its own
	case !like && !e.exists && errors.Is(err, errors.ErrUnsupported):
		return e.stage(e.base, reader(), 0o644, false) // an exclusive create at the name itself
	}
	return err
}

// putStaged is put for a file staged in the entry's own directory, removed when it fails.
func (e *namedEntry) putStaged(tmp string, onlyNew bool) error {
	err := e.put(e.dir, tmp, onlyNew)
	if err != nil {
		_ = removeName(e.dir, tmp, false)
	}
	if errors.Is(err, unix.EISDIR) || errors.Is(err, unix.ENOTDIR) {
		return errNotRegularFile()
	}
	return err
}

func errNotRegularFile() error { return &versionErr{http.StatusConflict, msgNotRegular, ""} }

// stage writes content to name, a new file in the entry's directory. With like the new file
// takes the standing file's owner, group, mode and extended attributes (POSIX ACLs and
// SELinux labels are such), or fs.ErrPermission. The set-user-ID and set-group-ID bits and
// file capabilities do not go to new bytes, as the kernel drops them on a write.
func (e *namedEntry) stage(name string, content io.Reader, perm fs.FileMode, like bool) (err error) {
	if like {
		perm = 0o600
	}
	fd, err := unix.Openat(int(e.dir.Fd()), name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, uint32(perm.Perm()))
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), name)
	defer func() {
		if err = errors.Join(err, f.Close()); err != nil {
			_ = removeName(e.dir, name, false)
		}
	}()
	if like {
		if err := e.copyMeta(f); err != nil {
			return err
		}
	}
	if _, err := io.Copy(f, content); err != nil {
		return err
	}
	return f.Sync() // on disk before it takes the name: a crash leaves the old file or the new one
}

func (e *namedEntry) copyMeta(f *os.File) error {
	fd := int(f.Fd())
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return err
	}
	if st.Uid != e.st.Uid || st.Gid != e.st.Gid {
		if err := unix.Fchown(fd, int(e.st.Uid), int(e.st.Gid)); err != nil {
			return err
		}
	}
	src, err := e.open(unix.O_RDONLY)
	if err != nil {
		return err
	}
	defer src.Close()
	if err := copyXattrs(int(src.Fd()), fd); err != nil {
		return &fs.PathError{Op: "copy attributes", Path: e.base, Err: errors.Join(fs.ErrPermission, err)}
	}
	return unix.Fchmod(fd, uint32(e.st.Mode)&0o777)
}

// open opens the regular file the entry holds, never blocking and following no link.
func (e *namedEntry) open(flags int) (*os.File, error) {
	fd, err := unix.Openat(int(e.dir.Fd()), e.base, flags|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), e.base)
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil || !statIsRegular(&st) || statID(&st) != statID(&e.st) {
		_ = f.Close()
		return nil, errors.Join(err, errEntryChanged)
	}
	if e.exact && !sameVersion(&st, &e.st) {
		_ = f.Close()
		return nil, &versionErr{http.StatusPreconditionFailed, msgChanged, ""}
	}
	e.st = st
	return f, nil
}

func (e *namedEntry) writeInPlace(content []byte) error {
	if _, err := e.again(); err != nil {
		return err
	}
	if !e.rule.judged {
		return unix.EEXIST // as put
	}
	f, err := e.open(unix.O_WRONLY)
	if err != nil {
		return err
	}
	defer f.Close()
	old, err := e.open(unix.O_RDONLY)
	if err != nil {
		return err
	}
	defer old.Close()
	if e.st.Nlink > 1 {
		return errNoReplacement
	}
	if err := e.rule.refuses(statMtime(&e.st)); err != nil {
		return err
	}
	var dst contentFile = f
	if e.inPlaceFile != nil {
		dst = e.inPlaceFile(f)
	}
	if err := overwriteInPlace(dst, old, e.st.Size, string(content)); err != nil {
		return err
	}
	return dst.Sync() // where the file ends, too
}

// contentFile is what an overwrite in place needs of the open file.
type contentFile interface {
	io.WriterAt
	Truncate(size int64) error
	Sync() error
}

// overwriteInPlace writes content over the size bytes that old reads, and puts them back
// when it cannot. The file is cut only once the content is on disk, so what is put back
// needs no space that another program could have taken.
func overwriteInPlace(file contentFile, old io.ReaderAt, size int64, content string) error {
	kept := make([]byte, min(size, int64(len(content))))
	if _, err := io.ReadFull(io.NewSectionReader(old, 0, int64(len(kept))), kept); err != nil {
		return err
	}
	_, err := file.WriteAt([]byte(content), 0)
	if err == nil {
		err = file.Sync()
	}
	if err == nil {
		err = file.Truncate(int64(len(content)))
	}
	if err == nil {
		return nil
	}
	_, back := file.WriteAt(kept, 0)
	return errors.Join(err, back, file.Truncate(size), file.Sync())
}

// accessACL is the extended attribute that holds a file's POSIX ACL (Linux).
const accessACL = "system.posix_acl_access"

// copyXattrs gives dst the extended attributes of src, but for file capabilities. An ACL a
// new file took from its folder's default one stays only if src has one too.
func copyXattrs(src, dst int) error {
	names := make([]byte, 64<<10)
	n, err := unix.Flistxattr(src, names)
	if errors.Is(err, errors.ErrUnsupported) {
		return nil
	}
	if err != nil {
		return err
	}
	value, there := make([]byte, 64<<10), make([]byte, 64<<10)
	has := strings.Split(strings.TrimSuffix(string(names[:n]), "\x00"), "\x00")
	if _, err := unix.Fgetxattr(dst, accessACL, there); err == nil && !slices.Contains(has, accessACL) {
		if err := unix.Fremovexattr(dst, accessACL); err != nil {
			return err
		}
	}
	for _, name := range has {
		if name == "" || name == "security.capability" {
			continue
		}
		n, err := unix.Fgetxattr(src, name, value)
		if err != nil {
			return err
		}
		// A label a new file already has (SELinux gives it one) needs no right to set it.
		if m, err := unix.Fgetxattr(dst, name, there); err == nil && string(there[:m]) == string(value[:n]) {
			continue
		}
		if err := unix.Fsetxattr(dst, name, value[:n], 0); err != nil {
			return err
		}
	}
	return nil
}

func removeName(dir *os.File, name string, isDir bool) error {
	flags := 0
	if isDir {
		flags = unix.AT_REMOVEDIR
	}
	return unix.Unlinkat(int(dir.Fd()), name, flags)
}

// removeTree removes what stands at name in dir, with everything in it when it is a folder.
// It follows no link, enters no other mount, and asks the rules of each thing just before it
// goes: kept names the kept folders by their directory, so one is met wherever it was moved.
func removeTree(dir *os.File, name string, rule recordsRule, kept map[fileID]recordsRule) error {
	var st unix.Stat_t
	if err := unix.Fstatat(int(dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if statIsDir(&st) {
		rule = rule.with(kept[statID(&st)])
	}
	if err := rule.refuses(statMtime(&st)); err != nil {
		return err
	}
	if err := removeName(dir, name, statIsDir(&st)); err == nil || !statIsDir(&st) {
		return err
	}
	sub, now, err := openDirAt(dir, name)
	if err != nil {
		return err
	}
	defer sub.Close()
	if statID(now) != statID(&st) {
		return errEntryChanged
	}
	if same, err := sameMount(dir, sub); err != nil || !same {
		return errors.Join(err, errOtherMount)
	}
	for {
		names, err := sub.Readdirnames(1024)
		if len(names) == 0 {
			if errors.Is(err, io.EOF) {
				err = removeName(dir, name, true)
			}
			return err
		}
		for _, child := range names {
			if err := removeTree(sub, child, rule, kept); err != nil && !errors.Is(err, unix.ENOENT) {
				return err
			}
		}
		if _, err := sub.Seek(0, io.SeekStart); err != nil {
			return err
		}
	}
}

// keptIn is why the rules keep what stands at name in dir, or the first thing below it that
// they keep, or nil. A link is judged as the link, and another mount is not entered: nothing
// in it goes.
func keptIn(dir *os.File, name string, rule recordsRule, kept map[fileID]recordsRule) error {
	var st unix.Stat_t
	if err := unix.Fstatat(int(dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if statIsDir(&st) {
		rule = rule.with(kept[statID(&st)])
	}
	if err := rule.refuses(statMtime(&st)); err != nil || !statIsDir(&st) {
		return err
	}
	sub, _, err := openDirAt(dir, name)
	if err != nil {
		return err
	}
	defer sub.Close()
	if same, err := sameMount(dir, sub); err != nil || !same {
		return err
	}
	for {
		names, err := sub.Readdirnames(1024)
		if len(names) == 0 {
			if errors.Is(err, io.EOF) {
				err = nil
			}
			return err
		}
		for _, child := range names {
			if err := keptIn(sub, child, rule, kept); err != nil && !errors.Is(err, unix.ENOENT) {
				return err
			}
		}
	}
}

// openDirAt opens the directory name in dir, following no link.
func openDirAt(dir *os.File, name string) (*os.File, *unix.Stat_t, error) {
	fd, err := unix.Openat(int(dir.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	f, st := os.NewFile(uintptr(fd), name), &unix.Stat_t{}
	if err := unix.Fstat(fd, st); err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	return f, st, nil
}

// openDirBelow opens the directory rel below root, one name at a time, following no link:
// a link in rel is errTraversal. With create the names that are missing are made, and made
// lists them, the deepest first, for a caller that gives up.
func openDirBelow(root *os.Root, rel string, create bool) (dir *os.File, made []string, err error) {
	if dir, err = root.Open("."); err != nil {
		return nil, nil, err
	}
	rel = filepath.Clean(rel)
	if rel == "." {
		return dir, nil, nil
	}
	if !filepath.IsLocal(rel) {
		_ = dir.Close()
		return nil, nil, errTraversal
	}
	at := ""
	for _, name := range strings.Split(rel, string(filepath.Separator)) {
		at = filepath.Join(at, name)
		next, _, err := openDirAt(dir, name)
		if create && errors.Is(err, unix.ENOENT) {
			if err = unix.Mkdirat(int(dir.Fd()), name, 0o755); err == nil {
				made = append([]string{at}, made...)
			} else if !errors.Is(err, unix.EEXIST) {
				_ = dir.Close()
				return nil, made, err
			}
			next, _, err = openDirAt(dir, name)
		}
		_ = dir.Close()
		if errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOTDIR) {
			err = errTraversal
		}
		if err != nil {
			return nil, made, err
		}
		dir = next
	}
	return dir, made, nil
}

// nameTaken reports whether err is that of a name another file took (EEXIST). fs.ErrExist is
// also that of a folder which is not empty.
func nameTaken(err error) bool { return errors.Is(err, unix.EEXIST) }

// renameNew is a rename that replaces nothing: EEXIST when the new name is taken. A
// file system without one (some network ones, and FreeBSD) gives a file its new name as a
// second link and then takes the old one away; a folder has no such way
// (errors.ErrUnsupported).
func renameNew(fromDir *os.File, from string, toDir *os.File, to string) error {
	fromFD, toFD := int(fromDir.Fd()), int(toDir.Fd())
	err := renameNoReplace(fromFD, from, toFD, to)
	if !errors.Is(err, unix.EINVAL) && !errors.Is(err, errors.ErrUnsupported) {
		return err
	}
	switch err := unix.Linkat(fromFD, from, toFD, to, 0); {
	case errors.Is(err, unix.EPERM), errors.Is(err, unix.EMLINK), errors.Is(err, unix.EISDIR), errors.Is(err, errors.ErrUnsupported):
		return errors.ErrUnsupported
	case err != nil:
		return err
	}
	return unix.Unlinkat(fromFD, from, 0)
}
