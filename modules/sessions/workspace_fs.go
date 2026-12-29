// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
)

// workspace_fs.go is the SECURITY CORE of the governed file API: the jail that
// confines every file operation to a workspace's canonical root. It defends against
// (1) lexical traversal (`../`, absolute paths, NUL bytes) and (2) SYMLINK escape (a
// link anywhere in the path — intermediate or final — that resolves outside the
// root). It is deny-closed and NEVER clamps a bad path to the root: an escape is an
// error, not a silent redirect.

// errTraversal is returned when a requested path escapes (or would escape) the
// workspace root. It maps to 403 (a refusal, never a clamp).
var errTraversal = errors.New("sessions: path escapes the workspace root (denied)")

// errFileNotExist is returned when a path that MUST exist (read/stat/list, and the
// directory of an entry to remove or rename) is absent. It maps to 404.
var errFileNotExist = errors.New("sessions: path does not exist")

// resolveWithin canonicalizes rel against the workspace root and returns the SAFE
// absolute path, refusing any escape. mustExist selects the resolution mode:
//
//   - mustExist=true  (read/stat/list): the target must exist; its FULLY
//     symlink-resolved real path must lie within the canonical root.
//   - mustExist=false (write/mkdir): the target may not exist yet; the
//     DEEPEST EXISTING ANCESTOR must resolve within the root (so a write cannot land
//     through a symlinked parent that points outside), and the lexical target path is
//     returned for creation.
//
// The root is itself EvalSymlinks-resolved first, so the containment check compares
// real paths on both sides (a symlinked root is handled correctly).
func resolveWithin(root, rel string, mustExist bool) (string, error) {
	rootReal, err := filepath.EvalSymlinks(root)
	if err != nil {
		// The registered root is gone/unreadable — fail closed (never fall back to rel).
		return "", err
	}
	return resolveBeneath(rootReal, rel, mustExist)
}

// cleanRel is rel as the jail takes a name: exactly as it was given, a leading or trailing
// space included (a file may be named so, and trimming it would name another file), with
// its lexical traversal folded. A NUL byte, an absolute path and a path that climbs to or
// above the root are refused, never clamped. "" is the root itself.
func cleanRel(rel string) (string, error) {
	if strings.IndexByte(rel, 0) >= 0 {
		return "", errTraversal // NUL byte: reject outright
	}
	if filepath.IsAbs(rel) {
		return "", errTraversal // absolute path: reject (never reinterpret as in-root)
	}
	// REJECT any escaping "..", never clamp it: Clean collapses internal traversal that
	// stays inside (a/b/../f → a/f), but a result that climbs to or above the root
	// (".." / "../x") is refused outright (deny-closed, the contract's "never clamp").
	cleaned := filepath.Clean(filepath.FromSlash(rel))
	if cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", errTraversal
	}
	if cleaned == "." {
		cleaned = ""
	}
	return cleaned, nil
}

// resolveEntryBeneath is resolveBeneath for a request that acts on a directory entry itself
// (remove, rename) and not on what the entry leads to. It returns the canonical path of the
// directory that holds the entry, which resolves beneath rootReal like every path the jail
// admits (a link in it that leaves the root is refused; with mustExist a directory that is
// not there is errFileNotExist), and the entry's name there, as given. The name is never
// resolved: an entry that is a link is the link, wherever it leads and whether or not it
// leads anywhere. base is "" when rel names the root itself.
func resolveEntryBeneath(rootReal, rel string, mustExist bool) (dir, base string, err error) {
	cleaned, err := cleanRel(rel)
	if err != nil {
		return "", "", err
	}
	if cleaned == "" {
		return rootReal, "", nil
	}
	if dir, err = resolveBeneath(rootReal, filepath.Dir(cleaned), mustExist); err != nil {
		return "", "", err
	}
	return dir, filepath.Base(cleaned), nil
}

// resolveBeneath is resolveWithin for rootReal, a root already canonical and held by the
// caller: the root's name is never resolved again, so a root swapped for a link since it was
// judged resolves outside it and is refused. The final name is resolved like every other:
// the path returned is where a read or a write of rel lands. A request that removes or
// renames the entry rel names uses resolveEntryBeneath.
func resolveBeneath(rootReal, rel string, mustExist bool) (string, error) {
	cleaned, err := cleanRel(rel)
	if err != nil {
		return "", err
	}
	abs := filepath.Join(rootReal, cleaned)
	if !within(rootReal, abs) {
		return "", errTraversal // lexical escape (defense in depth)
	}

	resolved, err := evalLinks(abs)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return "", errTraversal // unexpected lstat error → deny (never assume safe)
		}
		if mustExist {
			return "", errFileNotExist
		}
		// Create path: verify the deepest existing ancestor resolves within the root.
		anc, aerr := deepestExistingAncestor(abs)
		if aerr != nil {
			return "", errTraversal
		}
		ancReal, aerr := evalLinks(anc)
		if aerr != nil || !within(rootReal, ancReal) {
			return "", errTraversal
		}
		tail, rerr := filepath.Rel(anc, abs)
		if rerr != nil {
			return "", errTraversal
		}
		resolvedNew := filepath.Join(ancReal, tail)
		if !within(rootReal, resolvedNew) {
			return "", errTraversal
		}
		return resolvedNew, nil
	}
	if !within(rootReal, resolved) {
		return "", errTraversal // symlink (any component) escaped the root
	}
	return resolved, nil
}

// within reports whether p is the root itself or a descendant of it, comparing
// already-canonical paths. It rejects "..", "../x", and any absolute relativization.
func within(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." &&
		!strings.HasPrefix(rel, ".."+string(filepath.Separator)) &&
		!filepath.IsAbs(rel)
}

// openRegularForRead opens abs for a governed read. The open never blocks: a FIFO at the
// name would otherwise wait for a writer forever and hold the request. The descriptor,
// not the name, must be a regular file at the canonical path admitted by ws.jail.
func (ws *resolvedWorkspace) openRegularForRead(abs string) (*os.File, fs.FileInfo, error) {
	if !fileScopeSupported && len(ws.allowSubpaths) > 0 {
		return nil, nil, forbiddenErr("restricted file reads are not supported on this platform")
	}
	rel, err := ws.name(abs)
	if err != nil {
		return nil, nil, mapFSErr(err)
	}
	f, err := ws.root.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, mapFSErr(err)
	}
	info, err := f.Stat()
	switch {
	case err != nil:
		err = mapFSErr(err)
	case info.IsDir():
		err = badRequest("path is a directory (use list)")
	case !info.Mode().IsRegular():
		err = badRequest("path is not a regular file (a pipe, device or socket) and cannot be read")
	default:
		if fsName, isKernel, _ := fileKernelVirtualFS(f); isKernel {
			err = badRequest("path lies on a kernel virtual or device filesystem (" + fsName + ") and cannot be read")
		}
	}
	if err == nil && fileScopeSupported {
		// os.Root bounds the whole folder. The kernel path also catches a parent
		// swapped for a link to a denied subpath inside it, as ACP writes do.
		resolved, pathErr := openedPath(f)
		if pathErr != nil || resolved != abs {
			err = mapFSErr(errTraversal)
		}
	}
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	return f, info, nil
}

// deepestExistingAncestor walks up from abs's parent until an existing directory is
// found, returning it (used to validate the create path of a not-yet-existing file).
func deepestExistingAncestor(abs string) (string, error) {
	if selinuxEngineConfined() {
		return existingAncestor(abs)
	}
	dir := filepath.Dir(abs)
	for {
		if _, err := os.Lstat(dir); err == nil {
			return dir, nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fs.ErrNotExist // reached the filesystem root without an existing dir
		}
		dir = parent
	}
}

// openWhereNamed opens rel below the workspace folder through root and keeps the
// descriptor only when the kernel places it at rel itself. os.Root keeps an open inside
// the folder but follows a link that stays inside it, at any name of the path, so a
// folder the folder's writer swaps for a link to a subpath the workspace does not allow
// would be opened. The check is on the descriptor the caller then reads, as an ACP write
// does with openedPath. Off Linux the engine cannot ask, so a folder that allows only
// some subpaths is not opened there, as an ACP file request is refused.
func openWhereNamed(ws *resolvedWorkspace, root *os.Root, rel string, flag int) (*os.File, error) {
	if !fileScopeSupported && len(ws.allowSubpaths) > 0 {
		return nil, errors.ErrUnsupported
	}
	f, err := root.OpenFile(rel, flag, 0)
	if err != nil || !fileScopeSupported {
		return f, err
	}
	if _, isKernel, _ := fileKernelVirtualFS(f); isKernel {
		_ = f.Close()
		return nil, fs.ErrPermission
	}
	resolved, err := openedPath(f)
	if err == nil && resolved != filepath.Join(ws.rootReal, filepath.FromSlash(rel)) {
		err = fs.ErrInvalid
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// underAllowedSubpath reports whether the resolved real path lies within at least one
// of the workspace's allowlisted subpaths. An empty allowlist means the whole root is
// exposed.
func underAllowedSubpath(rootReal string, allow []string, resolved string) bool {
	if len(allow) == 0 {
		return true
	}
	for _, sub := range allow {
		base := filepath.Join(rootReal, filepath.FromSlash(filepath.Clean("/"+sub)))
		if within(base, resolved) {
			return true
		}
	}
	return false
}

// fileEntry is one filesystem entry returned by list/stat (metadata only — never
// content). Path is the workspace-relative slash path (the API's addressing key).
type fileEntry struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	Type      string `json:"type"` // file | dir | symlink | other
	Size      int64  `json:"size"`
	Mode      string `json:"mode"`
	ModTime   string `json:"mtime"`
	IsSymlink bool   `json:"is_symlink,omitempty"`
}

const (
	ftFile    = "file"
	ftDir     = "dir"
	ftSymlink = "symlink"
	ftOther   = "other"
)

// listDir reads one directory level (NOT recursive) of dir, a name below the held root,
// returning entries sorted by name. Symlinks are reported as symlinks WITHOUT being
// followed (a listing never leaks a link target's content). Each entry is read through
// the root, never by its path, so the listing is of the directory that was judged.
func listDir(root *os.Root, dir string) ([]fileEntry, error) {
	des, err := fs.ReadDir(root.FS(), filepath.ToSlash(dir))
	if err != nil {
		return nil, err
	}
	out := make([]fileEntry, 0, len(des))
	for _, de := range des {
		rel := filepath.Join(dir, de.Name())
		info, ierr := root.Lstat(rel)
		if ierr != nil {
			continue // entry vanished between ReadDir and Lstat; skip rather than fail the page
		}
		out = append(out, entryFromInfo(de.Name(), filepath.ToSlash(rel), info))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// entryFromInfo projects an os.FileInfo to a fileEntry (Lstat semantics: a symlink is
// reported as such, never followed).
func entryFromInfo(name, relPath string, info os.FileInfo) fileEntry {
	e := fileEntry{
		Name:    name,
		Path:    relPath,
		Size:    info.Size(),
		Mode:    info.Mode().String(),
		ModTime: info.ModTime().UTC().Format("2006-01-02T15:04:05.000000000Z07:00"),
	}
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		e.Type, e.IsSymlink = ftSymlink, true
	case info.IsDir():
		e.Type = ftDir
	case info.Mode().IsRegular():
		e.Type = ftFile
	default:
		e.Type = ftOther
	}
	return e
}
