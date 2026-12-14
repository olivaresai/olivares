// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"archive/zip"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

// A backup masks a tool's file as it streams into the bundle: every form of every value is
// replaced, byte for byte, with a mask byte that no form holds. The bundle carries exactly the
// bytes read, at the file's own length, and no copy of the file is made anywhere. Matches are
// found on the bytes as read, never on masked ones, so a value that another value overlaps is
// masked whole; and since the mask byte is in no form, the masked bytes can hold no form of
// any value: a form found nowhere in what was read cannot appear in what was written.
//
// A compressed file hides what it holds from that scan. One the standard library opens (gzip,
// zlib, bzip2, a zip archive's stored and deflated members) is read decompressed: it is carried
// as it is when no form of any value is in it, and left out, named, when one is, since a value
// inside compressed bytes cannot be masked in place. One it does not open (xz, zstd, lz4, 7z,
// rar, snappy, brotli, a PDF's streams) is left out, named: the backup cannot prove it holds
// no value.

// streamMaskBytes are the bytes a stream mask may use, in the order a backup tries them.
const streamMaskBytes = "*#~^!|"

// streamMaskByte is the first of streamMaskBytes that no needle holds.
func streamMaskByte(needles [][]byte) (byte, bool) {
	for i := 0; i < len(streamMaskBytes); i++ {
		c := streamMaskBytes[i]
		held := false
		for _, n := range needles {
			if bytes.IndexByte(n, c) >= 0 {
				held = true
				break
			}
		}
		if !held {
			return c, true
		}
	}
	return 0, false
}

// each calls fn for every place in w where a needle begins and ends within w.
func (s *needleScan) each(w []byte, fn func(at, length int)) {
	for _, i := range s.short {
		n := s.needles[i]
		for at := 0; at <= len(w)-len(n); {
			j := bytes.Index(w[at:], n)
			if j < 0 {
				break
			}
			fn(at+j, len(n))
			at += j + 1
		}
	}
	for at := 0; at+8 <= len(w); at++ {
		k := uint16(w[at]) | uint16(w[at+1])<<8
		if s.two[k>>3]&(1<<(k&7)) == 0 {
			continue
		}
		for _, i := range s.eight[binary.LittleEndian.Uint64(w[at:])] {
			if bytes.HasPrefix(w[at:], s.needles[i]) {
				fn(at, len(s.needles[i]))
			}
		}
	}
}

// maskStream writes up to size bytes of r, read once at offsets from its start, to w with every
// place a needle of s fills replaced byte for byte with mask, and returns how many bytes it
// wrote and how many of them it masked. It reads windows of scanChunk bytes and carries the
// longest needle less one byte of each into the next, with the marks already made on them, so a
// needle split across two reads is found whole, on the bytes as read, and masked whole. A file
// that ends before size bytes (it shrank while it was read) ends the stream there: written is
// then less than size, and the caller says so.
func (s *needleScan) maskStream(w io.Writer, r io.ReaderAt, size int64, mask byte) (written, masked int64, err error) {
	if size <= 0 {
		return 0, 0, nil
	}
	keep := max(s.longest-1, min(s.longest*7, scanChunk))
	buf := make([]byte, scanChunk+keep)
	hide := make([]bool, len(buf))
	out := make([]byte, len(buf))
	carry := 0
	for off := int64(0); ; {
		want := int(min(int64(scanChunk), size-off))
		got, rerr := r.ReadAt(buf[carry:carry+want], off)
		if got < want && rerr != nil && !errors.Is(rerr, io.EOF) {
			return written, masked, fmt.Errorf("read at %d: %w", off, rerr)
		}
		off += int64(got)
		total := carry + got
		last := off >= size || got < want
		s.each(buf[:total], func(at, length int) {
			for i := at; i < at+length; i++ {
				hide[i] = true
			}
		})
		jsonEscapeHits(buf[:total], total, s, func(at int, orig []byte) {
			for i := at; i < at+len(orig); i++ {
				hide[i] = true
			}
		})
		emit := total
		if !last {
			emit = max(total-keep, 0)
		}
		for i := 0; i < emit; i++ {
			if hide[i] {
				out[i] = mask
				masked++
			} else {
				out[i] = buf[i]
			}
		}
		if _, err := w.Write(out[:emit]); err != nil {
			return written, masked, err
		}
		written += int64(emit)
		if last {
			return written, masked, nil
		}
		carry = copy(buf, buf[emit:total])
		copy(hide, hide[emit:total])
		clear(hide[carry:])
	}
}

// foundInStream reports whether r holds any needle of s, reading at most limit bytes; reading
// more is errDecompressedTooLarge.
func (s *needleScan) foundInStream(r io.Reader, limit int64) (bool, error) {
	keep := max(s.longest-1, min(s.longest*7, scanChunk))
	buf := make([]byte, scanChunk+keep)
	carry := 0
	var read int64
	for {
		got, err := io.ReadFull(r, buf[carry:carry+scanChunk])
		read += int64(got)
		if read > limit {
			return false, errDecompressedTooLarge
		}
		total := carry + got
		found := false
		s.each(buf[:total], func(int, int) { found = true })
		if !found {
			jsonEscapeHits(buf[:total], total, s, func(int, []byte) { found = true })
		}
		if found {
			return true, nil
		}
		switch {
		case errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF):
			return false, nil
		case err != nil:
			return false, err
		}
		carry = copy(buf, buf[max(total-keep, 0):total])
	}
}

// errDecompressedTooLarge is a compressed file whose content runs past what a backup reads of it.
var errDecompressedTooLarge = errors.New("the decompressed content is larger than a backup reads")

// errDecompressBudgetSpent is a compressed file a backup no longer reads: its budget for reading
// compressed files decompressed is spent on others.
var errDecompressBudgetSpent = errors.New("the backup's budget for reading compressed files is spent")

// One backup's budget for reading compressed files decompressed, over every file it packs: a home
// full of small archives that each decompress to their limit cannot stall it. What it reads
// decompressed, and the time it spends decompressing, are charged as it reads.
const (
	backupDecompressedLimit = 16 << 30
	backupDecompressTime    = 10 * time.Minute
)

type decompressBudget struct {
	mu    sync.Mutex
	bytes int64
	time  time.Duration
}

// charge takes n bytes read in d from the budget, and says when it is spent.
func (b *decompressBudget) charge(n int64, d time.Duration) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.bytes -= n
	b.time -= d
	if b.bytes < 0 || b.time < 0 {
		return errDecompressBudgetSpent
	}
	return nil
}

// budgetReader is r, decompressed content, charged to b as it is read.
type budgetReader struct {
	r io.Reader
	b *decompressBudget
}

func (br budgetReader) Read(p []byte) (int, error) {
	if err := br.b.charge(0, 0); err != nil {
		return 0, err
	}
	start := time.Now()
	n, err := br.r.Read(p)
	if cerr := br.b.charge(int64(n), time.Since(start)); cerr != nil {
		return n, cerr
	}
	return n, err
}

// decompressedScanLimit is how much a backup reads of one compressed file's content, against a
// file that decompresses without end; nestedMemberLimit is how much of an archive inside an
// archive it holds in memory to look inside that too.
const (
	decompressedScanLimit = 4 << 30
	nestedMemberLimit     = 256 << 20
)

// compressedKind is what a backup can see of a file's content.
type compressedKind int

const (
	plainContent      compressedKind = iota // scanned and masked as it streams
	readableContent                         // compressed in a form the standard library opens: scanned decompressed
	unreadableContent                       // compressed in a form it does not open: left out
)

// compressedAs names the compression a file's first bytes declare, and what a backup can see of it.
func compressedAs(head []byte) (string, compressedKind) {
	has := func(magic string) bool { return bytes.HasPrefix(head, []byte(magic)) }
	switch {
	case has("\x1f\x8b"):
		return "gzip", readableContent
	case has("BZh") && len(head) > 3 && head[3] >= '1' && head[3] <= '9':
		return "bzip2", readableContent
	case has("PK\x03\x04"), has("PK\x05\x06"), has("PK\x07\x08"):
		return "zip", readableContent
	case len(head) >= 2 && head[0]&0x0f == 8 && head[0]>>4 <= 7 && (uint16(head[0])<<8|uint16(head[1]))%31 == 0:
		return "zlib", readableContent
	case has("\xfd7zXZ\x00"):
		return "xz", unreadableContent
	case has("\x28\xb5\x2f\xfd"):
		return "zstd", unreadableContent
	case has("\x04\x22\x4d\x18"):
		return "lz4", unreadableContent
	case has("7z\xbc\xaf\x27\x1c"):
		return "7z", unreadableContent
	case has("Rar!\x1a\x07"):
		return "rar", unreadableContent
	case has("\xff\x06\x00\x00sNaPpY"):
		return "snappy", unreadableContent
	case has("%PDF-"):
		return "PDF", unreadableContent
	case has("PACK\x00\x00\x00"):
		return "a Git pack", unreadableContent
	}
	return "", plainContent
}

// compressedHeadLen is how many first bytes compressedAs looks at.
const compressedHeadLen = 16

// compressedHolds reports whether the content of the size-byte file r, compressed as kind
// declares, holds any needle of s; depth bounds an archive inside an archive.
func (s *needleScan) compressedHolds(r io.ReaderAt, size int64, kind string, depth int, b *decompressBudget) (bool, error) {
	if depth > 3 {
		return false, errors.New("archives nested too deep")
	}
	if kind == "zip" {
		zr, err := zip.NewReader(r, size)
		if err != nil {
			return false, err
		}
		for _, f := range zr.File {
			if f.Flags&0x1 != 0 {
				return false, errors.New("an encrypted member")
			}
			if f.Method != zip.Store && f.Method != zip.Deflate {
				return false, fmt.Errorf("a member compressed with method %d", f.Method)
			}
			found, err := s.memberHolds(f, depth, b)
			if found || err != nil {
				return found, err
			}
		}
		return false, nil
	}
	var dec io.Reader
	sec := io.NewSectionReader(r, 0, size)
	switch kind {
	case "gzip":
		gz, err := gzip.NewReader(sec)
		if err != nil {
			return false, err
		}
		defer gz.Close()
		dec = gz
	case "zlib":
		zl, err := zlib.NewReader(sec)
		if err != nil {
			return false, err
		}
		defer zl.Close()
		dec = zl
	case "bzip2":
		dec = bzip2.NewReader(sec)
	default:
		return false, fmt.Errorf("%s is not read decompressed", kind)
	}
	return s.foundInStream(budgetReader{dec, b}, decompressedScanLimit)
}

// memberHolds reports whether a zip member holds any needle, decompressed, and inside it when
// it is itself compressed.
func (s *needleScan) memberHolds(f *zip.File, depth int, b *decompressBudget) (bool, error) {
	opened, err := f.Open()
	if err != nil {
		return false, err
	}
	defer opened.Close()
	rc := budgetReader{opened, b}
	head := make([]byte, compressedHeadLen)
	n, err := io.ReadFull(rc, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return false, err
	}
	head = head[:n]
	kind, what := compressedAs(head)
	switch what {
	case unreadableContent:
		return false, fmt.Errorf("a member compressed as %s", kind)
	case readableContent:
		// Read the member whole (bounded) to look inside it at offsets.
		body, err := io.ReadAll(io.LimitReader(io.MultiReader(bytes.NewReader(head), rc), nestedMemberLimit+1))
		if err != nil {
			return false, err
		}
		if int64(len(body)) > nestedMemberLimit {
			return false, errDecompressedTooLarge
		}
		if found, err := s.foundInStream(bytes.NewReader(body), nestedMemberLimit); found || err != nil {
			return found, err
		}
		return s.compressedHolds(bytes.NewReader(body), int64(len(body)), kind, depth+1, b)
	}
	return s.foundInStream(io.MultiReader(bytes.NewReader(head), rc), decompressedScanLimit)
}
