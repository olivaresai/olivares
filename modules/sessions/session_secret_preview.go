// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"
)

// partialText is one block of a reply (text or a thought) while Claude Code writes it: what
// the live preview may show of it so far. A run without secrets shows the block as it is. A
// run with secrets shows what its redactor leaves, read over the whole block and never per
// delta, so a value split across deltas is withheld like a whole one: a byte is shown only
// once no value can start at it (undecided bytes wait for the next delta).
//
// The text is compared in the form the tool writes it (toolJSONForm), which is the form the
// final frame is redacted in, so the preview shows nothing the final frame withholds.
type partialText struct {
	// needles and marks are the redactor's, longest first; none without secrets.
	needles, marks [][]byte
	// withheld stops the preview of this block: it is over the bound, or it cannot be
	// compared with the values. The redacted final frame still follows.
	withheld bool
	// none is a redactor that proves nothing safe (secretRedactor.withholdAll).
	none bool

	plain   strings.Builder // the block, without secrets
	pending []byte          // escaped text a value may still start in
	out     []byte          // escaped text that is decided, each value replaced by its mark
}

func newPartialText(r *secretRedactor) *partialText {
	p := &partialText{}
	if r == nil {
		return p
	}
	p.none = r.withholdAll
	type needle struct{ value, mark []byte }
	var all []needle
	add := func(value, mark []byte) {
		if !slices.ContainsFunc(all, func(n needle) bool { return bytes.Equal(n.value, value) }) {
			all = append(all, needle{value, mark})
		}
	}
	for i, value := range r.needles {
		add(value, r.marks[i])
		// A line of a value (secretLines) is kept raw: in a JSON string it is escaped.
		add([]byte(toolJSONForm(string(value))), r.marks[i])
	}
	slices.SortStableFunc(all, func(a, b needle) int { return len(b.value) - len(a.value) })
	for _, n := range all {
		p.needles, p.marks = append(p.needles, n.value), append(p.marks, n.mark)
	}
	return p
}

// reset starts another block.
func (p *partialText) reset() {
	p.withheld = false
	p.plain.Reset()
	p.pending, p.out = p.pending[:0], p.out[:0]
}

// write adds one delta of the block and reports whether the preview may have changed.
func (p *partialText) write(piece string) bool {
	if p.none || p.withheld || piece == "" {
		return false
	}
	if p.plain.Len()+len(p.out)+len(p.pending)+len(piece) > defaultRingBytes {
		p.withheld = true
		return false
	}
	if len(p.needles) == 0 {
		p.plain.WriteString(piece)
		return true
	}
	// Half a surrogate pair decodes to U+FFFD: the bytes of a value are then gone from the
	// text and cannot be compared, so nothing more of this block is shown.
	if strings.ContainsRune(piece, utf8.RuneError) {
		p.withheld = true
		return false
	}
	p.pending = append(p.pending, toolJSONForm(piece)...)
	at, before := 0, len(p.out)
	for at < len(p.pending) {
		n, undecided := p.match(p.pending[at:])
		if undecided {
			break
		}
		if n < 0 {
			p.out = append(p.out, p.pending[at])
			at++
			continue
		}
		p.out = append(p.out, p.marks[n]...)
		at += len(p.needles[n])
	}
	p.pending = append(p.pending[:0], p.pending[at:]...)
	return len(p.out) > before
}

// match is the longest value that starts text, or -1. undecided is a text that ends inside
// a value that may start it: the next delta decides.
func (p *partialText) match(text []byte) (n int, undecided bool) {
	for i, needle := range p.needles {
		if bytes.HasPrefix(text, needle) {
			return i, false
		}
		if len(text) < len(needle) && bytes.HasPrefix(needle, text) {
			return -1, true
		}
	}
	return -1, false
}

// maxCutEscape is the longest JSON escape (\u0000) short of its last byte.
const maxCutEscape = 5

// text is the preview: what is decided, without the part of an escape or of a character its
// end may hold.
func (p *partialText) text() string {
	if len(p.needles) == 0 {
		return p.plain.String()
	}
	for cut := 0; cut <= maxCutEscape && cut <= len(p.out); cut++ {
		var s string
		if json.Unmarshal(slices.Concat([]byte{'"'}, p.out[:len(p.out)-cut], []byte{'"'}), &s) == nil {
			return strings.TrimRight(s, string(utf8.RuneError))
		}
	}
	return ""
}

// size is how much text the preview holds.
func (p *partialText) size() int { return p.plain.Len() + len(p.out) }
