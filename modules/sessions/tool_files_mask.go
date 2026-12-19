// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/olivaresai/olivares/core/driverfacts"

	_ "modernc.org/sqlite" // the engine's own SQLite driver, which settles a tool's database
)

// Every value a launch handed its session in hand (a secret an administrator attached, a
// repository read token, a package registry token, a managed credential, and the stand-ins
// and proxy credential the server gave it) is masked out of the tool's own files once the
// launch's process has ended: a secret that a tool must receive is handed to that session
// alone and is gone when the session ends, and no secret that Olivares AI holds appears in
// plain text in a log, a transcript, the record or a backup.
//
// The engine's own stored output withholds them as it is written (secretRedactor). The tool's
// own conversations, history, logs and file copies live in its state folders in the session's
// home, which only the tool writes, so they are masked when it has stopped, as a CI system
// masks a job's secrets out of its log. Every form the redactor knows (as it is, JSON-escaped,
// URL-encoded, base64) is overwritten in place with as many '*' as it has bytes: the file
// keeps its length and every offset, so a JSON line or a JSON document stays readable, and a
// writer that appends to it (another session of the same person on the same home) loses
// nothing. A SQLite database (OpenCode's opencode.db) is settled through SQLite first, its
// write-ahead log or rollback journal emptied into it, and masked under its write lock
// (maskSQLiteDatabase): the log's and the journal's bytes carry checksums and are never masked
// raw. Only files changed since the launch started are read: a value it handed can be in no
// other, an earlier launch's having been masked when that launch ended.

// toolFiles is where a launch's tool keeps its own state: folders read whole, and single files
// beside them, written since the launch started.
type toolFiles struct {
	// roots are the tool's own folders and files its own files beside them, masked first; xdg
	// are the XDG homes the launch gave it (its caches, configuration, data and state), masked
	// after, skipping what lies in a root or is a file: a cache that takes the mask's time leaves
	// the tool's own transcript masked, not the other way round.
	roots []string
	files []string
	xdg   []string
	// homes are the folders the launch gave the tool (its HOME, its configuration home, its
	// XDG homes): every root and file is opened through the one it lies in (openToolDir).
	homes []string
	since time.Time
	// manifest is the account the launch left in its run's directory for an engine that
	// starts after this one died (tool_files_left.go); "" when it left none.
	manifest string
	// forwarded are the values of the server's environment the launch forwarded to its child
	// (forwardedValues), and forwardedNames their variables: the redactor of the output does
	// not withhold them, the mask of the tool's files does (tool_files_forwarded.go).
	forwarded, forwardedNames []string
	// kept are the values an earlier launch of the same run kept sealed in its account and whose
	// mask did not complete (pendingAccount): this launch's end masks with them too.
	kept []string
	// lost says why values an earlier launch of the run kept could not be opened again: the end
	// lists its files instead of proving them.
	lost string
	// onFile, when set, is told of each file the mask changed and how many places in it.
	onFile func(path string, masked int)
}

// paths are tf's folders, its files and its XDG homes, in the mask's order.
func (tf toolFiles) paths() []string {
	return append(append(slices.Clone(tf.roots), tf.files...), tf.xdg...)
}

// toolFilesMargin covers a file system whose modification times are coarser than the clock.
const toolFilesMargin = 2 * time.Second

// toolFilesOf is where the launch's tool keeps its own state, named by the launch's own
// environment: the tool's configuration home when the launch sets its variable (Gemini CLI's
// names the home that holds .gemini), else its configuration folder in HOME; Claude Code's
// .claude.json beside that folder; OpenCode's data and state under its XDG homes; and every
// tool's XDG cache, configuration, data and state homes. Never HOME
// itself, which may be the engine's data directory, and never a folder that holds the
// session's own folder or one the launch hands the child: what a person keeps there is theirs.
func toolFilesOf(driver string, spec LaunchSpec, since time.Time) toolFiles {
	env := func(name string) string {
		value := ""
		for _, e := range spec.Env {
			if e.Name == name {
				value = e.Value
			}
		}
		return value
	}
	facts, ok := driverfacts.Lookup(driver)
	if !ok {
		return toolFiles{}
	}
	home := env(envUserHome)
	tf := toolFiles{since: since.Add(-toolFilesMargin)}
	configHome := ""
	if facts.ConfigHomeEnv != "" {
		configHome = env(facts.ConfigHomeEnv)
	}
	switch {
	case configHome != "" && facts.ConfigHomeEnv == driverfacts.GeminiConfigHomeEnv:
		tf.roots = append(tf.roots, filepath.Join(configHome, facts.ConfigDir))
	case configHome != "":
		tf.roots = append(tf.roots, configHome)
	case home != "" && facts.ConfigDir != "":
		tf.roots = append(tf.roots, filepath.Join(home, filepath.FromSlash(facts.ConfigDir)))
		if driver == providerDriverClaude {
			tf.files = append(tf.files, filepath.Join(home, ".claude.json"))
		}
	}
	if driver == providerDriverOpenCode {
		for _, xdg := range []struct{ name, under string }{{envXDGDataHome, ".local/share"}, {envXDGStateHome, ".local/state"}} {
			base := env(xdg.name)
			if base == "" && home != "" {
				base = filepath.Join(home, filepath.FromSlash(xdg.under))
			}
			if base != "" {
				tf.roots = append(tf.roots, filepath.Join(base, "opencode"))
			}
		}
	}
	// What any tool keeps beside its configuration in the home the launch gave it: its caches,
	// logs and state under the XDG base directories, where the launch names them or in HOME
	// (Claude Code's MCP server logs are in .cache, a tool's debug log may be in .local/state).
	for _, xdg := range []struct{ name, under string }{
		{envXDGCacheHome, ".cache"}, {envXDGConfigHome, ".config"}, {envXDGDataHome, ".local/share"}, {envXDGStateHome, ".local/state"},
	} {
		if base := env(xdg.name); base != "" {
			tf.xdg = append(tf.xdg, base)
		} else if home != "" {
			tf.xdg = append(tf.xdg, filepath.Join(home, filepath.FromSlash(xdg.under)))
		}
	}
	// A person's folders: the session's own, the folder it holds, the folders judged for it and
	// those mounted into its container.
	folders := []string{spec.Dir}
	if spec.ConfinementFolder != nil {
		folders = append(folders, spec.ConfinementFolder.Name())
	}
	for _, d := range spec.ConfinementJudgedDirs {
		folders = append(folders, d.Path)
	}
	if spec.Workspace != nil {
		folders = append(folders, spec.Workspace.HostPath)
	}
	keep := func(path string) bool {
		path = filepath.Clean(path)
		if !filepath.IsAbs(path) || path == "/" || (home != "" && path == filepath.Clean(home)) {
			return false
		}
		for _, folder := range folders {
			if folder == "" || !filepath.IsAbs(folder) {
				continue
			}
			folder = filepath.Clean(folder)
			if folder == path || liesIn(folder, path) || liesIn(path, folder) {
				return false
			}
		}
		return true
	}
	tf.roots = slices.DeleteFunc(tf.roots, func(path string) bool { return !keep(path) })
	tf.files = slices.DeleteFunc(tf.files, func(path string) bool { return !keep(path) })
	tf.xdg = slices.DeleteFunc(tf.xdg, func(path string) bool { return !keep(path) })
	// A folder inside another of its kind is masked with it, once; a file inside one of the
	// tool's own folders, with its folder; an XDG home inside one of them, with it. A tool's own
	// folder inside an XDG home (OpenCode's data) stays its own, masked first.
	tf.roots = outermostFolders(tf.roots)
	tf.xdg = outermostFolders(tf.xdg)
	tf.files = slices.DeleteFunc(tf.files, func(path string) bool {
		return slices.ContainsFunc(tf.roots, func(root string) bool { return liesIn(filepath.Clean(path), root) })
	})
	tf.xdg = slices.DeleteFunc(tf.xdg, func(path string) bool {
		return slices.ContainsFunc(tf.roots, func(root string) bool { return path == root || liesIn(path, root) })
	})
	for _, name := range []string{facts.ConfigHomeEnv, envUserHome, envXDGDataHome, envXDGStateHome, envXDGCacheHome, envXDGConfigHome} {
		if name == "" {
			continue
		}
		if dir := env(name); filepath.IsAbs(dir) && !slices.Contains(tf.homes, filepath.Clean(dir)) {
			tf.homes = append(tf.homes, filepath.Clean(dir))
		}
	}
	return tf
}

// outermostFolders is folders, clean and sorted, each once, without one that lies inside another.
func outermostFolders(folders []string) []string {
	out := make([]string, 0, len(folders))
	for _, path := range folders {
		out = append(out, filepath.Clean(path))
	}
	slices.Sort(out)
	out = slices.Compact(out)
	return slices.DeleteFunc(slices.Clone(out), func(path string) bool {
		return slices.ContainsFunc(out, func(other string) bool { return liesIn(path, other) })
	})
}

// maskToolFiles overwrites every needle in the tool's files changed since tf.since: the tool's
// own folders, then its own files, then its XDG homes (skipping what lies in the former). A
// folder or file that is not there is nothing to mask; one the engine cannot read or write is
// named in the error, never with what it holds. A mask that does not finish (ctx ends: its
// deadline) names every folder and file it did not finish as unproven, to be listed.
func maskToolFiles(ctx context.Context, tf toolFiles, needles [][]byte) (masked int, err error) {
	needles = slices.DeleteFunc(slices.Clone(needles), func(n []byte) bool { return len(n) == 0 })
	if len(needles) == 0 {
		return 0, nil
	}
	var errs []error
	unfinished := func(path string) bool {
		if cerr := ctx.Err(); cerr != nil {
			errs = append(errs, fmt.Errorf("%s: %w", path, &unprovenMask{path: path, reason: fmt.Errorf("the mask did not finish: %w", cerr)}))
			return true
		}
		return false
	}
	for _, dir := range tf.roots {
		if unfinished(dir) {
			continue
		}
		n, rerr := maskToolFolder(ctx, tf.homes, dir, nil, tf.since, needles, tf.onFile)
		masked += n
		errs = append(errs, rerr)
	}
	for _, path := range tf.files {
		if unfinished(path) {
			continue
		}
		root, rerr := openToolDir(tf.homes, filepath.Dir(path))
		if errors.Is(rerr, fs.ErrNotExist) || errors.Is(rerr, syscall.ENOTDIR) {
			continue
		}
		if rerr != nil {
			errs = append(errs, fmt.Errorf("%s: %w", path, &unprovenMask{path: path, reason: rerr}))
			continue
		}
		n, ferr := maskOne(ctx, root, filepath.Dir(path), filepath.Base(path), tf.since, needles)
		_ = root.Close()
		masked += n
		if n > 0 && tf.onFile != nil {
			tf.onFile(path, n)
		}
		if ferr != nil {
			errs = append(errs, fmt.Errorf("%s: %w", path, ferr))
		}
	}
	done := append(slices.Clone(tf.roots), tf.files...)
	for _, dir := range tf.xdg {
		if unfinished(dir) {
			continue
		}
		n, rerr := maskToolFolder(ctx, tf.homes, dir, done, tf.since, needles, tf.onFile)
		masked += n
		errs = append(errs, rerr)
	}
	return masked, errors.Join(errs...)
}

// maskToolFolder masks the regular files under dir, never following a link: dir is opened
// through the home it lies in (openToolDir), os.Root keeps every open inside it, and a link is
// not walked into. What lies in done (masked already) is skipped. A walk that ctx ends names dir
// unproven: what it did not reach may still hold a value. onFile, when set, is told of each file
// the mask changed and how many places in it.
func maskToolFolder(ctx context.Context, homes []string, dir string, done []string, since time.Time, needles [][]byte, onFile func(string, int)) (int, error) {
	root, err := openToolDir(homes, dir)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("%s: %w", dir, &unprovenMask{path: dir, reason: err})
	}
	defer root.Close()
	masked := 0
	var errs []error
	walkErr := fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", filepath.Join(dir, path), &unprovenMask{path: filepath.Join(dir, path), reason: err}))
			return nil
		}
		if len(done) > 0 && slices.Contains(done, filepath.Join(dir, path)) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		n, ferr := maskOne(ctx, root, dir, path, since, needles)
		maskedOne(filepath.Join(dir, path))
		masked += n
		if n > 0 && onFile != nil {
			onFile(filepath.Join(dir, path), n)
		}
		if ferr != nil {
			errs = append(errs, fmt.Errorf("%s: %w", filepath.Join(dir, path), ferr))
		}
		return nil
	})
	if walkErr != nil && ctx.Err() != nil {
		walkErr = fmt.Errorf("%s: %w", dir, &unprovenMask{path: dir, reason: fmt.Errorf("the mask did not finish: %w", walkErr)})
	}
	return masked, errors.Join(append(errs, walkErr)...)
}

// maskedOne is told of each file a folder's mask has looked at; a test stands a deadline on it.
var maskedOne = func(string) {}

// openedToolFile is told of each file of a tool's the mask opens; a test counts them.
var openedToolFile = func(string) {}

// maskOne masks one regular file of a tool's folder (dir, opened as root): a SQLite database
// through maskSQLiteDatabase, a file SQLite keeps beside one never on its own, any other file in
// place when it changed since since. The time is read before the file is opened for writing,
// so a file the tool left read-only, or a program that is running, is never opened.
func maskOne(ctx context.Context, root *os.Root, dir, name string, since time.Time, needles [][]byte) (int, error) {
	// A file unchanged since the launch holds no value it handed, and is not opened: a large cache
	// costs a stat a file. A database whose log or journal changed is masked through it.
	if !changedSince(root, name, since) && !changedSince(root, name+"-wal", since) && !changedSince(root, name+"-journal", since) {
		return 0, nil
	}
	if base, ok := sqliteSidecarOf(name); ok && sqliteDatabase(root, base) {
		return 0, nil
	}
	var masked int
	var err error
	switch {
	case sqliteDatabase(root, name):
		masked, err = maskSQLiteDatabase(ctx, root, dir, name, since, needles)
	case !changedSince(root, name, since):
		return 0, nil
	default:
		masked, err = maskToolContent(ctx, root, name, since, needles)
	}
	if err != nil {
		return masked, &unprovenMask{path: filepath.Join(dir, name), reason: err}
	}
	return masked, nil
}

// unprovenMask is a file of a tool whose mask could not be proven: it may still hold a value,
// so a backup must not carry it (UnprovenToolFiles). Its message names no value.
type unprovenMask struct {
	path   string
	reason error
}

func (e *unprovenMask) Error() string {
	return "its mask could not be proven, so it may still hold a value: " + e.reason.Error()
}

func (e *unprovenMask) Unwrap() error { return e.reason }

// unprovenMasks lists every unproven file err names, in the order met.
func unprovenMasks(err error) []*unprovenMask {
	var out []*unprovenMask
	var walk func(error)
	walk = func(err error) {
		switch e := err.(type) {
		case nil:
		case *unprovenMask:
			out = append(out, e)
		case interface{ Unwrap() []error }:
			for _, inner := range e.Unwrap() {
				walk(inner)
			}
		case interface{ Unwrap() error }:
			walk(e.Unwrap())
		}
	}
	walk(err)
	return out
}

// changedSince reports whether name is a regular file changed since since.
func changedSince(root *os.Root, name string, since time.Time) bool {
	info, err := root.Lstat(name)
	return err == nil && info.Mode().IsRegular() && !info.ModTime().Before(since)
}

// sqliteHeader begins every SQLite database file.
var sqliteHeader = []byte("SQLite format 3\x00")

// sqliteSidecars are the files SQLite keeps beside a database: its write-ahead log, the log's
// shared-memory index and its rollback journal.
var sqliteSidecars = []string{"-wal", "-shm", "-journal"}

// sqliteSidecarOf is the database a file SQLite keeps beside it belongs to.
func sqliteSidecarOf(name string) (string, bool) {
	for _, suffix := range sqliteSidecars {
		if base, ok := strings.CutSuffix(name, suffix); ok && base != "" {
			return base, true
		}
	}
	return "", false
}

// sqliteDatabase reports whether name is a SQLite database: a regular file that begins with
// SQLite's header, or one beside which SQLite keeps a log or a journal (a database whose every
// page is still in its log may be empty).
func sqliteDatabase(root *os.Root, name string) bool {
	if info, err := root.Lstat(name); err != nil || !info.Mode().IsRegular() {
		return false
	}
	for _, suffix := range []string{"-wal", "-journal"} {
		if info, err := root.Lstat(name + suffix); err == nil && info.Mode().IsRegular() {
			return true
		}
	}
	openedToolFile(name)
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, len(sqliteHeader))
	_, err = io.ReadFull(f, head)
	return err == nil && bytes.Equal(head, sqliteHeader)
}

// maskSQLiteDatabase masks a SQLite database the tool keeps without breaking it or losing a
// commit. The frames of a write-ahead log and the pages of a rollback journal carry checksums:
// a frame masked raw ends the log there, and SQLite drops it and every later commit. And SQLite
// does not keep a value as one run of bytes everywhere: a long row spills into overflow pages,
// each beginning with a 4-byte pointer, and an index or a full-text index keeps it split and
// prefix-compressed in its b-tree. So the database is masked through SQLite, on a private copy
// only (maskSQLiteCopy): SQLite never opens a path in the tool's folder, a lock keeps every other
// connection out meanwhile, and the result is written back through the descriptors the copy was
// taken from. On the copy, on one connection (locking_mode EXCLUSIVE): its first read rolls a
// hot journal back, a write-ahead log is copied into it and truncated (wal_checkpoint
// TRUNCATE), every value of every table is masked in place and the full-text indexes and the
// indexes are rebuilt from them (maskSQLiteRows), and the file is rewritten (VACUUM, with
// secure_delete on, so no freed page keeps an old value) and settled again. Then the mask is
// proven on the same connection (proveSQLiteMasked) and in the copy's bytes (scanToolFile,
// read only). A pass SQLite refused in part, or a proof that fails, returns the error and
// nothing is written back: the database stays as it was, whole, and its caller names it
// unproven. So does a database another connection holds, left as it is.
func maskSQLiteDatabase(ctx context.Context, root *os.Root, dir, name string, since time.Time, needles [][]byte) (int, error) {
	if !changedSince(root, name, since) && !changedSince(root, name+"-wal", since) && !changedSince(root, name+"-journal", since) {
		return 0, nil
	}
	return maskSQLiteCopy(ctx, root, name, func(ctx context.Context, copyRoot *os.Root, copyName, copyPath string) (int, error) {
		conn, closeConn, err := openSQLiteHeld(ctx, copyPath, "rw")
		if err != nil {
			return 0, err
		}
		defer closeConn()
		if beforeSQLiteRead != nil {
			beforeSQLiteRead()
		}
		wal, err := settleSQLite(ctx, conn)
		if err != nil {
			return 0, err
		}
		// What SQLite accepts is masked; a pass it refused in part, or a proof that fails, leaves
		// the store unproven, and nothing is written back.
		rows, err := maskSQLiteRowsCounted(ctx, conn, needles)
		if err == nil {
			err = proveSQLiteMasked(ctx, conn, needles)
		}
		if wal {
			if _, serr := settleSQLite(ctx, conn); serr != nil {
				err = errors.Join(err, serr)
			}
		}
		if err != nil {
			return 0, err
		}
		closeConn()
		// The proof's last part, read only: no form of a value is left in the copy's bytes.
		if found, err := scanToolFile(copyRoot, copyName, needles); err != nil {
			return 0, err
		} else if found > 0 {
			return 0, fmt.Errorf("a form of a value is still in the database's bytes outside its rows (%d places)", found)
		}
		// A settled journal is never read again: the old pages it may keep are masked in place.
		masked := rows
		if _, err := copyRoot.Lstat(copyName + "-journal"); err == nil {
			n, jerr := maskToolFile(copyRoot, copyName+"-journal", time.Time{}, needles)
			masked += n
			if jerr != nil {
				return masked, jerr
			}
		}
		return masked, nil
	})
}

// proveSQLiteMasked proves on conn that the mask holds: integrity_check is ok, every full-text
// table passes its integrity check, and no form of a value is found through SQL in any column of
// any ordinary table (full-text shadow and content tables included) nor through a full-text
// search of any full-text table.
func proveSQLiteMasked(ctx context.Context, conn *sql.Conn, needles [][]byte) error {
	rows, err := conn.QueryContext(ctx, "PRAGMA integrity_check")
	if err != nil {
		return err
	}
	var problems []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			_ = rows.Close()
			return err
		}
		if line != "ok" {
			problems = append(problems, line)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	if len(problems) > 0 {
		return fmt.Errorf("integrity_check: %s", strings.Join(problems, "; "))
	}
	ordinary, fullText, err := sqliteTables(ctx, conn)
	if err != nil {
		return err
	}
	for _, t := range fullText {
		// #nosec G202 -- the only interpolated text is the full-text table's name, read from the file's own schema and quoted by sqliteName (SQLite identifier quoting, embedded quotes doubled); SQLite cannot bind an identifier, and every value is a bound parameter
		if _, err := conn.ExecContext(ctx, "INSERT INTO "+sqliteName(t)+"("+sqliteName(t)+") VALUES ('integrity-check')"); err != nil {
			return fmt.Errorf("full-text table %s fails its integrity check: %w", t, err)
		}
		for _, n := range needles {
			var hit int
			err := conn.QueryRowContext(ctx, "SELECT count(*) FROM "+sqliteName(t)+" WHERE "+sqliteName(t)+" MATCH ?", `"`+strings.ReplaceAll(string(n), `"`, `""`)+`"`).Scan(&hit)
			if err != nil {
				// FTS3 and FTS4 repeat a malformed MATCH in their error: never SQLite's text here.
				return fmt.Errorf("full-text table %s could not be searched for a value", t)
			}
			if hit > 0 {
				return fmt.Errorf("full-text table %s still finds a value", t)
			}
		}
	}
	scan := newNeedleScan(needles)
	for _, t := range ordinary {
		columns, err := sqliteColumns(ctx, conn, t)
		if err != nil {
			return fmt.Errorf("table %s: %w", t, err)
		}
		for _, c := range columns {
			for at := 0; at < len(needles); at += sqliteMaskBatch {
				var holds []string
				var args []any
				for i, n := range needles[at:min(at+sqliteMaskBatch, len(needles))] {
					holds = append(holds, fmt.Sprintf("instr(%s, ?%d) > 0", sqliteName(c), i+1))
					args = append(args, string(n))
				}
				var hit int
				if err := conn.QueryRowContext(ctx, "SELECT count(*) FROM "+sqliteName(t)+" WHERE typeof("+sqliteName(c)+") IN ('text', 'blob') AND ("+strings.Join(holds, " OR ")+")", args...).Scan(&hit); err != nil {
					return fmt.Errorf("table %s, column %s could not be searched for a value", t, c)
				}
				if hit > 0 {
					return fmt.Errorf("table %s, column %s still holds a value in %d rows", t, c, hit)
				}
			}
			if found, err := sqliteColumnJSONEscapeHits(ctx, conn, t, c, scan); err != nil {
				return fmt.Errorf("table %s, column %s could not be searched for an escaped value", t, c)
			} else if len(found) > 0 {
				return fmt.Errorf("table %s, column %s still holds a JSON-escaped value", t, c)
			}
		}
	}
	return nil
}

// openSQLiteHeld opens the database at path (mode rw, or ro) on one connection that keeps the
// lock its first access takes until it closes (locking_mode EXCLUSIVE). close ends both.
func openSQLiteHeld(ctx context.Context, path, mode string) (*sql.Conn, func(), error) {
	db, err := sql.Open("sqlite", "file:"+(&url.URL{Path: path}).EscapedPath()+"?mode="+mode+"&_pragma=busy_timeout(5000)&_pragma=locking_mode(EXCLUSIVE)")
	if err != nil {
		return nil, nil, err
	}
	db.SetMaxOpenConns(1)
	conn, err := db.Conn(ctx)
	if err != nil {
		_ = db.Close()
		return nil, nil, err
	}
	return conn, func() { _ = conn.Close(); _ = db.Close() }, nil
}

// settleSQLite reads the database (its first read rolls a hot journal back) and, in WAL mode,
// copies its log into it and truncates the log. It reports whether the database is in WAL
// mode.
func settleSQLite(ctx context.Context, conn *sql.Conn) (bool, error) {
	var mode string
	if err := conn.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err != nil {
		return false, fmt.Errorf("a SQLite database could not be read to settle it: %w", err)
	}
	if !strings.EqualFold(mode, "wal") {
		return false, nil
	}
	var busy, logged, moved int
	if err := conn.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logged, &moved); err != nil {
		return true, fmt.Errorf("a SQLite database's write-ahead log could not be emptied into it: %w", err)
	}
	if busy != 0 {
		return true, errors.New("another connection keeps a SQLite database's write-ahead log from being emptied; it was left as it is")
	}
	return true, nil
}

// maskSQLiteRowsCounted masks needles out of every value of every table of the database on conn,
// through SQL, so SQLite itself rewrites each value wherever it keeps it: with secure_delete on,
// every TEXT and BLOB value of every column of every ordinary table (a full-text index's shadow
// and content tables included) that holds a needle is replaced in place, each needle by as many
// '*' (longest first), again until a pass changes nothing (a tool's own trigger can copy an old
// value while the mask runs); every full-text table (fts3, fts4, fts5) is then rebuilt from what
// it now holds, every index is rebuilt (REINDEX), and the file is rewritten (VACUUM), which drops
// every freed page. A table or column that refuses the change is named in the error and the
// others go on; what SQLite accepted stays, and the database is then unproven. It returns how many
// row values it changed, every pass counted.
func maskSQLiteRowsCounted(ctx context.Context, conn *sql.Conn, needles [][]byte) (int, error) {
	return maskSQLiteRowsWithScan(ctx, conn, needles, newNeedleScan(needles))
}

// maskSQLiteRowsWithScan masks needles directly and also masks any JSON \uXXXX-escaped form of
// any needle in escapeScan (used by backups to scan JSON escapes against the full needle set
// while limiting direct SQLite UPDATE batches to needles actually found in the copy).
func maskSQLiteRowsWithScan(ctx context.Context, conn *sql.Conn, needles [][]byte, escapeScan *needleScan) (int, error) {
	needles = slices.Clone(needles)
	slices.SortStableFunc(needles, func(a, b []byte) int { return len(b) - len(a) })
	if _, err := conn.ExecContext(ctx, "PRAGMA secure_delete = ON"); err != nil {
		return 0, err
	}
	var errs []error
	ordinary, fullText, err := sqliteTables(ctx, conn)
	if err != nil {
		return 0, err
	}
	columns := map[string][]string{}
	for _, t := range ordinary {
		cs, err := sqliteColumns(ctx, conn, t)
		if err != nil {
			errs = append(errs, fmt.Errorf("table %s: %w", t, err))
			continue
		}
		columns[t] = cs
	}
	// A tool's own trigger can copy an old value into a table whose turn has passed, so the
	// tables are gone over again until a pass changes nothing. Each pass after the first only
	// meets what the previous one's triggers wrote; a database still changing after the last
	// one is named.
	failed := map[string]bool{}
	scan := escapeScan
	if scan == nil {
		scan = newNeedleScan(needles)
	}
	total := 0
	for pass := 1; ; pass++ {
		var changed int64
		for _, t := range ordinary {
			for _, c := range columns[t] {
				for at := 0; at < len(needles); at += sqliteMaskBatch {
					n, err := maskSQLiteColumn(ctx, conn, t, c, needles[at:min(at+sqliteMaskBatch, len(needles))])
					changed += n
					if key := t + "\x00" + c; err != nil && !failed[key] {
						failed[key] = true
						// SQLite's text of a statement that carries values may repeat one.
						errs = append(errs, fmt.Errorf("table %s, column %s: SQLite refused the change", t, c))
					}
				}
				n, err := maskSQLiteColumnJSONEscapes(ctx, conn, t, c, scan)
				changed += n
				if key := t + "\x00" + c; err != nil && !failed[key] {
					failed[key] = true
					errs = append(errs, fmt.Errorf("table %s, column %s: SQLite refused the change", t, c))
				}
			}
		}
		total += int(changed)
		if changed == 0 {
			break
		}
		if pass == sqliteMaskPasses {
			errs = append(errs, fmt.Errorf("the database's own triggers still copied values after %d passes", pass))
			break
		}
	}
	for _, t := range fullText {
		// #nosec G202 -- the only interpolated text is the full-text table's name, read from the file's own schema and quoted by sqliteName (SQLite identifier quoting, embedded quotes doubled); SQLite cannot bind an identifier, and every value is a bound parameter
		if _, err := conn.ExecContext(ctx, "INSERT INTO "+sqliteName(t)+"("+sqliteName(t)+") VALUES ('rebuild')"); err != nil {
			errs = append(errs, fmt.Errorf("full-text table %s could not be rebuilt: %w", t, err))
		}
	}
	for _, stmt := range []string{"REINDEX", "VACUUM"} {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", stmt, err))
		}
	}
	return total, errors.Join(errs...)
}

// sqliteTables lists the database's ordinary tables (a virtual table's shadow tables among
// them, which hold its values) and its full-text tables (fts3, fts4, fts5).
func sqliteTables(ctx context.Context, conn *sql.Conn) (ordinary, fullText []string, err error) {
	rows, err := conn.QueryContext(ctx, "SELECT name, coalesce(sql, '') FROM sqlite_schema WHERE type = 'table' AND name NOT LIKE 'sqlite\\_%' ESCAPE '\\'")
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name, create string
		if err := rows.Scan(&name, &create); err != nil {
			return nil, nil, err
		}
		switch {
		case !strings.HasPrefix(strings.ToUpper(strings.TrimSpace(create)), "CREATE VIRTUAL TABLE"):
			ordinary = append(ordinary, name)
		case fullTextModule(create):
			fullText = append(fullText, name)
		}
	}
	return ordinary, fullText, rows.Err()
}

// sqliteMaskBatch bounds how many needles one UPDATE replaces, within SQLite's expression depth.
const sqliteMaskBatch = 64

// sqliteMaskPasses bounds how many times the tables are gone over while triggers keep copying.
const sqliteMaskPasses = 8

// fullTextModule reports a CREATE VIRTUAL TABLE of SQLite's full-text modules.
func fullTextModule(create string) bool {
	_, using, ok := strings.Cut(strings.ToLower(create), " using ")
	if !ok {
		return false
	}
	using = strings.TrimSpace(using)
	for _, module := range []string{"fts5", "fts4", "fts3"} {
		if strings.HasPrefix(using, module) {
			return true
		}
	}
	return false
}

// sqliteColumns are the columns of table a statement can change (generated and hidden ones are
// left out).
func sqliteColumns(ctx context.Context, conn *sql.Conn, table string) ([]string, error) {
	rows, err := conn.QueryContext(ctx, "SELECT name, hidden FROM pragma_table_xinfo(?)", table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var columns []string
	for rows.Next() {
		var name string
		var hidden int
		if err := rows.Scan(&name, &hidden); err != nil {
			return nil, err
		}
		if hidden == 0 {
			columns = append(columns, name)
		}
	}
	return columns, rows.Err()
}

// maskSQLiteColumn replaces needles in every TEXT and BLOB value of one column that holds one,
// each by its mask of as many bytes (maskOf), keeping the value's type. It returns how many rows it changed itself
// (not those its triggers changed).
func maskSQLiteColumn(ctx context.Context, conn *sql.Conn, table, column string, needles [][]byte) (int64, error) {
	col := sqliteName(column)
	var args []any
	asText, asBlob := col, "CAST("+col+" AS TEXT)"
	var holds []string
	for _, n := range needles {
		needle, mask := len(args)+1, len(args)+2
		args = append(args, string(n), string(maskOf(n)))
		asText = fmt.Sprintf("replace(%s, ?%d, ?%d)", asText, needle, mask)
		asBlob = fmt.Sprintf("replace(%s, ?%d, ?%d)", asBlob, needle, mask)
		holds = append(holds, fmt.Sprintf("instr(%s, ?%d) > 0", col, needle))
	}
	// #nosec G202 -- the only interpolated text is the table's and the column's names, read from the file's own schema and quoted by sqliteName (SQLite identifier quoting, embedded quotes doubled), and the replace() nesting built above from them and numbered placeholders; SQLite cannot bind an identifier, and every value is a bound parameter (the needles and their masks)
	stmt := "UPDATE " + sqliteName(table) + " SET " + col + " = CASE typeof(" + col + ") WHEN 'blob' THEN CAST(" + asBlob +
		" AS BLOB) WHEN 'text' THEN " + asText + " ELSE " + col + " END WHERE typeof(" + col + ") IN ('text', 'blob') AND (" +
		strings.Join(holds, " OR ") + ")"
	res, err := conn.ExecContext(ctx, stmt, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// sqliteColumnJSONEscapeHits returns each distinct JSON \uXXXX-escaped form of a needle of scan
// held in any TEXT or BLOB value of column in table.
func sqliteColumnJSONEscapeHits(ctx context.Context, conn *sql.Conn, table, column string, scan *needleScan) ([][]byte, error) {
	col := sqliteName(column)
	// #nosec G202 -- identifiers come from sqlite_schema/pragma_table_xinfo and are quoted by sqliteName.
	rows, err := conn.QueryContext(ctx, "SELECT DISTINCT "+col+" FROM "+sqliteName(table)+" WHERE typeof("+col+") IN ('text', 'blob') AND instr("+col+", ?1) > 0", `\u`)
	if err != nil {
		return nil, err
	}
	var found [][]byte
	seen := map[string]bool{}
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			_ = rows.Close()
			return nil, err
		}
		jsonEscapeHits(raw, len(raw), scan, func(_ int, orig []byte) {
			if !seen[string(orig)] {
				seen[string(orig)] = true
				found = append(found, orig)
			}
		})
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	return found, nil
}

// maskSQLiteColumnJSONEscapes masks any JSON \uXXXX-escaped form of a needle in column.
func maskSQLiteColumnJSONEscapes(ctx context.Context, conn *sql.Conn, table, column string, scan *needleScan) (int64, error) {
	found, err := sqliteColumnJSONEscapeHits(ctx, conn, table, column, scan)
	if err != nil || len(found) == 0 {
		return 0, err
	}
	slices.SortStableFunc(found, func(a, b []byte) int { return len(b) - len(a) })
	var changed int64
	for at := 0; at < len(found); at += sqliteMaskBatch {
		n, err := maskSQLiteColumn(ctx, conn, table, column, found[at:min(at+sqliteMaskBatch, len(found))])
		changed += n
		if err != nil {
			return changed, err
		}
	}
	return changed, nil
}

// sqliteName quotes an identifier.
func sqliteName(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }

// needleHit is one place of a file that holds a needle.
type needleHit struct {
	at     int64
	needle []byte
}

// needleHits finds every needle in f, reading it a chunk at a time; a match across the edge of
// a read is found whole. It returns the longest needle's length too.
func needleHits(f *os.File, needles [][]byte) ([]needleHit, int, error) {
	scan := newNeedleScan(needles)
	longest := scan.longest
	if longest == 0 {
		return nil, 0, nil
	}
	var hits []needleHit
	// Overlap covers both a raw needle and a double-escaped \uXXXX one (up to 7 bytes per byte).
	overlap := max(longest-1, min(longest*7, maskChunk))
	buf := make([]byte, maskChunk+overlap)
	for off := int64(0); ; off += maskChunk {
		n, rerr := f.ReadAt(buf, off)
		if rerr != nil && rerr != io.EOF {
			return nil, longest, rerr
		}
		window := buf[:n]
		// A match that starts in the overlap is the next window's, when there is one.
		last := n < len(buf)
		limit := min(n, maskChunk)
		if last {
			limit = n
		}
		scan.eachNeedle(window, limit, func(at int, needle []byte) {
			hits = append(hits, needleHit{at: off + int64(at), needle: needle})
		})
		jsonEscapeHits(window, limit, scan, func(at int, orig []byte) {
			longest = max(longest, len(orig))
			hits = append(hits, needleHit{at: off + int64(at), needle: orig})
		})
		if last {
			break
		}
	}
	return hits, longest, nil
}

// scanToolFile counts the places of name that hold a needle, writing nothing.
func scanToolFile(root *os.Root, name string, needles [][]byte) (int, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	hits, _, err := needleHits(f, needles)
	return len(hits), err
}

// beforeSQLiteOpen, set by a test only, runs between the store being opened through its
// folder's root and its private copy being taken.
var beforeSQLiteOpen func()

// beforeSQLiteRead, set by a test only, runs between SQLite opening a store and its first read.
var beforeSQLiteRead func()

// errNotRewritten is why a file that is not text and holds a handed value is not rewritten: its
// own format may keep checksums or lengths over its bytes (a LevelDB log, a git pack or index), so
// a mask in place could break what the person keeps there. It is listed instead, and the backup
// treats it by its own rule for a listed file. A SQLite database is masked through SQLite.
var errNotRewritten = errors.New("it is not a text file, so the mask does not rewrite it: its own format may check its bytes")

// textFile reports whether f's first bytes hold no NUL, the way git tells text from binary.
func textFile(f *os.File) bool {
	head := make([]byte, 8000)
	n, err := f.ReadAt(head, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return false
	}
	return !bytes.Contains(head[:n], []byte{0})
}

// maskChunk is how much of a file one read looks at.
const maskChunk = 1 << 20

// maskToolFile masks one regular file changed since since. It scans the file read-only first and
// opens it for writing only when a needle is found, so a read-only file a tool unpacked during the
// session is proven clean without failing on EACCES; when a read-only regular file of the tool's
// own does hold a needle, its owner write bit is added on the verified inode long enough to
// overwrite each match in place and restored before closing.
func maskToolFile(root *os.Root, name string, since time.Time, needles [][]byte) (int, error) {
	openedToolFile(name)
	ro, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	info, err := ro.Stat()
	if err != nil {
		_ = ro.Close()
		return 0, err
	}
	if !info.Mode().IsRegular() || info.ModTime().Before(since) {
		_ = ro.Close()
		return 0, nil
	}
	hits, longest, err := needleHits(ro, needles)
	if err == nil && len(hits) > 0 && !textFile(ro) {
		err = errNotRewritten
	}
	_ = ro.Close()
	if err != nil || len(hits) == 0 {
		return 0, err
	}

	origPerm := info.Mode().Perm()
	restored := false
	f, err := root.OpenFile(name, os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrPermission) && origPerm&0o200 == 0 {
		cur, lerr := root.Lstat(name)
		if lerr != nil {
			if errors.Is(lerr, fs.ErrNotExist) {
				return 0, nil
			}
			return 0, lerr
		}
		if !cur.Mode().IsRegular() || !os.SameFile(info, cur) {
			return 0, fmt.Errorf("tool file %s changed identity while masking", name)
		}
		if cerr := root.Chmod(name, origPerm|0o200); cerr != nil {
			return 0, err
		}
		restored = true
		f, err = root.OpenFile(name, os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			_ = root.Chmod(name, origPerm)
			if errors.Is(err, fs.ErrNotExist) {
				return 0, nil
			}
			return 0, err
		}
	} else if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	} else if err != nil {
		return 0, err
	}
	defer func() {
		if restored {
			_ = f.Chmod(origPerm)
		}
		_ = f.Close()
	}()
	rwInfo, err := f.Stat()
	if err != nil {
		return 0, err
	}
	if !rwInfo.Mode().IsRegular() || !os.SameFile(info, rwInfo) {
		return 0, fmt.Errorf("tool file %s changed identity while masking", name)
	}
	// Longest first, so a value that holds another is masked whole.
	slices.SortStableFunc(hits, func(a, b needleHit) int { return len(b.needle) - len(a.needle) })
	masked := 0
	current := make([]byte, longest)
	for _, h := range hits {
		got := current[:len(h.needle)]
		if _, err := f.ReadAt(got, h.at); err != nil || !bytes.Equal(got, h.needle) {
			continue
		}
		if _, err := f.WriteAt(maskOf(h.needle), h.at); err != nil {
			return masked, err
		}
		masked++
	}
	if masked > 0 {
		if err := f.Sync(); err != nil {
			return masked, err
		}
	}
	if restored {
		restored = false
		if err := f.Chmod(origPerm); err != nil {
			return masked, err
		}
	}
	return masked, nil
}

// maskNeedles are what the tool's files are masked of: every form of every value the redactor
// withholds that a tool's files can hold (maskForms). Each once.
func (r *secretRedactor) maskNeedles() [][]byte {
	if r == nil {
		return nil
	}
	return maskNeedlesOf(r.values, 1)
}

// encodedForms are value as a tool writes it encoded: escaped for a URL's query and for its
// path, and in standard and URL-safe base64 starting at each of the three alignments a byte
// can have in an encoded run, as the characters that hold bits of value alone (those the bytes
// before it reach into, and the one a byte after it would share, are left out).
func encodedForms(value string) []string {
	forms := []string{url.QueryEscape(value), url.PathEscape(value)}
	for lead := 0; lead < 3; lead++ {
		raw := append(make([]byte, lead), value...)
		for _, enc := range []*base64.Encoding{base64.RawStdEncoding, base64.RawURLEncoding} {
			forms = append(forms, enc.EncodeToString(raw)[(lead*8+5)/6:len(raw)*8/6])
		}
	}
	return forms
}

// maskLaunchToolFiles masks the tool's own files of a launch whose process has ended, with
// every value the launch handed its session: what its redactor withholds, the values of the
// server's environment it forwarded, and what an earlier launch of the same run kept and did not
// finish. A mask complete and proven ends the run's account and what it listed; otherwise the
// files are listed as unproven and the account stays, its values sealed, for a later mask
// (tool_files_kept.go). Then what other sessions of the same homes left listed is masked again,
// now that this one let go of its files. A failure is logged by the run and the folder, never
// with a value or a path's contents.
func (m *Module) maskLaunchToolFiles(lr *liveRun) {
	lr.mu.Lock()
	tf, inherited, handedFrom := lr.toolFiles, slices.Clone(lr.inheritedNeedles), slices.Clone(lr.inheritedRuns)
	manifests := slices.Clone(lr.inheritedManifests)
	if tf.lost == "" && tf.manifest != "" && !slices.Contains(manifests, tf.manifest) {
		manifests = append(manifests, tf.manifest)
	}
	lr.mu.Unlock()
	defer func() {
		m.finishPendingRuns(tf.homes, lr.tenant, lr.runRef)
		m.finishRunToolFiles(lr)
	}()
	needles := append(lr.redact.maskNeedles(), forwardedNeedles(append(slices.Clone(tf.forwarded), tf.kept...))...)
	needles = append(needles, inherited...)
	if (len(needles) == 0 && tf.lost == "") || (len(tf.roots) == 0 && len(tf.files) == 0 && len(tf.xdg) == 0) {
		m.endRunAccount(tf.manifest, lr.runRef)
		for _, run := range handedFrom {
			m.endRunAccount(m.runAccountPath(run), run)
		}
		for _, p := range manifests {
			if p != tf.manifest {
				_ = os.Remove(p)
			}
		}
		return
	}
	// Another session of the same person that still runs in the same home keeps using what this
	// one left there (its database open, a value it was handed too): masking now would take a
	// value from it, or fail on a database it holds. The mask goes to it, and runs when the last
	// such session ends; meanwhile its files are listed, so a backup does not carry the values.
	// This run's account stays, its values sealed: an engine that dies before that session ends
	// leaves it to the next start, which masks with them (maskLeftToolFiles). A run whose kept
	// values could not be opened is handed on too, and stays listed.
	runs := handedFrom
	if tf.lost == "" {
		runs = append(runs, lr.runRef)
	}
	if holder := m.liveSharingHome(lr); holder != nil && holder.inheritMask(tf, needles, runs, manifests) {
		var held []error
		for _, path := range tf.paths() {
			held = append(held, &unprovenMask{path: path, reason: fmt.Errorf("a session of the same person that still runs in this home (%s) holds it; it is masked when that session ends: wait for it, or stop it", holder.runRef)})
		}
		if failed, lerr := noteUnprovenMasks(m.engineDataDir(), lr.runRef, errors.Join(held...), time.Now()); lerr != nil {
			m.warnf("sessions: files of the tool whose mask waits for another session could not be listed for the backup",
				"run_ref", lr.runRef, "files", failed, "reason", lerr.Error())
		}
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	// Overwriting file bytes in place with '*' mutates stored tool files. Ask the legal
	// holds under the store's disposition barrier first: while a hold covers this session
	// (or any run whose mask it inherited), its tool files stay untouched on disk and stay
	// listed as unproven so backups mask them on read without altering the held originals.
	err := m.underLegalHolds(ctx, lr.tenant, "tool-files-mask", func(ctx context.Context) error {
		for _, rref := range append([]string{lr.runRef}, handedFrom...) {
			if rref == "" {
				continue
			}
			if herr := m.guardRunOrSessionHold(ctx, lr.tenant, rref, "the tool's files",
				"this session is under a legal hold; its tool files cannot be masked in place until the hold is released"); herr != nil {
				var held []error
				for _, path := range tf.paths() {
					held = append(held, &unprovenMask{path: path, reason: herr})
				}
				return errors.Join(held...)
			}
		}
		holdWindow("tool-files-mask", "destroy")
		_, merr := maskToolFiles(ctx, tf, needles)
		return merr
	})
	if err != nil && len(unprovenMasks(err)) == 0 {
		var held []error
		for _, path := range tf.paths() {
			held = append(held, &unprovenMask{path: path, reason: err})
		}
		if len(held) > 0 {
			err = errors.Join(held...)
		}
	}
	if err == nil && tf.lost != "" {
		// Values an earlier launch kept could not be opened: its files cannot be proven.
		var lost []error
		for _, path := range tf.paths() {
			lost = append(lost, &unprovenMask{path: path, reason: errors.New(tf.lost)})
		}
		err = errors.Join(lost...)
	}
	if err == nil {
		m.endRunAccount(tf.manifest, lr.runRef)
		// The runs whose mask this one carried are masked now: their accounts and what they
		// listed end.
		for _, run := range handedFrom {
			m.endRunAccount(m.runAccountPath(run), run)
		}
		for _, p := range manifests {
			if p != tf.manifest {
				_ = os.Remove(p)
			}
		}
		return
	}
	m.warnf("sessions: the tool's own files could not all be masked of the values the session was given; they are listed as unproven, and the session keeps those values sealed for a later mask",
		"run_ref", lr.runRef, "reason", strings.SplitN(err.Error(), "\n", 2)[0])
	// What an earlier launch of the run listed and this mask proved goes; what it could not prove
	// is listed again.
	if cerr := clearUnprovenRun(m.engineDataDir(), lr.runRef); cerr != nil {
		m.warnf("sessions: the listed files of the session could not be cleared before they were listed again", "run_ref", lr.runRef, "reason", cerr.Error())
	}
	if failed, lerr := noteUnprovenMasks(m.engineDataDir(), lr.runRef, err, time.Now()); lerr != nil {
		m.warnf("sessions: files of the tool whose mask is unproven could not be listed",
			"run_ref", lr.runRef, "files", failed, "reason", lerr.Error())
	}
}

// endRunAccount ends a run's account, and the values it kept sealed with it, once its mask is
// complete and proven: what it listed ends too.
func (m *Module) endRunAccount(manifest, run string) {
	if manifest != "" {
		if err := os.Remove(manifest); err != nil && !errors.Is(err, fs.ErrNotExist) {
			m.warnf("sessions: the account of a session whose mask is complete could not be removed", "run_ref", run, "reason", err.Error())
			return
		}
	}
	if err := clearUnprovenRun(m.engineDataDir(), run); err != nil {
		m.warnf("sessions: the listed files of a session whose mask is complete could not be cleared", "run_ref", run, "reason", err.Error())
	}
}

// finishRunToolFiles marks lr's tool-file masking finished and retries any profile home
// retirements that were deferred while live sessions held those homes.
func (m *Module) finishRunToolFiles(lr *liveRun) {
	if m.rt == nil {
		return
	}
	m.rt.retireMu.Lock()
	lr.mu.Lock()
	lr.toolFilesDone = true
	lr.mu.Unlock()
	var retry []ProviderProfile
	for _, prof := range m.rt.deferredRetirements {
		retry = append(retry, prof)
	}
	m.rt.retireMu.Unlock()
	for _, prof := range retry {
		m.retirePersonsHomes(context.Background(), prof.Tenant, prof)
	}
}

// liveSharingHome is another session that still runs, has not ended, and was given a home lr was
// given (the same person's sessions on one profile share it), or nil.
func (m *Module) liveSharingHome(lr *liveRun) *liveRun {
	m.rt.mu.Lock()
	others := make([]*liveRun, 0, len(m.rt.live))
	for _, other := range m.rt.live {
		if other != lr {
			others = append(others, other)
		}
	}
	m.rt.mu.Unlock()
	lr.mu.Lock()
	homes := slices.Clone(lr.toolFiles.homes)
	lr.mu.Unlock()
	for _, other := range others {
		other.mu.Lock()
		shares := !other.finalized && slices.ContainsFunc(other.toolFiles.homes, func(h string) bool {
			return slices.ContainsFunc(homes, func(mine string) bool { return h == mine || liesIn(h, mine) || liesIn(mine, h) })
		})
		other.mu.Unlock()
		if shares {
			return other
		}
	}
	return nil
}

// inheritMask hands lr the mask of a session that ended in a home lr still runs in: its values,
// its folders and files, its start, and its manifest paths, so lr's own end masks what that
// session's tool wrote since it started and removes the manifests only once masking completes.
// It reports false when lr has ended meanwhile (its own mask is under way, and the caller masks
// itself).
func (lr *liveRun) inheritMask(tf toolFiles, needles [][]byte, runs []string, manifests []string) bool {
	lr.mu.Lock()
	defer lr.mu.Unlock()
	if lr.finalized {
		return false
	}
	lr.inheritedNeedles = append(lr.inheritedNeedles, needles...)
	lr.inheritedRuns = append(lr.inheritedRuns, runs...)
	for _, p := range manifests {
		if p != "" && !slices.Contains(lr.inheritedManifests, p) {
			lr.inheritedManifests = append(lr.inheritedManifests, p)
		}
	}
	if tf.since.Before(lr.toolFiles.since) || lr.toolFiles.since.IsZero() {
		lr.toolFiles.since = tf.since
	}
	lr.toolFiles.roots = outermostFolders(append(lr.toolFiles.roots, tf.roots...))
	lr.toolFiles.xdg = outermostFolders(append(lr.toolFiles.xdg, tf.xdg...))
	for _, f := range tf.files {
		if !slices.Contains(lr.toolFiles.files, f) {
			lr.toolFiles.files = append(lr.toolFiles.files, f)
		}
	}
	for _, h := range tf.homes {
		if !slices.Contains(lr.toolFiles.homes, h) {
			lr.toolFiles.homes = append(lr.toolFiles.homes, h)
		}
	}
	return true
}
