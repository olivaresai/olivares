// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package redact

import (
	"regexp"
	"strings"
)

// shellAssignment matches a leading environment assignment (FOO=..., FOO+=..., FOO[1]=...)
// by the shape of its NAME alone, so a value holding a '/', a URL or a secret never defeats
// the skip.
var shellAssignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\[[^\]]*\])?\+?=`)

// shellReserved are the words that open a compound command. What follows one is shell
// syntax (a loop's variable, a test), so no single word of it names a program.
var shellReserved = map[string]bool{
	"if": true, "for": true, "while": true, "until": true, "case": true, "select": true,
	"function": true, "[[": true,
}

// shellNotAName matches, in a word without its quotes, what no program's name holds: a blank,
// an operator, a substitution, or an expansion that carries a value of its own (${X:-value}).
// Such a word is a command line or a text somebody quoted, and can carry a secret whole. A
// brace that is not an expansion's, a bracket and a comma are data too: {"note":"..."},
// [string]'...', a list. So are the key of an entry (note:) and the = of an assignment, quoted
// or in another language ($env:NOTE='...', window.note='...', --note=...).
var shellNotAName = regexp.MustCompile("[\\s\\p{Z}\\p{C};&|<>`,=]|.:$|\\$[('\"]|\\$\\{[A-Za-z0-9_]*[^A-Za-z0-9_}]|(^|[^$])\\{|.[\\[\\]]|[\\[\\]].")

// shellPath matches a word that says it is a path: from the root, the home, the folder, an
// expansion or a drive.
var shellPath = regexp.MustCompile(`^(~|\.\.?|\$\{?[A-Za-z_][A-Za-z0-9_]*\}?|[A-Za-z]:)?[/\\]`)

// shellTextGoesOn matches, after a quoted text that looks like a path, what follows data and not
// a program: the end of a command, the rest of an entry or of a list, and a PowerShell operator.
var shellTextGoesOn = regexp.MustCompile(`^([\r\n;&|<>():,=}\]]|\+[\s'"$(]|(?i:-[ci]?(replace|split|join|eq|ne|match|notmatch|like|notlike))\b)`)

const (
	maxShellRead = 64 << 10 // how much of a command is read for its first word
	maxShellName = 4096     // the longest path Linux takes; anything longer is no program
)

// ShellProgram names the program a shell command starts, and nothing else of it: the first
// word after comments and environment assignments, cut at the first shell operator, with its
// quotes removed ("pwd; ls" is pwd). Arguments are never returned, they can carry secrets,
// and a word that is a URL loses its credentials and query. It answers "" when the command
// names no single program, or when it cannot tell where the first word ends.
func ShellProgram(command string) string {
	s := shellOpening(command[:min(len(command), maxShellRead)])
	for s != "" {
		if s[0] == '#' { // a comment, up to its line's end
			_, s, _ = strings.Cut(s, "\n")
			s = shellOpening(s)
			continue
		}
		word, end := shellWord(s)
		switch {
		case end <= 0:
			return "" // it opens with an operator, or a quote never closes: nothing to name
		case shellAssignment.MatchString(s[:end]):
			s = shellAfterAssignment(s[end:])
			continue
		case len(word) > maxShellName, shellReserved[s[:end]], shellNotAName.MatchString(word), shellAssignment.MatchString(word):
			return ""
		case strings.ContainsAny(s[:end], `'"`) && !shellQuotedProgram(word, s[end:]):
			return ""
		}
		return SanitizeURL(word)
	}
	return ""
}

// shellOpening is s without the blanks and the openings of a group before its first word. A
// brace opens a group only before a blank: {"note":"..."} is a text, and stays.
func shellOpening(s string) string {
	for {
		s = strings.TrimLeft(s, " \t\r\n(!")
		if len(s) < 2 || s[0] != '{' || strings.IndexByte(" \t\r\n", s[1]) < 0 {
			return s
		}
		s = s[1:]
	}
}

// shellQuotedProgram reports whether a first word with a quoted part names a program: a path with
// an argument after it, whose only colon is a drive's. Any other can be a text, wherever its
// quotes open: PowerShell writes 'text' | command and ,'text' | command, and an object "text":"x".
func shellQuotedProgram(word, after string) bool {
	arg := strings.TrimLeft(after, " \t")
	return shellPath.MatchString(word) && !strings.Contains(word[min(2, len(word)):], ":") &&
		arg != "" && len(arg) < len(after) && !shellTextGoesOn.MatchString(arg)
}

// shellAfterAssignment is s from the word after an assignment. A parenthesis on the same
// line is the list of an array's values and stays; on a later line it opens a command.
func shellAfterAssignment(s string) string {
	for continued := true; continued; {
		s, continued = strings.CutPrefix(strings.TrimLeft(s, " \t\r;"), "\\\n")
	}
	if strings.HasPrefix(s, "\n") {
		return shellOpening(s)
	}
	return s
}

// shellWord reads the first word of s, up to a blank, a newline or an operator outside
// quotes and substitutions. It answers the word with its quotes removed and where it ends
// in s, or -1 when a quote or a substitution is not closed or cannot be read.
func shellWord(s string) (word string, end int) {
	var b strings.Builder
	for i := 0; i < len(s); {
		switch c := s[i]; {
		case strings.IndexByte(" \t\r\n;&|<>()", c) >= 0:
			return b.String(), i
		case c == '\\':
			if i+1 < len(s) && s[i+1] != '\n' {
				b.WriteByte(s[i+1])
			}
			i = min(i+2, len(s))
		default:
			next := shellPart(s, i)
			if next < 0 {
				return "", -1
			}
			part := s[i:next]
			if c == '\'' || c == '"' {
				part = part[1 : len(part)-1]
			}
			b.WriteString(part)
			i = next
		}
	}
	return b.String(), len(s)
}

// shellPart is the end of the quoted text, the substitution or the plain byte at s[i], or -1
// when it is not closed.
func shellPart(s string, i int) int {
	switch rest := s[i:]; {
	case rest[0] == '\'':
		if n := strings.IndexByte(rest[1:], '\''); n >= 0 {
			return i + n + 2
		}
		return -1
	case rest[0] == '"', rest[0] == '`':
		return shellSpan(s, i+1, rest[0])
	case strings.HasPrefix(rest, "$("):
		return shellSpan(s, i+2, ')')
	case strings.HasPrefix(rest, "${"):
		return shellSpan(s, i+2, '}')
	case strings.HasPrefix(rest, "$'"):
		return shellSpan(s, i+2, '\'')
	}
	return i + 1
}

// shellSpan is the index after the closer of what opened before s[i], with the quotes and
// substitutions inside it skipped whole. It answers -1 when the closer is missing, and where
// a lone quote is only text: a here-document or a comment in a substitution, a ' in ${...}.
// A case in a substitution is not read either: the ) after its patterns closes nothing.
func shellSpan(s string, i int, closer byte) int {
	for i >= 0 && i < len(s) {
		c := s[i]
		switch {
		case c == closer:
			return i + 1
		case c == '\\':
			i += 2
		case closer == '\'', closer == '"' && (c == '\'' || strings.HasPrefix(s[i:], "$'")):
			i++ // no quote opens here
		case closer == '}' && c == '\'':
			return -1
		case closer == ')' && c == '(':
			i = shellSpan(s, i+1, ')')
		case closer != '"' && (strings.HasPrefix(s[i:], "<<") || c == '#' && strings.IndexByte(" \t\n;(", s[i-1]) >= 0),
			closer == ')' && shellCase(s, i):
			return -1
		default:
			i = shellPart(s, i)
		}
	}
	return -1
}

// shellCase reports whether the word at s[i], inside a substitution, is case.
func shellCase(s string, i int) bool {
	after, ok := strings.CutPrefix(s[i:], "case")
	return ok && strings.IndexByte(" \t\r\n;&|({`", s[i-1]) >= 0 && after != "" && strings.IndexByte(" \t\r\n\\", after[0]) >= 0
}
