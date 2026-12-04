#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# check-format-docs.sh — occurrence-aware guard for the OTLP export-token remap
# in LIVE documentation.
#
# Since the remap, on every surface (source of truth: sdk/siemwire/catalog.go):
#
#   otlp            = the complete, postable OTLP/HTTP JSON ExportLogsServiceRequest
#   otlp_envelope   = an exact byte-for-byte alias of otlp
#   otlp_log_record = the bare one-LogRecord-per-line projection (ledger pull export only)
#
# This script FAILS when live documentation still carries the pre-remap
# vocabulary. It is occurrence-aware, not blanket: every pattern below names a
# specific stale claim, and the exemptions state why a matching line is not one.
# The pattern set was hardened by the 2026-07-27 sweep itself, which
# adjudicated all 683 live occurrences and reported the spellings the first
# revision missed (backtick-separated lists, natural-language enumerations,
# truncated pre-LEEF lists, localized glosses). Plain grep on purpose — it must
# run in any build environment, ripgrep or not.
#
# Deliberate non-patterns, so the guard does not cry wolf:
#   - Uppercase family naming ("CEF/LEEF/syslog/OTLP/OCSF") is prose, not a
#     token enumeration; token patterns are lowercase and case-sensitive.
#   - Loose "open formats" enumerations (docs/trust/vendor-viability.md) assert
#     nothing about the remap.
# Known limit: a stale gloss wrapped across two physical lines (seen once in a
# CJK file) evades single-line grep; the sweep fixed the one instance, and the
# per-language phrase fragments below are chosen to sit inside one line.
#
# Frozen zones are exempt on purpose — they describe the state at their date:
#   docs-site/src/content/docs/2026-06/**   (published snapshot)
#   **, docs/superpowers/**   (dated research/design artifacts)
#   sessions/**, design/**                  (dated engineering logs and audit reports)
#   ESTADO-PROYECTO.md                      (dated status journal, not product docs)
#   (dated gap register: entries quote
#                                            historical code states as evidence;
#                                            its one live caveat was fixed by
#                                            the sweep before this exemption)
#
# scripts/format-docs-allow.txt carries the adjudicated exceptions: past-tense
# historical narrative (CHANGELOG bug entries) that truthfully quotes pre-remap
# spellings and that no pattern can tell from a stale present-tense claim.
set -euo pipefail
d=   # cleared before the trap: an exit before the assignment removes nothing of the caller's
trap 'rm -rf -- "${d:-}"' EXIT   # every exit, success or not
cd "$(dirname "$0")/.."

# ⛔ GIT ENVIRONMENT ISOLATION — required by `lint:git-env` of any script that pairs `mktemp -d`
# with git, and here it is not bureaucracy: the self-test below RUNS this very script inside a
# temporary tree, and an inherited `GIT_DIR` would make any git in that tree operate on ANOTHER
# repository. It is the repo's mechanism, already audited over 30 members.
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "FATAL: cannot source $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
unset _olivares_git_env

# ⛔ SELF-TEST: the anti-vacuity guard is tested in BOTH directions, or it tests nothing.
# The header of this file already warned —«the only figure that would have betrayed an empty sweep
# is the occurrence total near the end of this file, and that is computed by this same function
# and MERELY PRINTED»—. It was printed and not enforced: measured on 2026-08-15 with the script copied to
# an empty tree, it printed «occurrences: 0» and answered **OK, rc=0**.
#
# The decoy goes under $HOME because /tmp is mounted noexec in the container (execve → 126).
if [ "${1:-}" = "--selftest" ]; then
	_sut="$(cd "$(dirname "$0")" && pwd)/$(basename "$0")"
	_ok=0; _ko=0
	_case() { # <expected rc> <description> <doc content, empty = none>
		local want="$1" label="$2" body="${3:-}" d rc
		d="$(mktemp -d "${TMPDIR_SELFTEST:-${HOME:-${TMPDIR:-/tmp}}}/.fdst.XXXXXX")"
		mkdir -p "$d/scripts" "$d/docs"
		cp "$_sut" "$d/scripts/" && chmod +x "$d/scripts/$(basename "$0")"
		cp "$(dirname "$_sut")/format-docs-allow.txt" "$d/scripts/" 2>/dev/null || true
		# ⛔ The isolation library TRAVELS with the decoy: this script sources it on startup, so
		#    without it the inner copy exits 2 with «cannot source» and the case would measure that instead of
		#    what it says it measures. The self-test itself caught it by going 1/1.
		mkdir -p "$d/scripts/lib"
		cp "$(dirname "$_sut")/lib/git-env.sh" "$d/scripts/lib/" 2>/dev/null || true
		if [ -n "$body" ]; then printf '%s\n' "$body" > "$d/docs/x.md"; fi
		# ⛔ `|| rc=$?` and not `; rc=$?`: under `set -e` a subshell that exits ≠0 kills the script
		#    BEFORE the assignment runs. It happened to me twice in this same function —the
		#    other was a `[ … ] && printf` with an empty body—, and both times the symptom
		#    was the same: the self-test printed its header and NO case.
		rc=0
		( cd "$d" && "./scripts/$(basename "$0")" >/dev/null 2>&1 ) || rc=$?
		rm -rf "$d"
		if [ "$rc" -eq "$want" ]; then _ok=$((_ok+1)); printf '  ok    %-52s rc=%s\n' "$label" "$rc"
		else _ko=$((_ko+1)); printf '  FAIL  %-52s expected=%s got=%s\n' "$label" "$want" "$rc"; fi
	}
	echo "check-format-docs self-test"
	_case 2 'a scan with no subject returns COULD NOT CHECK' ''
	# ⛔ NEGATIVE CONTROL: without it, the case above would be satisfied by ALWAYS rejecting.
	_case 0 'a subject without obsolete vocabulary passes' 'The `otlp` field carries the complete envelope.'
	printf 'check-format-docs self-test: %d passed, %d failed\n' "$_ok" "$_ko"
	[ "$_ko" -eq 0 ]
	exit $?
fi

# grep exits 0 with matches, 1 with none and >=2 on ERROR. The trailing `|| true` used to
# make all three the same answer — an empty hit set — so every P1-P4 family reported OK
# and the gate passed. It does not take an exotic grep: measured 2026-08-01 on this very
# tree, GNU grep returns 2 for ANY unreadable file or directory encountered during the
# recursive walk, EVEN WHEN IT ALSO FOUND MATCHES. The only figure that would have
# betrayed an empty sweep is the occurrence total near the end of this file, and that is
# computed by this same function and merely printed.
live_docs() { # any number of grep -e patterns
  local out rc=0
  out="$(grep -rInE "$@" \
    --include='*.md' --include='*.mdx' \
    --exclude-dir=2026-06 --exclude-dir=research --exclude-dir=superpowers \
    --exclude-dir=sessions --exclude-dir=design --exclude-dir=node_modules \
    --exclude-dir=.git --exclude-dir=.export-tmp \
    --exclude=ESTADO-PROYECTO.md \
    --exclude=12-GAPS-Y-ROADMAP-ENTERPRISE.md \
    .)" || rc=$?
  if [ "$rc" -ge 2 ]; then
    echo "check-format-docs: the documentation sweep failed (grep exit ${rc});" >&2
    echo "  the live-doc vocabulary is UNVERIFIED. Refusing to report a clean tree." >&2
    exit 2
  fi
  # ⛔ WITH A TRAILING NEWLINE, AND THAT CHANGES THE NUMBER THIS GATE PUBLISHES. `printf '%s'` does not leave one, and
  # the total is computed with `wc -l`, which counts NEWLINES: the census always counted ONE TOO FEW.
  # Measured on 2026-08-15 with fabricated trees of 1, 2 and 3 occurrences → it reported 0, 1 and 2. With
  # a SINGLE occurrence the tree read as EMPTY, which is the worst of the three: without the
  # anti-vacuity guard it gave «clean», and with it it would give «could not look» on a tree that does have a
  # subject. The real figure for this repository is 840, not 839.
  #
  # The empty case is told apart by hand: `printf '%s\n' ""` would emit ONE blank line and `wc -l`
  # would count 1 on a sweep with no results, which is the symmetric error.
  if [ -n "$out" ]; then printf '%s\n' "$out"; fi
}

# allowed drops the adjudicated historical-narrative lines listed in
# scripts/format-docs-allow.txt (comments and blanks stripped).
allowed() { grep -vFf <(grep -vE '^#|^$' scripts/format-docs-allow.txt) || true; }

# other_surface drops the OTHER surfaces' legitimate adjacencies — narrowly, so
# a stale ledger list cannot hide behind an unrelated mention of another token
# on the same line (a review mutation proved the first, token-presence version
# of this exemption had exactly that hole). Exempt are: the eventing list's
# otlp_envelope→json tail (within a short window, covering separators and the
# "or"/CJK-comma spellings), the notification list's ocsf→asim tail, and the
# ledger list's own otlp_envelope→otlp_log_record adjacency.
#
# That third leg is WINDOWED for the same reason as the other two. It used to be
# a bare token-presence test, which a contrast round proved blind: a stale list
# that merely NAMES the projection token elsewhere on the line ("accepts
# `cef|…|otlp_envelope|ocsf`; `otlp_log_record` is not offered") escaped the whole
# family. A correct post-remap ledger list always carries the token INSIDE the
# enumeration, right after otlp_envelope — that adjacency is the exemption.
other_surface() {
  grep -vE 'otlp_envelope.{0,12}json|ocsf.{0,8}asim|otlp_envelope.{0,8}otlp_log_record' || true
}

# projection_owned drops a GLOSS line only when the bare-projection claim on it
# actually BELONGS to otlp_log_record — the one sentence the post-remap contract
# requires docs to write. Ownership is same-CLAUSE adjacency, in either order:
#
#   token then claim — "`otlp_log_record` is still the bare LogRecord projection"
#   claim then token — "…the bare LogRecord projection its own `otlp_log_record` token"
#
# with no sentence boundary between them. That boundary is the whole discriminator:
# the stale shape this replaces wears the token as camouflage in a SEPARATE clause
# ("The `otlp` format is a bare LogRecord projection; `otlp_log_record` is
# unrelated"), which the previous bare token-presence exemption let through and a
# contrast round proved blind. Commas do not separate — a trailing appositive
# ("…under its own token, `otlp_log_record`") still owns the claim.
#
# Implemented with grep, not awk, deliberately: mawk's regex engine does not match
# the multibyte CJK gloss patterns that grep -E matches (measured — match() returns
# 0 on the very line grep selected), so a position test in awk would silently exempt
# nothing in exactly the languages the sweep worked hardest on. One engine, one
# answer. $1 = the ERE its family matched on.
projection_owned() { # $1 = family ERE
  grep -vE "otlp_log_record[^.;]{0,160}(${1})|(${1})[^.;]{0,160}otlp_log_record" || true
}

# join_re renders a family's `-e pat -e pat` argument list as one ERE, so the
# position test above matches on exactly what the family matched on — no second,
# drifting copy of the patterns.
join_re() {
  local out="" p
  for p in "$@"; do
    [ "$p" = "-e" ] && continue
    if [ -z "$out" ]; then out="$p"; else out="$out|$p"; fi
  done
  printf '%s' "$out"
}

fail=0
report() { # $1 = pattern id, $2 = hits
  if [ -n "$2" ]; then
    echo "STALE[$1]:"
    echo "$2"
    fail=1
  fi
}

# P1 — pre-remap ledger token lists. Separators cover pipes (plain and escaped),
# slashes, commas, spaces, backticks and the CJK comma; natural-language
# enumerations bridge the last two tokens with a conjunction. The post-remap
# ledger list interposes otlp_log_record (exempt via other_surface), and the
# other surfaces' legitimate adjacencies are exempted narrowly there too.
# The list-ENDS-at-otlp patterns are anchored to end-of-line without a trailing
# comma: a correct seven-token list wrapped mid-enumeration ends its first
# physical line "`otlp`," (continuation), while a stale list truncated at otlp
# ends the claim there.
P1=(
  -e 'otlp_envelope[`\\ |/,、]{1,6}ocsf'
  -e 'otlp_envelope`?[^a-z_]{0,3}(and|und|y|et|и|和)[^a-z_]{0,3}`?ocsf'
  -e 'otlp[`\\ |/,、]{1,6}ocsf'
  -e 'cef[`\\|/, ]{1,4}syslog[`\\|/, ]{1,4}otlp'
  -e 'syslog[`\\|/,、 ]{1,4}otlp`?[.)]*$'
  -e ' (or|oder|ou|или|或) `?otlp`?[.)]*$'
)
p1=$(live_docs "${P1[@]}" | other_surface | allowed)
report P1-stale-ledger-token-list "$p1"

# P2 — the pre-remap "bare projection or postable request envelope" gloss, both
# halves, all seven languages, backticked or not. Post-remap prose may still
# describe the bare projection — but only while naming its token on the line.
P2=(
  -e 'bare .{0,2}LogRecord.{0,2} projection'
  -e 'bare (LogRecord )?projection'
  -e 'reine (LogRecord-)?Projektion'
  -e 'projection simple (de LogRecord|ou )'
  -e 'proyecci.{1,2}n simple (de LogRecord|o )'
  -e 'прост(ая|ой) проекци[^ ]*( LogRecord| или)'
  -e '素の ?(LogRecord ?射影|プロジェクション)'
  -e '裸.{0,6}投影'
  -e 'o(r|der) post(able|bare)[^.]{0,30}[Ee]nvelope'
  -e 'envoltorio de request posteable'
  -e 'enveloppe de requête postable'
  -e 'POST 可能なリクエスト・エンベロープ'
  -e 'отправляемый конверт запроса'
  -e '可 POST 的请求信封'
)
p2=$(live_docs "${P2[@]}" | projection_owned "$(join_re "${P2[@]}")" | allowed)
report P2-bare-projection-gloss "$p2"

# P3 — claims that the otlp token is not postable, that only otlp_envelope is,
# or that the alias is a different thing than its canonical form; plus the
# present-tense persistence variants and the proto-type spelling of the
# bare-shape claim.
P3=(
  -e 'otlp.{0,80}is a LogRecord projection'
  -e 'not an .?ExportLogsServiceRequest.? body'
  -e 'otlp_envelope.{0,40}is the postable one'
  -e '(stays|remains|is still) a bare'
  -e 'enviable es .otlp_envelope'
  -e 'publiable est .otlp_envelope'
  -e 'Sendefähig ist .otlp_envelope'
  -e 'Отправляемый вариант.{0,4}.otlp_envelope'
  -e 'POST 可能なのは .otlp_envelope'
  -e '投递的是 .otlp_envelope'
  # language-data-begin: localized phrases this gate looks for in the localized documentation
  -e 'otlp_envelope.\).{0,4}\|.{0,4}(OTLP/HTTP|Requête|Petición|Запрос экспорта|エクスポートリクエスト|导出请求)'
  # language-data-end
  -e 'logspb\.LogsData. real'
)
# language-data-begin: localized phrases this gate looks for in the localized documentation
ALIAS_DENIAL='two different things|zwei verschiedene Dinge|dos cosas distintas|deux choses différentes|разные вещи|別物|两样东西'
# language-data-end
p3a=$(live_docs "${P3[@]}" | projection_owned "$(join_re "${P3[@]}")" | allowed)
p3b=$(live_docs -e 'otlp_envelope' | { grep -E "$ALIAS_DENIAL" || true; } \
  | projection_owned "$ALIAS_DENIAL" | allowed)
# Join with a newline and drop the blank one, so two non-empty halves cannot glue
# the last hit of the first onto the first hit of the second: $(...) strips the
# trailing newline, and the operator reads the evidence this guard exists to print.
p3=$(printf '%s\n%s\n' "$p3a" "$p3b" | { grep -v '^$' || true; })
report P3-otlp-not-postable-claim "$p3"

# P4 — stale alias-scope and enum-drift claims: post-remap the alias holds on
# EVERY surface, and the OpenAPI enum derives from the engine registry.
P4=(
  -e 'DIFFER only on the ledger export'
  -e 'alias.{0,20}de .otlp. aqu'
  # language-data-begin: localized phrases this gate looks for in the localized documentation
  -e 'pero el motor también sirve'
  # language-data-end
)
p4=$(live_docs "${P4[@]}" | projection_owned "$(join_re "${P4[@]}")" | allowed)
report P4-alias-scope-claim "$p4"

# ---- SELF-TEST: the guard must still CATCH the known stale families and must
# still PASS the canonical correct spellings. A pattern or exemption edit that
# breaks either direction fails the run on its own — a review mutation proved
# the first exemption was broad enough to hide a real stale list, so blindness
# is treated as a failure, not a silent pass.
scan1() { printf '%s\n' "$1" | { grep -E "${P1[@]}" || true; } | other_surface; }
scan2() { printf '%s\n' "$1" | { grep -E "${P2[@]}" || true; } | projection_owned "$(join_re "${P2[@]}")"; }
scan3() { printf '%s\n' "$1" | { grep -E "${P3[@]}" || true; } | projection_owned "$(join_re "${P3[@]}")"; }
scan3b() { printf '%s\n' "$1" | { grep -E 'otlp_envelope' || true; } | { grep -E "$ALIAS_DENIAL" || true; } | projection_owned "$ALIAS_DENIAL"; }
scan4() { printf '%s\n' "$1" | { grep -E "${P4[@]}" || true; } | projection_owned "$(join_re "${P4[@]}")"; }
must_flag() { # $1 = family, $2 = probe line, $3 = scan result
  if [ -z "$3" ]; then
    echo "SELF-TEST BLIND[$1]: $2"
    fail=1
  fi
}
must_pass() { # $1 = family, $2 = probe line, $3 = scan result
  if [ -n "$3" ]; then
    echo "SELF-TEST FALSE-POSITIVE[$1]: $2"
    fail=1
  fi
}

probe='SIEM/ITSM push (CEF/LEEF/syslog/OTLP (bare LogRecord projection or postable request envelope)/OCSF)'
must_flag P2-en "$probe" "$(scan2 "$probe")"
probe='SIEM/ITSM-Push (CEF/LEEF/syslog/OTLP (reine LogRecord-Projektion oder postbare Request-Envelope)/OCSF)'
must_flag P2-de "$probe" "$(scan2 "$probe")"
probe='or an {"export_complete":true,...} JSON line for `otlp`/`ocsf`.'
must_flag P1-terminator "$probe" "$(scan1 "$probe")"
probe='Ledger export accepts cef|leef|syslog|otlp|otlp_envelope|ocsf; eventing also supports json.'
must_flag P1-review-mutation "$probe" "$(scan1 "$probe")"
probe='**`otlp` and `otlp_envelope` are two different things, on purpose.**'
must_flag P3-alias-denial "$probe" "$(scan3b "$probe")"
probe='The `otlp` format is a LogRecord projection — one JSON object per line.'
must_flag P3-not-postable "$probe" "$(scan3 "$probe")"
probe='the two DIFFER only on the ledger export'
must_flag P4-alias-scope "$probe" "$(scan4 "$probe")"
# The camouflage shapes: a stale claim that NAMES the projection token elsewhere on
# the line. The bare token-presence exemption swallowed both; the windowed P1 leg and
# projection_owned exist to catch them, and these two probes are what prove it.
probe='Ledger export accepts `cef|leef|syslog|otlp|otlp_envelope|ocsf`; `otlp_log_record` is not offered.'
must_flag P1-projection-camouflage "$probe" "$(scan1 "$probe")"
probe='The `otlp` ledger format is a bare LogRecord projection; `otlp_log_record` is unrelated.'
must_flag P2-projection-camouflage "$probe" "$(scan2 "$probe")"

probe='Ledger export accepts `cef|leef|syslog|otlp|otlp_envelope|otlp_log_record|ocsf` (default `cef`).'
must_pass ledger-seven "$probe" "$(scan1 "$probe")$(scan2 "$probe")"
probe='Eventing sink accepts `ocsf|cef|leef|syslog|otlp|otlp_envelope|json` (default `ocsf`).'
must_pass eventing-list "$probe" "$(scan1 "$probe")"
probe='Notification connectors accept `json|cef|leef|syslog|otlp|otlp_envelope|ocsf|asim`.'
must_pass notification-list "$probe" "$(scan1 "$probe")"
probe='Supported `format` values are `cef`, `leef`, `syslog`, `otlp`,'
must_pass wrapped-continuation "$probe" "$(scan1 "$probe")"
probe='still exists as the bare `LogRecord` projection under its own token, `otlp_log_record`.'
must_pass gloss-names-token "$probe" "$(scan2 "$probe")"
# Shape (a) of projection_owned: the token OWNS the claim by preceding it. P3 carried
# no token exemption at all before, so this correct sentence used to fail the gate.
probe='`otlp_log_record` is still the bare `LogRecord` projection, and it is not postable.'
must_pass projection-owns-claim "$probe" "$(scan2 "$probe")$(scan3 "$probe")"
probe='`otlp` and `otlp_envelope` carry the envelope; `otlp_log_record` is the bare projection.'
must_pass token-first-gloss "$probe" "$(scan2 "$probe")"

total=$(live_docs -ie '\botlp' | wc -l)
echo "info: live-doc OTLP-token occurrences (all verdicts): ${total}"

# ⛔ AN EMPTY CENSUS IS NOT CLEAN DOCUMENTATION: IT IS A CENSUS THAT STOPPED FINDING A SUBJECT.
# Measured on 2026-08-15 with the script copied to an empty tree: it printed «occurrences: 0» and
# answered **OK with rc=0**. This file already protects itself from `grep` FAILING (above), but not from
# finding NOTHING, which is the silent form of the same failure — and the worst, because the green
# travels to the machine all the same.
#
# The threshold is 1 on purpose, not a round number: what is asserted is that the sweep has a
# subject, not how much subject. This repository has 839 occurrences today; any specific figure
# would age and fail again for a reason other than the one it measures.
if [ "${total:-0}" -eq 0 ]; then
  echo "check-format-docs: COULD NOT CHECK: the scan found no occurrence of" >&2
  echo "  \`otlp\` in live documentation. An empty scan cannot verify the tree:" >&2
  echo "  it may be the wrong tree, an --include pattern may no longer match, or the documentation moved." >&2
  exit 2
fi

if [ "$fail" -ne 0 ]; then
  echo "NOT CLEAN: live documentation still carries pre-remap OTLP vocabulary."
  exit 1
fi
echo "OK: no pre-remap OTLP vocabulary in live documentation."
