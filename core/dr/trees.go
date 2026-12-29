// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/olivaresai/olivares/core/hostcmd"
)

// A bundle carries the files the database does not hold: the tools' sign-ins and
// homes under the data directory, and the registered folders. Each directory is one
// "tree": a tar of it, sealed under the KEK in the chunked format of the store
// snapshot (snapshotenc.go), stored as files/<kind>-<name>.tar.enc. The manifest
// lists every regular file of every tree by path, size and SHA-256, and the keyed
// inventory binds the sealed member, so an altered, dropped or swapped tree is
// refused before a restore writes anything.
const (
	// TreeKindData is a subtree of the data directory; it returns to the data
	// directory of the restore under the same name.
	TreeKindData = "data"
	// TreeKindFolder is a registered folder; it returns to its registered path, or
	// under --files-root on another host.
	TreeKindFolder = "folder"
	// NotIncludedUnknown is the kind of a NotIncluded entry that names something of the data
	// directory the backup neither carries nor leaves out by a rule of its own: content no
	// version of the engine declares (Manifest.UnknownContent). It is never a tree's kind.
	NotIncludedUnknown = "unknown"

	treeMemberDir = "files/"
	treeMemberExt = ".tar.enc"
)

var treeNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$`)

// TreeSource names a directory to carry. Name is a token: the subtree's directory
// name for TreeKindData, the folder's registry reference for TreeKindFolder.
type TreeSource struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	Path string `json:"path"`
	// Substitute, when set, is asked for every regular file of the tree what the bundle
	// carries in its place: path is where the file lies (to name it), dir the walk's own
	// handle on its folder and base its name there (open beside it only through dir: no path
	// is looked up again), held the file opened for reading through that handle (read it at an
	// offset: the walk may still copy it), and scratch a folder for a copy. A copy it names is
	// packed under the file's name, mode and time, then removed; Omit leaves the file out, and
	// Reason, when set, names it among what the bundle does not include; the zero
	// TreeSubstitute packs the file as it is. The tree's own files are never opened for
	// writing: a backup leaves them as they are, whoever writes them meanwhile (a running
	// session's tool).
	// It runs only where the tree is packed (PackTree, or PackTreeTo with a scratch folder): it
	// is no part of the source a child is handed (json "-").
	Substitute func(path string, dir *os.Root, base string, held *os.File, scratch string) (TreeSubstitute, error) `json:"-"`
	// MaskValues, when set, are the values a tree packed outside this process is masked of:
	// its packer hands them to the process that packs it (the engine's child, over its
	// standard input), which builds its own Substitute from them. They are no part of the
	// source as JSON, PackTree refuses a source that has them and no Substitute, and
	// CollectTreesWith wipes them once every tree is packed.
	MaskValues [][]byte `json:"-"`
	// Skip names folders of the tree, by their slash path from its root, that the bundle does
	// not carry, each with the reason: what the engine makes again by itself (the Git guard,
	// a copy of its own binary). A skipped folder found is named, with its reason, among what
	// the bundle does not include. It is no part of the source as JSON.
	Skip map[string]string `json:"-"`
}

// TreeSubstitute is what a tree's Substitute gives for one file.
type TreeSubstitute struct {
	// File is a copy to pack in the file's place, made by the source and removed once packed.
	File string
	// Omit leaves the file out of the bundle (one the copy of another already holds).
	Omit bool
	// Reason, with Omit, is why the bundle does not include the file; it is named in the
	// manifest's not-included list. Empty leaves a file another one's copy holds unnamed.
	Reason string
	// Through, when set, writes the file's content as the bundle carries it: read once from
	// the held file, at offsets, and at its own length (a mask that keeps every length), so
	// no copy is made. It returns how many bytes it wrote; fewer than size means the file
	// shrank while it was read, and the entry is padded and marked changed as a plain one is.
	Through func(held io.ReaderAt, size int64, w io.Writer) (int64, error)
}

// NotIncluded records a directory the backup left out and why, so a person reading
// the manifest never has to guess whether a folder was forgotten.
type NotIncluded struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// Tree describes one sealed tree of a bundle.
type Tree struct {
	// ID is Kind + "-" + Name.
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Name string `json:"name"`
	// Path is where the directory lived on the source host.
	Path string `json:"path"`
	// Member is the sealed tar member in the bundle.
	Member string `json:"member"`
	// SizeBytes and SHA256 describe the plaintext tar the member opens to.
	SizeBytes int64  `json:"size_bytes"`
	SHA256    string `json:"sha256"`
	// Files lists every regular file of the tree.
	Files []TreeFile `json:"files"`
	// Parents are the folders above a registered folder on the source host, outermost
	// first, as the backup found them: a restore that has to make one again gives it this
	// mode and owner, so the folder stays reachable by its owner (a parent made root's
	// with mode 0700 locks the engine's account out).
	Parents []TreeDir `json:"parents,omitempty"`
}

// TreeDir is one folder above a registered folder: its path, permission bits and owner.
type TreeDir struct {
	Path string `json:"path"`
	Mode uint32 `json:"mode"`
	UID  int    `json:"uid"`
	GID  int    `json:"gid"`
}

// TreeFile is one regular file of a tree.
type TreeFile struct {
	Path      string `json:"path"`
	SizeBytes int64  `json:"size_bytes"`
	SHA256    string `json:"sha256"`
	Mode      uint32 `json:"mode"`
	// Changed marks a file that was written to while it was being copied; the
	// bytes in the bundle are what the copy read, and a later backup with the
	// writers paused is the clean one.
	Changed bool `json:"changed_during_backup,omitempty"`
}

// ChangedFiles counts the files copied while they were being written to.
func (t Tree) ChangedFiles() int {
	n := 0
	for _, f := range t.Files {
		if f.Changed {
			n++
		}
	}
	return n
}

func treeID(kind, name string) string { return kind + "-" + name }

// validate checks the shape a reader trusts before it joins any path.
func (t Tree) validate() error {
	if t.Kind != TreeKindData && t.Kind != TreeKindFolder {
		return fmt.Errorf("dr: tree %q has unknown kind %q", t.ID, t.Kind)
	}
	if !treeNamePattern.MatchString(t.Name) || t.ID != treeID(t.Kind, t.Name) {
		return fmt.Errorf("dr: tree %q has an unsafe name", t.ID)
	}
	if t.Member != treeMemberDir+t.ID+treeMemberExt {
		return fmt.Errorf("dr: tree %q names the member %q", t.ID, t.Member)
	}
	if !filepath.IsAbs(t.Path) || filepath.Clean(t.Path) != t.Path {
		return fmt.Errorf("dr: tree %q has a path that is not absolute and clean: %q", t.ID, t.Path)
	}
	above := t.Path
	for i := len(t.Parents) - 1; i >= 0; i-- {
		d := t.Parents[i]
		if t.Kind != TreeKindFolder || d.Path != filepath.Dir(above) || d.Path == above || d.Mode&^0o1777 != 0 {
			return fmt.Errorf("dr: tree %q names %q as a folder above it", t.ID, d.Path)
		}
		above = d.Path
	}
	return nil
}

// treeParents are the folders above dir, outermost first, below the filesystem's root.
func treeParents(dir string) []TreeDir {
	var out []TreeDir
	for d := filepath.Dir(dir); d != filepath.Dir(d); d = filepath.Dir(d) {
		info, err := os.Lstat(d)
		if err != nil || !info.IsDir() {
			return nil
		}
		uid, gid, ok := treeOwnerOf(info)
		if !ok {
			return nil
		}
		mode := uint32(info.Mode().Perm())
		if info.Mode()&fs.ModeSticky != 0 {
			mode |= 0o1000
		}
		out = append([]TreeDir{{Path: d, Mode: mode, UID: uid, GID: gid}}, out...)
	}
	return out
}

// validateTrees checks every tree of a manifest and that no two share an ID.
func validateTrees(trees []Tree) error {
	seen := map[string]bool{}
	for _, t := range trees {
		if err := t.validate(); err != nil {
			return err
		}
		if seen[t.ID] {
			return fmt.Errorf("dr: duplicate tree %q", t.ID)
		}
		seen[t.ID] = true
	}
	return nil
}

// PackedTree is a tree sealed on disk, ready for WriteAuthenticatedBundle. PackTree
// makes one, and NewPackedTree takes one a child sealed only when the KEK opens it to
// the tree it describes, so a bundle cannot carry a tree in the clear.
type PackedTree struct {
	Tree   Tree
	sealed string
	// left are the files of the tree its source left out with a reason.
	left []NotIncluded
}

// Remove deletes the sealed copy.
func (p *PackedTree) Remove() {
	if p != nil && p.sealed != "" {
		_ = os.Remove(p.sealed)
	}
}

// PackTree walks src, seals its tar under c into a new file in scratch and returns
// it. The source is only read. The plaintext never touches the disk: the tar flows
// through a pipe into the sealer.
func PackTree(c *KeyCipher, src TreeSource, scratch string) (*PackedTree, error) {
	if len(src.MaskValues) > 0 && src.Substitute == nil {
		return nil, fmt.Errorf("dr: pack %s: the tree has values to be masked of and nothing here masks them", src.Path)
	}
	var out *os.File
	t, left, err := packTree(c, src, scratch, func() (io.Writer, error) {
		f, err := os.CreateTemp(scratch, "tree-*.sealed")
		if err != nil {
			return nil, err
		}
		out = f
		return f, nil
	})
	if out == nil {
		return nil, err
	}
	if closeErr := out.Close(); err == nil && closeErr != nil {
		err = fmt.Errorf("dr: pack %s: %w", src.Path, closeErr)
	}
	if err != nil {
		_ = os.Remove(out.Name())
		return nil, err
	}
	return &PackedTree{Tree: t, sealed: out.Name(), left: left}, nil
}

// PackTreeTo is PackTree into out, a file of the caller's: the engine's child seals the
// accounts tree into the file its parent made in the scratch directory, and the parent
// takes it with NewPackedTree. scratch is where src's Substitute makes its copies (a tool's
// SQLite store); a source with a Substitute and no scratch is refused, never packed without
// it. It returns the tree out holds once sealed and the files its Substitute left out.
func PackTreeTo(c *KeyCipher, src TreeSource, out io.Writer, scratch string) (Tree, []NotIncluded, error) {
	if out == nil {
		return Tree{}, nil, errors.New("dr: pack tree requires somewhere to seal it")
	}
	if src.Substitute != nil && scratch == "" {
		return Tree{}, nil, fmt.Errorf("dr: pack %s: a tree packed with a substitute needs a scratch folder for its copies", src.Path)
	}
	if len(src.MaskValues) > 0 && src.Substitute == nil {
		return Tree{}, nil, fmt.Errorf("dr: pack %s: the tree has values to be masked of and nothing here masks them", src.Path)
	}
	return packTree(c, src, scratch, func() (io.Writer, error) { return out, nil })
}

// packTree walks src and seals its tar under c into the writer open gives, which it
// asks for once the tree is held; scratch is where src's Substitute makes its copies. It
// returns the files the Substitute left out with a reason.
func packTree(c *KeyCipher, src TreeSource, scratch string, open func() (io.Writer, error)) (Tree, []NotIncluded, error) {
	if c == nil {
		return Tree{}, nil, errors.New("dr: pack tree requires a KEK")
	}
	t := Tree{
		ID: treeID(src.Kind, src.Name), Kind: src.Kind, Name: src.Name, Path: src.Path,
		Member: treeMemberDir + treeID(src.Kind, src.Name) + treeMemberExt,
	}
	if err := t.validate(); err != nil {
		return Tree{}, nil, err
	}
	resolved, err := filepath.EvalSymlinks(src.Path)
	if err != nil {
		return Tree{}, nil, fmt.Errorf("dr: pack %s: %w", src.Path, err)
	}
	if info, err := os.Stat(resolved); err != nil || !info.IsDir() {
		return Tree{}, nil, fmt.Errorf("dr: pack %s: not a directory", src.Path)
	}
	// A registered folder is stored at its canonical path, and the backup's listing left out
	// one whose path no longer resolves to itself. One that resolves elsewhere now became a
	// link, or a folder above it did, after that check: it is not followed.
	if src.Kind == TreeKindFolder && resolved != filepath.Clean(src.Path) {
		return Tree{}, nil, fmt.Errorf("dr: pack %s: %w", src.Path, errTreeRootMoved)
	}
	if src.Kind == TreeKindFolder {
		t.Parents = treeParents(resolved)
	}
	// The tree is opened once and read only through that handle (writeTree).
	root, err := openTreeRoot(resolved)
	if err != nil {
		return Tree{}, nil, fmt.Errorf("dr: pack %s: %w", src.Path, err)
	}
	defer func() { _ = root.Close() }()
	out, err := open()
	if err != nil {
		return Tree{}, nil, err
	}
	pr, pw := io.Pipe()
	type walked struct {
		files []TreeFile
		err   error
	}
	done := make(chan walked, 1)
	var substitute treeSubstitute
	var left []NotIncluded
	if src.Substitute != nil {
		substitute = func(name string, dir *os.Root, base string, held *os.File) (TreeSubstitute, error) {
			path := filepath.Join(resolved, filepath.FromSlash(name))
			sub, err := src.Substitute(path, dir, base, held, scratch)
			if err == nil && sub.Omit && sub.Reason != "" {
				left = append(left, NotIncluded{Kind: src.Kind, Name: src.Name, Path: path, Reason: sub.Reason})
			}
			return sub, err
		}
	}
	for name, reason := range src.Skip {
		if info, err := root.Lstat(filepath.FromSlash(name)); err == nil && info.IsDir() {
			left = append(left, NotIncluded{Kind: src.Kind, Name: src.Name, Path: filepath.Join(resolved, filepath.FromSlash(name)), Reason: reason})
		}
	}
	go func() {
		files, err := writeTree(pw, root, treeWalk{substitute: substitute, skip: src.Skip})
		_ = pw.CloseWithError(err)
		done <- walked{files, err}
	}()
	h := sha256.New()
	counted := &countingReader{r: io.TeeReader(pr, h)}
	sealErr := c.sealStream(out, counted, snapshotChunkSize)
	if sealErr != nil {
		_ = pr.CloseWithError(sealErr)
	}
	w := <-done
	for _, err := range []error{w.err, sealErr} {
		if err != nil {
			return Tree{}, nil, fmt.Errorf("dr: pack %s: %w", src.Path, err)
		}
	}
	t.Files, t.SizeBytes, t.SHA256 = w.files, counted.n, hex.EncodeToString(h.Sum(nil))
	return t, left, nil
}

// NewPackedTree takes the tree t a child sealed with PackTreeTo into sealed, a regular
// file directly in scratch: the engine's child packs the accounts tree into the file the
// engine made there. It authenticates every chunk under c and checks the plaintext
// against t's size and digest, so a bundle still carries no tree in the clear and none
// its manifest does not describe. It changes nothing when it refuses; once it takes the
// file, Remove deletes it.
func NewPackedTree(c *KeyCipher, t Tree, sealed, scratch string, left []NotIncluded) (*PackedTree, error) {
	if c == nil {
		return nil, errors.New("dr: a packed tree requires a KEK")
	}
	if err := t.validate(); err != nil {
		return nil, err
	}
	roots := []string{t.Path}
	if resolved, err := filepath.EvalSymlinks(t.Path); err == nil {
		roots = append(roots, resolved)
	}
	for _, l := range left {
		inside := false
		for _, root := range roots {
			rel, err := filepath.Rel(root, l.Path)
			inside = inside || (err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
		}
		if l.Kind != t.Kind || l.Name != t.Name || !inside || l.Reason == "" {
			return nil, fmt.Errorf("dr: the sealed tree %s names %q as left out, which is not a file of it with a reason", t.ID, l.Path)
		}
	}
	dir, err := filepath.Abs(scratch)
	if err != nil {
		return nil, err
	}
	path, err := filepath.Abs(sealed)
	if err != nil {
		return nil, err
	}
	if filepath.Dir(path) != dir {
		return nil, fmt.Errorf("dr: the sealed tree %s is not a file of the scratch directory %s", sealed, scratch)
	}
	in, err := os.OpenFile(path, os.O_RDONLY|openNoFollow, 0)
	if err != nil {
		return nil, fmt.Errorf("dr: the sealed tree %s: %w", t.ID, err)
	}
	defer func() { _ = in.Close() }()
	if info, err := in.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("dr: the sealed tree %s is not a regular file", sealed)
	}
	if now, err := os.Lstat(path); err != nil || !now.Mode().IsRegular() {
		return nil, fmt.Errorf("dr: the sealed tree %s is not a regular file", sealed)
	}
	h, n := sha256.New(), &countingWriter{}
	if err := c.openStream(io.MultiWriter(h, n), in); err != nil {
		return nil, fmt.Errorf("dr: the sealed tree %s does not open under the KEK: %w", t.ID, err)
	}
	if n.n != t.SizeBytes || hex.EncodeToString(h.Sum(nil)) != t.SHA256 {
		return nil, fmt.Errorf("dr: the sealed tree %s does not hold the tree its description gives", t.ID)
	}
	return &PackedTree{Tree: t, sealed: path, left: left}, nil
}

// TreePacker packs one source into a sealed file in scratch. PackTree is the default;
// the engine supplies one that packs the accounts tree, which holds the persons' homes,
// in a child of its own SELinux domain (PackTreeTo, NewPackedTree).
type TreePacker func(c *KeyCipher, src TreeSource, scratch string) (*PackedTree, error)

// CollectTrees packs every source. A data subtree the host does not have is
// skipped; a registered folder that is gone is listed as not included. Any other
// failure aborts and removes what was packed: a backup that cannot read a file
// says so instead of certifying a copy without it.
func CollectTrees(c *KeyCipher, sources []TreeSource, scratch string) ([]*PackedTree, []NotIncluded, error) {
	return CollectTreesWith(c, sources, scratch, PackTree)
}

// CollectTreesWith is CollectTrees packing each source with pack; nil is PackTree.
func CollectTreesWith(c *KeyCipher, sources []TreeSource, scratch string, pack TreePacker) ([]*PackedTree, []NotIncluded, error) {
	if pack == nil {
		pack = PackTree
	}
	defer func() {
		for _, src := range sources {
			for _, v := range src.MaskValues {
				clear(v)
			}
		}
	}()
	var packed []*PackedTree
	var left []NotIncluded
	fail := func(err error) ([]*PackedTree, []NotIncluded, error) {
		for _, p := range packed {
			p.Remove()
		}
		return nil, nil, err
	}
	seen := map[string]bool{}
	for _, src := range sources {
		id := treeID(src.Kind, src.Name)
		if seen[id] {
			return fail(fmt.Errorf("dr: duplicate tree source %q", id))
		}
		seen[id] = true
		if _, err := os.Stat(src.Path); errors.Is(err, fs.ErrNotExist) {
			if src.Kind == TreeKindFolder {
				left = append(left, NotIncluded{Kind: src.Kind, Name: src.Name, Path: src.Path, Reason: "the folder does not exist on this host"})
			}
			continue
		}
		p, err := pack(c, src, scratch)
		if errors.Is(err, errTreeRootMoved) && src.Kind == TreeKindFolder {
			left = append(left, NotIncluded{Kind: src.Kind, Name: src.Name, Path: src.Path, Reason: "the folder changed while the backup opened it (it, or a folder above it, was replaced), so the backup did not follow it; take the backup again"})
			continue
		}
		if err != nil {
			return fail(err)
		}
		packed = append(packed, p)
		left = append(left, p.left...)
	}
	return packed, left, nil
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

type countingWriter struct{ n int64 }

func (c *countingWriter) Write(p []byte) (int, error) {
	c.n += int64(len(p))
	return len(p), nil
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

// treeDirEntered is called with a directory's name in its tree ("." is the root) just
// before the walk reads that directory. Tests set it to change the tree mid-walk.
var treeDirEntered = func(string) {}

// errTreeRootMoved is a tree root that was no longer the directory its path named when
// the backup opened it.
var errTreeRootMoved = errors.New("the directory changed while the backup opened it")

// openTreeRoot holds the directory dirPath, a path with no link in it, and keeps the handle
// only when it is the directory dirPath names: on Linux as the kernel places the open
// directory, elsewhere when dirPath still names, with no link, the directory held. The walk
// then reaches the tree only through the handle.
func openTreeRoot(dirPath string) (*os.Root, error) {
	root, err := os.OpenRoot(dirPath)
	if err != nil {
		return nil, err
	}
	dir, err := root.Open(".")
	if err == nil {
		err = heldDirIs(dir, dirPath)
		_ = dir.Close()
	}
	if err != nil {
		_ = root.Close()
		return nil, err
	}
	return root, nil
}

func heldDirIs(dir *os.File, dirPath string) error {
	held, err := dir.Stat()
	if err != nil {
		return err
	}
	if !held.IsDir() {
		return errTreeRootMoved
	}
	if at, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(int(dir.Fd()))); err == nil {
		if at != dirPath {
			return errTreeRootMoved
		}
		return nil
	}
	now, err := os.Lstat(dirPath)
	if err != nil || !os.SameFile(held, now) {
		return errTreeRootMoved
	}
	return nil
}

// writeTree writes the tree held as root as a tar to w: directories, regular files and
// symlinks, each with its mode, owner, times and POSIX ACLs. Sockets, devices and pipes
// hold nothing to restore. Everything is opened for reading only, through the directory
// that holds it: a name that becomes a link during the walk is read as the link it now is,
// or left out when it leads out of its directory, never followed out of the tree.
// treeSubstitute asks a tree's source what to carry in the place of the file name of the tree
// (TreeSource.Substitute); nil packs every file as it is.
type treeSubstitute func(name string, dir *os.Root, base string, held *os.File) (TreeSubstitute, error)

// errTreeFileOmitted is a file the tree's source left out.
var errTreeFileOmitted = errors.New("dr: the tree's source left the file out")

// treeWalk is what a walk asks of the tree's source: the substitute of each file, and the
// folders it leaves out (TreeSource.Skip).
type treeWalk struct {
	substitute treeSubstitute
	skip       map[string]string
}

func writeTree(w io.Writer, root *os.Root, walk treeWalk) ([]TreeFile, error) {
	tw := tar.NewWriter(w)
	var files []TreeFile
	treeDirEntered(".")
	if err := writeTreeDir(tw, root, ".", &files, walk); err != nil {
		return nil, err
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	return files, nil
}

// writeTreeDir writes the held directory at, named name in its tree, and what is below it.
func writeTreeDir(tw *tar.Writer, at *os.Root, name string, files *[]TreeFile, walk treeWalk) error {
	dir, err := at.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	info, err := dir.Stat()
	if err != nil {
		return err
	}
	if err := writeTreeHeader(tw, info, dir, name+"/", "", 0); err != nil {
		return err
	}
	bases, err := dir.Readdirnames(-1)
	if err != nil {
		return err
	}
	slices.Sort(bases)
	// A folder that changes while it is listed may give a name twice; a restore takes each once.
	for _, base := range slices.Compact(bases) {
		child := base
		if name != "." {
			child = name + "/" + base
		}
		info, err := at.Lstat(base)
		if errors.Is(err, fs.ErrNotExist) {
			continue // removed while the walk was running
		} else if err != nil {
			return err
		}
		switch {
		case info.IsDir():
			if _, skip := walk.skip[child]; skip {
				continue
			}
			treeDirEntered(child)
			sub, err := at.OpenRoot(base)
			if err != nil {
				if treeNameGone(err) {
					continue // gone, or no longer a directory of this one, since the listing
				}
				return err
			}
			err = writeTreeDir(tw, sub, child, files, walk)
			_ = sub.Close()
			if err != nil {
				return err
			}
		case info.Mode().IsRegular():
			f, err := packTreeFile(tw, at, base, child, walk.substitute)
			if treeNameGone(err) || errors.Is(err, errTreeFileOmitted) {
				continue
			} else if err != nil {
				return err
			}
			*files = append(*files, f)
		case info.Mode()&fs.ModeSymlink != 0:
			link, err := at.Readlink(base)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			} else if err != nil {
				return err
			}
			if err := writeTreeHeader(tw, info, nil, child, link, 0); err != nil {
				return err
			}
		}
	}
	return nil
}

// treeNameGone reports an error that says a name is no longer there to read as it was
// listed: it does not exist, it is no longer a file or a directory (a link, a file where a
// directory was), or it now leads out of the directory that holds it, which os.Root
// refuses.
func treeNameGone(err error) bool {
	var pathErr *fs.PathError
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.ELOOP) ||
		errors.As(err, &pathErr) && pathErr.Err.Error() == "path escapes from parent"
}

// treeEntryInfo is the FileInfo a backup gives tar for an entry: its owner names are
// none, so tar.FileInfoHeader does not look them up in /etc/passwd and /etc/group,
// which the backup trees' SELinux domain does not read. An entry carries its owner's
// numeric ids only.
type treeEntryInfo struct{ fs.FileInfo }

func (treeEntryInfo) Uname() (string, error) { return "", nil }
func (treeEntryInfo) Gname() (string, error) { return "", nil }

// writeTreeHeader writes the header of one entry; held is the open directory or file
// whose ACLs it carries (nil for a link).
func writeTreeHeader(tw *tar.Writer, info fs.FileInfo, held *os.File, name, link string, size int64) error {
	hdr, err := treeFileInfoHeader(treeEntryInfo{info}, link)
	if err != nil {
		return err
	}
	hdr.Name, hdr.Size = name, size
	hdr.AccessTime, hdr.ChangeTime = time.Time{}, time.Time{}
	hdr.Format = tar.FormatPAX
	if held != nil && (info.Mode().IsDir() || info.Mode().IsRegular()) {
		for k, v := range readACLs(held) {
			if hdr.PAXRecords == nil {
				hdr.PAXRecords = map[string]string{}
			}
			hdr.PAXRecords[k] = v
		}
	}
	return tw.WriteHeader(hdr)
}

// packTreeFile copies the regular file base of the held directory at into the tar as
// name. The header carries the size seen when the file was opened; a file that shrinks
// while it is read is padded with zeros to that size and marked Changed, one that grows is
// cut at it. A name that is no longer a regular file when it is opened is left out. The
// tree's source, when it substitutes, gives a copy to pack instead (packTreeCopy) or leaves
// the file out; the file itself is only ever opened for reading.
func packTreeFile(tw *tar.Writer, at *os.Root, base, name string, substitute treeSubstitute) (TreeFile, error) {
	f, err := at.OpenFile(base, os.O_RDONLY|openNoFollow, 0)
	if err != nil {
		return TreeFile{}, err
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return TreeFile{}, err
	}
	if !st.Mode().IsRegular() {
		return TreeFile{}, fs.ErrNotExist // a link inside the folder, or a directory, since the listing
	}
	if substitute != nil {
		sub, err := substitute(name, at, base, f)
		switch {
		case err != nil:
			if sub.File != "" {
				_ = os.Remove(sub.File)
			}
			return TreeFile{}, fmt.Errorf("copy %s: %w", name, err)
		case sub.Omit:
			if sub.File != "" {
				_ = os.Remove(sub.File)
			}
			return TreeFile{}, errTreeFileOmitted
		case sub.File != "":
			return packTreeCopy(tw, st, f, sub.File, name)
		case sub.Through != nil:
			return packTreeThrough(tw, st, f, name, sub.Through)
		}
	}
	size := st.Size()
	if err := writeTreeHeader(tw, st, f, name, "", size); err != nil {
		return TreeFile{}, err
	}
	h := sha256.New()
	dst := io.MultiWriter(tw, h)
	n, err := io.CopyN(dst, f, size)
	changed := false
	if errors.Is(err, io.EOF) {
		changed = true
		_, err = io.CopyN(dst, zeroReader{}, size-n)
	}
	if err != nil {
		return TreeFile{}, fmt.Errorf("read %s: %w", name, err)
	}
	if after, err := f.Stat(); err == nil && (after.Size() != size || !after.ModTime().Equal(st.ModTime())) {
		changed = true
	}
	return TreeFile{
		Path: name, SizeBytes: size, SHA256: hex.EncodeToString(h.Sum(nil)),
		Mode: uint32(st.Mode().Perm()), Changed: changed,
	}, nil
}

// packTreeThrough packs the file f holds as through writes it: under the header of its own
// size, padded with zeros when the file shrank while it was read (marked changed), exactly as
// a plain entry is; a through that writes more than the size is an error.
func packTreeThrough(tw *tar.Writer, st fs.FileInfo, f *os.File, name string, through func(io.ReaderAt, int64, io.Writer) (int64, error)) (TreeFile, error) {
	size := st.Size()
	if err := writeTreeHeader(tw, st, f, name, "", size); err != nil {
		return TreeFile{}, err
	}
	h := sha256.New()
	dst := io.MultiWriter(tw, h)
	n, err := through(f, size, dst)
	if err != nil {
		return TreeFile{}, fmt.Errorf("mask %s: %w", name, err)
	}
	changed := false
	switch {
	case n > size:
		return TreeFile{}, fmt.Errorf("mask %s: wrote %d bytes of a %d-byte file", name, n, size)
	case n < size:
		changed = true
		if _, err := io.CopyN(dst, zeroReader{}, size-n); err != nil {
			return TreeFile{}, fmt.Errorf("read %s: %w", name, err)
		}
	}
	if after, err := f.Stat(); err == nil && (after.Size() != size || !after.ModTime().Equal(st.ModTime())) {
		changed = true
	}
	return TreeFile{
		Path: name, SizeBytes: size, SHA256: hex.EncodeToString(h.Sum(nil)),
		Mode: uint32(st.Mode().Perm()), Changed: changed,
	}, nil
}

// packTreeCopy packs the copy at path, which the tree's source made, as the file name whose
// mode, time and ACLs held and st carry, and removes the copy.
func packTreeCopy(tw *tar.Writer, st fs.FileInfo, held *os.File, path, name string) (TreeFile, error) {
	defer func() { _ = os.Remove(path) }()
	c, err := os.Open(path)
	if err != nil {
		return TreeFile{}, fmt.Errorf("copy %s: %w", name, err)
	}
	defer func() { _ = c.Close() }()
	cst, err := c.Stat()
	if err != nil {
		return TreeFile{}, fmt.Errorf("copy %s: %w", name, err)
	}
	size := cst.Size()
	if err := writeTreeHeader(tw, st, held, name, "", size); err != nil {
		return TreeFile{}, err
	}
	h := sha256.New()
	if _, err := io.CopyN(io.MultiWriter(tw, h), c, size); err != nil {
		return TreeFile{}, fmt.Errorf("copy %s: %w", name, err)
	}
	return TreeFile{Path: name, SizeBytes: size, SHA256: hex.EncodeToString(h.Sum(nil)), Mode: uint32(st.Mode().Perm())}, nil
}

// verifyTreeMember authenticates every chunk of a sealed tree and checks the
// plaintext against the digest the keyed manifest vouches for.
func verifyTreeMember(c *KeyCipher, work string, t Tree) error {
	p, err := safeJoin(work, t.Member)
	if err != nil {
		return err
	}
	in, err := os.Open(p)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	h, n := sha256.New(), &countingWriter{}
	if err := c.openStream(io.MultiWriter(h, n), in); err != nil {
		return fmt.Errorf("DR payload %s: %w", t.Member, err)
	}
	if n.n != t.SizeBytes || hex.EncodeToString(h.Sum(nil)) != t.SHA256 {
		return fmt.Errorf("DR payload digest mismatch after opening %s (corrupt or altered export)", t.Member)
	}
	return nil
}

// TreeTarget is where one tree will be restored.
type TreeTarget struct {
	Tree Tree   `json:"tree"`
	Dest string `json:"dest"`
	// Real is Dest without the links on the way to it, as the plan followed them (treeWay): the restore
	// reaches the destination by it, through no link. A target that no plan made has none, and the
	// links to its Dest are followed as they are.
	Real string `json:"real,omitempty"`
	// Account, when set, is the account that owns the place the tree goes to: the
	// engine's, for a tree restored into its data directory. A backup records numeric
	// ids, and the engine's account has other ids on another machine (a package on
	// another distribution, a container). An entry recorded with the ids of the tree's
	// own top directory, which the engine made where the backup was taken, takes the
	// account's ids; any other id is restored as recorded.
	Account *TreeAccount `json:"account,omitempty"`
	// Source, when set beside Account, is the engine's account where the backup was taken
	// (SourceAccount), and takes the place of the ids of the tree's top directory: a
	// registered folder's own top directory may be a person's, so it does not say what the
	// engine owned.
	Source *TreeAccount `json:"source,omitempty"`
	// Final, when set, is where the caller moves the tree once it is restored in Dest: the
	// report names the owners of its entries there.
	Final string `json:"final,omitempty"`
	// Keep, when set, is the suffix an entry the restore replaces is renamed with (KeptPath)
	// instead of being removed, so a restore that stops part way can put it back
	// (UndoTreeRestore) and one that completes removes it (CommitTreeRestore).
	Keep string `json:"keep,omitempty"`
	// restored holds what the earlier trees of the same restore wrote (RestoreTreesWith): one
	// registered folder may be inside another, and what the restore finds there is then its own.
	restored map[string]bool
	// taken holds, for the same reason, what the report of the restore already counts in OwnerTaken.
	taken map[string]bool
}

// keepOf is the suffix the entry at target is set aside with: none, so it is removed, when an earlier
// tree of the same restore wrote it. It is not this server's, and an undo must not put it back.
func (tg TreeTarget) keepOf(target string) string {
	if tg.restored[target] {
		return ""
	}
	return tg.Keep
}

// TreeAccount is the numeric owner and group a restored tree's entries take.
type TreeAccount struct {
	UID int `json:"uid"`
	GID int `json:"gid"`
}

// engine is the account whose entries the restore gives to tg.Account, top being the header
// of the tree's own top directory (nil until it is read). An id the restore gives nothing of
// is UnknownID. With Source, no number is taken from root or given to it: a registered folder
// may hold files of root's that the engine never owned.
func (tg TreeTarget) engine(top *tar.Header) TreeAccount {
	switch {
	case tg.Account != nil && tg.Source != nil:
		from := *tg.Source
		if from.UID == 0 || tg.Account.UID == 0 {
			from.UID = UnknownID
		}
		if from.GID == 0 || tg.Account.GID == 0 {
			from.GID = UnknownID
		}
		return from
	case tg.Account != nil && top != nil:
		return TreeAccount{UID: top.Uid, GID: top.Gid}
	}
	return TreeAccount{UID: UnknownID, GID: UnknownID}
}

// owner is the owner and group hdr's entry is restored with.
func (tg TreeTarget) owner(top, hdr *tar.Header) (uid, gid int) {
	uid, gid = hdr.Uid, hdr.Gid
	from := tg.engine(top)
	if from.UID != UnknownID && hdr.Uid == from.UID {
		uid = tg.Account.UID
	}
	if from.GID != UnknownID && hdr.Gid == from.GID {
		gid = tg.Account.GID
	}
	return uid, gid
}

// The seams tests replace: whether this process sets owners, the change itself (of a link in
// a folder held open, and by descriptor), the change of an ACL, and how a backup makes an entry's header.
var (
	treeRestoreAsRoot  = func() bool { return os.Geteuid() == 0 }
	treeLchown         = heldDir.chownLink
	treeFchown         = chownHandle
	treeWriteACL       = writeACL
	treeFileInfoHeader = tar.FileInfoHeader
)

// AnotherAccounts reports whether this process runs as root and the file or the folder of info belongs to
// another account, uid: that account says what is in it, so root does not act on what it says.
func AnotherAccounts(info fs.FileInfo) (uid int, is bool) {
	uid, _, known := treeOwnerOf(info)
	return uid, known && uid != 0 && treeRestoreAsRoot()
}

// PlanTreeRestore decides where every tree of m goes and refuses a destination
// that already holds files, before a restore writes anything. A data tree goes to
// dataDir/<name>. A folder goes to its registered path, or to filesRoot/<id> when
// filesRoot is set (another host). force allows writing into a non-empty place;
// files of the same name are replaced and nothing else is removed. replaceData
// lifts the check for data trees only: the caller moves the live ones aside first
// (an in-place restore).
//
// A destination reached through a link that another account can have put there is refused (treeWay):
// that account would say where a restore run by root writes.
//
// A folder this process cannot make or write in does not stop the plan: every such folder is
// named in one *UnwritableFoldersError, returned with the whole plan, so that the caller can say
// everything to run before the restore at once.
func PlanTreeRestore(m *Manifest, dataDir, filesRoot string, force, replaceData bool) ([]TreeTarget, error) {
	var out []TreeTarget
	var unwritable UnwritableFoldersError
	for _, t := range m.Trees {
		if err := t.validate(); err != nil {
			return nil, err
		}
		dest, given := filepath.Join(dataDir, t.Name), dataDir
		if t.Kind == TreeKindFolder {
			dest, given = t.Path, ""
			if filesRoot != "" {
				dest, given = filepath.Join(filesRoot, t.ID), filesRoot
			}
		}
		replaced := replaceData && t.Kind == TreeKindData
		way, err := treeWay(t.Kind, given, dest, replaced)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", t.ID, err)
		}
		if !replaced {
			if err := checkTreeDestination(dest, force); err != nil {
				return nil, fmt.Errorf("%s: %w", t.ID, err)
			}
		}
		if t.Kind == TreeKindFolder {
			if at, err := treeDestinationBlocked(dest); at != "" {
				unwritable.Folders = append(unwritable.Folders, UnwritableFolder{Tree: t.ID, Dest: dest, At: at, Cause: err})
			}
		}
		out = append(out, TreeTarget{Tree: t, Dest: dest, Real: way})
	}
	if len(unwritable.Folders) > 0 {
		return out, &unwritable
	}
	return out, nil
}

// UnwritableFolder is a registered folder a restore cannot make or write in: Dest, kept from it by
// At (Dest itself, or the nearest folder above it that exists), for Cause.
type UnwritableFolder struct {
	Tree, Dest, At string
	Cause          error
}

// UnwritableFoldersError is the refusal of a restore with folders it cannot make or write in, with
// the two ways out: make each first for the account that runs the restore, or restore the folders
// under a directory that account can write. PlanTreeRestore returns it before anything is written.
type UnwritableFoldersError struct {
	Folders []UnwritableFolder
}

func (e *UnwritableFoldersError) Error() string {
	owner, group := "<account>", "<group>"
	if u, err := user.Current(); err == nil {
		owner, group = u.Username, u.Gid
		if g, err := user.LookupGroupId(u.Gid); err == nil {
			group = g.Name
		}
	}
	parts := make([]string, 0, len(e.Folders))
	for _, f := range e.Folders {
		parts = append(parts, fmt.Sprintf("%s: the restore cannot write %s: %s is not writable by %s (%v), and nothing has been restored yet. "+
			"Make the folder first: sudo install -d -o %s -g %s %s; or restore the folders under a directory %s can write: olivares dr restore … --files-root <directory>",
			f.Tree, f.Dest, f.At, owner, f.Cause, owner, group, hostcmd.Word(f.Dest), owner))
	}
	return strings.Join(parts, "\n")
}

func checkTreeDestination(dest string, force bool) error {
	entries, err := os.ReadDir(dest)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return fmt.Errorf("%s is not a readable directory: %w", dest, err)
	case len(entries) > 0 && !force:
		return fmt.Errorf("%s already holds files; restore them elsewhere with --files-root, or pass --force to replace files of the same name", dest)
	}
	return nil
}

// PreserveDataTrees renames every existing data-tree destination to dest+suffix, so
// a restore that replaces the live state keeps the old one beside it, as it does the
// store and the keys.
func PreserveDataTrees(targets []TreeTarget, suffix string) error {
	for _, tg := range targets {
		if tg.Tree.Kind != TreeKindData {
			continue
		}
		if _, err := os.Lstat(tg.Dest); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return fmt.Errorf("preserve %s before restoring its files: %w", tg.Dest, err)
		}
		if err := os.Rename(tg.Dest, tg.Dest+suffix); err != nil {
			return fmt.Errorf("preserve %s before restoring its files: %w", tg.Dest, err)
		}
	}
	return nil
}

// TreeRestoreReport counts what RestoreTrees wrote.
type TreeRestoreReport struct {
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
	// OwnerSkipped and ACLSkipped count entries whose owner or ACL could not be
	// restored (the restoring user is not root, or the filesystem has no ACLs).
	OwnerSkipped int `json:"owner_skipped"`
	ACLSkipped   int `json:"acl_skipped"`
	// Of the entries of the trees restored with TreeTarget.Source: OwnerMapped were the engine's
	// account's where the backup was taken (their owner or their group) and were given to
	// TreeTarget.Account, OwnerMappedAt the first; OwnerKept have an owner or a group of
	// another account, and keep its number. Neither counts an entry that was there already with
	// the owner and group the restore gives it. OwnerTaken are those another account's number
	// gives to TreeTarget.Account, as their owner, their group or a name in their ACL, with the
	// folders made above the trees, and on every run; OwnerTakenAt the first maxOwnerPaths.
	OwnerMapped   int      `json:"owner_mapped,omitempty"`
	OwnerMappedAt string   `json:"owner_mapped_at,omitempty"`
	OwnerKept     int      `json:"owner_kept,omitempty"`
	OwnerTaken    int      `json:"owner_taken,omitempty"`
	OwnerTakenAt  []string `json:"owner_taken_at,omitempty"`
	// RootOwned lists the entries restored with root as their owner because the
	// backup recorded root, so a caller that gives what root wrote to another account
	// leaves them root's.
	RootOwned []string `json:"root_owned,omitempty"`
	// ParentsMade lists the folders above a tree the restore had to make and what each was
	// given; ParentsSkipped, each folder it made and then left as made, with the reason.
	ParentsMade    []TreeParentMade `json:"parents_made,omitempty"`
	ParentsSkipped []string         `json:"parents_skipped,omitempty"`
	// LinksLeft lists the links that were where the backup holds an empty folder: the restore left
	// each, and what it leads to, as they were (LinkLeftNote).
	LinksLeft []string `json:"links_left,omitempty"`
	// Dests lists the destinations the restore wrote in (RestoredFolders).
	Dests []TreeDest `json:"dests,omitempty"`
	// Wrote lists every file, link and folder the restore made, in the order it made them,
	// also when it fails part way; Kept, each entry it renamed aside (KeptPath with
	// TreeTarget.Keep). UndoTreeRestore and CommitTreeRestore read both.
	Wrote []string `json:"wrote,omitempty"`
	Kept  []string `json:"kept,omitempty"`
	// DirModes are the modes of the folders that were there before and got the backup's.
	DirModes []TreeDirMode `json:"dir_modes,omitempty"`
}

// MapPaths is r with f applied to every path in it that an undo or a change of owner goes by, to the
// links it left and to the entries whose owner it names: PathText where the report travels as JSON, and ParsePathText where it arrives.
func (r TreeRestoreReport) MapPaths(f func(string) (string, error)) (TreeRestoreReport, error) {
	var err error
	for _, list := range []*[]string{&r.RootOwned, &r.LinksLeft, &r.Wrote, &r.Kept, &r.OwnerTakenAt} {
		*list = slices.Clone(*list)
		for i := range *list {
			if (*list)[i], err = f((*list)[i]); err != nil {
				return r, err
			}
		}
	}
	if r.OwnerMappedAt != "" {
		if r.OwnerMappedAt, err = f(r.OwnerMappedAt); err != nil {
			return r, err
		}
	}
	r.DirModes = slices.Clone(r.DirModes)
	for i := range r.DirModes {
		if r.DirModes[i].Path, err = f(r.DirModes[i].Path); err != nil {
			return r, err
		}
	}
	r.Dests = slices.Clone(r.Dests)
	for i := range r.Dests {
		d := &r.Dests[i]
		if d.Dest, err = f(d.Dest); err != nil {
			return r, err
		}
		if d.Real, err = f(d.Real); err != nil {
			return r, err
		}
	}
	return r, nil
}

// TreeDirMode is the mode, the set-id and sticky bits included, of a folder at Path.
type TreeDirMode struct {
	Path string      `json:"path"`
	Mode fs.FileMode `json:"mode"`
}

const treeDirModeBits = fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky

// TreeParentMade is a folder a restore made above a tree: the mode it gave it; whether that
// mode is the one the backup found it with (else the default 0755), and, if not, whether the
// bundle recorded it for another place (the tree went elsewhere); and whether the restore gave
// it the owner the backup found it with (only a restore that runs as root can), or, where that
// was the engine's account there, the engine's here.
type TreeParentMade struct {
	Path       string `json:"path"`
	Mode       uint32 `json:"mode"`
	AsRecorded bool   `json:"as_recorded"`
	Elsewhere  bool   `json:"elsewhere,omitempty"`
	OwnerGiven bool   `json:"owner_given,omitempty"`
	// OwnerMapped is set with OwnerGiven when the owner or group given has another number here.
	OwnerMapped bool `json:"owner_mapped,omitempty"`
}

func (r *TreeRestoreReport) add(o TreeRestoreReport) {
	r.Files += o.Files
	r.Bytes += o.Bytes
	r.OwnerSkipped += o.OwnerSkipped
	r.ACLSkipped += o.ACLSkipped
	r.OwnerMapped += o.OwnerMapped
	r.OwnerKept += o.OwnerKept
	r.OwnerTaken += o.OwnerTaken
	if r.OwnerMappedAt == "" {
		r.OwnerMappedAt = o.OwnerMappedAt
	}
	r.OwnerTakenAt = append(r.OwnerTakenAt, o.OwnerTakenAt[:min(len(o.OwnerTakenAt), maxOwnerPaths-len(r.OwnerTakenAt))]...)
	r.RootOwned = append(r.RootOwned, o.RootOwned...)
	r.ParentsMade = append(r.ParentsMade, o.ParentsMade...)
	r.ParentsSkipped = append(r.ParentsSkipped, o.ParentsSkipped...)
	r.LinksLeft = append(r.LinksLeft, o.LinksLeft...)
	r.Dests = append(r.Dests, o.Dests...)
	r.Wrote = append(r.Wrote, o.Wrote...)
	r.Kept = append(r.Kept, o.Kept...)
	r.DirModes = append(r.DirModes, o.DirModes...)
}

// fileNameMax is the longest file name, in bytes, of the filesystems a server keeps its folders on.
const fileNameMax = 255

// KeptPath is where a restore with TreeTarget.Keep keep sets the entry at p aside: p + keep, or, when
// that name is longer than a file name may be, a shorter one that a digest of the whole name keeps
// apart from any other's.
func KeptPath(p, keep string) string {
	dir, base := filepath.Split(p)
	if len(base)+len(keep) <= fileNameMax {
		return p + keep
	}
	sum := sha256.Sum256([]byte(base))
	tail := "." + hex.EncodeToString(sum[:8]) + keep
	return dir + strings.ToValidUTF8(base[:fileNameMax-len(tail)], "") + tail
}

// UnfinishedTreeFile is the name, set aside as KeptPath does, that a restore into a registered folder
// writes each file under until the file is whole. So a file under its own name there is a whole one,
// with the time the backup recorded, or it is not the restore's.
const UnfinishedTreeFile = ".olivares-unfinished"

// UndoTreeRestore takes back what a restore reported writing (rep): every file, link and folder it
// made is removed, last made first, and every entry it replaced is put back from where it was set
// aside (KeptPath). It goes by the names: what another program saved there after the restore wrote it
// goes too. A path that two trees of the restore wrote, one registered folder being inside another, is
// taken back once: by the second time this server's own entry is there again.
//
// A log beside a database the restore wrote is that database's, also one another program wrote there
// since, and goes with it; the log set aside with the replaced database comes back after it, so an
// undo that is cut short never leaves it beside the restored one. It needs no room: it only removes
// and renames. A folder it made that holds something else now (written there by another program while
// the restore ran) is left, and named in the error with every step that failed; the steps that can go
// on, do. So is what it wrote in a folder that something else has taken the place of since
// (RestoredFolders). The folders take the modes they had first (RestoredFolders.Reopen).
func UndoTreeRestore(rep TreeRestoreReport, keep string) error {
	folders := RestoredFolders{Dests: rep.Dests}
	defer folders.Close()
	folders.Reopen(rep.DirModes, rep.Wrote)
	kept := make(map[string]bool, len(rep.Kept))
	for _, p := range rep.Kept {
		kept[p] = true
	}
	wrote := make(map[string]bool, len(rep.Wrote))
	for _, p := range rep.Wrote {
		wrote[p] = true
	}
	var errs []error
	putBack := func(p string) {
		if err := folders.Rename(KeptPath(p, keep), p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, fmt.Errorf("put back %s: %w", p, err))
		}
		delete(kept, p)
	}
	remove := func(p string) {
		if err := folders.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, fmt.Errorf("remove %s, which the restore wrote: %w", p, err))
		}
	}
	undone := make(map[string]bool, len(wrote))
	for i := len(rep.Wrote) - 1; i >= 0; i-- {
		p := rep.Wrote[i]
		if undone[p] {
			continue
		}
		undone[p] = true
		if database, err := folders.IsSQLiteFile(p); err != nil {
			// Its log cannot be told from another file, and beside the old database it would do harm.
			errs = append(errs, fmt.Errorf("read %s: %w", p, err))
			delete(kept, p)
			continue
		} else if database {
			for _, suffix := range SQLiteSides {
				if _, err := folders.Lstat(p + suffix); err == nil {
					remove(p + suffix)
				}
			}
		}
		if kept[p] && !wrote[SQLiteSideOf(p)] {
			putBack(p)
			continue
		}
		remove(p)
	}
	// An entry renamed aside whose new copy was never made, and the log of a database put back above.
	for _, p := range rep.Kept {
		if kept[p] {
			putBack(p)
		}
	}
	return errors.Join(append(errs, folders.Left())...)
}

// CommitTreeRestore removes the entries a completed restore replaced (rep.Kept), where it set them
// aside (KeptPath).
func CommitTreeRestore(rep TreeRestoreReport, keep string) error {
	folders := RestoredFolders{Dests: rep.Dests}
	defer folders.Close()
	var errs []error
	for _, p := range rep.Kept {
		if err := folders.Remove(KeptPath(p, keep)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, fmt.Errorf("remove %s, the copy the restore replaced: %w", KeptPath(p, keep), err))
		}
	}
	return errors.Join(errs...)
}

// LinkLeftNote says what a restore did about link, one of TreeRestoreReport.LinksLeft.
func LinkLeftNote(link string) string {
	return link + " is a symbolic link where the backup holds an empty folder: the restore left the link, and what it leads to, as they were"
}

// replaceTreeEntry clears name in the folder in for a new entry: an entry there is renamed aside
// (KeptPath) and noted in rep.Kept when keep is set, and removed otherwise. The first entry set aside is
// the one that was there before the restore: a later one never takes its place.
func replaceTreeEntry(in heldDir, name, keep string, rep *TreeRestoreReport) error {
	if _, err := in.lstat(name); err != nil {
		return nil
	}
	if keep == "" {
		return in.remove(name)
	}
	aside := KeptPath(name, keep)
	if _, err := in.lstat(aside); err == nil {
		return in.remove(name)
	}
	if err := in.rename(name, aside); err != nil {
		return err
	}
	rep.Kept = append(rep.Kept, in.at(name))
	return nil
}

// TreeEntry is one entry of a tree as its sealed member holds it: a folder, a file, or a link, whose
// Link is what it points to.
type TreeEntry struct {
	Path    string
	Dir     bool
	Link    string
	ModTime time.Time
}

// ListTree reads the entries of the sealed member of t in work, an opened bundle that
// VerifyBundleIntegrity accepted, and writes none. The manifest lists the files alone.
func ListTree(c *KeyCipher, work string, t Tree) ([]TreeEntry, error) {
	in, err := OpenTreeMember(work, t)
	if err != nil {
		return nil, err
	}
	defer func() { _ = in.Close() }()
	pr, pw := io.Pipe()
	go func() {
		_ = pw.CloseWithError(c.openStream(pw, in))
	}()
	defer func() { _ = pr.Close() }()
	var entries []TreeEntry
	for tr := tar.NewReader(pr); ; {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return entries, nil
		}
		if err != nil {
			return nil, fmt.Errorf("list %s: %w", t.ID, err)
		}
		e := TreeEntry{Path: strings.TrimSuffix(hdr.Name, "/"), Dir: hdr.Typeflag == tar.TypeDir, ModTime: hdr.ModTime}
		if e.Path != "." {
			if _, err := joinTreeEntry(work, e.Path); err != nil {
				return nil, err
			}
		}
		if hdr.Typeflag == tar.TypeSymlink {
			e.Link = hdr.Linkname
		}
		entries = append(entries, e)
	}
}

// TreeUnpacker restores one tree of work, an opened bundle, under its target and
// reports what it wrote, also when it fails part way. RestoreTree is the default; the
// engine supplies one that restores the accounts tree, which holds the persons' homes,
// in a child of its own SELinux domain (OpenTreeMember, RestoreTreeFrom).
type TreeUnpacker func(c *KeyCipher, work string, tg TreeTarget) (TreeRestoreReport, error)

// RestoreTrees opens every sealed tree in work and writes it under its target. It
// re-checks each file against the manifest's digest as it lands and fails on a
// file the manifest does not list or one it lists and the tar lacks.
func RestoreTrees(c *KeyCipher, work string, targets []TreeTarget) (TreeRestoreReport, error) {
	return RestoreTreesWith(c, work, targets, RestoreTree)
}

// RestoreTreesWith is RestoreTrees restoring each tree with unpack; nil is RestoreTree.
func RestoreTreesWith(c *KeyCipher, work string, targets []TreeTarget, unpack TreeUnpacker) (TreeRestoreReport, error) {
	if unpack == nil {
		unpack = RestoreTree
	}
	var rep TreeRestoreReport
	restored, taken := map[string]bool{}, map[string]bool{}
	for _, tg := range targets {
		tg.restored, tg.taken = restored, taken
		one, err := unpack(c, work, tg)
		rep.add(one)
		for _, p := range one.Wrote {
			restored[p] = true
		}
		if err != nil {
			return rep, fmt.Errorf("restore %s into %s: %w", tg.Tree.ID, tg.Dest, err)
		}
	}
	return rep, nil
}

// RestoreTree restores the sealed member of tg in work under tg.Dest.
func RestoreTree(c *KeyCipher, work string, tg TreeTarget) (TreeRestoreReport, error) {
	in, err := OpenTreeMember(work, tg.Tree)
	if err != nil {
		return TreeRestoreReport{}, err
	}
	defer func() { _ = in.Close() }()
	return RestoreTreeFrom(c, in, tg)
}

// OpenTreeMember opens the sealed member of t in work, an opened bundle, for reading.
func OpenTreeMember(work string, t Tree) (*os.File, error) {
	if err := t.validate(); err != nil {
		return nil, err
	}
	member, err := safeJoin(work, t.Member)
	if err != nil {
		return nil, err
	}
	return os.Open(member)
}

// RestoreTreeFrom restores tg from sealed, its sealed member, under tg.Dest: the
// engine's child restores the accounts tree from the member its parent opened.
func RestoreTreeFrom(c *KeyCipher, sealed io.Reader, tg TreeTarget) (TreeRestoreReport, error) {
	var rep TreeRestoreReport
	if c == nil {
		return rep, errors.New("dr: restore tree requires a KEK")
	}
	if err := tg.Tree.validate(); err != nil {
		return rep, err
	}
	err := restoreTree(c, sealed, tg, &rep)
	return rep, err
}

// treeEntry is one entry of a tree being restored: where it goes, its header, and the owner
// and group of what lay there before (TreeTarget.ownerBefore).
type treeEntry struct {
	path string
	hdr  *tar.Header
	was  *TreeAccount
}

// dirMeta is a folder of the tree, whose metadata is set last (applyTreeDirMeta).
type dirMeta struct {
	treeEntry
	name string // in the tree
}

func restoreTree(c *KeyCipher, in io.Reader, tg TreeTarget, rep *TreeRestoreReport) error {
	pr, pw := io.Pipe()
	go func() {
		_ = pw.CloseWithError(c.openStream(pw, in))
	}()
	defer func() { _ = pr.Close() }()

	h, n := sha256.New(), &countingWriter{}
	stream := io.TeeReader(pr, io.MultiWriter(h, n))
	tr := tar.NewReader(stream)
	want := make(map[string][]TreeFile, len(tg.Tree.Files)) // by recordedName: more than one may share it
	for _, f := range tg.Tree.Files {
		name := recordedName(f.Path)
		want[name] = append(want[name], f)
	}
	topWas := tg.ownerBefore(tg.Dest)
	dest, made, err := holdTreeWay(tg.Dest, tg.Real, rep)
	if err != nil {
		return err
	}
	defer dest.close()
	defer closeMadeTreeDirs(made)
	if n := len(made); n > 0 && made[n-1].path == tg.Dest {
		made = made[:n-1] // the tree brings the destination's own mode and owner
	}
	if err := checkMadeTreeDirs(made); err != nil {
		return err
	}
	var dir heldDir // the folder of the entry
	defer func() { dir.close() }()
	var dirs []dirMeta
	var top *tar.Header
	seen, given := 0, tarNames{}
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		name := strings.TrimSuffix(hdr.Name, "/")
		target := tg.Dest
		if name != "." {
			if target, err = joinTreeEntry(tg.Dest, name); err != nil {
				return err
			}
		}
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
		e := treeEntry{path: target, hdr: hdr, was: topWas}
		if name != "." {
			e.was = tg.ownerBefore(target)
		}
		if !dest.still() {
			return treeReplacedError(tg.Dest)
		}
		dir.close()
		if dir, err = dest.enter(path.Dir(name), rep); err != nil {
			return err
		}
		base := path.Base(name)
		switch hdr.Typeflag {
		case tar.TypeDir:
			there, _ := dir.lstat(base)
			if there.Mode&fs.ModeSymlink != 0 {
				rep.LinksLeft = append(rep.LinksLeft, target)
				continue
			}
			// The top may have been made above; the others only here.
			if mode, is := there.DirMode(target); is && (name != "." || !slices.Contains(rep.Wrote, target)) {
				rep.DirModes = append(rep.DirModes, mode)
			}
			folder, err := dir.enter(base, rep)
			if err != nil {
				return err
			}
			folder.close()
			if name == "." {
				top = hdr
			}
			dirs = append(dirs, dirMeta{e, name})
		case tar.TypeReg:
			recorded := recordedName(name)
			if len(want[recorded]) == 0 {
				return fmt.Errorf("the tar holds %q, which the manifest does not list", name)
			}
			mixed := false
			if db := given.databaseOfAnotherPass(name); db != "" {
				if mixed, err = isSQLiteFile(dir, path.Base(db)); err != nil {
					return err
				}
			}
			var is int
			if mixed {
				is, _, err = readTreeFile(io.Discard, tr, name, want[recorded]) // checked, not written
			} else {
				is, err = restoreTreeFile(tr, dir, base, e, tg, top, want[recorded], rep)
			}
			if err != nil {
				return err
			}
			want[recorded] = slices.Delete(want[recorded], is, is+1)
			seen++
		case tar.TypeSymlink:
			if there, err := dir.lstat(base); err == nil && there.Mode.IsDir() {
				return fmt.Errorf("%s is a directory and the backup holds a link there", target)
			}
			if err := replaceTreeEntry(dir, base, tg.keepOf(target), rep); err != nil {
				return err
			}
			if err := dir.symlink(hdr.Linkname, base); err != nil {
				return err
			}
			rep.Wrote = append(rep.Wrote, target)
			giveTreeOwner(e, tg, top, func(uid, gid int) error { return treeLchown(dir, base, uid, gid) }, rep)
		default:
			return fmt.Errorf("entry %q has unsupported type %q", hdr.Name, string(hdr.Typeflag))
		}
	}
	if _, err := io.Copy(io.Discard, stream); err != nil {
		return err
	}
	if seen != len(tg.Tree.Files) {
		return fmt.Errorf("the manifest lists %d files and the tar holds %d", len(tg.Tree.Files), seen)
	}
	if n.n != tg.Tree.SizeBytes || hex.EncodeToString(h.Sum(nil)) != tg.Tree.SHA256 {
		return errors.New("the opened tree does not match its manifest digest")
	}
	if !dest.still() {
		return treeReplacedError(tg.Dest)
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		if err := applyTreeDirMeta(dest, dirs[i], tg, top, rep); err != nil {
			return err
		}
	}
	return giveTreeParents(tg, top, made, rep)
}

// treeNameTwiceError refuses a tar that holds an entry of a tree twice: a file that stands twice for its name
// would stand for one the tar lacks.
func treeNameTwiceError(name string) error { return fmt.Errorf("the tar holds %q twice", name) }

// readTreeEntryAgain reads an entry whose name the tar has already given, as an entry of the type kind, and
// returns how many files of want, the manifest's, it stands for. The backups up to version 1.0.6 took a name
// twice when the system gave it twice, which it may do for a folder that changes while it is listed: the
// manifest then lists the file twice too, each with its own digest. The first one stays, and the other is
// checked and not written. Every other name that comes twice is refused, and so is one that the manifest may
// record for another (recordedName).
func readTreeEntryAgain(tr io.Reader, hdr *tar.Header, kind byte, name string, want map[string][]TreeFile) (files int, err error) {
	switch {
	case hdr.Typeflag != kind:
	case kind == tar.TypeDir || kind == tar.TypeSymlink:
		return 0, nil
	case kind == tar.TypeReg && len(want[name]) > 0 && !strings.ContainsRune(name, utf8.RuneError):
		is, _, err := readTreeFile(io.Discard, tr, name, want[name])
		if err != nil {
			return 0, err
		}
		want[name] = slices.Delete(want[name], is, is+1)
		return 1, nil
	}
	return 0, treeNameTwiceError(name)
}

// tarNames are the names that a tar has given. A backup up to version 1.0.6 can hold a folder twice, each time
// with what was in it then (readTreeEntryAgain), so a name keeps which pass of its folder gave it.
type tarNames map[string]*tarName

type tarName struct {
	kind   byte // the type of the entry
	pass   int  // of the folder that holds it
	passes int  // of a folder: how often it came again
}

func (n tarNames) passOf(name string) int {
	if dir := n[path.Dir(name)]; dir != nil {
		return dir.passes
	}
	return 0
}

func (n tarNames) add(name string, kind byte) {
	n[name] = &tarName{kind: kind, pass: n.passOf(name)}
}

func (n tarNames) cameAgain(name string) { n[name].passes++ }

// databaseOfAnotherPass is the file that name, just added, would be a side of (SQLiteSides) when an earlier pass of
// their folder gave that file, else "". The log of a live database is of its own pass only: beside the database of
// an earlier one, the next program that opens it would replay the log into it, with no error.
func (n tarNames) databaseOfAnotherPass(name string) string {
	db := SQLiteSideOf(name)
	if was := n[db]; was == nil || was.kind != tar.TypeReg || was.pass == n[name].pass {
		return ""
	}
	return db
}

// madeTreeDir is a folder a restore made above a tree, held open from its making
// (holdTreeWay), with the device and inode it was made with.
type madeTreeDir struct {
	path     string
	f        *os.File
	dev, ino uint64
}

func closeMadeTreeDirs(made []madeTreeDir) {
	for _, m := range made {
		_ = m.f.Close()
	}
}

// checkMadeTreeDirs checks that this process owns the folders made above a tree: they are the ones it
// made, and not others put in their place before it opened them.
func checkMadeTreeDirs(made []madeTreeDir) error {
	for _, m := range made {
		info, err := m.f.Stat()
		if err != nil {
			return err
		}
		if uid, _, ok := treeOwnerOf(info); ok && uid != os.Geteuid() {
			return fmt.Errorf("%s is not the folder this restore made", m.path)
		}
	}
	return nil
}

// giveTreeParents gives each folder the restore made above tg's destination, innermost
// first and through the descriptor it was made with, the mode, SELinux label (when run as
// root, before handing ownership away) and owner the backup found it with when the tree
// goes back where it was taken (its owner taken as the tree's own entries are,
// TreeTarget.owner), and else mode 0755, root's: no folder is handed to another account
// while root still has to act below it, and nothing is done through a path. A folder whose
// path no longer names the one the restore made is left as made and named. A mode it cannot
// set fails the restore: the folder would stay root's with mode 0700.
func giveTreeParents(tg TreeTarget, top *tar.Header, made []madeTreeDir, rep *TreeRestoreReport) error {
	defer closeMadeTreeDirs(made)
	recorded := map[string]TreeDir{}
	if tg.Dest == tg.Tree.Path {
		for _, d := range tg.Tree.Parents {
			recorded[d.Path] = d
		}
	}
	for i := len(made) - 1; i >= 0; i-- {
		m := made[i]
		if !madeTreeDirStill(m) {
			rep.ParentsSkipped = append(rep.ParentsSkipped, m.path+": it was replaced while the restore ran, so the restore left it as it was made (root's, 0700)")
			continue
		}
		d, ok := recorded[m.path]
		mode := fs.FileMode(0o755)
		if ok {
			mode = fs.FileMode(d.Mode & 0o777)
			if d.Mode&0o1000 != 0 {
				mode |= fs.ModeSticky
			}
		}
		if err := m.f.Chmod(mode); err != nil {
			return fmt.Errorf("give %s, a folder the restore made above %s, mode %#o: %w", m.path, tg.Dest, mode.Perm(), err)
		}
		// Only a restore that runs as root (the CLI) relabels: the engine's console restore
		// leaves what it makes with the label the engine gives it, as it does the tree's own.
		// Label through the open handle while the folder is still root's, before fchown hands
		// ownership to another account.
		if treeRestoreAsRoot() {
			labelMadeDir(m)
		}
		ownerGiven, ownerMapped := false, false
		if ok && treeRestoreAsRoot() {
			hdr := &tar.Header{Uid: d.UID, Gid: d.GID}
			uid, gid := tg.owner(top, hdr)
			if err := treeFchown(m.f, uid, gid); err != nil {
				rep.OwnerSkipped++
				rep.ParentsSkipped = append(rep.ParentsSkipped, fmt.Sprintf("%s: its owner could not be set (%v)", m.path, err))
			} else {
				ownerGiven, ownerMapped = true, uid != d.UID || gid != d.GID
				if tg.takesOwner(hdr) {
					rep.noteTaken(tg, m.path)
				}
			}
		}
		bits := uint32(mode.Perm())
		if mode&fs.ModeSticky != 0 {
			bits |= 0o1000
		}
		rep.ParentsMade = append([]TreeParentMade{{Path: m.path, Mode: bits, AsRecorded: ok, OwnerGiven: ownerGiven, OwnerMapped: ownerMapped,
			Elsewhere: !ok && tg.Dest != tg.Tree.Path && len(tg.Tree.Parents) > 0}}, rep.ParentsMade...)
	}
	return nil
}

// SQLiteSides are the suffixes of the files SQLite keeps beside a database: what a server or a tool
// that was killed left there holds changes of that database only. A restore that sets a database aside
// sets them aside with it, and whoever puts the database back puts them back too.
var SQLiteSides = []string{"-wal", "-shm", "-journal"}

// sqliteMagic is how every SQLite database starts.
const sqliteMagic = "SQLite format 3\x00"

// SQLiteSideOf is the database that a file named p would be a side of (SQLiteSides), or "".
func SQLiteSideOf(p string) string {
	for _, suffix := range SQLiteSides {
		if db, ok := strings.CutSuffix(p, suffix); ok {
			return db
		}
	}
	return ""
}

// isSQLiteFile is RestoredFolders.IsSQLiteFile of name in the folder in.
func isSQLiteFile(in heldDir, name string) (bool, error) {
	there, err := in.lstat(name)
	if err == nil && !there.Mode.IsRegular() {
		return false, nil
	}
	var f *os.File
	if err == nil {
		f, err = in.openFile(name)
	}
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) || errors.Is(err, errNotPlainFile) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	return startsAsSQLite(f)
}

func startsAsSQLite(f io.Reader) (bool, error) {
	head := make([]byte, len(sqliteMagic))
	if _, err := io.ReadFull(f, head); errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return string(head) == sqliteMagic, nil
}

// restoreTreeFile writes the next file of tr, the entry e, as name in the folder in. When it is a SQLite
// database, the files SQLite kept beside the replaced one (SQLiteSides) go too, but for those this restore wrote: the
// next program that opened the restored database would replay such a log into it, with no error. They
// are cleared as the replaced file is, and first: a restore that is killed never leaves the restored
// database beside them, also when the tree brings a log of its own, which comes after its database. What
// the file holds decides, not a list of stores: a tool's store, and the store of an edition this build is
// not, are cleared too.
//
// In a registered folder of a restore that keeps what it replaces (TreeTarget.Keep), the file is
// written under another name (UnfinishedTreeFile) and takes its own once it is whole, so whoever undoes a
// killed restore can tell its files from those of other programs. A data folder was moved aside before,
// with all it held, and its files are written in place.
//
// want are the manifest's files of that name; restoreTreeFile returns the place of the one it wrote,
// which their size and digest tell.
func restoreTreeFile(tr io.Reader, in heldDir, name string, e treeEntry, tg TreeTarget, top *tar.Header, want []TreeFile, rep *TreeRestoreReport) (int, error) {
	target := in.at(name)
	if there, err := in.lstat(name); err == nil && there.Mode.IsDir() {
		return 0, fmt.Errorf("%s is a directory and the backup holds a file there", target)
	}
	head := make([]byte, len(sqliteMagic))
	read, err := io.ReadFull(tr, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return 0, err
	}
	clearTarget := func() error {
		replaced, err := isSQLiteFile(in, name)
		if err != nil {
			return err
		}
		if string(head) == sqliteMagic || replaced {
			for _, suffix := range SQLiteSides {
				side := in.at(name + suffix)
				if slices.Contains(rep.Wrote, side) {
					continue
				}
				keep := tg.keepOf(side)
				if replaced && tg.restored[target] {
					keep = "" // a log of the database an earlier tree restored, whoever wrote it
				}
				if err := replaceTreeEntry(in, name+suffix, keep, rep); err != nil {
					return err
				}
			}
		}
		keep := tg.keepOf(target)
		if db := SQLiteSideOf(name); db != "" && (tg.restored[in.at(db)] || slices.Contains(rep.Wrote, in.at(db))) {
			if restored, err := isSQLiteFile(in, db); err != nil {
				return err
			} else if restored {
				keep = "" // another program's log of the restored database: nothing to put back
			}
		}
		return replaceTreeEntry(in, name, keep, rep)
	}
	at := name
	if tg.Keep != "" && tg.Tree.Kind == TreeKindFolder {
		at = KeptPath(UnfinishedTreeFile, tg.Keep)
	} else if err := clearTarget(); err != nil {
		return 0, err
	}
	f, err := in.create(at)
	if err != nil {
		return 0, err
	}
	rep.Wrote = append(rep.Wrote, in.at(at))
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.MultiReader(bytes.NewReader(head[:read]), tr))
	sum := hex.EncodeToString(h.Sum(nil))
	is := slices.IndexFunc(want, func(f TreeFile) bool { return f.SizeBytes == n && f.SHA256 == sum })
	if err == nil && is < 0 {
		err = fmt.Errorf("%q does not match its manifest digest", e.hdr.Name)
	}
	if err == nil {
		// Through the handle that wrote it: another file may have its name by now.
		applyTreeMeta(f, e, tg, top, rep)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return 0, err
	}
	if at != name {
		if err := clearTarget(); err != nil {
			return 0, err
		}
		if err := in.rename(at, name); err != nil {
			return 0, err
		}
		rep.Wrote[len(rep.Wrote)-1] = target
	}
	rep.Files++
	rep.Bytes += n
	return is, nil
}

// linkInTheWayError refuses link, on the way to where a tree of kind goes, with the ways out.
func linkInTheWayError(kind, link string) error {
	other := "restore the folders elsewhere: olivares dr restore … --files-root <directory>"
	if kind == TreeKindData {
		other = "restore with --in-place (SQLite) or from the console, which move the link aside first"
	}
	return fmt.Errorf("%s is a symbolic link that another account can have put there, so the restore does not follow it, and nothing has been restored yet. "+
		"Put the folder itself, or a bind mount, in the place of the link; or %s", link, other)
}

// treeReplacedError stops a restore that finds something else where dir was, a folder it writes in.
func treeReplacedError(dir string) error {
	return fmt.Errorf("%s was replaced by something else while the restore ran", dir)
}

// applyTreeMeta sets the owner (TreeTarget.owner), mode, ACLs (TreeTarget.acl) and times of f, the file or
// the folder that the restore wrote for e.
// Setuid and setgid bits are never restored. An owner or ACL the restoring user
// cannot set is counted, not fatal.
func applyTreeMeta(f *os.File, e treeEntry, tg TreeTarget, top *tar.Header, rep *TreeRestoreReport) {
	giveTreeOwner(e, tg, top, func(uid, gid int) error { return treeFchown(f, uid, gid) }, rep)
	taken := false
	_ = treeFchmod(f, fs.FileMode(e.hdr.Mode).Perm())
	for k, v := range e.hdr.PAXRecords {
		if attr, ok := strings.CutPrefix(k, aclRecordPrefix); ok {
			value, names := tg.acl(top, []byte(v))
			if err := treeWriteACL(f, attr, value); err != nil {
				rep.ACLSkipped++
			} else if names {
				taken = true
			}
		}
	}
	if taken && !tg.takesOwner(e.hdr) {
		rep.noteTaken(tg, e.path)
	}
	_ = treeFtimes(f, e.hdr.ModTime)
}

// giveTreeOwner gives e its owner with chown, when this process is root.
func giveTreeOwner(e treeEntry, tg TreeTarget, top *tar.Header, chown func(uid, gid int) error, rep *TreeRestoreReport) {
	uid, gid := tg.owner(top, e.hdr)
	if treeRestoreAsRoot() {
		if err := chown(uid, gid); err != nil {
			rep.OwnerSkipped++
		} else {
			if uid == 0 {
				rep.RootOwned = append(rep.RootOwned, tg.final(e.path))
			}
			rep.countOwner(tg, e, uid, gid)
		}
	} else if uid != os.Geteuid() || gid != os.Getegid() {
		rep.OwnerSkipped++
	}
}

// applyTreeDirMeta is applyTreeMeta for d, a folder of the tree in dest. The folders get theirs last, once
// all their files are in place: whoever may write there has had the whole restore to put a link in the
// place of one.
func applyTreeDirMeta(dest heldDir, d dirMeta, tg TreeTarget, top *tar.Header, rep *TreeRestoreReport) error {
	folder, err := dest.enter(d.name, nil)
	if errors.Is(err, errNotPlainDir) {
		return fmt.Errorf("%w: %w", treeReplacedError(d.path), err)
	} else if err != nil {
		// It is not there any more.
		giveTreeOwner(d.treeEntry, tg, top, func(int, int) error { return err }, rep)
		return nil
	}
	defer folder.close()
	f, done := folder.forMeta()
	defer done()
	applyTreeMeta(f, d.treeEntry, tg, top, rep)
	return nil
}
