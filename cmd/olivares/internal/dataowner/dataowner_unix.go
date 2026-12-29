// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package dataowner

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// Host is what Begin and Finish ask of the system: whether this process may give
// files away, the account that owns a directory, the change itself, and durability syncs.
type Host struct {
	AsRoot   func() bool
	DirOwner func(dir string) (uid, gid int, err error)
	Give     func(root *os.Root, name string, uid, gid int) error
	// GiveFile gives an open file, by its descriptor, before it has its final name (Owner).
	GiveFile  func(f *os.File, uid, gid int) error
	SyncFile  func(root *os.Root, name string) error
	SyncDir   func(root *os.Root, dir string) error
	ChownFile func(f *os.File, uid, gid int) error
}

var host = Host{
	AsRoot:   func() bool { return os.Geteuid() == 0 },
	DirOwner: DirAccount,
	Give:     func(root *os.Root, name string, uid, gid int) error { return root.Lchown(name, uid, gid) },
	GiveFile: func(f *os.File, uid, gid int) error { return f.Chown(uid, gid) },
	SyncFile: syncRootEntry,
	SyncDir:  syncRootEntry,
}

func syncRootEntry(root *os.Root, name string) error {
	f, err := root.Open(name)
	if err != nil {
		return err
	}
	serr := f.Sync()
	cerr := f.Close()
	if serr != nil {
		return serr
	}
	return cerr
}

// MatchDirOwner gives the staged temporary file f the owner and group of dst's parent directory
// before f is synced and renamed into place, so a file written by root never exists at dst under
// root even briefly. When not running as real root (unless a test explicitly installed ChownFile),
// this is a no-op.
func MatchDirOwner(f *os.File, dst string) error {
	chownFn := host.ChownFile
	if chownFn == nil {
		if os.Geteuid() != 0 {
			return nil
		}
		chownFn = func(file *os.File, uid, gid int) error { return file.Chown(uid, gid) }
	} else if !host.AsRoot() {
		return nil
	}
	uid, gid, err := host.DirOwner(filepath.Dir(dst))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	if uid == 0 && gid == 0 {
		return nil
	}
	return chownFn(f, uid, gid)
}

// SetTestHost replaces the fields of h that are set, for a test of a command that
// uses this package, and returns the restore. It panics unless the running program is
// a `go test` binary: production configuration and the environment cannot reach it.
func SetTestHost(h Host) (restore func()) {
	if flag.Lookup("test.v") == nil {
		panic("dataowner.SetTestHost is test-only")
	}
	prev := host
	if h.AsRoot != nil {
		host.AsRoot = h.AsRoot
	}
	if h.DirOwner != nil {
		host.DirOwner = h.DirOwner
	}
	if h.Give != nil {
		host.Give = h.Give
	}
	if h.GiveFile != nil {
		host.GiveFile = h.GiveFile
	}
	if h.SyncFile != nil {
		host.SyncFile = h.SyncFile
	}
	if h.SyncDir != nil {
		host.SyncDir = h.SyncDir
	}
	if h.ChownFile != nil {
		host.ChownFile = h.ChownFile
	}
	return func() { host = prev }
}

// fileID is one inode: what an entry is, whatever it is named after a rename. A number
// names one inode only while it is allocated: a file system gives the number of an
// inode that is gone to a file it creates later (ext4 and XFS the lowest free one), so
// what a Handover knows by number it holds (holdEntry) until Finish.
type fileID struct{ dev, ino uint64 }

// Place is a directory a command writes in. Names limits it to those entries of the
// directory (a SQLite store kept outside the data directory); nil is the whole tree
// below it.
type Place struct {
	Dir   string
	Names []string
}

// packageRecord is the install record at the top of the data directory. The package's scripts write it,
// root:olivares 0640, and `olivares uninstall` accepts it only from root; no command of this program does.
// Finish leaves it as it finds it: the edition switch that `olivares activate` starts installs the other
// package while the command waits for it, and that record then looks like one the command wrote.
const packageRecord = "install-manifest.json"

// Handover is one run's record of what it found, and the account it gives what it
// writes to. A nil Handover gives nothing away: the command writes as the account that
// will read the files.
type Handover struct {
	uid, gid int
	places   []Place
	// before holds the entries this process's account owned before the command wrote
	// anything; they keep their owner.
	before map[fileID]struct{}
	// held holds each of them until Finish, so that none of their numbers can be given to
	// a file the command writes in the meantime, which the walk would then take for the
	// entry that was there and leave root's (an activation file a restore wrote after it
	// replaced root's public/setup.complete took that file's number on ext4).
	held []*os.File
}

// DirAccount is the owner and group of the directory dir.
func DirAccount(dir string) (uid, gid int, err error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return 0, 0, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || !ok {
		return 0, 0, fmt.Errorf("%s is not a directory", dir)
	}
	return int(st.Uid), int(st.Gid), nil
}

// StoreFile is the Place of a SQLite store file outside dataDir: the file and the
// journal, WAL and shared-memory files SQLite writes beside it. It is nil when the
// store is inside dataDir (the walk of dataDir holds it) or there is none.
func StoreFile(dataDir, storeFile string) []Place {
	if storeFile == "" || Inside(storeFile, dataDir) {
		return nil
	}
	base := filepath.Base(storeFile)
	return []Place{{Dir: filepath.Dir(storeFile), Names: []string{base, base + "-wal", base + "-shm", base + "-journal"}}}
}

// Begin reads the account that owns dataDir and what this process's account already
// owns in dataDir and extra, before the command writes anything. command is the
// command line the refusal names, such as "olivares license install <file>".
//
// It returns nil when there is nothing to give: dataDir does not exist yet (the
// command creates it, as the account that runs it), the account that runs the
// command owns it, or root owns it and that account may write in it (a Kubernetes
// persistent volume, which fsGroup opens to the pod's group). An account other than root cannot give files away, and the files it
// would write could not be read by the directory's account, so that run is refused
// here, before anything changes, with the two commands that work.
func Begin(dataDir, command string, extra ...Place) (*Handover, error) {
	uid, gid, give, err := decide(dataDir, command)
	if err != nil || !give {
		return nil, err
	}
	h := &Handover{uid: uid, gid: gid, places: append([]Place{{Dir: dataDir}}, extra...), before: map[fileID]struct{}{}}
	err = h.walk(func(root *os.Root, name string, id fileID, _ *syscall.Stat_t) error {
		return h.remember(id, func() (*os.File, error) { return holdEntry(root, name) })
	})
	if err != nil {
		h.release()
		return nil, fmt.Errorf("read what the data directory holds before writing to it: %w", err)
	}
	return h, nil
}

// BeginNames is Begin narrowed to the named entries of dataDir (such as
// enterprise-activation.json and its temporary sibling), so a writer of a single
// file in dataDir gives what it creates or replaces to dataDir's account without
// walking the whole directory tree.
func BeginNames(dataDir, command string, names ...string) (*Handover, error) {
	uid, gid, give, err := decide(dataDir, command)
	if err != nil || !give {
		return nil, err
	}
	h := &Handover{
		uid:    uid,
		gid:    gid,
		places: []Place{{Dir: dataDir, Names: names}},
		before: map[fileID]struct{}{},
	}
	err = h.walk(func(root *os.Root, name string, id fileID, _ *syscall.Stat_t) error {
		return h.remember(id, func() (*os.File, error) { return holdEntry(root, name) })
	})
	if err != nil {
		h.release()
		return nil, fmt.Errorf("read what the data directory holds before writing to it: %w", err)
	}
	return h, nil
}

// remember records the entry found with number id as one that keeps its owner, and holds
// it until Finish, opened by open as a path only; that open's own reading of the entry is
// the one recorded, and only an entry this process's account owns is. Where there is no
// such open (open returns nil), id is recorded as it was found.
func (h *Handover) remember(id fileID, open func() (*os.File, error)) error {
	f, err := open()
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if f != nil {
		info, err := f.Stat()
		st, ok := statOf(info)
		if err != nil || !ok || st.Uid != uint32(os.Geteuid()) {
			_ = f.Close()
			return err
		}
		id = fileID{dev: uint64(st.Dev), ino: uint64(st.Ino)}
		h.held = append(h.held, f)
	}
	h.before[id] = struct{}{}
	return nil
}

// release lets go of what remember holds.
func (h *Handover) release() {
	for _, f := range h.held {
		_ = f.Close()
	}
	h.held = nil
}

func statOf(info fs.FileInfo) (*syscall.Stat_t, bool) {
	if info == nil {
		return nil, false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return st, ok
}

// Refuse is Begin's decision without reading what dataDir holds: the refusal of a run by an
// account other than root that does not own dataDir, or nil. A command calls it before it
// reads the data directory at all, so that the person sees the commands that work, not a
// permission error on a file they could never read.
func Refuse(dataDir, command string) error {
	_, _, _, err := decide(dataDir, command)
	return err
}

// RefuseRead checks whether dataDir belongs to another account that this non-root process
// cannot read as, and returns a usage error naming the sudo commands that work without
// creating files, taking locks, or changing ownership. A directory opened to this account
// through its group (openedByGroup) is read as it is.
func RefuseRead(dataDir, command string) error {
	uid, _, err := host.DirOwner(dataDir)
	if err != nil {
		return nil
	}
	me := os.Geteuid()
	if uid == me || host.AsRoot() || openedByGroup(dataDir, uid) {
		return nil
	}
	return exitcode.New(exitcode.Usage, fmt.Errorf(
		"%s belongs to uid %d, and uid %d cannot read it. Run it as that account (sudo -u '#%d' %s), or as root (sudo %s); nothing was changed",
		dataDir, uid, me, uid, command, command))
}

// openedByGroup reports whether dataDir, which uid owns, is root's and this account may
// write in it: it was given to the engine's account through its group or mode, not its
// owner. A Kubernetes persistent volume is root's, and fsGroup gives the pod's group the
// right to write in it.
func openedByGroup(dataDir string, uid int) bool {
	return uid == 0 && !host.AsRoot() && unix.Access(dataDir, unix.W_OK|unix.X_OK) == nil
}

// decide reads the account that owns dataDir and whether this run gives what it writes to
// it (give: run by root over a directory another account owns), or refuses it.
func decide(dataDir, command string) (uid, gid int, give bool, err error) {
	uid, gid, err = host.DirOwner(dataDir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, 0, false, nil
	}
	if err != nil {
		return 0, 0, false, fmt.Errorf("read the account that owns the data directory: %w", err)
	}
	me := os.Geteuid()
	if uid == me {
		return 0, 0, false, nil
	}
	// Root reads what this account writes, and the account that may write there reads its own
	// files: nothing to give. Where it may not write, the refusal below names the commands
	// that work.
	if openedByGroup(dataDir, uid) {
		return 0, 0, false, nil
	}
	if !host.AsRoot() {
		return 0, 0, false, exitcode.New(exitcode.Usage, fmt.Errorf(
			"%s belongs to uid %d, and the engine running as that account could not read what uid %d writes there. "+
				"Run it as that account (sudo -u '#%d' %s), or as root (sudo %s), which gives what it writes to that account; nothing was changed",
			dataDir, uid, me, uid, command, command))
	}
	return uid, gid, true, nil
}

// Owner is the account one file written into a data directory belongs to, decided before the
// file is written. A nil Owner gives nothing: the account writing the file is the one that reads it.
//
// It is what a writer that publishes a file by renaming a staged copy over it uses instead of a
// Handover: the staged file is given to the account BEFORE the rename (Give), so a run stopped at
// any instant leaves either the previous file or the new one, and either belongs to the account
// that reads it. A Handover gives what was written at Finish, after the rename: a run killed in
// between leaves a file of root's, mode 0600, that the engine cannot open.
type Owner struct{ uid, gid int }

// For decides the Owner of what this run writes into dataDir, as Begin does: nil when there is
// nothing to give (no directory yet, this account owns it, or it may write there through its
// group), the directory's account when root writes into a directory another account owns, and
// Begin's refusal, before anything is written, for any other account.
func For(dataDir, command string) (*Owner, error) {
	uid, gid, give, err := decide(dataDir, command)
	if err != nil || !give {
		return nil, err
	}
	return &Owner{uid: uid, gid: gid}, nil
}

// Give hands the open file f to the Owner's account. A nil Owner gives nothing.
func (o *Owner) Give(f *os.File) error {
	if o == nil {
		return nil
	}
	if err := host.GiveFile(f, o.uid, o.gid); err != nil {
		return fmt.Errorf("give %s to uid %d, gid %d, the account that owns its directory: %w", f.Name(), o.uid, o.gid, err)
	}
	return nil
}

// Account is the account the handover gives entries to; ok is false for a nil
// Handover, which gives nothing.
func (h *Handover) Account() (uid, gid int, ok bool) {
	if h == nil {
		return 0, 0, false
	}
	return h.uid, h.gid, true
}

// AccountOf is the account a Handover of dataDir would give entries to, for a command that writes
// outside it and leaves it as it is; ok is false when this run gives nothing away. A link at dataDir
// is followed: the account is the one of the directory it leads to.
func AccountOf(dataDir string) (uid, gid int, ok bool, err error) {
	if !host.AsRoot() {
		return 0, 0, false, nil
	}
	dir, err := filepath.EvalSymlinks(dataDir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, 0, false, nil
	}
	if err != nil {
		return 0, 0, false, fmt.Errorf("read the account that owns the data directory: %w", err)
	}
	return decide(dir, "")
}

// Keep leaves root's the entries at paths, which the command made root's on purpose
// (a restored tool that root installed where the backup was taken).
func (h *Handover) Keep(paths ...string) {
	if h == nil {
		return
	}
	for _, path := range paths {
		info, err := os.Lstat(path)
		if err != nil {
			continue
		}
		if st, ok := statOf(info); ok {
			_ = h.remember(fileID{dev: uint64(st.Dev), ino: uint64(st.Ino)}, func() (*os.File, error) { return holdPath(path) })
		}
	}
}

// Finish gives the account every entry this process's account created since Begin,
// syncs every given entry and its parent directory so the ownership change is durable
// across a sudden power loss before success is reported, and joins what it could not
// give or sync to the command's own result. Call it on every path out of the command,
// a failed one too: a run that stopped half way must not leave the engine files it
// cannot open. note, when not nil, receives one line saying what was given.
func (h *Handover) Finish(note func(string), result error) error {
	if h == nil {
		return result
	}
	defer h.release()
	given := 0
	var linked []string
	var syncedRoots []*os.Root
	dirsByRoot := map[*os.Root]map[string]struct{}{}
	err := h.walkWithRoot(func(root *os.Root, name string, id fileID, st *syscall.Stat_t) error {
		if _, ok := h.before[id]; ok || name == packageRecord {
			return nil
		}
		if st.Mode&syscall.S_IFMT == syscall.S_IFREG && st.Nlink > 1 {
			linked = append(linked, name)
			return nil
		}
		if err := host.Give(root, name, h.uid, h.gid); err != nil {
			return err
		}
		if st.Mode&syscall.S_IFMT != syscall.S_IFLNK && host.SyncFile != nil {
			if err := host.SyncFile(root, name); err != nil {
				return fmt.Errorf("sync %s: %w", name, err)
			}
		}
		dirs := dirsByRoot[root]
		if dirs == nil {
			dirs = map[string]struct{}{}
			dirsByRoot[root] = dirs
			syncedRoots = append(syncedRoots, root)
		}
		dirs[filepath.Dir(name)] = struct{}{}
		dirs["."] = struct{}{}
		given++
		return nil
	}, func(root *os.Root) error {
		dirs := dirsByRoot[root]
		if len(dirs) == 0 || host.SyncDir == nil {
			return nil
		}
		list := make([]string, 0, len(dirs))
		for d := range dirs {
			list = append(list, d)
		}
		sort.Strings(list)
		for _, d := range list {
			if err := host.SyncDir(root, d); err != nil {
				return fmt.Errorf("sync directory %s: %w", d, err)
			}
		}
		return nil
	})
	_ = syncedRoots
	if err == nil && len(linked) > 0 {
		err = fmt.Errorf("%s has more than one name, and a file this command wrote has one; it was not given away", strings.Join(linked, ", "))
	}
	if err != nil {
		err = fmt.Errorf("give what this command wrote to the account that owns %s (uid %d, gid %d): %w; until it is, the engine cannot open those files",
			h.places[0].Dir, h.uid, h.gid, err)
		if result != nil {
			return errors.Join(result, err)
		}
		return err
	}
	if given > 0 && result == nil && note != nil {
		note(fmt.Sprintf("%d files and directories this command wrote now belong to uid %d, gid %d, the account that owns %s, as the engine's own files do",
			given, h.uid, h.gid, h.places[0].Dir))
	}
	return result
}

// walk calls fn for every entry of the handover's places that this process's account
// owns: the whole tree below a directory, or the named entries of one.
func (h *Handover) walk(fn func(root *os.Root, name string, id fileID, st *syscall.Stat_t) error) error {
	return h.walkWithRoot(fn, nil)
}

func (h *Handover) walkWithRoot(fn func(root *os.Root, name string, id fileID, st *syscall.Stat_t) error, afterRoot func(root *os.Root) error) error {
	me := uint32(os.Geteuid())
	for _, p := range h.places {
		root, err := os.OpenRoot(p.Dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		visit := func(name string, info fs.FileInfo) error {
			st, ok := info.Sys().(*syscall.Stat_t)
			if !ok || st.Uid != me {
				return nil
			}
			return fn(root, name, fileID{dev: uint64(st.Dev), ino: uint64(st.Ino)}, st)
		}
		if p.Names != nil {
			for _, name := range p.Names {
				info, err := root.Lstat(name)
				if errors.Is(err, fs.ErrNotExist) {
					continue
				}
				if err == nil {
					err = visit(name, info)
				}
				if err != nil {
					_ = root.Close()
					return err
				}
			}
			if afterRoot != nil {
				if err := afterRoot(root); err != nil {
					_ = root.Close()
					return err
				}
			}
			_ = root.Close()
			continue
		}
		err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if name == "." {
				return nil
			}
			info, err := d.Info()
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			return visit(name, info)
		})
		if err == nil && afterRoot != nil {
			err = afterRoot(root)
		}
		_ = root.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// Inside reports whether path lies below dir, both made absolute first.
func Inside(path, dir string) bool {
	rel, err := filepath.Rel(abs(dir), abs(path))
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func abs(p string) string {
	if a, err := filepath.Abs(p); err == nil {
		return a
	}
	return filepath.Clean(p)
}
