// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package proposalscan

import (
	"bytes"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	// DefaultDiffContextLines is the number of unchanged lines shown around each
	// diff hunk when contextLines is omitted or negative.
	DefaultDiffContextLines = 3

	// maxLCSProduct caps the dynamic programming table size (len(old)*len(new))
	// so pathological inputs fall back cleanly to a full-replace hunk instead of
	// allocating unbounded memory.
	maxLCSProduct = 2_000_000
)

type diffOpKind uint8

const (
	diffOpEqual diffOpKind = iota
	diffOpDelete
	diffOpInsert
)

type diffEdit struct {
	kind diffOpKind
	line string
}

type indexedDiffEdit struct {
	op     diffEdit
	oldNum int // 1-based line number in old (0 for insert)
	newNum int // 1-based line number in new (0 for delete)
}

// UnifiedDiff generates a standard unified diff between oldText and newText
// suitable for human approval review. Identical inputs return the empty string.
func UnifiedDiff(oldLabel, newLabel, oldText, newText string, contextLines int) string {
	if oldText == newText {
		return ""
	}
	if contextLines < 0 {
		contextLines = DefaultDiffContextLines
	}
	oldLines := splitLines(oldText)
	newLines := splitLines(newText)
	edits := computeLineEdits(oldLines, newLines)

	indexed := make([]indexedDiffEdit, 0, len(edits))
	oLine, nLine := 1, 1
	for _, e := range edits {
		switch e.kind {
		case diffOpEqual:
			indexed = append(indexed, indexedDiffEdit{op: e, oldNum: oLine, newNum: nLine})
			oLine++
			nLine++
		case diffOpDelete:
			indexed = append(indexed, indexedDiffEdit{op: e, oldNum: oLine})
			oLine++
		case diffOpInsert:
			indexed = append(indexed, indexedDiffEdit{op: e, newNum: nLine})
			nLine++
		}
	}

	type hunkRange struct {
		start int
		end   int // exclusive
	}
	var hunks []hunkRange
	for i, ie := range indexed {
		if ie.op.kind == diffOpEqual {
			continue
		}
		lo := i - contextLines
		if lo < 0 {
			lo = 0
		}
		hi := i + contextLines + 1
		if hi > len(indexed) {
			hi = len(indexed)
		}
		if len(hunks) > 0 && lo <= hunks[len(hunks)-1].end {
			if hi > hunks[len(hunks)-1].end {
				hunks[len(hunks)-1].end = hi
			}
		} else {
			hunks = append(hunks, hunkRange{start: lo, end: hi})
		}
	}
	if len(hunks) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString("--- ")
	b.WriteString(oldLabel)
	b.WriteString("\n+++ ")
	b.WriteString(newLabel)
	b.WriteString("\n")

	for _, hr := range hunks {
		slice := indexed[hr.start:hr.end]
		oldStart, oldCount := 0, 0
		newStart, newCount := 0, 0
		for _, ie := range slice {
			switch ie.op.kind {
			case diffOpEqual:
				if oldStart == 0 {
					oldStart = ie.oldNum
				}
				if newStart == 0 {
					newStart = ie.newNum
				}
				oldCount++
				newCount++
			case diffOpDelete:
				if oldStart == 0 {
					oldStart = ie.oldNum
				}
				oldCount++
			case diffOpInsert:
				if newStart == 0 {
					newStart = ie.newNum
				}
				newCount++
			}
		}
		if oldCount == 0 {
			oldStart = precedingLine(indexed[:hr.start], true)
		}
		if newCount == 0 {
			newStart = precedingLine(indexed[:hr.start], false)
		}
		fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", oldStart, oldCount, newStart, newCount)
		for _, ie := range slice {
			switch ie.op.kind {
			case diffOpEqual:
				b.WriteByte(' ')
			case diffOpDelete:
				b.WriteByte('-')
			case diffOpInsert:
				b.WriteByte('+')
			}
			b.WriteString(ie.op.line)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func precedingLine(prefix []indexedDiffEdit, wantOld bool) int {
	for i := len(prefix) - 1; i >= 0; i-- {
		if wantOld && prefix[i].oldNum > 0 {
			return prefix[i].oldNum
		}
		if !wantOld && prefix[i].newNum > 0 {
			return prefix[i].newNum
		}
	}
	return 0
}

// SanitizeTextForStorage replaces NUL (0x00) bytes with the Unicode replacement
// character so blocked proposals can be stored in PostgreSQL text columns
// without losing their audit record. Scanners must still inspect raw input.
func SanitizeTextForStorage(s string) string {
	return strings.ReplaceAll(s, "\x00", "\uFFFD")
}

func isBinaryDiffContent(data []byte) bool {
	return len(data) > 0 && (!utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0)
}

// SkillBundleDiff generates a deterministic concatenated unified diff across
// all files in oldFiles and newFiles, sorted by path. Binary or non-UTF-8 files
// emit a single marker line instead of raw bytes so the diff stays valid UTF-8
// without NUL bytes.
func SkillBundleDiff(oldFiles, newFiles []SkillFile, contextLines int) string {
	oldMap := make(map[string][]byte, len(oldFiles))
	newMap := make(map[string][]byte, len(newFiles))
	pathSet := make(map[string]struct{}, len(oldFiles)+len(newFiles))

	for _, f := range oldFiles {
		oldMap[f.Path] = f.Content
		pathSet[f.Path] = struct{}{}
	}
	for _, f := range newFiles {
		newMap[f.Path] = f.Content
		pathSet[f.Path] = struct{}{}
	}

	paths := make([]string, 0, len(pathSet))
	for p := range pathSet {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	var b strings.Builder
	for _, p := range paths {
		oldBytes, hasOld := oldMap[p]
		newBytes, hasNew := newMap[p]
		safePath := SanitizeTextForStorage(p)
		oldLabel := "a/" + safePath
		if !hasOld {
			oldLabel = "/dev/null"
		}
		newLabel := "b/" + safePath
		if !hasNew {
			newLabel = "/dev/null"
		}
		if isBinaryDiffContent(oldBytes) || isBinaryDiffContent(newBytes) {
			if !bytes.Equal(oldBytes, newBytes) {
				fmt.Fprintf(&b, "Binary files %s and %s differ\n", oldLabel, newLabel)
			}
			continue
		}
		d := UnifiedDiff(oldLabel, newLabel, string(oldBytes), string(newBytes), contextLines)
		if d != "" {
			b.WriteString(d)
		}
	}
	return b.String()
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.TrimSuffix(s, "\n")
	return strings.Split(s, "\n")
}

func computeLineEdits(a, b []string) []diffEdit {
	// Trim common prefix and suffix to keep the DP matrix minimal.
	prefix := 0
	for prefix < len(a) && prefix < len(b) && a[prefix] == b[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(a)-prefix && suffix < len(b)-prefix && a[len(a)-1-suffix] == b[len(b)-1-suffix] {
		suffix++
	}

	midA := a[prefix : len(a)-suffix]
	midB := b[prefix : len(b)-suffix]

	out := make([]diffEdit, 0, len(a)+len(b))
	for i := 0; i < prefix; i++ {
		out = append(out, diffEdit{kind: diffOpEqual, line: a[i]})
	}

	if len(midA) == 0 {
		for _, line := range midB {
			out = append(out, diffEdit{kind: diffOpInsert, line: line})
		}
	} else if len(midB) == 0 {
		for _, line := range midA {
			out = append(out, diffEdit{kind: diffOpDelete, line: line})
		}
	} else if len(midA)*len(midB) > maxLCSProduct {
		for _, line := range midA {
			out = append(out, diffEdit{kind: diffOpDelete, line: line})
		}
		for _, line := range midB {
			out = append(out, diffEdit{kind: diffOpInsert, line: line})
		}
	} else {
		out = append(out, lcsEdits(midA, midB)...)
	}

	for i := len(a) - suffix; i < len(a); i++ {
		out = append(out, diffEdit{kind: diffOpEqual, line: a[i]})
	}
	return out
}

func lcsEdits(a, b []string) []diffEdit {
	m, n := len(a), len(b)
	dp := make([]int, (m+1)*(n+1))
	stride := n + 1
	for i := m - 1; i >= 0; i-- {
		for j := n - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i*stride+j] = dp[(i+1)*stride+(j+1)] + 1
			} else if dp[(i+1)*stride+j] >= dp[i*stride+(j+1)] {
				dp[i*stride+j] = dp[(i+1)*stride+j]
			} else {
				dp[i*stride+j] = dp[i*stride+(j+1)]
			}
		}
	}

	out := make([]diffEdit, 0, m+n)
	i, j := 0, 0
	for i < m && j < n {
		if a[i] == b[j] {
			out = append(out, diffEdit{kind: diffOpEqual, line: a[i]})
			i++
			j++
		} else if dp[(i+1)*stride+j] >= dp[i*stride+(j+1)] {
			out = append(out, diffEdit{kind: diffOpDelete, line: a[i]})
			i++
		} else {
			out = append(out, diffEdit{kind: diffOpInsert, line: b[j]})
			j++
		}
	}
	for i < m {
		out = append(out, diffEdit{kind: diffOpDelete, line: a[i]})
		i++
	}
	for j < n {
		out = append(out, diffEdit{kind: diffOpInsert, line: b[j]})
		j++
	}
	return out
}
