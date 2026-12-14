// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"encoding/binary"
	"io"
)

// needleScan finds which of a set of needles a file holds, in one pass over it, whatever their
// number (a backup looks for every form of every value the store holds, thousands of them, in
// every file of every tool's home). A position is looked at further only when its first two
// bytes begin a needle (one bit of a 64 Kbit table), then only when its first eight do (a map),
// and only then compared whole. A needle shorter than eight bytes is looked for on its own.
type needleScan struct {
	two     [1 << 13]byte
	eight   map[uint64][]int
	short   []int
	needles [][]byte
	longest int
}

// newNeedleScan prepares the scan of needles; empty ones are left out.
func newNeedleScan(needles [][]byte) *needleScan {
	s := &needleScan{eight: map[uint64][]int{}}
	for _, n := range needles {
		if len(n) == 0 {
			continue
		}
		i := len(s.needles)
		s.needles = append(s.needles, n)
		s.longest = max(s.longest, len(n))
		if len(n) < 8 {
			s.short = append(s.short, i)
			continue
		}
		k := uint16(n[0]) | uint16(n[1])<<8
		s.two[k>>3] |= 1 << (k & 7)
		key := binary.LittleEndian.Uint64(n)
		s.eight[key] = append(s.eight[key], i)
	}
	return s
}

// scanChunk is how much of a file one read looks at.
const scanChunk = 1 << 20

// found is the needles r (size bytes) holds, each once, in no order. It reads r at offsets
// only, so a file a backup holds is read without moving its offset.
func (s *needleScan) found(r io.ReaderAt, size int64) ([][]byte, error) {
	hit := make([]bool, len(s.needles))
	if err := s.markReader(r, size, hit); err != nil {
		return nil, err
	}
	return s.hits(hit), nil
}

// markReader marks in hit the needles r (size bytes) holds.
func (s *needleScan) markReader(r io.ReaderAt, size int64, hit []bool) error {
	return s.markReaderWithJSONEscapes(r, size, hit, nil)
}

// markReaderWithJSONEscapes marks in hit the needles r (size bytes) holds and, when onEscape is
// non-nil, calls it for every JSON \uXXXX-escaped form of a needle of s found in r.
func (s *needleScan) markReaderWithJSONEscapes(r io.ReaderAt, size int64, hit []bool, onEscape func([]byte)) error {
	if len(s.needles) == 0 || size == 0 {
		return nil
	}
	overlap := max(s.longest-1, 0)
	if onEscape != nil {
		overlap = max(overlap, min(s.longest*7, scanChunk))
	}
	buf := make([]byte, scanChunk+overlap)
	for off := int64(0); off < size; off += scanChunk {
		n, err := r.ReadAt(buf[:min(int64(len(buf)), size-off)], off)
		if err != nil && err != io.EOF {
			return err
		}
		// A match that starts in the overlap is the next window's, when there is one.
		last := off+int64(n) >= size
		limit := n
		if !last {
			limit = min(n, scanChunk)
		}
		s.mark(buf[:n], limit, hit)
		if onEscape != nil {
			jsonEscapeHits(buf[:n], limit, s, func(_ int, orig []byte) { onEscape(orig) })
		}
		if last {
			break
		}
	}
	return nil
}

// mark marks in hit the needles that begin in w before limit (a short one anywhere in w).
func (s *needleScan) mark(w []byte, limit int, hit []bool) {
	for _, i := range s.short {
		if !hit[i] && bytes.Contains(w, s.needles[i]) {
			hit[i] = true
		}
	}
	end := min(len(w)-7, limit)
	for at := 0; at < end; at++ {
		k := uint16(w[at]) | uint16(w[at+1])<<8
		if s.two[k>>3]&(1<<(k&7)) == 0 {
			continue
		}
		for _, i := range s.eight[binary.LittleEndian.Uint64(w[at:])] {
			if !hit[i] && bytes.HasPrefix(w[at:], s.needles[i]) {
				hit[i] = true
			}
		}
	}
}

// hits are the needles hit marks.
func (s *needleScan) hits(hit []bool) [][]byte {
	var out [][]byte
	for i, h := range hit {
		if h {
			out = append(out, s.needles[i])
		}
	}
	return out
}

// eachNeedle calls fn with every place in w, before limit, where a needle begins, and the needle: every
// needle that begins there, overlapping ones included.
func (s *needleScan) eachNeedle(w []byte, limit int, fn func(at int, needle []byte)) {
	for _, i := range s.short {
		n := s.needles[i]
		for from := 0; from < limit; {
			at := bytes.Index(w[from:], n)
			if at < 0 || from+at >= limit {
				break
			}
			fn(from+at, n)
			from += at + 1
		}
	}
	end := min(len(w)-7, limit)
	for at := 0; at < end; at++ {
		k := uint16(w[at]) | uint16(w[at+1])<<8
		if s.two[k>>3]&(1<<(k&7)) == 0 {
			continue
		}
		for _, i := range s.eight[binary.LittleEndian.Uint64(w[at:])] {
			if bytes.HasPrefix(w[at:], s.needles[i]) {
				fn(at, s.needles[i])
			}
		}
	}
}
