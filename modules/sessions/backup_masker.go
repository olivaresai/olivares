// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/olivaresai/olivares/core/dr"
)

// Every backup carries a masked copy of every tool's home, whatever its sessions (live, ended
// or never used), deny closed, so that no secret that Olivares AI holds appears in plain
// text in a backup. What it masks is every value the
// sealed store holds and every token a launch wrote for a session in its run's directory, each
// in every form the redactor knows and every encoding of those. Each file is read through the
// backup's own read-only handle, and nothing beside it is looked up by path: the walk hands the
// masker its handle on the file's folder.
//   - a file is read once, into a copy of the backup's own, which is scanned, masked where it
//     holds any of them, and carried: the bundle holds exactly the bytes scanned, whatever a
//     running tool writes meanwhile;
//   - a database's side file whose database this backup did not copy is left out, named;
//   - a SQLite database is carried as a copy the backup makes of it (copyDatabase): the
//     database, its log and its journal read through the folder's handle until two reads
//     agree (a tool still writing it gets a few tries), settled by SQLite in the backup's own
//     scratch (SQLite never opens a path in a tool's folder), read through SQL as well as raw
//     (SQLite keeps a value split across overflow pages where a raw read cannot see it whole),
//     and, when it holds any value, masked through SQL and proven; its log, the log's index and
//     its journal are left out. A database that does not hold still, cannot be settled, or
//     whose mask cannot be proven is left out of the bundle, named with the reason.
// No file of a tool's home is ever opened for writing. A value shorter than minSecretValue is
// left out, as the redactor leaves it: masking it would rewrite ordinary text.

// BackupMasker is what a backup carries of every file of the tools' homes (core/dr
// TreeSource.Substitute, its Copy method).
type BackupMasker struct {
	scan *needleScan
	// mask is the byte a file's forms of a value are replaced with as it streams into the
	// bundle, one no form holds; noMask is a set of forms that holds every candidate.
	mask   byte
	noMask bool
	// budget is what this backup still reads of compressed files decompressed.
	budget *decompressBudget
	// Short is how many values were too short to mask.
	Short int

	mu sync.Mutex
	// copied are the databases this backup carries as copies: their side files are left out.
	copied map[string]bool
}

// NewBackupMasker masks values, in every form and encoding.
func NewBackupMasker(values [][]byte) *BackupMasker {
	b := &BackupMasker{copied: map[string]bool{}, budget: &decompressBudget{bytes: backupDecompressedLimit, time: backupDecompressTime}}
	seen := map[string]bool{}
	var needles [][]byte
	add := func(form string) {
		if form != "" && !seen[form] {
			seen[form] = true
			needles = append(needles, []byte(form))
		}
	}
	for _, v := range values {
		if len(v) < minSecretValue {
			b.Short++
			continue
		}
		// A value encoded alone ends padded: its whole encoding is a form of its own.
		add(base64.StdEncoding.EncodeToString(v))
		add(base64.URLEncoding.EncodeToString(v))
		for _, form := range maskForms(string(v), 1) {
			add(form)
		}
	}
	b.scan = newNeedleScan(needles)
	var ok bool
	b.mask, ok = streamMaskByte(needles)
	b.noMask = !ok
	return b
}

// RunTokens are the tokens the launches wrote for their sessions in the run directories of the
// data directory (<data>/run/<run ref>): the repository read tokens and the package registry
// tokens (leftTokens). A data directory without one has none.
func RunTokens(dataDir string) ([][]byte, error) {
	runs := filepath.Join(dataDir, "run")
	entries, err := os.ReadDir(runs)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var tokens [][]byte
	for _, e := range entries {
		if !e.IsDir() || !runDirName(e.Name()) {
			continue
		}
		root, err := os.OpenRoot(filepath.Join(runs, e.Name()))
		if err != nil {
			continue
		}
		for _, token := range leftTokens(root) {
			tokens = append(tokens, []byte(token))
		}
		_ = root.Close()
	}
	return tokens, nil
}

// Copy is what the backup carries in the place of the file at path, held read-only by the
// backup, which also hands its own handle on the file's folder (dir) and the file's name there
// (name); scratch is the backup's own folder for a copy.
func (b *BackupMasker) Copy(path string, dir *os.Root, name string, held *os.File, scratch string) (dr.TreeSubstitute, error) {
	if base, ok := sqliteSidecarOf(name); ok && sqliteDatabase(dir, base) {
		// The database sorts before its side files, so this backup has judged it. A side file
		// whose database it did not copy (one that appeared, or became a database, after its
		// own entry was walked) holds row data in the clear and is never packed as it is.
		b.mu.Lock()
		copied := b.copied[filepath.Join(filepath.Dir(path), base)]
		b.mu.Unlock()
		if copied {
			return dr.TreeSubstitute{Omit: true}, nil
		}
		return dr.TreeSubstitute{Omit: true, Reason: "a file SQLite keeps beside a database this backup did not copy (the database appeared while the backup ran); take the backup again"}, nil
	}
	if sqliteDatabase(dir, name) {
		return b.copyDatabase(path, dir, name, scratch)
	}
	if _, ok := sqliteSidecarOf(name); ok && loneSQLiteLog(held) {
		// A log or journal with no database beside it holds pages no SQL read can reach.
		return dr.TreeSubstitute{Omit: true, Reason: "a SQLite log or journal with no database beside it; it holds pages no read of a database can mask"}, nil
	}
	if len(b.scan.needles) == 0 {
		return dr.TreeSubstitute{}, nil
	}
	head := make([]byte, compressedHeadLen)
	n, err := held.ReadAt(head, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return dr.TreeSubstitute{}, err
	}
	if kind, what := compressedAs(head[:n]); what != plainContent {
		leave := func(reason string) (dr.TreeSubstitute, error) {
			if strings.Contains(filepath.ToSlash(path), "/"+checkpointRepoDir+"/objects/") {
				reason += "; the session checkpoint it belongs to cannot be reverted to after a restore"
			}
			return dr.TreeSubstitute{Omit: true, Reason: reason}, nil
		}
		if what == unreadableContent {
			return leave("a file compressed as " + kind + ", which a backup cannot look inside to mask")
		}
		info, err := held.Stat()
		if err != nil {
			return dr.TreeSubstitute{}, err
		}
		found, err := b.scan.compressedHolds(held, info.Size(), kind, 0, b.budget)
		switch {
		case errors.Is(err, errDecompressBudgetSpent):
			return leave("a file compressed as " + kind + " that this backup did not look inside: its budget for reading compressed files decompressed (16 GiB, or 10 minutes of decompressing) was spent on others; take the backup again with fewer compressed files in the tools' homes")
		case err != nil && kind == "zlib":
			// Two bytes that only look like a zlib header: the file is read as it is.
		case err != nil:
			return leave("a file compressed as " + kind + " that could not be read decompressed to mask it")
		case found:
			return leave("a file compressed as " + kind + " that holds a value a backup masks, which cannot be masked inside compressed bytes")
		}
	}
	if b.noMask {
		return dr.TreeSubstitute{Omit: true, Reason: "the values a backup masks hold every mask byte it can use, so this file cannot be masked"}, nil
	}
	// Masked as it streams into the bundle: read once, at its own length, no copy made.
	return dr.TreeSubstitute{Through: b.through}, nil
}

// through writes held, masked, as the bundle carries it (TreeSubstitute.Through).
func (b *BackupMasker) through(held io.ReaderAt, size int64, w io.Writer) (int64, error) {
	written, _, err := b.scan.maskStream(w, held, size, b.mask)
	return written, err
}

// copyDatabase is what the backup carries of the SQLite database name of dir: a copy of its own,
// settled, and masked and proven when it holds a value; or nothing, named with the reason. Its
// side files are left out either way.
func (b *BackupMasker) copyDatabase(path string, dir *os.Root, name, scratch string) (dr.TreeSubstitute, error) {
	b.mu.Lock()
	b.copied[filepath.Clean(path)] = true
	b.mu.Unlock()
	work, err := os.MkdirTemp(scratch, "tool-db-")
	if err != nil {
		return dr.TreeSubstitute{}, err
	}
	defer os.RemoveAll(work)
	copyPath := filepath.Join(work, sqliteCopyName)
	leave := func(reason string) (dr.TreeSubstitute, error) {
		return dr.TreeSubstitute{Omit: true, Reason: reason}, nil
	}
	switch err := stableStoreCopy(dir, name, copyPath); {
	case errors.Is(err, errStoreKeptChanging):
		return leave("the AI tool wrote this database during every attempt to copy it; take the backup again when the tool is idle")
	case err != nil:
		return dr.TreeSubstitute{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if err := settleSQLiteCopy(ctx, copyPath); err != nil {
		return leave("the copy of this database could not be settled through SQLite, so it could not be read to mask it")
	}
	found, err := b.foundInCopy(ctx, copyPath)
	if err != nil {
		return leave("the copy of this database could not be read through SQLite to mask it")
	}
	if len(found) > 0 {
		if err := maskBackupCopy(ctx, copyPath, found, b.scan); err != nil {
			return leave("the mask of this database's copy could not be proven, so the backup does not carry it")
		}
	}
	target, err := scratchName(scratch, "tool-db-")
	if err != nil {
		return dr.TreeSubstitute{}, err
	}
	if err := os.Rename(copyPath, target); err != nil {
		return dr.TreeSubstitute{}, err
	}
	return dr.TreeSubstitute{File: target}, nil
}

// maskBackupCopy masks found out of the settled copy at path through SQL and proves it: no form
// of any needle in scan (including JSON \uXXXX escapes) through SQL, a full-text search or the
// copy's bytes, and integrity_check ok.
func maskBackupCopy(ctx context.Context, path string, found [][]byte, scan *needleScan) error {
	conn, closeConn, err := openSQLiteHeld(ctx, path, "rw")
	if err != nil {
		return err
	}
	_, err = maskSQLiteRowsWithScan(ctx, conn, found, scan)
	if err == nil {
		err = proveSQLiteMasked(ctx, conn, scan.needles)
	}
	if err == nil {
		_, err = settleSQLite(ctx, conn)
	}
	closeConn()
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer root.Close()
	if n, err := scanToolFile(root, filepath.Base(path), scan.needles); err != nil || n > 0 {
		return errors.Join(err, errors.New("a form of a value is still in the copy's bytes"))
	}
	return nil
}

// errStoreKeptChanging is a database whose files changed between every two reads of them.
var errStoreKeptChanging = errors.New("the database changed while it was copied")

// storeCopyTries is how many times a database being written is read twice.
const storeCopyTries = 4

// stableStoreCopy copies the database name of dir, with its -wal and -journal, through dir (no
// link followed, regular files only) to dst (dst-wal, dst-journal), reading them twice and
// keeping the copy only when both reads agree: no write fell between them.
func stableStoreCopy(dir *os.Root, name, dst string) error {
	for try := 0; try < storeCopyTries; try++ {
		if try > 0 {
			time.Sleep(time.Duration(try) * 200 * time.Millisecond)
		}
		first, err := storeFilesDigest(dir, name, dst)
		if err != nil {
			return err
		}
		second, err := storeFilesDigest(dir, name, "")
		if err != nil {
			return err
		}
		if first == second {
			return nil
		}
		for _, suffix := range []string{"", "-wal", "-journal"} {
			_ = os.Remove(dst + suffix)
		}
	}
	return errStoreKeptChanging
}

// storeFilesDigest reads the database name of dir and its -wal and -journal, copying them to
// dst when it is set, and returns a digest of what it read.
func storeFilesDigest(dir *os.Root, name, dst string) (string, error) {
	h := sha256.New()
	for _, suffix := range []string{"", "-wal", "-journal"} {
		f, err := dir.OpenFile(name+suffix, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if errors.Is(err, os.ErrNotExist) && suffix != "" {
			fmt.Fprintf(h, "%s:absent;", suffix)
			continue
		}
		if err != nil {
			return "", err
		}
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() {
			_ = f.Close()
			return "", errors.Join(err, errors.New("a file of the database is not a regular file"))
		}
		fmt.Fprintf(h, "%s:%d;", suffix, info.Size())
		var w io.Writer = h
		var out *os.File
		if dst != "" {
			out, err = os.OpenFile(dst+suffix, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
			if err != nil {
				_ = f.Close()
				return "", err
			}
			w = io.MultiWriter(h, out)
		}
		_, err = io.Copy(w, io.NewSectionReader(f, 0, info.Size()))
		_ = f.Close()
		if out != nil {
			err = errors.Join(err, out.Close())
		}
		if err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// foundInCopy is what the settled copy at path holds of the values: in its bytes, and in every
// TEXT and BLOB value of every table read through SQL, including arbitrary JSON \uXXXX escapes.
func (b *BackupMasker) foundInCopy(ctx context.Context, path string) ([][]byte, error) {
	hit := make([]bool, len(b.scan.needles))
	seenEsc := map[string]bool{}
	var esc [][]byte
	addEsc := func(orig []byte) {
		if !seenEsc[string(orig)] {
			seenEsc[string(orig)] = true
			esc = append(esc, orig)
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil {
		err = b.scan.markReaderWithJSONEscapes(f, info.Size(), hit, addEsc)
	}
	_ = f.Close()
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+(&url.URL{Path: path}).EscapedPath()+"?mode=ro")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	ordinary, _, err := sqliteTables(ctx, conn)
	if err != nil {
		return nil, err
	}
	for _, t := range ordinary {
		columns, err := sqliteColumns(ctx, conn, t)
		if err != nil {
			return nil, err
		}
		for _, c := range columns {
			col := sqliteName(c)
			// #nosec G202 -- the only interpolated values are a column and a table name read from the copy's own schema, each quoted by sqliteName (doubled quotes); SQLite cannot bind an identifier position
			rows, err := conn.QueryContext(ctx, "SELECT "+col+" FROM "+sqliteName(t)+" WHERE typeof("+col+") IN ('text', 'blob')")
			if err != nil {
				return nil, err
			}
			for rows.Next() {
				var v []byte
				if err := rows.Scan(&v); err != nil {
					_ = rows.Close()
					return nil, err
				}
				b.scan.mark(v, len(v), hit)
				jsonEscapeHits(v, len(v), b.scan, func(_ int, orig []byte) { addEsc(orig) })
			}
			if err := errors.Join(rows.Err(), rows.Close()); err != nil {
				return nil, err
			}
		}
	}
	return append(b.scan.hits(hit), esc...), nil
}

// loneSQLiteLog reports a file that begins as a SQLite write-ahead log or rollback journal
// does (their magic numbers).
func loneSQLiteLog(held *os.File) bool {
	var head [8]byte
	if n, _ := held.ReadAt(head[:], 0); n < 4 {
		return false
	}
	wal := head[0] == 0x37 && head[1] == 0x7f && head[2] == 0x06 && (head[3] == 0x82 || head[3] == 0x83)
	journal := bytes.Equal(head[:], []byte{0xd9, 0xd5, 0x05, 0xf9, 0x20, 0xa1, 0x63, 0xd7})
	return wal || journal
}
