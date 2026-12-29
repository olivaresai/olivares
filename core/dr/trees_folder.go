// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// singleFolderRename is the rename seam used by RestoreSingleFolderAtomic so tests can
// inject a swap failure and verify automatic rollback of the preserved original folder.
var singleFolderRename = heldDir.rename

// SingleFolderRestoreReport describes the outcome of an atomic single-folder restore.
type SingleFolderRestoreReport struct {
	Tree       Tree              `json:"tree"`
	Dest       string            `json:"dest"`
	BackupPath string            `json:"backup_path,omitempty"`
	Report     TreeRestoreReport `json:"report"`
}

// hasTraversalSegment reports whether selector contains a ".." path segment or null byte.
func hasTraversalSegment(selector string) bool {
	if strings.ContainsRune(selector, '\x00') {
		return true
	}
	normalized := strings.ReplaceAll(selector, `\`, "/")
	for _, seg := range strings.Split(normalized, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

// SelectFolderTree deterministically resolves one registered folder tree (TreeKindFolder)
// from m by ref (Tree.Name), tree ID (Tree.ID), or absolute registered path (Tree.Path).
// Internal TreeKindData trees are never matched.
func SelectFolderTree(m *Manifest, selector string) (Tree, error) {
	if m == nil {
		return Tree{}, errors.New("dr: single-folder restore requires a manifest")
	}
	if strings.TrimSpace(selector) == "" {
		return Tree{}, errors.New("dr: folder selector is required")
	}
	if hasTraversalSegment(selector) {
		return Tree{}, fmt.Errorf("dr: folder selector %q contains path traversal", selector)
	}

	// Priority 1: exact match on folder ref (Name) or tree ID (folder-<name>).
	var matches []Tree
	for _, t := range m.Trees {
		if t.Kind != TreeKindFolder {
			continue
		}
		if t.Name == selector || t.ID == selector {
			matches = append(matches, t)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		return Tree{}, fmt.Errorf("dr: ambiguous folder selector %q matches %d folders in bundle", selector, len(matches))
	}

	// Priority 2: exact match on clean absolute registered path.
	if filepath.IsAbs(selector) {
		cleanPath := filepath.Clean(selector)
		for _, t := range m.Trees {
			if t.Kind != TreeKindFolder {
				continue
			}
			if t.Path == cleanPath {
				matches = append(matches, t)
			}
		}
		if len(matches) == 1 {
			return matches[0], nil
		}
		if len(matches) > 1 {
			return Tree{}, fmt.Errorf("dr: ambiguous folder selector %q matches %d folders in bundle", selector, len(matches))
		}
	}

	// Check whether the requested folder was explicitly omitted at backup time.
	for _, ni := range m.NotIncluded {
		if ni.Kind != TreeKindFolder {
			continue
		}
		if ni.Name == selector || treeID(ni.Kind, ni.Name) == selector || (filepath.IsAbs(selector) && filepath.Clean(selector) == ni.Path) {
			return Tree{}, fmt.Errorf("dr: folder %q (%s) was not included in this bundle: %s", ni.Name, ni.Path, ni.Reason)
		}
	}

	// Build a helpful error listing every available registered folder in the bundle.
	var avail []string
	for _, t := range m.Trees {
		if t.Kind != TreeKindFolder {
			continue
		}
		avail = append(avail, fmt.Sprintf("%s (%s)", t.Name, t.Path))
	}
	if len(avail) == 0 {
		return Tree{}, fmt.Errorf("dr: folder %q not found in bundle (bundle contains no registered folders)", selector)
	}
	return Tree{}, fmt.Errorf("dr: folder %q not found in bundle; available folders: %s", selector, strings.Join(avail, ", "))
}

// PlanSingleFolderRestore resolves one folder tree from m, computes its destination
// (Tree.Path, or filepath.Join(filesRoot, Tree.ID) when filesRoot is set), refuses
// non-directory/symlink destinations and non-empty destinations without force, and
// checks writability before anything is written.
//
// When the destination or its parent directory is not writable by this process,
// PlanSingleFolderRestore returns the resolved TreeTarget alongside an
// *UnwritableFoldersError so callers can combine it with SELinux pre-checks.
func PlanSingleFolderRestore(m *Manifest, selector, filesRoot string, force bool) (TreeTarget, error) {
	t, err := SelectFolderTree(m, selector)
	if err != nil {
		return TreeTarget{}, err
	}
	if err := t.validate(); err != nil {
		return TreeTarget{}, err
	}
	dest := filepath.Clean(t.Path)
	if filesRoot != "" {
		absRoot, err := filepath.Abs(filesRoot)
		if err != nil {
			return TreeTarget{}, fmt.Errorf("%s: resolve --files-root %q: %w", t.ID, filesRoot, err)
		}
		dest = filepath.Clean(filepath.Join(absRoot, t.ID))
	}
	way, err := treeWay(t.Kind, filesRoot, filepath.Dir(dest), false)
	if err != nil {
		return TreeTarget{}, fmt.Errorf("%s: %w", t.ID, err)
	}

	if info, lerr := os.Lstat(dest); lerr == nil {
		if info.Mode()&fs.ModeSymlink != 0 {
			return TreeTarget{}, fmt.Errorf("%s: destination %s is a symbolic link; refusing to overwrite", t.ID, dest)
		}
		if !info.IsDir() {
			return TreeTarget{}, fmt.Errorf("%s: destination %s is not a directory", t.ID, dest)
		}
	} else if !errors.Is(lerr, fs.ErrNotExist) {
		return TreeTarget{}, fmt.Errorf("%s: inspect destination %s: %w", t.ID, dest, lerr)
	}

	entries, rerr := os.ReadDir(dest)
	switch {
	case errors.Is(rerr, fs.ErrNotExist):
	case rerr != nil:
		return TreeTarget{}, fmt.Errorf("%s: %s is not a readable directory: %w", t.ID, dest, rerr)
	case len(entries) > 0 && !force:
		return TreeTarget{}, fmt.Errorf("%s: destination %s already exists and is not empty; pass --force to replace it atomically (previous copy preserved as %s.pre-restore-<ts>) or --files-root <dir>", t.ID, dest, dest)
	}

	tg := TreeTarget{Tree: t, Dest: dest, Real: filepath.Join(way, filepath.Base(dest))}

	// Check writability of dest (or nearest existing ancestor) AND its parent directory,
	// because atomic sibling staging requires creating a temp dir and renaming inside parent.
	at, berr := treeDestinationBlocked(dest)
	if at == "" {
		if pat, pberr := treeDestinationBlocked(filepath.Dir(dest)); pat != "" {
			at, berr = pat, pberr
		}
	}
	if at != "" {
		return tg, &UnwritableFoldersError{
			Folders: []UnwritableFolder{{Tree: t.ID, Dest: dest, At: at, Cause: berr}},
		}
	}
	return tg, nil
}

// RestoreSingleFolderAtomic decrypts and verifies tg into a same-filesystem sibling
// staging directory, rejects any archive symlink that escapes the folder root, and then
// atomically swaps the staged directory into tg.Dest. When tg.Dest already exists, it is
// first renamed to <tg.Dest>.pre-restore-<ts>; if promoting the staged directory fails,
// the original directory is rolled back immediately.
func RestoreSingleFolderAtomic(c *KeyCipher, work string, tg TreeTarget, ts string) (SingleFolderRestoreReport, error) {
	if c == nil {
		return SingleFolderRestoreReport{}, errors.New("dr: restore single folder requires a KEK")
	}
	if err := tg.Tree.validate(); err != nil {
		return SingleFolderRestoreReport{}, err
	}
	if tg.Tree.Kind != TreeKindFolder {
		return SingleFolderRestoreReport{}, fmt.Errorf("dr: single-folder restore only supports folder trees, got %q", tg.Tree.Kind)
	}
	if !filepath.IsAbs(tg.Dest) || filepath.Clean(tg.Dest) != tg.Dest {
		return SingleFolderRestoreReport{}, fmt.Errorf("dr: destination %q must be an absolute clean path", tg.Dest)
	}
	if ts == "" {
		ts = time.Now().UTC().Format("20060102-150405")
	}

	destExists := false
	var backupPath string
	if info, err := os.Lstat(tg.Dest); err == nil {
		if info.Mode()&fs.ModeSymlink != 0 {
			return SingleFolderRestoreReport{}, fmt.Errorf("dr: destination %s is a symbolic link; refusing to overwrite", tg.Dest)
		}
		if !info.IsDir() {
			return SingleFolderRestoreReport{}, fmt.Errorf("dr: destination %s is not a directory", tg.Dest)
		}
		destExists = true
		backupPath = tg.Dest + ".pre-restore-" + ts
		if _, berr := os.Lstat(backupPath); berr == nil {
			return SingleFolderRestoreReport{}, fmt.Errorf("dr: pre-restore backup path %s already exists; refusing to overwrite", backupPath)
		} else if !errors.Is(berr, fs.ErrNotExist) {
			return SingleFolderRestoreReport{}, fmt.Errorf("dr: inspect pre-restore backup path %s: %w", backupPath, berr)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return SingleFolderRestoreReport{}, fmt.Errorf("dr: inspect destination %s: %w", tg.Dest, err)
	}

	way := ""
	if tg.Real != "" {
		way = filepath.Dir(tg.Real)
	}
	var above TreeRestoreReport // the folders it makes above the destination
	parent, made, err := holdTreeWay(filepath.Dir(tg.Dest), way, &above)
	committed := false
	defer func() {
		closeMadeTreeDirs(made)
		if !committed {
			_ = UndoTreeRestore(above, "")
		}
	}()
	if err != nil {
		return SingleFolderRestoreReport{}, err
	}
	defer parent.close()
	if err := checkMadeTreeDirs(made); err != nil {
		return SingleFolderRestoreReport{}, err
	}

	staged := ".olivares-restore-" + tg.Tree.ID + "-" + ts + "-" + rand.Text()
	if err := parent.mkdir(staged); err != nil {
		return SingleFolderRestoreReport{}, fmt.Errorf("dr: create staging directory beside %s: %w", tg.Dest, err)
	}
	stagedMoved := false
	defer func() {
		if !stagedMoved {
			_ = parent.removeAll(staged)
		}
	}()

	stagedDir := parent.at(staged)
	stagedTarget := TreeTarget{
		Tree:    tg.Tree,
		Dest:    stagedDir,
		Real:    filepath.Join(above.Dests[0].Real, staged),
		Account: tg.Account,
		Source:  tg.Source,
		Final:   tg.Dest,
	}
	rep, err := RestoreTree(c, work, stagedTarget)
	if err != nil {
		return SingleFolderRestoreReport{}, fmt.Errorf("dr: restore %s into staging directory: %w", tg.Tree.ID, err)
	}
	if err := validateSingleFolderStagedTree(stagedDir); err != nil {
		return SingleFolderRestoreReport{}, err
	}
	if err := syncDir(stagedDir); err != nil {
		return SingleFolderRestoreReport{}, fmt.Errorf("dr: sync staged folder %s: %w", stagedDir, err)
	}
	if !parent.still() {
		return SingleFolderRestoreReport{}, treeReplacedError(parent.path)
	}

	name := filepath.Base(tg.Dest)
	if !destExists {
		if err := singleFolderRename(parent, staged, name); err != nil {
			return SingleFolderRestoreReport{}, fmt.Errorf("dr: promote restored folder %s: %w", tg.Dest, err)
		}
		stagedMoved = true
		_ = syncDir(parent.path)
	} else {
		kept := filepath.Base(backupPath)
		if err := singleFolderRename(parent, name, kept); err != nil {
			return SingleFolderRestoreReport{}, fmt.Errorf("dr: preserve existing folder %s as %s: %w", tg.Dest, backupPath, err)
		}
		if err := singleFolderRename(parent, staged, name); err != nil {
			rbErr := singleFolderRename(parent, kept, name)
			if rbErr != nil {
				return SingleFolderRestoreReport{}, fmt.Errorf("dr: promote restored folder %s failed (%w) and rollback from %s failed (%w)", tg.Dest, err, backupPath, rbErr)
			}
			return SingleFolderRestoreReport{}, fmt.Errorf("dr: promote restored folder %s failed (original folder rolled back from %s): %w", tg.Dest, backupPath, err)
		}
		stagedMoved = true
		_ = syncDir(parent.path)
	}

	if len(made) > 0 {
		if err := giveTreeParents(tg, nil, made, &rep); err != nil {
			committed = true
			return SingleFolderRestoreReport{Tree: tg.Tree, Dest: tg.Dest, BackupPath: backupPath, Report: rep}, err
		}
	}
	committed = true
	return SingleFolderRestoreReport{
		Tree:       tg.Tree,
		Dest:       tg.Dest,
		BackupPath: backupPath,
		Report:     rep,
	}, nil
}

const maxSymlinkHops = 40

// validateSingleFolderStagedTree verifies that every symbolic link extracted into stagedDir
// resolves strictly within stagedDir across iterative hop-by-hop resolution (capped at 40 hops),
// rejecting absolute targets, cycles, and any intermediate or final component that escapes stagedDir.
func validateSingleFolderStagedTree(stagedDir string) error {
	cleanRoot := filepath.Clean(stagedDir)
	return filepath.WalkDir(cleanRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&fs.ModeSymlink == 0 {
			return nil
		}
		rel, rerr := filepath.Rel(cleanRoot, p)
		if rerr != nil {
			return rerr
		}
		if lerr := resolveSymlinkWithinRoot(cleanRoot, rel); lerr != nil {
			return fmt.Errorf("%w; the folder was left as it is: `olivares dr restore-folder` brings back its files without the links, into a new subfolder", lerr)
		}
		return nil
	})
}

func resolveSymlinkWithinRoot(cleanRoot, startRel string) error {
	startKey := filepath.ToSlash(startRel)
	target, err := os.Readlink(filepath.Join(cleanRoot, startRel))
	if err != nil {
		return fmt.Errorf("dr: read restored symlink %q: %w", startRel, err)
	}
	if target == "" {
		return fmt.Errorf("dr: symlink %q has empty target", startRel)
	}
	if filepath.IsAbs(target) {
		return fmt.Errorf("dr: symlink %q points to absolute path %q outside folder root", startRel, target)
	}

	var cur []string
	if dir := filepath.Dir(startRel); dir != "." {
		cur = splitRelSegments(dir)
	}
	queue := splitRelSegments(target)
	hops := 1
	visited := map[string]struct{}{startKey: {}}

	for len(queue) > 0 {
		seg := queue[0]
		queue = queue[1:]

		if seg == ".." {
			if len(cur) == 0 {
				return fmt.Errorf("dr: symlink %q escapes folder root", startRel)
			}
			cur = cur[:len(cur)-1]
			continue
		}

		candParts := make([]string, len(cur)+1)
		copy(candParts, cur)
		candParts[len(cur)] = seg
		candRel := strings.Join(candParts, "/")
		candPath := filepath.Join(append([]string{cleanRoot}, candParts...)...)

		info, lerr := os.Lstat(candPath)
		if lerr != nil {
			if errors.Is(lerr, fs.ErrNotExist) {
				// Dangling internal path component: keep resolving remaining segments
				// lexically so any subsequent ".." cannot escape cleanRoot.
				cur = candParts
				continue
			}
			return fmt.Errorf("dr: inspect symlink %q target component %q: %w", startRel, candRel, lerr)
		}

		if info.Mode()&fs.ModeSymlink == 0 {
			cur = candParts
			continue
		}

		if _, seen := visited[candRel]; seen {
			return fmt.Errorf("dr: symlink %q contains a symbolic link cycle at %q", startRel, candRel)
		}
		hops++
		if hops > maxSymlinkHops {
			return fmt.Errorf("dr: symlink %q exceeds maximum resolution depth (%d)", startRel, maxSymlinkHops)
		}
		visited[candRel] = struct{}{}

		nextTarget, rerr := os.Readlink(candPath)
		if rerr != nil {
			return fmt.Errorf("dr: read chained symlink %q from %q: %w", candRel, startRel, rerr)
		}
		if nextTarget == "" {
			return fmt.Errorf("dr: chained symlink %q from %q has empty target", candRel, startRel)
		}
		if filepath.IsAbs(nextTarget) {
			return fmt.Errorf("dr: symlink %q escapes folder root via absolute target %q at %q", startRel, nextTarget, candRel)
		}
		nextSegs := splitRelSegments(nextTarget)
		newQueue := make([]string, 0, len(nextSegs)+len(queue))
		newQueue = append(newQueue, nextSegs...)
		newQueue = append(newQueue, queue...)
		queue = newQueue
	}

	return nil
}

func splitRelSegments(p string) []string {
	raw := strings.Split(filepath.ToSlash(p), "/")
	out := make([]string, 0, len(raw))
	for _, seg := range raw {
		if seg == "" || seg == "." {
			continue
		}
		out = append(out, seg)
	}
	return out
}

// syncDir flushes directory metadata to storage when supported by the filesystem.
func syncDir(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if err := f.Sync(); err != nil {
		if errors.Is(err, syscall.EINVAL) {
			return nil
		}
		return err
	}
	return nil
}
