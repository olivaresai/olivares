#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# test-check-community-cockpit-strings.sh — the battery for
# scripts/check-community-cockpit-strings.sh.
#
# TWO KINDS OF CASE, and the split is deliberate.
#
#  · SYNTHETIC (always): throwaway files standing in for a binary's string table. They
#    exercise the parser, the allowlist, the positive control and the three answers in
#    milliseconds, and each red case is checked by its MESSAGE as well as its rc — a red
#    case that only compares rc passes without ever reaching its guard, which is a
#    failure this house has measured.
#
#  · REAL (default on, OLIVARES_COCKPIT_STRINGS_REAL=0 to skip): builds the actual
#    community binary, injects a private literal by MUTATION into a copy of it and
#    requires red, then requires green on the unmutated one. Without it the battery
#    would only prove the parser works on files somebody wrote for it.
#
# Three answers: 0 all cases held · 1 a case did not · 2 could not run.
set -uo pipefail
export LC_ALL=C

# ⛔ GIT ENVIRONMENT ISOLATION, and it is not hygiene: `GIT_DIR` is INHERITED. git exports it to every
# `pre-push` hook, so this script —which runs INSIDE the hook and also creates throwaway
# repos/directories with `mktemp -d`— would see the `.git` of ANOTHER tree and would measure the wrong binary or
# the wrong tree. `lint:git-env` caught it by rejecting my push: *«pairs 'mktemp -d' with git, does not
# source lib/git-env.sh, and does not refuse a poisoned GIT_DIR»*.
#
# Fail-closed: a sanitizer that cannot be loaded is «could not isolate», never «it was not needed».
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "$(basename "$0"): FATAL: cannot load $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
unset _olivares_git_env

ROOT="${OLIVARES_ROOT:-$(git rev-parse --show-toplevel 2>/dev/null || true)}"
[ -n "$ROOT" ] || { echo "battery: COULD NOT RUN — not inside a git work tree" >&2; exit 2; }
cd "$ROOT" || exit 2
GATE="$ROOT/scripts/check-community-cockpit-strings.sh"
[ -x "$GATE" ] || { echo "battery: COULD NOT RUN — $GATE is not executable" >&2; exit 2; }

[ -n "${TMPDIR:-}" ] && mkdir -p "$TMPDIR" 2>/dev/null
WORK="$(mktemp -d 2>/dev/null)" || { echo "battery: COULD NOT RUN — no scratch dir (TMPDIR=${TMPDIR:-unset})" >&2; exit 2; }
trap 'rm -rf "$WORK"' EXIT

pass=0; fail=0; ran=0
# check <name> <expected-rc> <expected-substring-in-output> <file>
check() {
	local name="$1" want="$2" needle="$3" file="$4" out rc
	ran=$((ran + 1))
	out="$(bash "$GATE" "$file" 2>&1)"; rc=$?
	if [ "$rc" != "$want" ]; then
		echo "  ✗ $name: rc=$rc, expected $want"; echo "$out" | sed 's/^/      /'
		fail=$((fail + 1)); return
	fi
	# The message is checked too, so a case cannot pass by failing for another reason.
	#
	# ⛔ NO PIPE, and it is not style. Under `set -o pipefail`, `printf … | grep -qF` returns
	# **141 WHEN IT FINDS**: grep exits at the first match, closes its end, the producer
	# receives SIGPIPE and pipefail propagates that 141 — the check fails exactly when it succeeds,
	# intermittently and only with large outputs. `lint:sigpipe-booleans` charges for it, and it charged
	# me: this battery raised the debt from 0 to 2. `case` on the variable opens no pipe.
	if [ -n "$needle" ] && case "$out" in *"$needle"*) false ;; *) true ;; esac; then
		echo "  ✗ $name: correct rc ($rc) but the message does not mention «$needle» — the guard"
		echo "     exercised by this case may not have run."
		echo "$out" | sed 's/^/      /'
		fail=$((fail + 1)); return
	fi
	echo "  ✓ $name"
	pass=$((pass + 1))
}

# The five allowed literals, as a binary that carries exactly the placeholder would.
clean="$WORK/clean.bin"
{
	printf 'unrelated string\n'
	# ⛔ ALL EIGHT, not a sample: since REQUIRED is «every allowed literal», a
	# fixture with two of them no longer proves that the placeholder is present — which is
	# precisely the gap that the contrast pointed out in the gate's positive control.
	command grep -vE '^[[:space:]]*(#|$)' "$ROOT/scripts/community-session-cockpit-strings.allow"
	printf 'some/other/package/path\n'
} > "$clean"

echo "SYNTHETIC"
check "positive control: all EIGHT allowed literals and nothing else" 0 "OK" "$clean"

# These are present in the unmodified Community binary: the packed public-suffix
# data/text from golang.org/x/net and the embedded core/modulespec/modules.json.
suffix='from-callyfrom-cockpitrentin-suedtirol'
package='"package": "sessioncockpit"'
constructor='"constructor": "sessioncockpit.NewPlaceholder()"'
outside_allowlist='OUTSIDE THE ALLOWLIST'
for literal in "$suffix" "$package" "$constructor"; do
	mut="$WORK/metadata.bin"; cp "$clean" "$mut"; printf '%s\n' "$literal" >> "$mut"
	check "public dependency or placeholder metadata: $literal" 0 "OK" "$mut"
done

# A similar name is not a public-suffix table window or placeholder metadata.
for literal in 'from-cockpit-provider' '"package": "sessioncockpit.Agent"' '"constructor": "sessioncockpit.NewEngine()"'; do
	mut="$WORK/near-miss.bin"; cp "$clean" "$mut"; printf '%s\n' "$literal" >> "$mut"
	check "non-placeholder near miss: $literal" 1 "$outside_allowlist" "$mut"
done

# Exempt text packed alongside a private literal must not hide the private marker.
for literal in '/v1/m/session-cockpit/input-sessions' 'olivares.cockpit.agent.v1.InputFrame' \
	'cockpit_agent.proto' 'SessionCockpitAgentClient' '@xterm/xterm' \
	'enterprise/sessioncockpit.Placeholder' 'session-cockpit.js' 'cockpit-provider-mark'; do
	mut="$WORK/metadata-private.bin"; cp "$clean" "$mut"
	printf '%s%s%s%s\n' "$suffix" "$package" "$constructor" "$literal" >> "$mut"
	check "public metadata cannot hide a private literal: $literal" 1 "$outside_allowlist" "$mut"
done

mut="$WORK/route.bin"; cp "$clean" "$mut"; printf '/v1/m/session-cockpit/input-sessions\n' >> "$mut"
check "complete private route → red" 1 "OUTSIDE THE ALLOWLIST" "$mut"

mut="$WORK/proto.bin"; cp "$clean" "$mut"; printf 'olivares.cockpit.agent.v1.InputFrame\n' >> "$mut"
check "proto name → red" 1 "OUTSIDE THE ALLOWLIST" "$mut"

mut="$WORK/xterm.bin"; cp "$clean" "$mut"; printf '@xterm/xterm\n' >> "$mut"
check "xterm chunk → red" 1 "OUTSIDE THE ALLOWLIST" "$mut"

mut="$WORK/xterm-css.bin"; cp "$clean" "$mut"; printf 'xterm.css\n' >> "$mut"
check "xterm stylesheet → red" 1 "OUTSIDE THE ALLOWLIST" "$mut"

mut="$WORK/term-env.bin"; cp "$clean" "$mut"; printf 'sessions.sftp.xterm-256color.claude-plugin\n' >> "$mut"
check "packed session terminal TERM=xterm-256color → green" 0 "OK" "$mut"

mut="$WORK/symbol.bin"; cp "$clean" "$mut"; printf 'enterprise/sessioncockpit/input.(*AuthorizedInputSink).Write\n' >> "$mut"
check "private engine symbol → red" 1 "OUTSIDE THE ALLOWLIST" "$mut"

mut="$WORK/rename.bin"; cp "$clean" "$mut"; printf 'SessionCockpitAgentClient\n' >> "$mut"
check "service rename → red (a name denylist would miss it)" 1 "OUTSIDE THE ALLOWLIST" "$mut"

# ⛔ THE NEXT TWO WERE FOUND BY THE ADVERSARIAL CONTRAST (Codex sol, 2026-09-02), not by me,
# and that is why they live here: a finding that is only fixed comes back; one that is also pinned in the
# battery does not. Both were FALSE GREENS — the silent class.
mut="$WORK/chunk.bin"; cp "$clean" "$mut"; printf 'session-cockpit.js\n' >> "$mut"
check "private chunk 'session-cockpit.js' → red ('.' cannot erase the marker)" 1 "OUTSIDE THE ALLOWLIST" "$mut"

mut="$WORK/exempt-cross.bin"; cp "$clean" "$mut"
printf 'github.com/olivaresai/olivares/modules/sessioncockpit/github.com/olivaresai/olivares/enterprise/sessioncockpit/input.Write\n' >> "$mut"
check "placeholder exemption crossing into enterprise/ → red" 1 "OUTSIDE THE ALLOWLIST" "$mut"

# ⛔ THE NEXT THREE ARE THE FALSE GREENS THAT THE ADVERSARIAL CONTRAST PRODUCED
# AGAINST THE PREVIOUS VERSION, with their exact strings. Two were cured; the third is a
# LIMIT and is pinned AS a limit, because a gate that hides its blind spot is worse than one
# that does not have it.
mut="$WORK/exempt-tail.bin"; cp "$clean" "$mut"; printf 'enterprise/sessioncockpit.Placeholder\n' >> "$mut"
check "unanchored exemption accepted enterprise/…Placeholder → red" 1 "OUTSIDE THE ALLOWLIST" "$mut"

mut="$WORK/sep-unknown.bin"; cp "$clean" "$mut"; printf 'session-cockpit?input-sessions\n' >> "$mut"
check "unlisted separator ('?') → red from the forbidden-shapes pass" 1 "OUTSIDE THE ALLOWLIST" "$mut"

# THE BLIND SPOT, declared and exercised. `session-cockpitInput` is what BOTH a private
# symbol with that name AND the allowed literal glued to a foreign `Input…` in
# .rodata produce. No rule about the following character separates them: both worlds produce
# a letter. This case demands GREEN on purpose, so that the limit is visible in the
# battery output and not a belief; if one day it is closed, this case turns red and
# whoever closes it will see it here.
mut="$WORK/blind.bin"; cp "$clean" "$mut"; printf 'session-cockpitInput\n' >> "$mut"
check "declared BLIND SPOT: indistinguishable packed adjacency → green" 0 "OK" "$mut"

# The positive control of the gate itself: a binary that never carried the placeholder
# must NOT be reported clean.
# ⛔ THE DECOY'S PROSE MUST NOT CONTAIN THE WORD IT TESTS THE ABSENCE OF, and this line
# is written that way because the first version did: "a binary with no cockpit at all"
# tripped the marker on its own text, so the case failed with a TRACE finding instead of
# the MISSING-REQUIRED finding it exists to exercise. It had the right rc for the wrong
# reason — which is exactly why every red case here is checked by its message too.
empty="$WORK/nothing.bin"; printf 'a binary with no such surface at all\navailability\n' > "$empty"
check "binary without placeholder → red, not green" 1 "MISSING" "$empty"

check "unreadable binary → 2, never 0" 2 "COULD NOT LOOK" "$WORK/does-not-exist.bin"

# An empty allowlist must refuse rather than call everything clean.
# The host's Cockpit (the Linux web console of the Server image) is not the session cockpit: its
# exact texts and the host ledger's Go names are green, packed as the linker packs them.
for literal in '/run/olivares-helpers/cockpit-sessions.sock' 'host.cockpit.session.dropped' \
	'host.cockpit_sessionflushed_on_cap_evict' 'main.(*cockpitSessionLedger).cycle.(*cockpitSessionLedger).append.func2' \
	'type:.eq.main.cockpitSessionEvent' 'main.startCockpitSessionLedger.readCockpitSessions.func2.deferwrap1' \
	"RPC: [%v]Cockpit'sEsc leave" 'audit: Cockpit sessions are recorded again' \
	'deniedcockpitpolkitdrpcuser' 'LICENSECOPYINGcockpitpolkitdrpcuser'; do
	mut="$WORK/host.bin"; cp "$clean" "$mut"; printf '%s\n' "$literal" >> "$mut"
	check "the host's Cockpit, not the session cockpit: $literal" 0 "OK" "$mut"
done
# …and nothing near them, beside the host account prefix as a real binary carries it: another Go
# name, a generic sentence, a second bare word, one after «session», and a private literal glued to
# a host text all stay red. The prefix is ONE bare «cockpit»; a second one makes both findings.
for literal in 'main.cockpitSessionAgent' 'main.(*cockpitSessionLedger).cycle.(*cockpitAgent).run' \
	'the Cockpit engine' 'cockpit-agent' 'sessioncockpitstore' \
	'the Cockpit session ledger/v1/m/session-cockpit/input-sessions'; do
	mut="$WORK/host-near.bin"; cp "$clean" "$mut"
	printf 'COPYINGcockpitpolkitd\n%s\n' "$literal" >> "$mut"
	check "not the host's Cockpit: $literal" 1 "$outside_allowlist" "$mut"
done
#
# ⛔ THIS CASE USED TO EDIT THE TRACKED FILE AND RESTORE IT ON THE NEXT LINE. A `kill`, a
# Ctrl-C or two runs at the same time could leave the REAL gate with an empty list — that is, the leg
# that checks integrity altering the input authority of its own subject. The adversarial contrast
# pointed it out and the class that `lint:git-env` watches confirms it. Now the gate is pointed
# at a DISPOSABLE allowlist through an environment variable and the tree's file is not touched.
ran=$((ran + 1))
tmp_allow="$WORK/allow-empty"; printf '# only a comment\n' > "$tmp_allow"
out="$(OLIVARES_COCKPIT_ALLOWLIST="$tmp_allow" bash "$GATE" "$clean" 2>&1)"; rc=$?
# Same reason as above: `case` instead of a pipe, so that a hit cannot exit 141.
if [ "$rc" = 2 ] && case "$out" in *"ZERO literals"*) true ;; *) false ;; esac; then
	echo "  ✓ empty allowlist → 2 (does not report anything as clean)"; pass=$((pass + 1))
else
	echo "  ✗ empty allowlist: rc=$rc"; echo "$out" | sed 's/^/      /'; fail=$((fail + 1))
fi

if [ "${OLIVARES_COCKPIT_STRINGS_REAL:-1}" = "1" ]; then
	echo "REAL (community build + binary mutation)"
	if ! command -v go >/dev/null 2>&1; then
		echo "  ! no Go toolchain: real cases did NOT run (this is NOT a pass)"
		fail=$((fail + 1))
	else
		bin="$WORK/olivares-community"
		# The same reason as in the gate: a bare `go build` embeds the path of the
		# checkout in every source reference, so this real case used to judge WHERE
		# the repository is. Measured on 2026-09-18 from a working tree whose
		# name carries a marker: ~1950 findings, all paths, and the «real community
		# binary → green» case red. build_olivares_bin is the single definition.
		if ! ( . "$ROOT/scripts/lib/build-bin.sh" && build_olivares_bin "$bin" ) 2>"$WORK/build.err"; then
			echo "  ! community binary did not build: real cases did NOT run"
			sed 's/^/      /' "$WORK/build.err"
			fail=$((fail + 1))
		else
			check "real community binary → green" 0 "OK" "$bin"
			# MUTATION: append a private literal to a COPY of the real binary. Appending
			# past the ELF image does not change what the program does, and it is exactly
			# what the gate's discovery reads — the string table.
			mutbin="$WORK/olivares-community-mutated"
			cp "$bin" "$mutbin"
			printf '\n/v1/m/session-cockpit/input-sessions\n' >> "$mutbin"
			check "community binary + private literal → red" 1 "OUTSIDE THE ALLOWLIST" "$mutbin"
		fi
	fi
else
	echo "REAL: SKIPPED by OLIVARES_COCKPIT_STRINGS_REAL=0 — this run does NOT cover the binary"
fi

echo
echo "cases run: $ran · passed: $pass · failed: $fail"
[ "$ran" -gt 0 ] || { echo "battery: examined ZERO cases — that is not a pass" >&2; exit 2; }
[ "$fail" -eq 0 ] || exit 1
exit 0
