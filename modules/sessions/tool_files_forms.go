// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// The forms of a value the mask of a tool's files names, and what it writes in their place.
//
// A tool keeps what it was given in more forms than its output carries (secretForms) and than the
// encodings a link or a header give it (encodedForms): a dump of bytes in hexadecimal, a command
// line quoted for the shell (in the tool's history and in the JSON line its transcript records the
// command in), and JSON written with every character outside ASCII escaped. maskForms is every one
// of them, each also as the tool's JSON writes it inside a string.

// fileForms are value as a tool's files can hold it beyond secretForms and encodedForms: in
// hexadecimal, lower and upper case; quoted for a POSIX shell, as a command line records it
// (single quotes, a quote inside written by closing them and opening them again around a quote
// in double quotes or escaped with a backslash; double quotes, with \,
// ", $ and ` escaped; each special character escaped with a backslash, as printf %q and a shell's
// history write it); and in JSON with every character outside ASCII as \uXXXX in either case of
// hexadecimal (Python's json.dumps, Jackson and others) and with "/" escaped as "\/". A form equal
// to the value is not repeated.
func fileForms(value string) []string {
	forms := []string{hex.EncodeToString([]byte(value)), strings.ToUpper(hex.EncodeToString([]byte(value)))}
	if strings.Contains(value, "'") {
		forms = append(forms, strings.ReplaceAll(value, "'", `'"'"'`), strings.ReplaceAll(value, "'", `'\''`))
	}
	forms = append(forms, strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`, "`", "\\`").Replace(value))
	forms = append(forms, shellEscaped(value))
	for _, upper := range []bool{false, true} {
		forms = append(forms, asciiJSONForm(value, upper))
	}
	if strings.Contains(value, "/") {
		forms = append(forms, strings.ReplaceAll(toolJSONForm(value), "/", `\/`))
	}
	out := forms[:0]
	for _, form := range forms {
		if form != value && !containsString(out, form) {
			out = append(out, form)
		}
	}
	return out
}

// shellEscaped is value with each character a POSIX shell treats specially escaped by a
// backslash, as bash's printf %q writes a value that needs no $'...' quoting.
func shellEscaped(value string) string {
	var b strings.Builder
	for _, r := range value {
		if strings.ContainsRune(" \t!\"#$&'()*,;<=>?[\\]^`{|}~", r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// asciiJSONForm is value as a JSON writer that keeps to ASCII writes it inside a string: the
// quote, the backslash and control characters escaped as toolJSONForm does, and every character
// outside ASCII as \uXXXX (a surrogate pair beyond the Basic Multilingual Plane), in lower or upper
// case hexadecimal. A byte that is not UTF-8 is written as U+FFFD would be.
func asciiJSONForm(value string, upper bool) string {
	format := `\u%04x`
	if upper {
		format = `\u%04X`
	}
	var b strings.Builder
	for i := 0; i < len(value); {
		r, size := utf8.DecodeRuneInString(value[i:])
		i += size
		switch {
		case r < utf8.RuneSelf:
			b.WriteString(toolJSONForm(string(r)))
		case r > 0xFFFF:
			r -= 0x10000
			fmt.Fprintf(&b, format+format, 0xD800+(r>>10), 0xDC00+(r&0x3FF))
		default:
			fmt.Fprintf(&b, format, r)
		}
	}
	return b.String()
}

// maskForms is every form of value the mask of a tool's files names: the output's forms
// (secretForms) of the value and of each of its file forms, and the encodings of the value's own
// (encodedForms). Each once; a form shorter than least is left out, as one is from the output.
func maskForms(value string, least int) []string {
	var out []string
	add := func(form string) {
		if len(form) >= least && form != "" && !containsString(out, form) {
			out = append(out, form)
		}
	}
	for _, form := range secretForms(value) {
		add(form)
		if len(form) >= minSecretValue {
			for _, encoded := range encodedForms(form) {
				add(encoded)
			}
		}
	}
	if len(value) < minSecretValue {
		return out
	}
	for _, file := range fileForms(value) {
		for _, form := range secretForms(file) {
			add(form)
		}
	}
	return out
}

// maskNeedlesOf is every form of values the mask of a tool's files names (maskForms), each once.
func maskNeedlesOf(values []string, least int) [][]byte {
	seen := map[string]bool{}
	var needles [][]byte
	for _, value := range values {
		for _, form := range maskForms(value, least) {
			if !seen[form] {
				seen[form] = true
				needles = append(needles, []byte(form))
			}
		}
	}
	return needles
}

// containsString reports whether list holds s.
func containsString(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

// maskKey is this process's key for what a value is masked with (maskOf).
var maskKey = func() []byte {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		panic("sessions: no random source for the mask's key: " + err.Error())
	}
	return key
}()

// maskAlphabet is what the end of a mask is written in: no character a JSON string, a shell word,
// a URL or a SQL literal treats specially.
const maskAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

// maskOf is what a form of a value is overwritten with: as many bytes as it has, so a file keeps
// its length and every offset, '*' first and then up to twelve characters drawn from the form
// under this process's key (maskKey). Two values of one length so never mask to the same bytes,
// and a UNIQUE column that held both takes the mask; nothing of the value can be read back from it.
func maskOf(needle []byte) []byte {
	out := bytes.Repeat([]byte{'*'}, len(needle))
	tail := len(needle) - max(len(needle)-12, (len(needle)+1)/2)
	if tail <= 0 {
		return out
	}
	mac := hmac.New(sha256.New, maskKey)
	mac.Write(needle)
	sum := mac.Sum(nil)
	for i := 0; i < tail; i++ {
		out[len(out)-tail+i] = maskAlphabet[int(sum[i])%len(maskAlphabet)]
	}
	return out
}

// jsonEscapeHits finds every place in w, starting before limit, where a needle of scan appears
// with one or more JSON \uXXXX escapes (whether ASCII or outside ASCII, in either case of hex,
// surrogate pairs included, and one layer of JSON string escaping over that), and calls fn with
// the starting offset in w and the exact escaped bytes in w. When w holds no "\u", it returns at
// once without allocating.
func jsonEscapeHits(w []byte, limit int, scan *needleScan, fn func(at int, orig []byte)) {
	if !bytes.Contains(w, []byte(`\u`)) {
		return
	}
	decoded, starts, ends := decodeJSONEscapes(w)
	emit := func(dec []byte, s, e []int) {
		scan.eachNeedle(dec, len(dec), func(at int, needle []byte) {
			origStart, origEnd := s[at], e[at+len(needle)-1]
			if origStart >= limit {
				return
			}
			orig := w[origStart:origEnd]
			if !bytes.Contains(orig, []byte(`\u`)) {
				return
			}
			fn(origStart, bytes.Clone(orig))
		})
	}
	emit(decoded, starts, ends)
	// A JSON string carrying another JSON string writes \uXXXX as \\uXXXX: after one decode pass
	// the inner \uXXXX is exposed, and its span still maps cleanly back to w's bytes.
	if bytes.Contains(decoded, []byte(`\u`)) {
		dec2, s2, e2 := decodeJSONEscapes(decoded)
		for i := range s2 {
			s2[i] = starts[s2[i]]
			e2[i] = ends[e2[i]-1]
		}
		emit(dec2, s2, e2)
	}
}

// decodeJSONEscapes decodes JSON string escapes (\uXXXX with UTF-16 surrogate pairs, and \", \\,
// \/, \b, \f, \n, \r, \t) in w, returning the decoded bytes and, for each decoded byte, the
// half-open [start, end) span in w it came from.
func decodeJSONEscapes(w []byte) (decoded []byte, starts, ends []int) {
	decoded = make([]byte, 0, len(w))
	starts = make([]int, 0, len(w))
	ends = make([]int, 0, len(w))
	var ubuf [utf8.UTFMax]byte
	for i := 0; i < len(w); {
		if w[i] == '\\' && i+1 < len(w) {
			switch w[i+1] {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
				var b byte
				switch w[i+1] {
				case '"':
					b = '"'
				case '\\':
					b = '\\'
				case '/':
					b = '/'
				case 'b':
					b = '\b'
				case 'f':
					b = '\f'
				case 'n':
					b = '\n'
				case 'r':
					b = '\r'
				case 't':
					b = '\t'
				}
				decoded = append(decoded, b)
				starts = append(starts, i)
				ends = append(ends, i+2)
				i += 2
				continue
			case 'u':
				if r1, ok := parseHex4(w, i+2); ok {
					spanEnd := i + 6
					r := r1
					if utf16.IsSurrogate(r1) && r1 >= 0xD800 && r1 <= 0xDBFF &&
						i+12 <= len(w) && w[i+6] == '\\' && w[i+7] == 'u' {
						if r2, ok := parseHex4(w, i+8); ok && r2 >= 0xDC00 && r2 <= 0xDFFF {
							r = utf16.DecodeRune(r1, r2)
							spanEnd = i + 12
						}
					}
					n := utf8.EncodeRune(ubuf[:], r)
					for k := 0; k < n; k++ {
						decoded = append(decoded, ubuf[k])
						starts = append(starts, i)
						ends = append(ends, spanEnd)
					}
					i = spanEnd
					continue
				}
			}
		}
		decoded = append(decoded, w[i])
		starts = append(starts, i)
		ends = append(ends, i+1)
		i++
	}
	return decoded, starts, ends
}

// parseHex4 parses four ASCII hex digits at w[at:at+4].
func parseHex4(w []byte, at int) (rune, bool) {
	if at+4 > len(w) {
		return 0, false
	}
	var r rune
	for k := 0; k < 4; k++ {
		c := w[at+k]
		var d rune
		switch {
		case c >= '0' && c <= '9':
			d = rune(c - '0')
		case c >= 'a' && c <= 'f':
			d = rune(c-'a') + 10
		case c >= 'A' && c <= 'F':
			d = rune(c-'A') + 10
		default:
			return 0, false
		}
		r = (r << 4) | d
	}
	return r, true
}
