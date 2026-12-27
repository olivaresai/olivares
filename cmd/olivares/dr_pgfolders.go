// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/olivaresai/olivares/modules/sessions"
)

// drPGFoldersMaxBytes bounds what pg_restore may print for the one registry table:
// about a hundred thousand folders, far past any registry, and still a bound.
const drPGFoldersMaxBytes = 64 << 20

// pgFoldersReadLimit is how long pg_restore may take to find the registry in a dump
// of size bytes. A dump pg_dump wrote to a file records where each table's data
// starts, and pg_restore seeks there at once. A dump written through a pipe (a
// --snapshot-file made by `pg_dump ... | ...`) records no data offsets, so pg_restore
// reads through the archive's data blocks until it reaches the table. The limit
// allows that whole pass at 25 MiB/s, the slow end of a spinning disk or network
// storage, plus two minutes: 2 minutes for an empty dump, about 70 for 100 GiB. The
// engine's own reader (drNoPGRestore) always makes that whole pass.
func pgFoldersReadLimit(size int64) time.Duration {
	return 2*time.Minute + time.Duration(size/(25<<20))*time.Second
}

// pgDumpFolders reads the registered folders from the custom-format dump a
// PostgreSQL bundle carries, as registeredFolders reads them from a SQLite
// snapshot: the folders are those of the very store the bundle restores. pg_restore
// prints the rows of the registry table as COPY text; nothing connects to a
// database, and no DSN is involved. With drNoPGRestore the engine reads those rows
// from the dump itself, and refuses a dump that is not whole.
//
// A dump without the table (the sessions module never ran) has no folders. Any
// other answer that cannot be read refuses the backup: a backup that cannot say
// which folders it must carry must not report itself complete.
func pgDumpFolders(ctx context.Context, pgRestore, dump string) ([]sessions.BackupFolder, error) {
	if pgRestore == "" {
		pgRestore = "pg_restore"
	}
	var size int64
	if info, err := os.Stat(dump); err == nil {
		size = info.Size()
	}
	limit := pgFoldersReadLimit(size)
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	started := time.Now()
	out := &drBoundedBuffer{limit: drPGFoldersMaxBytes}
	if err := printPGFolders(ctx, pgRestore, dump, out); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			why := "A dump written through a pipe has no data offsets, so all of it is read to find the table: write the dump with pg_dump --file, or back up from faster storage"
			if pgRestore == drNoPGRestore {
				why = "Without pg_restore the server reads all of the dump, to see that it is whole: back up from faster storage"
			}
			return nil, fmt.Errorf("the backup did not finish reading the folder registry from the %d-byte PostgreSQL dump before its deadline "+
				"(it ran %s; the limit is %s, one pass over the dump at 25 MiB/s plus two minutes). %s",
				size, time.Since(started).Round(time.Second), limit, why)
		}
		return nil, err
	}
	folders, err := parsePGCopyFolders(&out.buffer)
	if err != nil {
		return nil, fmt.Errorf("read the registered folders from the PostgreSQL dump: %w", err)
	}
	return folders, nil
}

// printPGFolders writes the folder registry of the dump as pg_restore prints it.
func printPGFolders(ctx context.Context, pgRestore, dump string, out io.Writer) error {
	if pgRestore == drNoPGRestore {
		archive, err := openPGArchive(ctx, dump)
		if err == nil {
			defer archive.close()
			err = archive.printTable("public", sessions.BackupFolderTable, out)
		}
		if err != nil {
			return fmt.Errorf("read the registered folders from the PostgreSQL dump: %w", err)
		}
		return nil
	}
	// pg_restore reads the dump on its standard input, the file opened here (a regular file, so it still seeks to the
	// table's data): under SELinux it runs in a domain of its own (runPgClient), which opens no file of the backups.
	archive, err := os.Open(dump)
	if err != nil {
		return fmt.Errorf("open the PostgreSQL dump to read its folder registry: %w", err)
	}
	defer func() { _ = archive.Close() }()
	cmd := exec.CommandContext(ctx, pgRestore, "--data-only", "--schema=public", "--table="+sessions.BackupFolderTable, "--file=-") // #nosec G204 -- operator-selected native client; fixed arguments, no shell or DSN
	cmd.WaitDelay = time.Second
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	errOut := &drBoundedBuffer{limit: 4 << 10}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = archive, out, errOut
	if err := runPgClient(cmd); err != nil {
		detail := strings.TrimSpace(strings.SplitN(errOut.buffer.String(), "\n", 2)[0])
		if detail != "" {
			detail = ": " + detail
		}
		return fmt.Errorf("read the registered folders from the PostgreSQL dump with %s: %w%s", pgRestore, err, detail)
	}
	return nil
}

// drBoundedBuffer keeps what a child writes, up to limit bytes, and fails the write
// past it, which ends the child with an error instead of filling memory.
type drBoundedBuffer struct {
	buffer bytes.Buffer
	limit  int
}

func (b *drBoundedBuffer) Write(p []byte) (int, error) {
	if b.buffer.Len()+len(p) > b.limit {
		return 0, fmt.Errorf("output exceeds %d bytes", b.limit)
	}
	return b.buffer.Write(p)
}

// parsePGCopyFolders reads the folder registry from the script pg_restore prints
// for the registry table: one COPY block in the text format, its columns named in
// the header. The backup column is optional, as it is in a SQLite store written by
// an older binary.
func parsePGCopyFolders(r io.Reader) ([]sessions.BackupFolder, error) {
	br := bufio.NewReader(r)
	var (
		out      []sessions.BackupFolder
		encoding string
		found    bool
	)
	for {
		line, err := br.ReadString('\n')
		if err != nil && err != io.EOF {
			return nil, err
		}
		if line == "" && err == io.EOF {
			break
		}
		line = strings.TrimSuffix(line, "\n")
		if v, ok := strings.CutPrefix(line, "SET client_encoding = '"); ok {
			encoding = strings.TrimSuffix(v, "';")
		}
		if strings.HasPrefix(line, "INSERT INTO ") {
			return nil, errors.New("the dump holds the folder registry as INSERT statements; take it with pg_dump's default COPY data (no --inserts)")
		}
		columns, ok := pgCopyOf(line, "public", sessions.BackupFolderTable)
		if !ok {
			if strings.HasPrefix(line, "COPY ") { // not passed over: these rows may be the folders
				return nil, fmt.Errorf("the dump names the folder registry in a way that this version does not read: %q", line)
			}
			if err == io.EOF {
				break
			}
			continue
		}
		if found {
			return nil, errors.New("the dump holds the folder registry twice")
		}
		found = true
		cols, ok := pgCopyColumns(columns)
		if !ok {
			return nil, fmt.Errorf("unreadable COPY header %q", line)
		}
		ref, root, backup := -1, -1, -1
		for i, c := range cols {
			switch c {
			case sessions.BackupFolderRefColumn:
				ref = i
			case sessions.BackupFolderRootColumn:
				root = i
			case sessions.BackupFolderBackupColumn:
				backup = i
			}
		}
		if ref < 0 || root < 0 {
			return nil, fmt.Errorf("the folder registry in the dump has no %s or %s column", sessions.BackupFolderRefColumn, sessions.BackupFolderRootColumn)
		}
		rows, err := readPGCopyRows(br, len(cols))
		if err != nil {
			return nil, err
		}
		// SQL_ASCII converts nothing: the dump holds the bytes the engine wrote, which
		// are UTF8. Any other encoding would need converting before a path is the path
		// on disk, and a registry with no row has no path to convert.
		if len(rows) > 0 && encoding != "UTF8" && encoding != "SQL_ASCII" {
			return nil, fmt.Errorf("the dump is in encoding %q and registers %d folders; a backup reads folder paths in UTF8 or SQL_ASCII: take the dump with PGCLIENTENCODING=UTF8", encoding, len(rows))
		}
		for _, row := range rows {
			if row[ref] == nil || row[root] == nil {
				return nil, errors.New("a registered folder in the dump has no reference or path")
			}
			var b sql.NullBool
			if backup >= 0 && row[backup] != nil {
				v, err := pgCopyBool(*row[backup])
				if err != nil {
					return nil, err
				}
				b = sql.NullBool{Bool: v, Valid: true}
			}
			out = append(out, sessions.BackupFolderFrom(*row[ref], *row[root], b))
		}
	}
	return out, nil
}

// pgCopyOf returns what follows "COPY schema.table (" in that table's statement. pg_dump --quote-all-identifiers
// writes the two names in quotes.
func pgCopyOf(statement, schema, table string) (string, bool) {
	if rest, ok := strings.CutPrefix(statement, "COPY "+schema+"."+table+" ("); ok {
		return rest, true
	}
	return strings.CutPrefix(statement, `COPY "`+schema+`"."`+table+`" (`)
}

// pgCopyColumns reads "a, b, "c d") FROM stdin;", the rest of a COPY header.
func pgCopyColumns(rest string) ([]string, bool) {
	list, ok := strings.CutSuffix(rest, ") FROM stdin;")
	if !ok || list == "" {
		return nil, false
	}
	var cols []string
	for _, c := range strings.Split(list, ", ") {
		if strings.HasPrefix(c, `"`) {
			if len(c) < 2 || !strings.HasSuffix(c, `"`) {
				return nil, false
			}
			c = strings.ReplaceAll(c[1:len(c)-1], `""`, `"`)
		}
		if c == "" {
			return nil, false
		}
		cols = append(cols, c)
	}
	return cols, true
}

// readPGCopyRows reads COPY text rows up to the end marker. A field is nil for NULL.
func readPGCopyRows(br *bufio.Reader, width int) ([][]*string, error) {
	var rows [][]*string
	for {
		line, err := br.ReadString('\n')
		if err != nil && (err != io.EOF || line == "") {
			return nil, errors.New("the folder registry in the dump ends before its end marker")
		}
		line = strings.TrimSuffix(line, "\n")
		if line == `\.` {
			return rows, nil
		}
		fields := strings.Split(line, "\t")
		if len(fields) != width {
			return nil, fmt.Errorf("a row of the folder registry in the dump has %d fields, want %d", len(fields), width)
		}
		row := make([]*string, width)
		for i, f := range fields {
			if f == `\N` {
				continue
			}
			v, err := pgCopyUnescape(f)
			if err != nil {
				return nil, err
			}
			row[i] = &v
		}
		rows = append(rows, row)
	}
}

// pgCopyUnescape decodes one field of PostgreSQL's COPY text format: backslash
// escapes for the control characters, octal and hexadecimal bytes, and any other
// character taken as itself.
func pgCopyUnescape(f string) (string, error) {
	if !strings.Contains(f, `\`) {
		return f, nil
	}
	var b strings.Builder
	for i := 0; i < len(f); i++ {
		c := f[i]
		if c != '\\' {
			b.WriteByte(c)
			continue
		}
		i++
		if i >= len(f) {
			return "", errors.New("a field of the folder registry in the dump ends in a lone backslash")
		}
		switch c = f[i]; c {
		case 'b':
			b.WriteByte('\b')
		case 'f':
			b.WriteByte('\f')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case 'v':
			b.WriteByte('\v')
		case 'x':
			j := i + 1
			for j < len(f) && j < i+3 && isHexDigit(f[j]) {
				j++
			}
			if j == i+1 {
				b.WriteByte('x')
				continue
			}
			v, _ := strconv.ParseUint(f[i+1:j], 16, 8)
			b.WriteByte(byte(v))
			i = j - 1
		case '0', '1', '2', '3', '4', '5', '6', '7':
			j := i
			for j < len(f) && j < i+3 && f[j] >= '0' && f[j] <= '7' {
				j++
			}
			v, _ := strconv.ParseUint(f[i:j], 8, 16)
			b.WriteByte(byte(v))
			i = j - 1
		default:
			b.WriteByte(c)
		}
	}
	return b.String(), nil
}

func isHexDigit(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// pgCopyBool reads a boolean as COPY prints it ("t" or "f"); an integer column,
// as some stores keep it, reads as SQLite does.
func pgCopyBool(v string) (bool, error) {
	switch v {
	case "t", "true", "1":
		return true, nil
	case "f", "false", "0":
		return false, nil
	}
	return false, fmt.Errorf("the backup value %q of a registered folder in the dump is not a boolean", v)
}
