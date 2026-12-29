// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package dr

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// What a restore run as root wrote gets the SELinux label the host's policy names for its path, as
// restorecon gives it. restorecon names every entry by its path from the top of the filesystem, and an
// account that owns a folder on the way, or the restored folder itself, can move it and put a link in its
// place while restorecon runs: the label would go to the entry the link leads to. A pre-existing hard link
// inside the folder to a file owned by that account elsewhere shares the same inode, so restorecon would
// also retype the outside file. So the restore asks the policy for the labels (matchpathcon, which changes
// nothing), traverses strictly through held open descriptors without following links (heldDir), skips
// non-directories with more than one link (nlink > 1) and kernel virtual filesystems, and sets each label
// on the open descriptor via /proc/self/fd/<fd>.

// labelAttr is the extended attribute that holds the label, and selinuxOn whether this host runs SELinux.
// Tests replace them, labelsFor, setLabelAttr, readHandleLink, relabelFstatfs and relabelMountinfo.
var (
	labelAttr = "security.selinux"
	selinuxOn = func() bool {
		_, err := os.Stat("/sys/fs/selinux/enforce")
		return err == nil
	}
	setLabelAttr = func(f *os.File, label []byte) error {
		return unix.Setxattr(throughHandle(f), labelAttr, label, 0)
	}
	readHandleLink = func(f *os.File) (string, error) {
		defer runtime.KeepAlive(f)
		return os.Readlink(throughHandle(f))
	}
	relabelFstatfs   = unix.Fstatfs
	relabelMountinfo = "/proc/self/mountinfo"
)

// labelBatch and labelBatchBytes bound the paths one matchpathcon is asked for: the kernel limits the
// length of a command's arguments.
const (
	labelBatch      = 512
	labelBatchBytes = 96 << 10
	maxLabelBytes   = 4096
)

// noLabel is matchpathcon's answer for a path the policy names no label for.
const noLabel = "<<none>>"

// errPseudoFS marks a directory backed by a Linux kernel virtual or device filesystem that must never
// be relabeled or descended into.
var errPseudoFS = errors.New("kernel virtual filesystem")

// Linux kernel filesystem magic numbers (uapi/linux/magic.h and net/sunrpc/rpc_pipe.c) for kernel virtual
// and device filesystems. Ordinary filesystems (ext4, xfs, btrfs, zfs, overlay, tmpfs, FUSE, NFS, SMB, 9p,
// virtiofs) are allowed; devtmpfs shares TMPFS_MAGIC and is disambiguated via /proc/self/mountinfo.
const (
	fsMagicProc       = 0x9fa0
	fsMagicSysfs      = 0x62656572
	fsMagicTmpfs      = 0x01021994
	fsMagicDevpts     = 0x1cd1
	fsMagicDebugfs    = 0x64626720
	fsMagicTracefs    = 0x74726163
	fsMagicSecurityfs = 0x73636673
	fsMagicCgroup     = 0x27e0eb
	fsMagicCgroup2    = 0x63677270
	fsMagicConfigfs   = 0x62656570
	fsMagicBPF        = 0xcafe4a11
	fsMagicEfivarfs   = 0xde5e81e4
	fsMagicMqueue     = 0x19800202
	fsMagicHugetlbfs  = 0x958458f6
	fsMagicPstore     = 0x6165676c
	fsMagicSelinux    = 0xf97cff8c
	fsMagicBinfmtMisc = 0x42494e4d
	fsMagicFusectl    = 0x65735543
	fsMagicNsfs       = 0x6e736673
	fsMagicRPCPipefs  = 0x67596969
)

// labelsFor returns the label the host's policy names for each of paths, entries of one kind (a file
// type of stat(2)).
var labelsFor = func(kind uint32, paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	letter, ok := map[uint32]string{unix.S_IFREG: "f", unix.S_IFDIR: "d", unix.S_IFLNK: "l", unix.S_IFIFO: "p", unix.S_IFSOCK: "s", unix.S_IFCHR: "c", unix.S_IFBLK: "b"}[kind]
	if !ok {
		return nil, fmt.Errorf("%#o is not a file type", kind)
	}
	bin, err := SELinuxTool("matchpathcon")
	if err != nil {
		return nil, fmt.Errorf("SELinux is on and matchpathcon is not installed (libselinux-utils): %w", err)
	}
	var stderr bytes.Buffer
	// #nosec G204 -- matchpathcon is the policy's own tool at a fixed path; the paths are arguments after "--", without a shell.
	cmd := exec.Command(bin, append([]string{"-n", "-N", "-m", letter, "--"}, paths...)...)
	cmd.Env = []string{"LC_ALL=C"}
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("matchpathcon: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	labels := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(labels) != len(paths) {
		return nil, fmt.Errorf("matchpathcon named %d labels for %d paths", len(labels), len(paths))
	}
	return labels, nil
}

// SELinuxTool is the path of one of the policy's own tools in a root-owned system
// directory, verifying the binary is a root-owned, non-group/world-writable regular file:
// never one that PATH names.
func SELinuxTool(name string) (string, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return "", &fs.PathError{Op: "find", Path: name, Err: fs.ErrInvalid}
	}
	for _, dir := range []string{"/usr/sbin", "/sbin", "/usr/bin"} {
		path := filepath.Join(dir, name)
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Uid == 0 && info.Mode().Perm()&0o022 == 0 {
			return path, nil
		}
	}
	return "", &fs.PathError{Op: "find", Path: name, Err: fs.ErrNotExist}
}

// customizableTypes are the types an administrator gives an entry by hand, which restorecon leaves.
func customizableTypes() map[string]bool {
	types := map[string]bool{}
	conf, err := os.ReadFile("/etc/selinux/config")
	if err != nil {
		return types
	}
	policy := "targeted"
	for _, line := range strings.Split(string(conf), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "SELINUXTYPE="); ok {
			policy = strings.TrimSpace(v)
		}
	}
	if policy == "" || policy == "." || policy == ".." {
		policy = "targeted"
	}
	list, _ := os.ReadFile(filepath.Join("/etc/selinux", filepath.Base(policy), "contexts", "customizable_types"))
	for _, typ := range strings.Fields(string(list)) {
		types[typ] = true
	}
	return types
}

// readLabel reads the extended attribute labelAttr on the entry f holds, sizing the buffer dynamically
// on ERANGE up to maxLabelBytes so long MLS/MCS contexts succeed.
func readLabel(f *os.File) ([]byte, error) {
	defer runtime.KeepAlive(f)
	handle := throughHandle(f)
	buf := make([]byte, 512)
	n, err := unix.Getxattr(handle, labelAttr, buf)
	if errors.Is(err, unix.ERANGE) {
		size, serr := unix.Getxattr(handle, labelAttr, nil)
		if serr != nil {
			return nil, serr
		}
		if size > maxLabelBytes {
			return nil, fmt.Errorf("SELinux label exceeds %d bytes (%d)", maxLabelBytes, size)
		}
		buf = make([]byte, size)
		n, err = unix.Getxattr(handle, labelAttr, buf)
	}
	if err != nil {
		return nil, err
	}
	return buf[:n], nil
}

// labelToSet is the label to give the entry f holds, "" when it needs none: the type of label, and all of
// label when the entry has none. The user, the role and the range an entry has stay, and so does a type an
// administrator gave it by hand (keep), as with restorecon.
func labelToSet(f *os.File, label string, keep map[string]bool) (string, error) {
	want := strings.SplitN(label, ":", 4)
	if label == noLabel || len(want) < 3 {
		return "", nil
	}
	raw, err := readLabel(f)
	switch {
	case errors.Is(err, unix.ENOTSUP):
		return "", nil // a filesystem that holds no labels
	case err != nil && !errors.Is(err, unix.ENODATA):
		return "", err
	case err == nil:
		now := strings.SplitN(string(bytes.TrimRight(raw, "\x00")), ":", 4)
		if len(now) >= 3 && (now[2] == want[2] || keep[now[2]]) {
			return "", nil
		}
		if len(now) >= 3 {
			now[2] = want[2]
			label = strings.Join(now, ":")
		}
	}
	return label, nil
}

// setLabel gives the entry f holds label.
func setLabel(f *os.File, label string) error {
	defer runtime.KeepAlive(f)
	err := setLabelAttr(f, append([]byte(label), 0))
	if errors.Is(err, unix.ENOTSUP) {
		// NFS without labels, vfat or a mount with context=: every entry reads as the label the mount gives,
		// and none takes another. restorecon leaves such a filesystem as it is.
		return nil
	}
	return err
}

func fstatHandle(f *os.File, st *unix.Stat_t) error {
	defer runtime.KeepAlive(f)
	for {
		err := unix.Fstat(int(f.Fd()), st)
		if !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}

func fstatatHandle(dir *os.File, name string, st *unix.Stat_t) error {
	defer runtime.KeepAlive(dir)
	for {
		err := unix.Fstatat(int(dir.Fd()), name, st, unix.AT_SYMLINK_NOFOLLOW)
		if !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}

// verifiedHandlePath reads the canonical path of the open handle f via /proc/self/fd and refuses
// handles whose directory has been unlinked (" (deleted)") or does not resolve to an absolute path.
func verifiedHandlePath(f *os.File) (string, error) {
	p, err := readHandleLink(f)
	if err != nil {
		return "", err
	}
	if strings.HasSuffix(p, " (deleted)") || !filepath.IsAbs(p) {
		return "", fmt.Errorf("open directory handle no longer maps to a live path (%q)", p)
	}
	return p, nil
}

// pseudoFSType reports whether the open handle f resides on a Linux kernel virtual or device filesystem.
func pseudoFSType(f *os.File) (string, bool) {
	defer runtime.KeepAlive(f)
	var sfs unix.Statfs_t
	var err error
	for {
		err = relabelFstatfs(int(f.Fd()), &sfs)
		if !errors.Is(err, unix.EINTR) {
			break
		}
	}
	if err != nil {
		return "", false
	}
	switch uint64(sfs.Type) & 0xffffffff {
	case fsMagicProc:
		return "procfs", true
	case fsMagicSysfs:
		return "sysfs", true
	case fsMagicDevpts:
		return "devpts", true
	case fsMagicDebugfs:
		return "debugfs", true
	case fsMagicTracefs:
		return "tracefs", true
	case fsMagicSecurityfs:
		return "securityfs", true
	case fsMagicCgroup:
		return "cgroup", true
	case fsMagicCgroup2:
		return "cgroup2", true
	case fsMagicConfigfs:
		return "configfs", true
	case fsMagicBPF:
		return "bpf", true
	case fsMagicEfivarfs:
		return "efivarfs", true
	case fsMagicMqueue:
		return "mqueue", true
	case fsMagicHugetlbfs:
		return "hugetlbfs", true
	case fsMagicPstore:
		return "pstore", true
	case fsMagicSelinux:
		return "selinuxfs", true
	case fsMagicBinfmtMisc:
		return "binfmt_misc", true
	case fsMagicFusectl:
		return "fusectl", true
	case fsMagicNsfs:
		return "nsfs", true
	case fsMagicRPCPipefs:
		return "rpc_pipefs", true
	case fsMagicTmpfs:
		var st unix.Stat_t
		if fstatHandle(f, &st) == nil && mountinfoIsDevtmpfs(st.Dev) {
			return "devtmpfs", true
		}
		return "", false
	default:
		return "", false
	}
}

func mountinfoIsDevtmpfs(dev uint64) bool {
	want := fmt.Sprintf("%d:%d", unix.Major(dev), unix.Minor(dev))
	f, err := os.Open(relabelMountinfo)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		pre, post, ok := strings.Cut(sc.Text(), " - ")
		if !ok {
			continue
		}
		fields := strings.Fields(pre)
		if len(fields) < 3 || fields[2] != want {
			continue
		}
		postFields := strings.Fields(post)
		if len(postFields) > 0 && postFields[0] == "devtmpfs" {
			return true
		}
	}
	return false
}

type labelEntry struct {
	name string // below the top, "." for the top itself
	kind uint32
}

type relabelWalker struct {
	root  heldDir
	open  []heldDir // open[0] == root; open[1:] are cached subdirectories along one branch
	names []string  // names[0] == "."; names[i] is the segment of open[i] inside open[i-1]
	skip  map[string]bool
}

func newRelabelWalker(root heldDir, skip []string) *relabelWalker {
	skipSet := make(map[string]bool, len(skip))
	for _, name := range skip {
		if name != "" {
			skipSet[name] = true
		}
	}
	return &relabelWalker{
		root:  root,
		open:  []heldDir{root},
		names: []string{"."},
		skip:  skipSet,
	}
}

// reset closes cached subdirectory handles while keeping root open so subsequent lookups re-verify
// each segment with O_NOFOLLOW from root.
func (w *relabelWalker) reset() {
	for i := len(w.open) - 1; i >= 1; i-- {
		w.open[i].close()
	}
	w.open = w.open[:1]
	w.names = w.names[:1]
}

func (w *relabelWalker) close() {
	w.reset()
	w.root.close()
}

func (w *relabelWalker) dir(rel string) (heldDir, error) {
	if rel == "." || rel == "" {
		return w.root, nil
	}
	segs := splitRelSegments(rel)
	common := 0
	for common < len(segs) && common+1 < len(w.names) && w.names[common+1] == segs[common] {
		common++
	}
	for i := len(w.open) - 1; i > common; i-- {
		w.open[i].close()
	}
	w.open = w.open[:common+1]
	w.names = w.names[:common+1]
	for _, seg := range segs[common:] {
		next, err := w.open[len(w.open)-1].openDir(seg)
		if err != nil {
			return heldDir{}, err
		}
		if _, pseudo := pseudoFSType(next.f); pseudo {
			next.close()
			return heldDir{}, errPseudoFS
		}
		w.open = append(w.open, next)
		w.names = append(w.names, seg)
	}
	return w.open[len(w.open)-1], nil
}

// RelabelTree gives top, and everything in it except top-level entries named in skip, the label the host's
// policy names for its real path, and returns the entries it left with another label because they have
// another hard link (nlink > 1). way is top's verified symlink-free real path; when empty, RelabelTree
// resolves top via treeWay (following only root/self-owned links) and then walks from "/" without following
// links via openTreeWay.
//
// Mount policy: kernel virtual filesystems (procfs, sysfs, devtmpfs, cgroup, cgroup2, etc.) are refused at
// top and skipped at nested mount points. Ordinary sub-mounts (such as a separate disk mounted under
// dataDir/tools or dataDir/accounts) are relabeled unless listed in skip (e.g. "ollama"); mounts without
// SELinux xattr support (NFS without labels, vfat, context= mounts) return ENOTSUP and succeed cleanly.
func RelabelTree(top, way string, skip ...string) (LabelsLeft, error) {
	var left LabelsLeft
	if !selinuxOn() {
		return left, nil
	}
	if way == "" {
		var err error
		if way, err = treeWay(TreeKindFolder, "", top, false); err != nil {
			return left, err
		}
	} else {
		var err error
		if way, err = filepath.Abs(way); err != nil {
			return left, err
		}
	}
	rootDir, err := openTreeWay(top, way)
	if err != nil {
		return left, err
	}
	w := newRelabelWalker(rootDir, skip)
	defer w.close()

	// The policy names a label by the canonical real path, which the kernel knows of the held descriptor.
	// Refuse any handle whose path was unlinked (" (deleted)") or moved/replaced while opening.
	realTop, err := verifiedHandlePath(rootDir.f)
	if err != nil {
		return left, fmt.Errorf("relabel %s: %w", top, err)
	}
	if realTop != way || !rootDir.still() {
		return left, fmt.Errorf("relabel %s: directory moved or replaced while opening (%q != %q)", top, realTop, way)
	}
	if fsName, pseudo := pseudoFSType(rootDir.f); pseudo {
		return left, fmt.Errorf("refusing to relabel %s: kernel filesystem %s", top, fsName)
	}

	keep := customizableTypes()
	var (
		errs      []error
		totalErrs int
	)
	addErr := func(err error) {
		if err == nil {
			return
		}
		totalErrs++
		if len(errs) < 5 {
			errs = append(errs, err)
		}
	}

	var batch []labelEntry
	batchBytes := len(realTop) + 1
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		byKind := map[uint32][]string{}
		for _, e := range batch {
			byKind[e.kind] = append(byKind[e.kind], e.name)
		}
		batch, batchBytes = batch[:0], 0
		for _, kind := range slices.Sorted(maps.Keys(byKind)) {
			names := byKind[kind]
			paths := make([]string, len(names))
			for i, name := range names {
				paths[i] = filepath.Join(realTop, name)
			}
			labels, err := labelsFor(kind, paths)
			if err != nil {
				return err
			}
			// Drop cached subdir handles after matchpathcon returns so any directory swapped for a
			// symlink while matchpathcon ran is caught on re-open from root with O_NOFOLLOW.
			w.reset()
			for i, name := range names {
				named, err := w.label(name, kind, labels[i], keep)
				if err != nil {
					addErr(fmt.Errorf("label %s: %w", paths[i], err))
				}
				if named {
					left.add(paths[i])
				}
			}
		}
		return nil
	}

	queue := []string{"."}
	batch = append(batch, labelEntry{name: ".", kind: unix.S_IFDIR})
	for len(queue) > 0 {
		dir := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		entries, err := w.list(dir, realTop, addErr)
		if err != nil {
			addErr(err)
			continue
		}
		for _, e := range entries {
			if e.kind == unix.S_IFDIR {
				queue = append(queue, e.name)
			}
			entryBytes := len(realTop) + len(e.name) + 2
			if len(batch) > 0 && (len(batch) >= labelBatch || batchBytes+entryBytes > labelBatchBytes) {
				if err := flush(); err != nil {
					return left, err
				}
			}
			batch = append(batch, e)
			batchBytes += entryBytes
		}
	}
	if err := flush(); err != nil {
		return left, err
	}
	if totalErrs > len(errs) {
		errs = append(errs, fmt.Errorf("and %d more SELinux relabel errors", totalErrs-len(errs)))
	}
	return left, errors.Join(errs...)
}

// gone reports whether err says that an entry is not there any more, or that another kind of entry took
// its place: another program works in the folder, and what it puts there gets its label as it is made.
func gone(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, unix.ENOTDIR) || errors.Is(err, unix.ELOOP) || errors.Is(err, errNotPlainDir)
}

// list returns the entries of the folder dir, skipping top-level skipped names and nested kernel virtual
// filesystem mounts.
func (w *relabelWalker) list(dir, realTop string, addErr func(error)) ([]labelEntry, error) {
	at, err := w.dir(dir)
	if gone(err) || errors.Is(err, errPseudoFS) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var parentSt unix.Stat_t
	if err := fstatHandle(at.f, &parentSt); err != nil {
		if gone(err) {
			return nil, nil
		}
		return nil, err
	}
	f, err := at.open(".", unix.O_RDONLY|unix.O_DIRECTORY)
	if gone(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	names, err := f.Readdirnames(-1)
	_ = f.Close()
	if err != nil {
		return nil, err
	}
	var out []labelEntry
	for _, name := range names {
		if name == "." || name == ".." {
			continue
		}
		if dir == "." && w.skip[name] {
			continue
		}
		var st unix.Stat_t
		if err := fstatatHandle(at.f, name, &st); err != nil {
			if !gone(err) {
				addErr(fmt.Errorf("stat %s: %w", filepath.Join(realTop, dir, name), err))
			}
			continue
		}
		kind := st.Mode & unix.S_IFMT
		if kind == unix.S_IFDIR && st.Dev != parentSt.Dev {
			child, err := at.openDir(name)
			if err != nil {
				if !gone(err) {
					addErr(fmt.Errorf("open %s: %w", filepath.Join(realTop, dir, name), err))
				}
				continue
			}
			_, pseudo := pseudoFSType(child.f)
			child.close()
			if pseudo {
				continue
			}
		}
		out = append(out, labelEntry{name: filepath.Join(dir, name), kind: kind})
	}
	return out, nil
}

// label gives the entry name, when it still is one of kind, its label through an O_PATH|O_NOFOLLOW handle.
// It reports whether it left the entry with another label because it has another hard link (nlink > 1).
func (w *relabelWalker) label(name string, kind uint32, label string, keep map[string]bool) (bool, error) {
	var (
		f   *os.File
		err error
	)
	if name == "." {
		var dup heldDir
		dup, err = w.root.again()
		if err != nil {
			return false, err
		}
		f = dup.f
	} else {
		at, err := w.dir(filepath.Dir(name))
		if gone(err) || errors.Is(err, errPseudoFS) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		f, err = at.open(filepath.Base(name), unix.O_PATH)
		if gone(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
	defer func() { _ = f.Close() }()

	var st unix.Stat_t
	if err := fstatHandle(f, &st); err != nil {
		return false, err
	}
	if st.Mode&unix.S_IFMT != kind {
		return false, nil
	}
	if kind == unix.S_IFDIR {
		if _, pseudo := pseudoFSType(f); pseudo {
			return false, nil
		}
	}
	nextLabel, err := labelToSet(f, label, keep)
	if err != nil || nextLabel == "" {
		return false, err
	}
	// An entry with another name may be one the account has outside the folder too, and the label is the
	// inode's. What the restore wrote has one name.
	if kind != unix.S_IFDIR && st.Nlink > 1 {
		return true, nil
	}
	// Re-stat immediately before Setxattr to narrow any concurrent linkat(2) race window.
	var st2 unix.Stat_t
	if err := fstatHandle(f, &st2); err != nil {
		return false, err
	}
	if st2.Mode&unix.S_IFMT != kind {
		return false, nil
	}
	if kind != unix.S_IFDIR && st2.Nlink > 1 {
		return true, nil
	}
	return false, setLabel(f, nextLabel)
}

// labelMadeDir gives m, a folder the restore made above a tree, held open and still root's, its
// host-policy SELinux label through its descriptor before ownership is handed to another account.
func labelMadeDir(m madeTreeDir) {
	if m.f == nil || !selinuxOn() {
		return
	}
	if !madeTreeDirStill(m) {
		return
	}
	if _, pseudo := pseudoFSType(m.f); pseudo {
		return
	}
	path, err := verifiedHandlePath(m.f)
	if err != nil {
		return
	}
	labels, err := labelsFor(unix.S_IFDIR, []string{path})
	if err != nil || len(labels) != 1 {
		return // the folder keeps the label it was made with, as on a host without the policy's tools
	}
	if label, err := labelToSet(m.f, labels[0], nil); err == nil && label != "" {
		_ = setLabel(m.f, label)
	}
}
