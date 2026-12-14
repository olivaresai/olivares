# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Counts, per line, the pipelines of form 2: an assignment from a command substitution whose rc IS
# TESTED (`VAR="$( … | consumer … )"` followed by `||` or `&&`), with the consumer in COMMAND
# position and outside quotes.
function is_consumer(rest,   word, i) {
	# skip the admitted prefixes: `command `, `builtin ` and environment assignments VAR=val
	while (1) {
		if (match(rest, /^(command|builtin)[ \t]+/)) { rest = substr(rest, RLENGTH + 1); continue }
		if (match(rest, /^[A-Za-z_][A-Za-z0-9_]*=[^ \t]+[ \t]+/)) { rest = substr(rest, RLENGTH + 1); continue }
		break
	}
	if (match(rest, /^(head|read)([ \t]|$|\))/)) return 1
	if (match(rest, /^grep[ \t]/)) {
		# `grep` counts only with -…q or --quiet BEFORE the first non-option
		word = substr(rest, RLENGTH + 1)
		if (match(word, /^[^)]*(-[a-zA-Z]*q([ \t]|$)|--quiet([ \t]|$))/)) return 1
	}
	return 0
}
{
	l = $0
	sub(/^[ \t]*#.*$/, "", l)
	if (l == "") next
	# the FORM: an assignment `="$(` … `)"` and the rc tested with `||` or `&&`
	if (l !~ /="\$\(/) next
	if (l !~ /\)"[ \t]*(\|\||&&)/) next
	start = index(l, "=\"$(") + 4
	q = ""; depth = 1; n = 0
	for (i = start; i <= length(l); i++) {
		c = substr(l, i, 1)
		if (q == "") {
			if (c == "'" || c == "\"") { q = c; continue }
			if (c == "(") { depth++; continue }
			if (c == ")") { depth--; if (depth == 0) break; continue }
			if (c == "|") {
				if (substr(l, i + 1, 1) == "|") { i++; continue }   # an OR is not a pipe
				rest = substr(l, i + 1); sub(/^[ \t]+/, "", rest)
				if (is_consumer(rest)) n++
			}
		} else if (c == q) { q = "" }
	}
	total += n
}
END { print total + 0 }
