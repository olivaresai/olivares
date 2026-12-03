// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// SQLite never opens a path in a tool's folder. Measured with strace, it resolves a folder it
// is given to its real path and opens the store, and later, lazily, its -wal, -shm and
// -journal, by that path, following any folder swapped for a link in between. So the store
// and its -wal and -journal are opened through the folder's root (os.Root, no link followed,
// no component leaving it), locked against every other SQLite connection, copied into a
// private folder of the engine's, settled and masked there, and the result is put in place
// beside them, through the folder's root, so that a crash leaves the old store or the masked
// one (writeBackSQLite).

// sqliteCopyName is the store's name in its private copy.
const sqliteCopyName = "store.db"

// sqliteLockBytes are the bytes of a SQLite database every connection locks (PENDING_BYTE,
// RESERVED_BYTE and the shared range): a write lock on them keeps every other connection from
// reading or writing it.
const (
	sqlitePendingByte = 0x40000000
	sqliteLockSpan    = 512
)

// maskSQLiteCopy masks the store name of root through a private copy: mask settles and masks
// the copy at copyPath (copyName in copyRoot), and only when it succeeds is the result written
// back (writeBackSQLite). A store another connection holds is left as it is.
func maskSQLiteCopy(ctx context.Context, root *os.Root, name string, mask func(ctx context.Context, copyRoot *os.Root, copyName, copyPath string) (int, error)) (int, error) {
	main, err := openStoreFile(root, name)
	if err != nil {
		return 0, err
	}
	defer main.Close()
	if err := lockSQLiteStore(main); err != nil {
		return 0, fmt.Errorf("another connection holds the SQLite database, which was left as it is: %w", err)
	}
	info, err := main.Stat()
	if err != nil {
		return 0, err
	}
	removeStaleWriteBacks(root, name)
	sidecars := map[string]*os.File{}
	for _, suffix := range []string{"-wal", "-journal"} {
		f, err := openStoreFile(root, name+suffix)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return 0, err
		}
		defer f.Close()
		sidecars[suffix] = f
	}
	if beforeSQLiteOpen != nil {
		beforeSQLiteOpen()
	}
	private, err := os.MkdirTemp("", "olivares-sqlite-mask-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(private)
	// Two copies: one settled only (the old store, whole, with its log applied), one masked.
	var paths [2]string
	for i, sub := range []string{"settled", "masked"} {
		if err := os.Mkdir(filepath.Join(private, sub), 0o700); err != nil {
			return 0, err
		}
		paths[i] = filepath.Join(private, sub, sqliteCopyName)
		if err := copyStoreFile(main, paths[i]); err != nil {
			return 0, err
		}
		for suffix, f := range sidecars {
			if err := copyStoreFile(f, paths[i]+suffix); err != nil {
				return 0, err
			}
		}
	}
	settledPath, maskedPath := paths[0], paths[1]
	if err := settleSQLiteCopy(ctx, settledPath); err != nil {
		return 0, err
	}
	copyRoot, err := os.OpenRoot(filepath.Dir(maskedPath))
	if err != nil {
		return 0, err
	}
	defer copyRoot.Close()
	masked, err := mask(ctx, copyRoot, sqliteCopyName, maskedPath)
	if err != nil {
		return masked, err
	}
	if err := writeBackSQLite(root, name, info, settledPath, maskedPath); err != nil {
		return masked, fmt.Errorf("the masked database could not be written back: %w", err)
	}
	return masked, nil
}

// settleSQLiteCopy settles the private copy at path through SQLite: its first read rolls a hot
// journal back, a write-ahead log is copied into it, and closing it leaves the file alone whole.
func settleSQLiteCopy(ctx context.Context, path string) error {
	db, err := sql.Open("sqlite", "file:"+(&url.URL{Path: path}).EscapedPath()+"?mode=rw")
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var mode string
	if err := db.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err != nil {
		return fmt.Errorf("a SQLite database could not be read to settle it: %w", err)
	}
	if strings.EqualFold(mode, "wal") {
		var busy, logged, moved int
		if err := db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logged, &moved); err != nil || busy != 0 {
			return errors.New("a SQLite database's write-ahead log could not be emptied into it; it was left as it is")
		}
	}
	return db.Close()
}

// openStoreFile opens name in root for reading and writing, never following a link, and only
// when it is a regular file.
func openStoreFile(root *os.Root, name string) (*os.File, error) {
	f, err := root.OpenFile(name, os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, errors.New("a file of the SQLite database is not a regular file; it was left as it is")
	}
	return f, nil
}

// copyStoreFile copies all of f into a new private file at path.
func copyStoreFile(f *os.File, path string) error {
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, io.NewSectionReader(f, 0, 1<<62)); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// writeBackPrefix starts the name of a file write-back makes beside the store, before it is
// renamed over the store's name.
const writeBackPrefix = ".olivares-mask-"

// writeBackStep, set by a test only, is called after each step of a write-back; an error stops
// it there, as a crash would.
var writeBackStep func(step string) error

// writeBackSQLite puts the masked store in place of the store name in root so that a crash at
// any point leaves either the old store or the masked one, whole, never a torn one. Each file
// is written beside the store through root (O_EXCL, no link followed, with the store's mode and
// owner), synced, locked against every other connection, and renamed over a name, and the
// folder is synced after each rename:
//  1. the settled copy (the old store with its log applied) over the store's name: with the
//     old -wal or -journal still beside it, SQLite replays pages it already holds, so this is
//     still the old store;
//  2. the -wal, -journal and -shm removed: the settled store alone is the old store;
//  3. the masked copy over the store's name.
func writeBackSQLite(root *os.Root, name string, info fs.FileInfo, settledPath, maskedPath string) error {
	dir := filepath.Dir(name)
	folder, err := root.Open(dir)
	if err != nil {
		return err
	}
	defer folder.Close()
	step := func(s string) error {
		if writeBackStep != nil {
			return writeBackStep(s)
		}
		return nil
	}
	var held []*os.File
	defer func() {
		for _, f := range held {
			_ = f.Close()
		}
	}()
	// The name must still be the file the copy was taken from (then the settled one put in its
	// place): a store swapped meanwhile is not replaced.
	current := info
	replace := func(src, stage string) error {
		f, tmp, err := writeBackFile(root, name, info, src)
		if f != nil {
			held = append(held, f)
		}
		if err != nil {
			return err
		}
		if err := step(stage + " written"); err != nil {
			return err
		}
		if now, err := root.Lstat(name); err != nil || !os.SameFile(now, current) {
			_ = root.Remove(tmp)
			return errors.New("the store's name no longer names the database the copy was taken from; it was left as it is")
		}
		if err := root.Rename(tmp, name); err != nil {
			_ = root.Remove(tmp)
			return err
		}
		if current, err = f.Stat(); err != nil {
			return err
		}
		if err := folder.Sync(); err != nil {
			return err
		}
		return step(stage + " in place")
	}
	if err := replace(settledPath, "settled"); err != nil {
		return err
	}
	for _, suffix := range []string{"-wal", "-journal", "-shm"} {
		if err := root.Remove(name + suffix); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if err := folder.Sync(); err != nil {
		return err
	}
	if err := step("sidecars removed"); err != nil {
		return err
	}
	return replace(maskedPath, "masked")
}

// writeBackFile writes src into a new file beside the store name in root, with the store's
// mode and owner, synced and locked, and returns it, open, and its name in root.
func writeBackFile(root *os.Root, name string, info fs.FileInfo, src string) (*os.File, string, error) {
	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		return nil, "", err
	}
	tmp := filepath.Join(filepath.Dir(name), writeBackPrefix+filepath.Base(name)+"-"+hex.EncodeToString(random[:]))
	f, err := root.OpenFile(tmp, os.O_RDWR|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, "", err
	}
	fail := func(err error) (*os.File, string, error) {
		_ = root.Remove(tmp)
		return f, "", err
	}
	if err := lockSQLiteStore(f); err != nil {
		return fail(err)
	}
	if err := f.Chmod(info.Mode().Perm()); err != nil {
		return fail(err)
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && (int(st.Uid) != os.Geteuid() || int(st.Gid) != os.Getegid()) {
		if err := f.Chown(int(st.Uid), int(st.Gid)); err != nil {
			return fail(fmt.Errorf("the store's owner could not be kept: %w", err))
		}
	}
	in, err := os.Open(src)
	if err != nil {
		return fail(err)
	}
	defer in.Close()
	if _, err := io.Copy(f, in); err != nil {
		return fail(err)
	}
	if err := f.Sync(); err != nil {
		return fail(err)
	}
	return f, tmp, nil
}

// removeStaleWriteBacks removes the files a write-back an earlier crash stopped left beside
// the store name: they were never renamed over anything.
func removeStaleWriteBacks(root *os.Root, name string) {
	entries, err := fs.ReadDir(root.FS(), filepath.Dir(name))
	if err != nil {
		return
	}
	prefix := writeBackPrefix + filepath.Base(name) + "-"
	for _, e := range entries {
		if e.Type().IsRegular() && strings.HasPrefix(e.Name(), prefix) {
			_ = root.Remove(filepath.Join(filepath.Dir(name), e.Name()))
		}
	}
}
