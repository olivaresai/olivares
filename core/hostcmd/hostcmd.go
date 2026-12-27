// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package hostcmd writes the parts of the commands the product prints for an administrator to copy and run.
package hostcmd

import (
	"regexp"
	"strings"
)

// Word is s as one word that a POSIX shell reads back unchanged: as it is when it holds only ASCII letters, digits and
// /._-+,=@%: and does not start with = (zsh expands =name), and in single quotes otherwise. A path printed in a command goes through it: unquoted, a space, `;`, `&`
// or `|` in the path splits the line, and the shell runs a part of it as another command.
func Word(s string) string {
	if s != "" && s[0] != '=' && strings.IndexFunc(s, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && !strings.ContainsRune("/._-+,=@%:", r)
	}) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// Words is each of paths as a Word, separated by spaces.
func Words(paths ...string) string {
	words := make([]string, len(paths))
	for i, p := range paths {
		words[i] = Word(p)
	}
	return strings.Join(words, " ")
}

// FileContextRule is the SELinux file-context expression for folder and everything in it, as `semanage fcontext` takes
// it: folder escaped as a regular expression, then `(/.*)?`. semanage refuses an expression with a space in it («File
// specification can not include spaces»), and a tab ends the expression in the file of the records, so each is written as
// the class [[:space:]].
func FileContextRule(folder string) string {
	return strings.NewReplacer(" ", "[[:space:]]", "\t", "[[:space:]]").Replace(regexp.QuoteMeta(folder)) + "(/.*)?"
}
