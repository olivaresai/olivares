// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"archive/zip"
	"bufio"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"compress/zlib"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"syscall"
	"time"
	"unicode/utf8"
)

// A file of a tool the mask cannot read as text.
//
// A needle is looked for in a file's bytes; a value a tool wrote compressed, or into a format of
// its own, is not in them as it is. So every file of the tool changed since the launch is first
// looked at by its head: a file compressed as gzip or zlib is decompressed, masked and written back
// in its format (a log rotated and compressed while the session ran); one compressed as bzip2 or
// zip is read decompressed, and a zip that holds a value is written back too (bzip2 cannot be
// written here); a Git object or pack is read decompressed and never written (its name is the hash
// of its bytes, so a masked object would break the repository: a tool that keeps a repository of
// the session's files, as OpenCode's snapshots do, keeps what the session wrote in it), and nor is
// the index, pack index or graph a Git repository keeps beside them (each ends in a checksum of its
// bytes); everything is bounded in size. What cannot be read that way (a file compressed as xz,
// zstd or another the product cannot open, a database other than SQLite, any other binary) is left
// as it is and listed as unproven with its reason (unprovenMask), and so is what holds a value and
// cannot be written back. Each reason names the file's kind, never a value.

// maskDecompressedLimit is the most a file is decompressed to for its mask: a compressed log a
// tool rotated is far smaller; a larger file is listed instead.
const maskDecompressedLimit = 64 << 20

// gitPackLimit is the most a Git pack is read of, decompressed, for its mask.
const gitPackLimit = 512 << 20

// contentHeadLen is how much of a file's head tells its kind.
const contentHeadLen = 8 << 10

var (
	// gitObjectName is a loose object or a pack of a Git repository, as a path under the tool's
	// folder: objects/<2 hex>/<38 or 62 hex>, objects/pack/pack-<hex>.pack.
	gitObjectName = regexp.MustCompile(`(^|/)objects/([0-9a-f]{2}/[0-9a-f]{38}([0-9a-f]{24})?|pack/pack-[0-9a-f]+\.pack)$`)
	// gitChecksummed are the heads of the files Git keeps beside its objects that end in a
	// checksum of their bytes: the index, a pack's index, its reverse index and its bitmap, the
	// commit graph and the multi-pack index.
	gitChecksummed = []string{"DIRC", "\xfftOc", "RIDX", "BITM", "CGPH", "MIDX"}
)

// maskToolContent masks one regular file of a tool's folder, not a SQLite database, changed since
// since, by its kind (above): a text file in place (maskToolFile).
func maskToolContent(ctx context.Context, root *os.Root, name string, since time.Time, needles [][]byte) (int, error) {
	head, err := readToolHead(root, name)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	slashed := path.Clean(filepath.ToSlash(name))
	switch kind, what := compressedAs(head); {
	case gitObjectName.MatchString(slashed):
		return 0, scanGitObject(ctx, root, name, slashed, needles)
	case gitChecksum(head):
		return 0, scanUnwritable(root, name, needles, "a file Git keeps beside a repository's objects, which ends in a checksum of its bytes")
	case what == unreadableContent:
		return 0, fmt.Errorf("a file compressed as %s, which the mask cannot read; it was left as it is", kind)
	case what == readableContent:
		masked, err := maskCompressedFile(ctx, root, name, kind, needles)
		if !errors.Is(err, errNotCompressed) {
			return masked, err
		}
		// Two bytes that only look like a zlib header: the file is read as it is.
	}
	if binaryHead(head) {
		// Not rewritten (errNotRewritten): its own format may check its bytes. Listed whether or
		// not a value is found in its bytes as they are, since a format of its own can hold one
		// in a form no needle names.
		if n, err := scanToolFile(root, name, needles); err != nil || n > 0 {
			return 0, errors.Join(err, errNotRewritten)
		}
		return 0, errors.New("it is not a text file, and the mask cannot read what its own format holds; it was left as it is")
	}
	return maskToolFile(root, name, since, needles)
}

// readToolHead reads the first contentHeadLen bytes of name, never following a link.
func readToolHead(root *os.Root, name string) ([]byte, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	head := make([]byte, contentHeadLen)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, err
	}
	return head[:n], nil
}

// binaryHead reports whether head is not text: it holds a NUL byte, or is not UTF-8 (a character
// cut at its end aside).
func binaryHead(head []byte) bool {
	if bytes.IndexByte(head, 0) >= 0 {
		return true
	}
	for cut := 0; cut < utf8.UTFMax && cut <= len(head); cut++ {
		if utf8.Valid(head[:len(head)-cut]) {
			return false
		}
	}
	return true
}

// gitChecksum reports whether head begins one of the files Git checksums whole (gitChecksummed).
func gitChecksum(head []byte) bool {
	for _, magic := range gitChecksummed {
		if bytes.HasPrefix(head, []byte(magic)) {
			return true
		}
	}
	return false
}

// scanUnwritable reads name as it is and fails, naming what, when it holds a needle: it cannot be
// written without breaking it.
func scanUnwritable(root *os.Root, name string, needles [][]byte, what string) error {
	n, err := scanToolFile(root, name, needles)
	if err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("%s holds a value, and masking it would break it; it was left as it is", what)
	}
	return nil
}

// errNotCompressed is a file whose head only looked compressed.
var errNotCompressed = errors.New("not compressed")

// errMaskDecompressedTooLarge is a file larger, decompressed, than the mask decompresses.
var errMaskDecompressedTooLarge = errors.New("too large")

// readBounded reads r to its end, at most limit bytes.
func readBounded(r io.Reader, limit int64) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		clear(raw)
		return nil, errMaskDecompressedTooLarge
	}
	return raw, nil
}

// maskBytes masks every needle in data in place, longest first, and says how many places.
func maskBytes(data []byte, needles [][]byte) int {
	scan := newNeedleScan(needles)
	var hits []needleHit
	scan.eachNeedle(data, len(data), func(at int, needle []byte) { hits = append(hits, needleHit{at: int64(at), needle: needle}) })
	jsonEscapeHits(data, len(data), scan, func(at int, orig []byte) { hits = append(hits, needleHit{at: int64(at), needle: orig}) })
	slices.SortStableFunc(hits, func(a, b needleHit) int { return len(b.needle) - len(a.needle) })
	masked := 0
	for _, h := range hits {
		at := int(h.at)
		if bytes.HasPrefix(data[at:], h.needle) {
			copy(data[at:], maskOf(h.needle))
			masked++
		}
	}
	return masked
}

// holdsNeedle reports whether data holds a needle.
func holdsNeedle(data []byte, needles [][]byte) bool {
	hit := make([]bool, len(needles))
	scan := newNeedleScan(needles)
	scan.mark(data, len(data), hit)
	if slices.Contains(hit, true) {
		return true
	}
	found := false
	jsonEscapeHits(data, len(data), scan, func(int, []byte) { found = true })
	return found
}

// maskCompressedFile masks a file compressed as kind (gzip, zlib, bzip2 or zip): decompressed,
// bounded, masked, written back in its format through a new file renamed over it, and proven by
// reading it again. errNotCompressed: its bytes are not of kind after all.
func maskCompressedFile(ctx context.Context, root *os.Root, name, kind string, needles [][]byte) (int, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	tooLarge := fmt.Errorf("a file compressed as %s larger than %d MiB decompressed, which the mask does not decompress; it was left as it is", kind, maskDecompressedLimit>>20)
	if kind == "zip" {
		return maskZipFile(ctx, root, name, f, info, needles, tooLarge)
	}
	var (
		plain  []byte
		header gzip.Header
	)
	switch kind {
	case "gzip":
		zr, zerr := gzip.NewReader(bufio.NewReader(f))
		if zerr != nil {
			return 0, fmt.Errorf("a file compressed as gzip that could not be read to mask it; it was left as it is")
		}
		header = zr.Header
		plain, err = readBounded(zr, maskDecompressedLimit)
		if cerr := zr.Close(); err == nil {
			err = cerr
		}
	case "zlib":
		zr, zerr := zlib.NewReader(bufio.NewReader(f))
		if zerr != nil {
			return 0, errNotCompressed
		}
		plain, err = readBounded(zr, maskDecompressedLimit)
		if cerr := zr.Close(); err == nil {
			err = cerr
		}
		if err != nil && !errors.Is(err, errMaskDecompressedTooLarge) {
			return 0, errNotCompressed
		}
	case "bzip2":
		plain, err = readBounded(bzip2.NewReader(bufio.NewReader(f)), maskDecompressedLimit)
	default:
		return 0, fmt.Errorf("a file compressed as %s, which the mask cannot read; it was left as it is", kind)
	}
	switch {
	case errors.Is(err, errMaskDecompressedTooLarge):
		return 0, tooLarge
	case err != nil:
		return 0, fmt.Errorf("a file compressed as %s that could not be read to mask it; it was left as it is", kind)
	}
	defer clear(plain)
	masked := maskBytes(plain, needles)
	if masked == 0 {
		return 0, nil
	}
	if kind == "bzip2" {
		return 0, errors.New("a file compressed as bzip2 holds a value, and bzip2 cannot be written back here; it was left as it is")
	}
	if holdsNeedle(plain, needles) {
		return 0, fmt.Errorf("a file compressed as %s whose mask could not be completed; it was left as it is", kind)
	}
	err = replaceToolFile(ctx, root, name, info, func(w io.Writer) error {
		var zw io.WriteCloser
		if kind == "gzip" {
			gw := gzip.NewWriter(w)
			gw.Header = header
			zw = gw
		} else {
			zw = zlib.NewWriter(w)
		}
		if _, err := zw.Write(plain); err != nil {
			return err
		}
		return zw.Close()
	}, func(r io.Reader) ([]byte, error) {
		if kind == "gzip" {
			zr, err := gzip.NewReader(r)
			if err != nil {
				return nil, err
			}
			plain, err := readBounded(zr, maskDecompressedLimit)
			if cerr := zr.Close(); err == nil {
				err = cerr
			}
			return plain, err
		}
		zr, err := zlib.NewReader(r)
		if err != nil {
			return nil, err
		}
		plain, err := readBounded(zr, maskDecompressedLimit)
		if cerr := zr.Close(); err == nil {
			err = cerr
		}
		return plain, err
	}, needles)
	if err != nil {
		return 0, fmt.Errorf("a file compressed as %s that holds a value could not be written back masked (%s); it was left as it is", kind, errText(err))
	}
	return masked, nil
}

// maskZipFile masks a zip archive: every member read decompressed, bounded; when one holds a
// value, the archive is written again with that member masked and every other copied as it is.
func maskZipFile(ctx context.Context, root *os.Root, name string, f *os.File, info fs.FileInfo, needles [][]byte, tooLarge error) (int, error) {
	zr, err := zip.NewReader(f, info.Size())
	if err != nil {
		return 0, errors.New("a zip archive that could not be read to mask it; it was left as it is")
	}
	masked := map[int][]byte{}
	count := 0
	defer func() {
		for _, b := range masked {
			clear(b)
		}
	}()
	var total int64
	for i, member := range zr.File {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if member.FileInfo().IsDir() {
			continue
		}
		rc, err := member.Open()
		if err != nil {
			return 0, errors.New("a zip archive with a member that could not be read to mask it; it was left as it is")
		}
		plain, err := readBounded(rc, maskDecompressedLimit-total)
		_ = rc.Close()
		if errors.Is(err, errMaskDecompressedTooLarge) {
			return 0, tooLarge
		}
		if err != nil {
			return 0, errors.New("a zip archive with a member that could not be read to mask it; it was left as it is")
		}
		total += int64(len(plain))
		if n := maskBytes(plain, needles); n > 0 {
			masked[i] = plain
			count += n
			continue
		}
		clear(plain)
	}
	if count == 0 {
		return 0, nil
	}
	err = replaceToolFile(ctx, root, name, info, func(w io.Writer) error {
		zw := zip.NewWriter(w)
		if err := zw.SetComment(zr.Comment); err != nil {
			return err
		}
		for i, member := range zr.File {
			plain, ok := masked[i]
			if !ok {
				if err := zw.Copy(member); err != nil {
					return err
				}
				continue
			}
			header := member.FileHeader
			header.CompressedSize64, header.UncompressedSize64, header.CRC32 = 0, 0, 0
			mw, err := zw.CreateHeader(&header)
			if err != nil {
				return err
			}
			if _, err := mw.Write(plain); err != nil {
				return err
			}
		}
		return zw.Close()
	}, func(r io.Reader) ([]byte, error) {
		raw, err := readBounded(r, min(info.Size(), maskDecompressedLimit)+maskDecompressedLimit)
		if err != nil {
			return nil, err
		}
		defer clear(raw)
		again, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			return nil, err
		}
		var (
			all         []byte
			verifyTotal int64
		)
		ok := false
		defer func() {
			if !ok {
				clear(all)
			}
		}()
		for _, member := range again.File {
			if member.FileInfo().IsDir() {
				continue
			}
			rc, err := member.Open()
			if err != nil {
				return nil, err
			}
			plain, err := readBounded(rc, maskDecompressedLimit-verifyTotal)
			_ = rc.Close()
			if err != nil {
				return nil, err
			}
			verifyTotal += int64(len(plain))
			all = append(all, plain...)
			clear(plain)
			all = append(all, 0)
		}
		ok = true
		return all, nil
	}, needles)
	if err != nil {
		return 0, fmt.Errorf("a zip archive that holds a value could not be written back masked (%s); it was left as it is", errText(err))
	}
	return count, nil
}

// replaceToolFile writes name of root again through write, into a new file beside it with name's
// permissions, proves it (read decompresses the new file; no needle may be left), and renames it
// over name; the new file is removed on any failure, so name is either as it was or masked whole.
func replaceToolFile(ctx context.Context, root *os.Root, name string, info fs.FileInfo, write func(io.Writer) error, read func(io.Reader) ([]byte, error), needles [][]byte) error {
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		return err
	}
	tmp := path.Join(path.Dir(filepath.ToSlash(name)), "."+path.Base(filepath.ToSlash(name))+".mask-"+hex.EncodeToString(suffix))
	tmp = filepath.FromSlash(tmp)
	out, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, info.Mode().Perm()|0o200)
	if err != nil {
		return err
	}
	done := false
	defer func() {
		if !done {
			_ = root.Remove(tmp)
		}
	}()
	werr := write(out)
	if werr == nil {
		werr = out.Sync()
	}
	if err := errors.Join(werr, out.Close()); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	check, err := root.OpenFile(tmp, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	plain, rerr := read(bufio.NewReader(check))
	_ = check.Close()
	if rerr != nil {
		return rerr
	}
	held := holdsNeedle(plain, needles)
	clear(plain)
	if held {
		return errors.New("a value was still there once written again")
	}
	if err := root.Chmod(tmp, info.Mode().Perm()); err != nil {
		return err
	}
	cur, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if !os.SameFile(info, cur) {
		return errors.New("the file was replaced while it was masked")
	}
	if err := root.Rename(tmp, name); err != nil {
		return err
	}
	done = true
	return nil
}

// errText is err's first line.
func errText(err error) string { return firstTextLine(err.Error()) }

// scanGitObject reads a Git loose object or pack (name, slashed as gitObjectName matched it),
// decompressed, and fails, naming what, when it holds a needle: an object is named by the hash of
// its bytes, so it is never written.
func scanGitObject(ctx context.Context, root *os.Root, name, slashed string, needles [][]byte) error {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	const holds = "a Git object of a repository the tool keeps holds a value; an object is named by the hash of its bytes, so masking it would break the repository, and it was left as it is"
	if path.Ext(slashed) != ".pack" {
		zr, err := zlib.NewReader(bufio.NewReader(f))
		if err != nil {
			return errors.New("a Git object that could not be read to mask it; it was left as it is")
		}
		plain, err := readBounded(zr, maskDecompressedLimit)
		if cerr := zr.Close(); err == nil {
			err = cerr
		}
		if errors.Is(err, errMaskDecompressedTooLarge) {
			return fmt.Errorf("a Git object larger than %d MiB, which the mask does not decompress; it was left as it is", maskDecompressedLimit>>20)
		}
		if err != nil {
			return errors.New("a Git object that could not be read to mask it; it was left as it is")
		}
		defer clear(plain)
		if holdsNeedle(plain, needles) {
			return errors.New(holds)
		}
		return nil
	}
	found, err := gitPackHolds(ctx, bufio.NewReader(f), needles)
	switch {
	case errors.Is(err, errMaskDecompressedTooLarge):
		return fmt.Errorf("a Git pack larger than %d MiB decompressed, which the mask does not read whole; it was left as it is", gitPackLimit>>20)
	case err != nil:
		return errors.New("a Git pack that could not be read to mask it; it was left as it is")
	case found:
		return errors.New(holds)
	}
	return nil
}

// gitPackHolds reads a Git pack entry by entry, each decompressed (an object whole, a delta as its
// instructions and, apart, the bytes it inserts, so a value split across two insertions is found),
// and reports whether one holds a needle.
func gitPackHolds(ctx context.Context, r *bufio.Reader, needles [][]byte) (bool, error) {
	var head [12]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return false, err
	}
	if string(head[:4]) != "PACK" {
		return false, errors.New("not a pack")
	}
	count := uint32(head[8])<<24 | uint32(head[9])<<16 | uint32(head[10])<<8 | uint32(head[11])
	var total int64
	for i := uint32(0); i < count; i++ {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		c, err := r.ReadByte()
		if err != nil {
			return false, err
		}
		kind := (c >> 4) & 7
		for c&0x80 != 0 {
			if c, err = r.ReadByte(); err != nil {
				return false, err
			}
		}
		switch kind {
		case 6: // a delta against an object at an offset
			for {
				if c, err = r.ReadByte(); err != nil {
					return false, err
				}
				if c&0x80 == 0 {
					break
				}
			}
		case 7: // a delta against an object by its hash (SHA-1)
			if _, err := io.ReadFull(r, make([]byte, 20)); err != nil {
				return false, err
			}
		}
		zr, err := zlib.NewReader(r)
		if err != nil {
			return false, err
		}
		plain, err := readBounded(zr, gitPackLimit-total)
		if cerr := zr.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return false, err
		}
		total += int64(len(plain))
		held := holdsNeedle(plain, needles)
		if !held && kind >= 6 {
			inserted := deltaInsertions(plain)
			held = holdsNeedle(inserted, needles)
			clear(inserted)
		}
		clear(plain)
		if held {
			return true, nil
		}
	}
	return false, nil
}

// deltaInsertions are the bytes a Git delta inserts, one after the other.
func deltaInsertions(delta []byte) []byte {
	at := 0
	for range 2 { // the base's size and the result's
		for at < len(delta) && delta[at]&0x80 != 0 {
			at++
		}
		at++
	}
	var out []byte
	for at < len(delta) {
		op := delta[at]
		at++
		if op&0x80 != 0 {
			for bit := 0; bit < 7; bit++ {
				if op&(1<<bit) != 0 {
					at++
				}
			}
			continue
		}
		n := int(op)
		if n == 0 || at+n > len(delta) {
			break
		}
		out = append(out, delta[at:at+n]...)
		at += n
	}
	return out
}
