// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/model"
)

const folderBackupPassphrase = "correct horse battery staple"

// folderBackupServer is a server whose backup directory holds one backup of the folder
// wsp_docs, which had notes.txt; the passphrase file is the scheduled backups'.
func folderBackupServer(t *testing.T) (s *Server, folder string) {
	t.Helper()
	folder = t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "notes.txt"), []byte("yesterday"), 0o600); err != nil {
		t.Fatal(err)
	}
	bundle, _ := buildTestBundleWithTrees(t, folderBackupPassphrase, []dr.TreeSource{{Kind: dr.TreeKindFolder, Name: "wsp_docs", Path: folder}})
	backups := t.TempDir()
	if err := os.Rename(bundle, filepath.Join(backups, "nightly.drbundle")); err != nil {
		t.Fatal(err)
	}
	pass := filepath.Join(t.TempDir(), "passphrase")
	if err := os.WriteFile(pass, []byte(folderBackupPassphrase+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", t.TempDir())
	return &Server{version: "1.9.0", log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		drSvc: newDRService(DRConfig{DataDir: t.TempDir(), BackupDir: backups, PassphraseFile: pass, EngineKind: "sqlite"})}, folder
}

func folderRestoreOf(t *testing.T, folder string) FolderRestore {
	t.Helper()
	root, err := os.OpenRoot(folder)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return FolderRestore{Backup: "nightly.drbundle", Ref: "wsp_docs", Folder: root, Path: folder, To: "back",
		Record: func(string, dr.Tree, string) error { return nil }}
}

func TestFolderBackupsNamesOnlyTheBackupsThatHoldTheFolder(t *testing.T) {
	s, _ := folderBackupServer(t)
	got, err := s.FolderBackups(t.Context(), "wsp_docs")
	if err != nil || len(got) != 1 || got[0].ID != "nightly.drbundle" || got[0].Files != 1 || got[0].SizeBytes != int64(len("yesterday")) || got[0].CreatedAt == "" {
		t.Fatalf("FolderBackups = %+v, %v", got, err)
	}
	for _, ref := range []string{"wsp_other", "", "folder-wsp_docs"} {
		if got, err := s.FolderBackups(t.Context(), ref); err != nil || len(got) != 0 {
			t.Errorf("FolderBackups(%q) = %+v, %v; want none", ref, got, err)
		}
	}
	if _, err := (&Server{}).FolderBackups(t.Context(), "wsp_docs"); !errors.Is(err, ErrFolderBackupsUnavailable) {
		t.Errorf("a server without backups: %v", err)
	}
}

func TestRestoreFolderBackupRecordsBeforeItWrites(t *testing.T) {
	s, folder := folderBackupServer(t)
	if err := os.Remove(filepath.Join(folder, "notes.txt")); err != nil {
		t.Fatal(err)
	}
	req := folderRestoreOf(t, folder)
	refused := errors.New("the ledger is closed")
	req.Record = func(dest string, tree dr.Tree, createdAt string) error {
		if dest != "back" || tree.Name != "wsp_docs" || createdAt == "" {
			t.Errorf("recorded %q %q %q", dest, tree.Name, createdAt)
		}
		if left, _ := os.ReadDir(folder); len(left) != 0 {
			t.Errorf("written before it was recorded: %v", left)
		}
		return refused
	}
	if _, err := s.RestoreFolderBackup(t.Context(), req); !errors.Is(err, refused) {
		t.Fatalf("an unrecorded copy: %v; want it refused", err)
	}
	if left, _ := os.ReadDir(folder); len(left) != 0 {
		t.Fatalf("an unrecorded copy wrote %v", left)
	}
	req.Record = func(string, dr.Tree, string) error { return nil }
	rep, err := s.RestoreFolderBackup(t.Context(), req)
	if err != nil || rep.Files != 1 || rep.Dest != "back" {
		t.Fatalf("RestoreFolderBackup = %+v, %v", rep, err)
	}
	if got, err := os.ReadFile(filepath.Join(folder, "back", "notes.txt")); err != nil || string(got) != "yesterday" {
		t.Fatalf("the copy holds %q, %v", got, err)
	}
}

func TestRestoreFolderBackupRefusals(t *testing.T) {
	s, folder := folderBackupServer(t)
	for name, c := range map[string]struct {
		edit func(*FolderRestore)
		want error
	}{
		"another passphrase": {func(r *FolderRestore) { r.Passphrase = "not the one it was made with" }, ErrFolderBackupKey},
		"no such backup":     {func(r *FolderRestore) { r.Backup = "absent.drbundle" }, ErrFolderBackupNotFound},
		"a path, not a name": {func(r *FolderRestore) { r.Backup = "../nightly.drbundle" }, ErrFolderBackupNotFound},
		"another folder":     {func(r *FolderRestore) { r.Ref = "wsp_other" }, ErrFolderBackupNotFound},
		"out of the folder":  {func(r *FolderRestore) { r.To = "../out" }, dr.ErrFolderCopyDestination},
		"over what is there": {func(r *FolderRestore) { r.To = "notes.txt" }, dr.ErrFolderCopyExists},
	} {
		t.Run(name, func(t *testing.T) {
			req := folderRestoreOf(t, folder)
			req.Record = func(string, dr.Tree, string) error { t.Error("a refused copy was recorded"); return nil }
			c.edit(&req)
			if _, err := s.RestoreFolderBackup(t.Context(), req); !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
			if left, _ := os.ReadDir(folder); len(left) != 1 {
				t.Fatalf("a refused copy left %v", left)
			}
		})
	}
	s.drSvc.folderRestoreMu.Lock()
	defer s.drSvc.folderRestoreMu.Unlock()
	if _, err := s.RestoreFolderBackup(t.Context(), folderRestoreOf(t, folder)); !errors.Is(err, ErrFolderBackupBusy) {
		t.Fatalf("a second copy at once: %v, want ErrFolderBackupBusy", err)
	}
}

// A route may not disclose its refusals without concealing them from everyone else.
func TestRefusalDisclosedToNeedsConcealment(t *testing.T) {
	told := func(auth.Principal, model.TenantID) bool { return true }
	if err := validateCoreEntityRef(EntityRef{Kind: "x.row", IDParam: "id", RefusalDisclosedTo: told}, nil); err == nil {
		t.Fatal("accepted without ConcealDeniedAsNotFound")
	}
	if err := validateCoreEntityRef(EntityRef{Kind: "x.row", IDParam: "id", ConcealDeniedAsNotFound: true, RefusalDisclosedTo: told}, nil); err != nil {
		t.Fatal(err)
	}
}
