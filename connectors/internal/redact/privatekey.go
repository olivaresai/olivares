// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package redact

import "regexp"

const privateKeyMark = "[REDACTED:private-key]"

const pemKeyLabel = `(?:[A-Z0-9]+ )*PRIVATE KEY(?: BLOCK)?-----`

var (
	pemKeyBeginRe = regexp.MustCompile(`-----BEGIN ` + pemKeyLabel)
	pemKeyEndRe   = regexp.MustCompile(`-----END ` + pemKeyLabel)
	// pemKeyCutRe is what follows the BEGIN line of a key that was cut before its END line: its
	// header fields, its lines and the part of a line it stops at. A line break may be the two
	// characters of an escaped one, as in JSON or a shell string.
	pemKeyCutRe = regexp.MustCompile(`^(?:(?:\s|\\[rn])*(?:Proc-Type|DEK-Info|Version|Comment):[^\r\n\\]*)*` +
		`(?:(?:(?:\s|\\[rn])*[0-9A-Za-z+/=]{16,})+(?:(?:\s|\\[rn])+[0-9A-Za-z+/=]+)?)?`)
)

// pemKeyLineMin is the shortest run of characters taken for a line of a key, so that the words
// of a sentence beside a marker are not.
const pemKeyLineMin = 16

// privateKeys finds the private keys of text, each whole: the lines between BEGIN and END are
// the key, so masking the first line alone would show it. A key that was cut is found by the
// part that is left, on either side of the cut. It reads text once however many markers it has,
// so no text can make it slow.
func privateKeys(text string) []maskReplacement {
	ends := pemKeyEndRe.FindAllStringIndex(text, -1)
	begins := pemKeyBeginRe.FindAllStringIndex(text, -1)
	var found []maskReplacement
	masked := 0 // where the last key found ends
	for len(begins) > 0 || len(ends) > 0 {
		switch {
		case len(begins) > 0 && begins[0][0] < masked:
			begins = begins[1:] // inside the key found last
		case len(ends) > 0 && ends[0][0] < masked:
			ends = ends[1:]
		case len(ends) > 0 && (len(begins) == 0 || ends[0][0] < begins[0][0]):
			found = append(found, maskReplacement{cutKeyStart(text, masked, ends[0][0]), ends[0][1]})
			masked = ends[0][1]
		case len(ends) > 0:
			found = append(found, maskReplacement{begins[0][0], ends[0][1]})
			masked = ends[0][1]
		default:
			masked = begins[0][1] + pemKeyCutRe.FindStringIndex(text[begins[0][1]:])[1]
			found = append(found, maskReplacement{begins[0][0], masked})
		}
	}
	return found
}

// cutKeyStart is where the lines of a key that ends at end begin, not before from, when its
// BEGIN line is gone: whole lines of it, and the last one however short.
func cutKeyStart(text string, from, end int) int {
	// escaped reports whether a line break written as two characters begins at i.
	escaped := func(i int) bool {
		return i >= from && i+1 < end && text[i] == '\\' && (text[i+1] == 'n' || text[i+1] == 'r')
	}
	start := end
	for last := true; ; last = false {
		at := start
		for at > from {
			if c := text[at-1]; c == ' ' || c >= '\t' && c <= '\r' {
				at--
			} else if escaped(at - 2) {
				at -= 2
			} else {
				break
			}
		}
		line := at
		for line > from && pemKeyByte(text[line-1]) && !escaped(line-2) {
			line--
		}
		if line == at || !last && at-line < pemKeyLineMin {
			return start
		}
		start = line
	}
}

func pemKeyByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '+' || c == '/' || c == '='
}
