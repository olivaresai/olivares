// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bufio"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/klauspost/compress/zstd"
)

// pgArchive reads a dump that pg_dump wrote with --format=custom, for a backup on a server that has
// no PostgreSQL programs: the container image has none, and there the dump comes from a PostgreSQL
// image beside it (dr backup --snapshot-file). It gives the two texts that the backup asks
// pg_restore for elsewhere, the list of contents and the rows of one table, so the same checks read
// both. A restore still needs pg_restore.
//
// It also sees that the dump is whole, which pg_restore does not when it prints one table: each entry
// with data must have its data, once and complete, and no other data may follow. For that it also reads
// a finished dump on a server that has pg_restore (classifyPGBackup).
//
// The format is that of pg_backup_archiver.c and pg_backup_custom.c, 1.14 to 1.16, which is what
// pg_dump 15 to 18 write. No count or length of the file is trusted: a text that is kept has a
// limit, one that is not is passed over unread, and what is printed goes to a writer with a limit.
type pgArchive struct {
	ctx         context.Context
	file        *os.File
	r           *bufio.Reader
	minor       byte // of the format 1.x
	offsetSize  int
	compression byte
	entries     int64 // in the table of contents
	err         error // the first one; every read after it gives nothing
}

// The values of pg_backup_archiver.h, pg_backup_custom.c and compress_io.h that are read here.
const (
	pgArchiveCustom = 1 // archCustom

	pgBlockData  = 1 // BLK_DATA
	pgBlockLarge = 3 // BLK_BLOBS

	pgOffsetUnknown = 1 // K_OFFSET_POS_NOT_SET
	pgOffsetSet     = 2 // K_OFFSET_POS_SET
	pgOffsetNoData  = 3 // K_OFFSET_NO_DATA

	pgCompressNone = 0
	pgCompressGzip = 1
	pgCompressLZ4  = 2
	pgCompressZstd = 3

	pgIntSize = 4
	// A kept text is a name, a COPY statement or the encoding; a table has at most 1600 columns.
	pgArchiveTextMax = 1 << 20
)

// pgArchiveEntry is one entry of the table of contents, less the SQL that nothing here reads.
type pgArchiveEntry struct {
	id                    int64
	tableOID, oid         string
	tag, desc             string
	namespace, owner      string
	definition, copyRows  string // only of the entries that printTable asks for
	hasNamespace, hasData bool
	offsetState           byte
	offset                int64
}

func openPGArchive(ctx context.Context, path string) (*pgArchive, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	return &pgArchive{ctx: ctx, file: f, r: bufio.NewReaderSize(f, 64<<10)}, nil
}

func (a *pgArchive) close() { _ = a.file.Close() }

func (a *pgArchive) fail(format string, args ...any) {
	if a.err == nil {
		a.err = fmt.Errorf(format, args...)
	}
}

// ended keeps the error of a read; a file that ends inside something is named as such.
func (a *pgArchive) ended(err error) {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		err = errors.New("the dump ends early: it is cut short or damaged")
	}
	if a.err == nil {
		a.err = err
	}
}

func (a *pgArchive) byte() byte {
	if a.err != nil {
		return 0
	}
	b, err := a.r.ReadByte()
	if err != nil {
		a.ended(err)
		return 0
	}
	return b
}

// int reads what WriteInt wrote: a sign, then the value with its lowest byte first.
func (a *pgArchive) int() int64 {
	sign := a.byte()
	var v int64
	for i := range pgIntSize {
		v |= int64(a.byte()) << (8 * i)
	}
	if sign > 1 {
		a.fail("the dump is damaged: a number has the sign %d", sign)
	}
	if a.err != nil {
		return 0
	}
	if sign == 1 {
		return -v
	}
	return v
}

// length reads the length of a text; a text that is not there has a negative one.
func (a *pgArchive) length() (n int64, there bool) {
	n = a.int()
	if n < 0 || a.err != nil {
		return 0, false
	}
	return n, true
}

// text reads a text that is kept, and whether the dump has it at all.
func (a *pgArchive) text(what string) (string, bool) {
	n, there := a.length()
	if !there {
		return "", false
	}
	if n > pgArchiveTextMax {
		a.fail("the dump is damaged: %s has %d bytes, more than %d", what, n, pgArchiveTextMax)
		return "", false
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(a.r, b); err != nil {
		a.ended(err)
		return "", false
	}
	s := string(b)
	if strings.IndexByte(s, 0) >= 0 { // PostgreSQL's own programs would read up to it, and see another name
		a.fail("the dump is damaged: %s holds a zero byte", what)
		return "", false
	}
	return s, true
}

func (a *pgArchive) skip(n int64) {
	for n > 0 && a.err == nil {
		if a.err = a.ctx.Err(); a.err != nil {
			return
		}
		step := min(n, 64<<20)
		if _, err := a.r.Discard(int(step)); err != nil {
			a.ended(err)
		}
		n -= step
	}
}

func (a *pgArchive) skipText() {
	if n, there := a.length(); there {
		a.skip(n)
	}
}

// contents reads the dump from its beginning up to its data: the head as pg_restore --list prints
// it, and each entry of the table of contents. wants says of an entry whether its definition and
// its COPY statement are kept.
func (a *pgArchive) contents(head io.Writer, wants func(desc, tag string) bool, each func(*pgArchiveEntry) error) error {
	magic := make([]byte, 5)
	if _, err := io.ReadFull(a.r, magic); err != nil {
		a.ended(err)
		return a.err
	}
	if string(magic) != "PGDMP" {
		return errors.New("the file is not a dump of pg_dump --format=custom")
	}
	major, minor, _ := a.byte(), a.byte(), a.byte()
	intSize, offsetSize, format := a.byte(), a.byte(), a.byte()
	if a.err != nil {
		return a.err
	}
	if major != 1 || minor < 14 || minor > 16 {
		return fmt.Errorf("the dump has the archive format %d.%d, and this server reads 1.14 to 1.16: take the dump with pg_dump 15 to 18", major, minor)
	}
	if intSize != pgIntSize || offsetSize != 4 && offsetSize != 8 || format != pgArchiveCustom {
		return fmt.Errorf("the dump is damaged or not of pg_dump --format=custom (integers of %d bytes, offsets of %d, format %d)", intSize, offsetSize, format)
	}
	a.minor, a.offsetSize = minor, int(offsetSize)
	if minor >= 15 {
		a.compression = a.byte()
	} else if a.int() != 0 { // a level of gzip, the only method before PostgreSQL 16
		a.compression = pgCompressGzip
	}
	for range 7 { // when it was made
		a.int()
	}
	a.skipText() // the name of the database
	a.skipText() // the version of the server
	client, _ := a.text("the version of pg_dump")
	count := a.int()
	if a.err != nil {
		return a.err
	}
	if count < 0 {
		return fmt.Errorf("the dump is damaged: its table of contents has %d entries", count)
	}
	a.entries = count
	if _, err := fmt.Fprintf(head, ";     Format: CUSTOM\n;     Dumped by pg_dump version: %s\n", pgSanitized(client)); err != nil {
		return err
	}
	for range count {
		e := a.entry(wants)
		if a.err != nil {
			return a.err
		}
		if err := each(e); err != nil {
			return err
		}
	}
	return nil
}

func (a *pgArchive) entry(wants func(desc, tag string) bool) *pgArchiveEntry {
	if a.err == nil {
		a.err = a.ctx.Err()
	}
	e := &pgArchiveEntry{id: a.int()}
	if a.err == nil && e.id <= 0 {
		a.fail("the dump is damaged: an entry of its table of contents has the number %d", e.id)
	}
	e.hasData = a.int() != 0
	e.tableOID, e.oid = a.objectNumber(), a.objectNumber()
	e.tag, _ = a.text("a name")
	e.desc, _ = a.text("a kind of object")
	a.int() // the section
	if a.err == nil && wants(e.desc, e.tag) {
		e.definition, _ = a.text("a definition")
		a.skipText() // how to drop it
		e.copyRows, _ = a.text("a COPY statement")
	} else {
		a.skipText()
		a.skipText()
		a.skipText()
	}
	e.namespace, e.hasNamespace = a.text("a schema name")
	a.skipText() // the tablespace
	a.skipText() // the table access method
	if a.minor >= 16 {
		a.int() // the kind of relation
	}
	e.owner, _ = a.text("an owner")
	a.skipText() // whether it has OIDs, which no supported version writes
	for a.err == nil {
		if a.err = a.ctx.Err(); a.err != nil {
			break
		}
		n, there := a.length() // one dependency; a text that is not there ends the list
		if !there {
			break
		}
		a.skip(n)
	}
	e.offsetState = a.byte()
	for i := range a.offsetSize {
		b := a.byte()
		if i < 8 {
			e.offset |= int64(b) << (8 * i)
		}
	}
	if a.err == nil && (e.offsetState < pgOffsetUnknown || e.offsetState > pgOffsetNoData || e.offset < 0 || e.hasData == (e.offsetState == pgOffsetNoData)) {
		a.fail("the dump is damaged: an entry of its table of contents has no valid place of its data")
	}
	return e
}

// objectNumber reads a number that the dump holds as a text. Anything else in it could pass for other
// fields of the entry's line in the list.
func (a *pgArchive) objectNumber() string {
	n, _ := a.text("an object number")
	if a.err == nil && (n == "" || strings.Trim(n, "0123456789") != "") {
		a.fail("the dump is damaged: an object number in its table of contents is not a number")
	}
	return n
}

func keepNoSQL(string, string) bool { return false }

// list prints the table of contents as pg_restore --list does. It also names the entries that
// pg_restore leaves out of its list: those of the database itself, its encoding and its settings.
func (a *pgArchive) list(out io.Writer) error {
	return a.contents(out, keepNoSQL, func(e *pgArchiveEntry) error {
		namespace := "-"
		if e.hasNamespace {
			namespace = pgSanitized(e.namespace)
		}
		_, err := fmt.Fprintf(out, "%d; %s %s %s %s %s %s\n", e.id, pgSanitized(e.tableOID), pgSanitized(e.oid), pgSanitized(e.desc), namespace, pgSanitized(e.tag), pgSanitized(e.owner))
		return err
	})
}

// pgSanitized is sanitize_line of pg_dump: a name cannot begin another line of the list.
func pgSanitized(s string) string {
	return strings.NewReplacer("\n", " ", "\r", " ").Replace(s)
}

// pgArchiveData is where the data of one entry must be.
type pgArchiveData struct {
	large  bool  // the data of large objects
	offset int64 // -1 when the dump does not say, as one that went through a pipe
}

// printTable prints what pg_restore --data-only prints of one table, as far as its reader needs it:
// the encoding, the COPY statement and the rows. A dump without that table prints no rows. The dump is
// read to its end, and one that is not whole is refused, with or without the table. To io.Discard it only
// checks that, and unpacks nothing, so the dump may have any compression.
func (a *pgArchive) printTable(schema, table string, out io.Writer) error {
	var rows *pgArchiveEntry
	hasTable := false
	missing := map[int64]pgArchiveData{} // of each entry whose data was not read yet
	wants := func(desc, tag string) bool { return desc == "ENCODING" || desc == "TABLE DATA" && tag == table }
	err := a.contents(io.Discard, wants, func(e *pgArchiveEntry) error {
		if e.hasData {
			if _, twice := missing[e.id]; twice {
				return fmt.Errorf("the dump is damaged: its table of contents has the entry %d twice", e.id)
			}
			data := pgArchiveData{large: e.desc == "BLOBS", offset: -1}
			if e.offsetState == pgOffsetSet {
				data.offset = e.offset
			}
			missing[e.id] = data
		}
		switch {
		case e.desc == "ENCODING":
			_, err := io.WriteString(out, e.definition+"\n") // so that no damage joins the COPY statement to this line
			return err
		case e.tag != table || e.namespace != schema:
		case e.desc == "TABLE":
			hasTable = true
		case e.desc == "TABLE DATA":
			if rows != nil {
				return fmt.Errorf("the dump is damaged: it holds the rows of %s.%s more than once", schema, table)
			}
			rows = e
		}
		return nil
	})
	if err != nil {
		return err
	}
	if rows == nil && hasTable || rows != nil && !rows.hasData {
		return fmt.Errorf("the dump has the table %s.%s without its rows: it is damaged, or was taken without them (--schema-only, --exclude-table-data)", schema, table)
	}
	if rows != nil && rows.copyRows != "" {
		if _, ok := pgCopyOf(rows.copyRows, schema, table); !ok {
			return fmt.Errorf("the dump is damaged: the rows of %s.%s have the COPY statement of something else", schema, table)
		}
	}
	return a.data(missing, func(id int64) error {
		if rows == nil || id != rows.id || out == io.Discard {
			a.skipRows()
			return a.err
		}
		if _, err := io.WriteString(out, rows.copyRows); err != nil {
			return err
		}
		return a.rows(out)
	})
}

// data reads the dump from the end of its table of contents to the end of the file. Every entry in
// missing must have its data there, whole and in its place, and nothing else may be there but a second
// table of contents. table reads the rows of one entry.
func (a *pgArchive) data(missing map[int64]pgArchiveData, table func(id int64) error) error {
	for {
		at, err := a.position()
		if err != nil {
			return err
		}
		kind, err := a.r.ReadByte()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if len(missing) == 0 {
			return a.secondContents(kind)
		}
		id := a.int()
		if a.err != nil {
			return a.err
		}
		want, there := missing[id]
		if !there || kind != pgBlockData && kind != pgBlockLarge || want.large != (kind == pgBlockLarge) || want.offset >= 0 && want.offset != at {
			return fmt.Errorf("the dump is damaged: at byte %d it has a block of the kind %d for the entry %d, which its table of contents does not have there", at, kind, id)
		}
		delete(missing, id)
		if !want.large {
			if err := table(id); err != nil {
				return err
			}
			continue
		}
		for a.err == nil && a.int() != 0 { // the large objects, each with its number
			a.skipRows()
		}
		if a.err != nil {
			return a.err
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("the dump ends early: it is cut short or damaged, and has no data of %d entries of its table of contents", len(missing))
	}
	return nil
}

// secondContents reads what may follow the data. When pg_dump has written all of it, it goes back and
// writes the table of contents again, now with the place of each entry's data. But from PostgreSQL 16 on
// it opens its standard output for appending, so when that is a file (pg_dump > file, runPgDump), the
// second one lands at the end. No program reads it there: it only has to be whole, and the last thing.
func (a *pgArchive) secondContents(first byte) error {
	more := errors.New("the dump goes on after its data: it is damaged, or was added to the end of a file (write each dump to a new file)")
	if first != 0 { // the sign of its number of entries
		return more
	}
	if err := a.r.UnreadByte(); err != nil {
		return err
	}
	again := a.int()
	if a.err == nil && again != a.entries {
		return more
	}
	for n := int64(0); n < again && a.err == nil; n++ {
		a.entry(keepNoSQL)
	}
	if a.err != nil {
		return a.err
	}
	switch _, err := a.r.ReadByte(); {
	case errors.Is(err, io.EOF):
		return nil
	case err != nil:
		return err
	}
	return more
}

// position is the place in the file of the next byte to read.
func (a *pgArchive) position() (int64, error) {
	at, err := a.file.Seek(0, io.SeekCurrent)
	return at - int64(a.r.Buffered()), err
}

func (a *pgArchive) skipRows() {
	for {
		n := a.piece()
		if n == 0 {
			return
		}
		a.skip(n)
	}
}

// piece reads the length of the next piece of a block; the block ends with an empty one.
func (a *pgArchive) piece() int64 {
	if a.err == nil {
		a.err = a.ctx.Err()
	}
	n := a.int()
	if n < 0 {
		a.fail("the dump is damaged: a piece of its data has %d bytes", n)
	}
	if a.err != nil {
		return 0
	}
	return n
}

// rows writes the block where the file is, and leaves the file at its end.
func (a *pgArchive) rows(out io.Writer) error {
	block := &pgBlock{a: a}
	var in io.Reader = block
	switch a.compression {
	case pgCompressNone:
	case pgCompressGzip:
		z, err := zlib.NewReader(in)
		if err != nil {
			return a.damagedRows(err)
		}
		defer func() { _ = z.Close() }()
		in = z
	case pgCompressZstd:
		const window = 128 << 20 // that of pg_dump --compress=zstd:long, the largest one it writes by itself
		z, err := zstd.NewReader(in, zstd.WithDecoderConcurrency(1), zstd.WithDecoderLowmem(true), zstd.WithDecoderMaxMemory(window), zstd.WithDecoderMaxWindow(window))
		if err != nil {
			return a.damagedRows(err)
		}
		defer z.Close()
		in = z
	default:
		name := "method " + strconv.Itoa(int(a.compression))
		if a.compression == pgCompressLZ4 {
			name = "lz4"
		}
		return fmt.Errorf("the dump is compressed with %s, and without pg_restore this server reads gzip, zstd and no compression: "+
			"take it with pg_dump's default compression, or install the PostgreSQL client programs on this server", name)
	}
	// The writer has a limit, so what a small block unpacks to has one too.
	if _, err := io.Copy(out, in); err != nil {
		return a.damagedRows(err)
	}
	_, err := io.Copy(io.Discard, block) // a decompressor stops at the end of its own data
	return err
}

// damagedRows names the cause that the file itself gave before the one of the decompressor.
func (a *pgArchive) damagedRows(err error) error {
	if a.err != nil {
		return a.err
	}
	return fmt.Errorf("read the rows in the dump: %w", err)
}

// pgBlock is the data of one block, its pieces joined.
type pgBlock struct {
	a    *pgArchive
	left int64
	done bool
}

func (b *pgBlock) Read(p []byte) (int, error) {
	if b.done {
		return 0, io.EOF
	}
	if len(p) == 0 {
		return 0, nil
	}
	if b.left == 0 {
		b.left = b.a.piece()
		if b.a.err != nil {
			return 0, b.a.err
		}
		if b.left == 0 {
			b.done = true
			return 0, io.EOF
		}
	}
	n, err := b.a.r.Read(p[:min(int64(len(p)), b.left)])
	b.left -= int64(n)
	if err != nil {
		b.a.ended(err)
		return n, b.a.err
	}
	return n, nil
}
