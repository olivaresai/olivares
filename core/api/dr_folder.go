// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/dr"
)

// The backups of one registered folder, for the module that holds the folders: it decides who
// may see them and where a copy goes (its own jail), and asks here for the bundles.

var (
	// ErrFolderBackupsUnavailable answers a server that keeps no backups.
	ErrFolderBackupsUnavailable = errors.New("this server keeps no backups")
	// ErrFolderBackupNotFound answers a backup that is not there or does not hold the folder.
	ErrFolderBackupNotFound = errors.New("no such backup of this folder")
	// ErrFolderBackupKey answers a backup its passphrase does not open.
	ErrFolderBackupKey = errors.New("the backup could not be opened: its passphrase is another one, or the backup is damaged")
	// ErrFolderBackupBusy answers a copy asked for while another one is being made: each
	// unpacks a whole backup.
	ErrFolderBackupBusy = errors.New("another folder is being restored from a backup; try again when it has finished")
)

// FolderBackup is one backup that holds a folder, by what the backup says of itself: no file
// of the folder is named.
type FolderBackup struct {
	ID        string
	CreatedAt string
	// Files and SizeBytes are what the backup holds of the folder.
	Files     int
	SizeBytes int64
}

// FolderRestore asks for a copy of what Backup holds of the folder with reference Ref.
type FolderRestore struct {
	Backup string
	// Passphrase opens the backup; empty is the server's own (its scheduled backups').
	Passphrase string
	Ref        string
	// Folder is the held folder and Path its name on this server, for the room check.
	Folder *os.Root
	Path   string
	// Parent and To choose the new subfolder (dr.PlanFolderCopy).
	Parent, To string
	// Admit, when set, says which entries the copy may hold (dr.RestoreFolderCopy).
	Admit func(name string) bool
	// Record is called once the backup is verified and the subfolder chosen, before
	// anything is written in the folder; an error stops the copy.
	Record func(dest string, tree dr.Tree, createdAt string) error
}

// FolderBackups lists the backups that hold the folder with reference ref, the newest first.
// It reads each backup's manifest and writes nothing.
func (s *Server) FolderBackups(ctx context.Context, ref string) ([]FolderBackup, error) {
	if s.drSvc == nil {
		return nil, ErrFolderBackupsUnavailable
	}
	files, err := listBundleFiles(s.drSvc.backupReadDirectories())
	if err != nil {
		return nil, err
	}
	out := []FolderBackup{}
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		m := s.inspectBundle(filepath.Join(f.dir, f.entry.Name()), false)
		tree, ok := folderTreeOf(m, ref)
		if !ok {
			continue
		}
		b := FolderBackup{ID: f.entry.Name(), CreatedAt: m.CreatedAt, Files: len(tree.Files)}
		for _, file := range tree.Files {
			b.SizeBytes += file.SizeBytes
		}
		out = append(out, b)
	}
	slices.SortFunc(out, func(a, b FolderBackup) int {
		return cmp.Or(cmp.Compare(b.CreatedAt, a.CreatedAt), cmp.Compare(b.ID, a.ID))
	})
	return out, nil
}

// folderTreeOf is the tree m holds of the folder with exactly this reference.
func folderTreeOf(m *dr.Manifest, ref string) (dr.Tree, bool) {
	if m == nil || ref == "" {
		return dr.Tree{}, false
	}
	for _, t := range m.Trees {
		if t.Kind == dr.TreeKindFolder && t.Name == ref {
			return t, true
		}
	}
	return dr.Tree{}, false
}

// RestoreFolderBackup writes what a backup holds of a folder into a new subfolder of it
// (dr.RestoreFolderCopy). The whole backup is unpacked and verified in a scratch folder first,
// so a damaged or altered one, or a wrong passphrase, changes nothing.
func (s *Server) RestoreFolderBackup(ctx context.Context, req FolderRestore) (dr.FolderCopyReport, error) {
	var none dr.FolderCopyReport
	if s.drSvc == nil {
		return none, ErrFolderBackupsUnavailable
	}
	if filepath.Base(req.Backup) != req.Backup || !strings.HasSuffix(req.Backup, ".drbundle") {
		return none, ErrFolderBackupNotFound
	}
	path := s.drSvc.bundlePath(req.Backup)
	if _, ok := folderTreeOf(s.inspectBundle(path, false), req.Ref); !ok {
		return none, ErrFolderBackupNotFound
	}
	pass := req.Passphrase
	if pass == "" {
		var err error
		if pass, err = s.drSchedulePassphrase(); err != nil {
			s.log.Warn("dr: a folder copy found no passphrase of the server's own", "err", err)
			return none, ErrFolderBackupKey
		}
	}
	if !s.drSvc.folderRestoreMu.TryLock() {
		return none, ErrFolderBackupBusy
	}
	defer s.drSvc.folderRestoreMu.Unlock()

	need, err := consoleRestoreNeed(path)
	if err != nil {
		return none, err
	}
	scr, err := dr.MakeEngineScratch(drRestoreScratchPrefix, need, restoreScratchDir(path))
	if err != nil {
		return none, err
	}
	defer scr.Remove()
	f, err := os.Open(path)
	if err != nil {
		return none, err
	}
	m, kdf, err := dr.ExtractBundle(f, scr.Dir)
	_ = f.Close()
	var disk *fs.PathError
	switch {
	case errors.As(err, &disk):
		return none, err // the scratch folder failed, not the backup
	case err != nil:
		return none, fmt.Errorf("%w: %w", ErrFolderBackupKey, err)
	}
	if err := dr.CheckImportCompatibility(m, s.version); err != nil {
		return none, err
	}
	cipher, err := dr.OpenCipher([]byte(pass), kdf)
	if err != nil {
		return none, fmt.Errorf("%w: %w", ErrFolderBackupKey, err)
	}
	defer cipher.Wipe()
	if err := dr.VerifyBundleIntegrity(scr.Dir, m, kdf, cipher, false); err != nil {
		return none, fmt.Errorf("%w: %w", ErrFolderBackupKey, err)
	}
	// Only now is the manifest the one the backup was made with.
	tree, ok := folderTreeOf(m, req.Ref)
	if !ok {
		return none, ErrFolderBackupNotFound
	}
	dest, err := dr.PlanFolderCopy(req.Folder, req.Parent, req.To, time.Now())
	if err != nil {
		return none, err
	}
	target := dr.TreeTarget{Tree: tree, Dest: filepath.Join(req.Path, filepath.FromSlash(dest))}
	if err := dr.CheckRestoreRoom(dr.TreeRoomNeeds([]dr.TreeTarget{target}, false)); err != nil {
		return none, err
	}
	if err := ctx.Err(); err != nil {
		return none, err
	}
	if err := req.Record(dest, tree, m.CreatedAt); err != nil {
		return none, err
	}
	return dr.RestoreFolderCopy(cipher, scr.Dir, tree, req.Folder, dest, req.Admit)
}
