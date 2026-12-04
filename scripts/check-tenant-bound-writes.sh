#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# check-tenant-bound-writes.sh — in a client file that ALREADY binds the tenant, a write
# that does NOT bind it is a survivor, and without a ratchet the figure can only worsen silently.
#
# WHAT DEFECT IT CLOSES, and the window is narrow on purpose. The normal request is already bounded:
# the client PINS the tenant on entry (web/src/lib/api/client.ts). What stays open is the
# PAUSED MUTATION — offline, retry, network down — that resumes AFTER a tenant
# change and goes out with the new one. `` demonstrates it with an executable witness in
# web/src/features/knowledge/scans-view.test.tsx: offline, click, tenant change, online, and it
# requires the mutation to go out with the tenant that STARTED it.
#
# WHY THIS SCOPE AND NOT «ALL WRITES». Measured on 2026-08-23 on the tip of:
# the tree has ~363 write calls in production and only ~30 bound. A ratchet over
# those 363 would be born with ~330 exemptions, and a list of three hundred exceptions is not a ratchet:
# it is a shopping list nobody rereads. The scope that DOES work is «where the work was already
# done»: NINE files import the mechanism and inside them there are 165 writes. There the defect
# is not theoretical -- `finops/api.ts` binds `ingestOutcome` and leaves `createBudget`, `updateBudget` and
# `deleteBudget` unbound, three lines further down, because the population of the fix came from a census
# of CACHE KEYS and not from the class of the defect.
#
# And IT GROWS ON ITS OWN, which is the property that makes it cheap: the day someone binds the first write
# of another file, that file enters the scope and its sisters are covered by the same
# rule. The scope is widened by the WORK, not by a list someone has to remember to touch.
#
# THE OPERATING RULE, SINGLE FOR THE WHOLE CONSOLE (adjudicated by PLAN, 2026-08-23T10:54Z):
#
#     NO RESUMPTION LANDS ON A DIFFERENT TENANT THAN THE ONE THAT REQUESTED IT.
#
# ⚠ And it is met by TWO different paths, which must not be unified -- unifying them would be a
# regression, and it came close to being adjudicated:
#
#   · if the tenant TRAVELS WITH THE REQUEST (`TenantRequestOptions`), the paused mutation carries it
#     with it and RESUMES: it lands where it was requested, without bothering the operator.
#   · if the resumption is a NEW CALL that only keeps `vars` -- the case of the privileged
#     hook, `web/src/lib/hooks/use-privileged-mutation.ts:160-165` -- the origin tenant
#     does NOT travel, so the only correct way out is to REJECT AND WARN (`:236-247`).
#
# They are not two policies for the same fact: they are two CAPABILITIES. A component that refuses is not
# choosing to refuse; it cannot do anything else. Whoever reads only one of the two halves will conclude that
# the console contradicts itself -- this author concluded it, published it, and had to retract it.
#
# THE RULE OF THIS GATE, which is how the one above is measured on the first path: in a file that
# imports `TenantRequestOptions`, every write carries it -- or is in `exempt()` with its reason written down.
#
# THREE ANSWERS: 0 clean / 1 there are survivors / 2 COULD NOT CHECK.
set -uo pipefail
export LC_ALL=C

cannot_check() { printf 'check-tenant-bound-writes: 2 COULD NOT CHECK — %s\n' "$*" >&2; exit 2; }
ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)" || cannot_check "cannot resolve the root"

MECHANISM='TenantRequestOptions'
WRITE_CALL='http\.(post|put|patch|delete|putRaw|postWithMeta|putWithMeta|patchWithMeta|deleteWithMeta)'

# EXEMPT writes, each with its reason, live in a data file: one line per write,
# `<file>:<name><TAB><reason, naming the engine file:line that shows the write holds no tenant
# data>`, under the section of its source file. An exemption without a reason is a hole with a
# nice name: it exempts nothing, and the run names it (see the selftest).
EXEMPTIONS="${OLIVARES_TBW_EXEMPTIONS:-docs/tenant-bound-writes-exemptions.txt}"
case "$EXEMPTIONS" in /*) EXEMPTIONS_ABS="$EXEMPTIONS" ;; *) EXEMPTIONS_ABS="$ROOT/$EXEMPTIONS" ;; esac
EXEMPT_LIST=""
REASONLESS=""
if [ -f "$EXEMPTIONS_ABS" ]; then
	while IFS= read -r l || [ -n "$l" ]; do
		case "$l" in ''|'#'*) continue ;; esac
		key="${l%%$'\t'*}"
		reason=""
		[ "$key" != "$l" ] && reason="${l#*$'\t'}"
		if [ -z "${reason//[[:space:]]/}" ]; then
			REASONLESS="${REASONLESS}${key}
"
			continue
		fi
		EXEMPT_LIST="${EXEMPT_LIST}${key}
"
	done < "$EXEMPTIONS_ABS"
fi
exempt() {
	case $'\n'"$EXEMPT_LIST" in
	*$'\n'"$1"$'\n'*) return 0 ;;
	esac
	return 1
}

# ─────────────────────────────────────────────────────────────────────────────────────────────
# THE FILES THAT MUST HAVE ADOPTED IT, whether or not they name the mechanism yet.
#
# ⛔ ADOPTION ALONE LEFT THE BUSINESS OVERLAY'S SEAMS OUT. Measured on 2026-11-15 (the review of
# the overlay's own tenant fix): the overlay calls red-team, governance, identity, capabilities
# and claude-policy write functions from mutations that a tenant switch can resume, and none
# of those five clients named TenantRequestOptions, so the census never opened them and this
# check said CLEAN over every one. Like IRREVERSIBLE below, this is a short list chosen by hand,
# by consequence: the clients whose writes another tree calls. A file listed here is in the
# scope from the start, so a write in it that takes no tenant is a finding at once.
MUST_ADOPT_DEFAULT="features/capabilities/api.ts features/claude-policy/api.ts features/governance/api.ts features/identity/api.ts features/redteam/api.ts"
# Read at each call, not once at the top, so a selftest cell can set it for one census.
must_adopt() {
	case " ${OLIVARES_TBW_MUST_ADOPT-$MUST_ADOPT_DEFAULT} " in
	*" $1 "*) return 0 ;;
	esac
	return 1
}

# The callee's own exemptions. When the overlay runs this check, EXEMPTIONS is the overlay's
# file and the functions it calls live here, in this tree: a write exempt here (a person's own
# sign-in, a system route) is exempt for every caller.
# Read when callees() starts, so a selftest cell can name its own file.
load_callee_exemptions() {
	local file="${OLIVARES_TBW_CALLEE_EXEMPTIONS:-$ROOT/docs/tenant-bound-writes-exemptions.txt}" l key reason
	CALLEE_EXEMPT_LIST="$EXEMPT_LIST"
	[ -f "$file" ] || return 0
	while IFS= read -r l || [ -n "$l" ]; do
		case "$l" in ''|'#'*) continue ;; esac
		key="${l%%$'\t'*}"
		[ "$key" != "$l" ] || continue
		reason="${l#*$'\t'}"
		[ -n "${reason//[[:space:]]/}" ] || continue
		CALLEE_EXEMPT_LIST="${CALLEE_EXEMPT_LIST}${key}
"
	done < "$file"
}
callee_exempt() {
	case $'\n'"$CALLEE_EXEMPT_LIST" in
	*$'\n'"$1"$'\n'*) return 0 ;;
	esac
	return 1
}

# Who owns the write at line `$2`: `<line>:<name>` of the top-level function it sits in, else of
# the nearest two-space property above it. A write inside a module-level helper (`function
# send(intent: WorkIntent, ...)`, compliance's `postDocument`) used to be named after the
# helper's own parameter line (`headers:`, `document:`), so the window missed the parameter
# that carries the tenant.
# A function also ends at the next top-level declaration: one with no body closed by `}` at
# column 0 (an empty one-liner, an overload, a `declare`) must not own every write after it.
# ⛔ Literal two spaces, never `{2}`: this box's awk is mawk, which has no interval expressions.
owner_of() {
	awk -v last="$2" '
		NR<=last && fl && NR>fl && /^(}|(export|const|let|var|type|interface|class|enum|declare|import|abstract)[[:space:]])/ { closed=1 }
		NR<=last && /^(export[[:space:]]+)?(async[[:space:]]+)?function[[:space:]]/ { fl=NR; fn=$0; closed=0 }
		NR<=last && /^  [a-zA-Z_][a-zA-Z0-9_]*:/ { line=NR; nom=$0 }
		END {
			if (fl && !closed) {
				sub(/^(export[[:space:]]+)?(async[[:space:]]+)?function[[:space:]]+/,"",fn)
				sub(/[^a-zA-Z0-9_].*/,"",fn)
				print fl ":" fn
				exit
			}
			if (nom!="") { sub(/^[[:space:]]*/,"",nom); sub(/:.*/,"",nom); print line ":" nom }
		}
	' "$1"
}

# The local names a file gives the mechanism: a `type X = TenantRequestOptions & ...`, or an
# interface that extends it or types a field with it (`tenant: TenantRequestOptions['tenant']`).
# A write whose signature takes one of them carries the tenant the same way: communications
# (`MutationOptions`), skills (`ActionRequest`) and work (`WorkIntent`) were reported for the
# spelling, not for the binding. Defined in the SAME file only: a name imported from elsewhere
# is not followed.
# ⛔ It must CARRY the tenant, not merely name it: comments are stripped first, an
# `Omit<TenantRequestOptions, ...>` or a `Pick` without 'tenant' (its only key) does not count, and
# a type ends at the first column-0 line that does not continue it, so the doc comment or signature
# of the next declaration is not read as its body.
#
# The same reader also lists the DIRECT client writes (`apifetch` mode, see `write_lines`), so both
# readings strip comments one way.
tbw_read() {
	OLIVARES_TBW_MODE="$1" OLIVARES_TBW_FILE="$2" python3 - <<'PY'
import os, re
try:
    raw = open(os.environ["OLIVARES_TBW_FILE"], encoding="utf8").read()
except OSError:
    raise SystemExit(0)
# strip // and /* */ comments outside string and template literals, keeping newlines
out, i, q, n = [], 0, None, len(raw)
while i < n:
    c = raw[i]
    if q:
        out.append(c)
        if c == '\\' and i + 1 < n:
            out.append(raw[i + 1]); i += 2; continue
        # a quote or apostrophe string ends at its line (JSX text such as `Don't` opens none)
        if c == q or (c == '\n' and q != '`'):
            q = None
        i += 1
    elif c in '\'"`':
        q = c; out.append(c); i += 1
    elif raw.startswith('//', i):
        while i < n and raw[i] != '\n':
            i += 1
    elif raw.startswith('/*', i):
        j = raw.find('*/', i + 2)
        j = n if j < 0 else j + 2
        out.append('\n' * raw.count('\n', i, j)); i = j
    else:
        out.append(c); i += 1
s = ''.join(out)
if os.environ["OLIVARES_TBW_MODE"] == "optional":
    # `<line>:<source line>` of each declaration that lets a call leave the tenant out: an
    # optional parameter or field typed with the mechanism (`request?: TenantRequestOptions`, also
    # inside an intersection), a `Partial` of it, or the mechanism widened with `undefined`.
    lines = raw.split('\n')
    seen = set()
    for pat in (r'\?\s*:\s*(?:Partial\s*<\s*)?TenantRequestOptions\b',
                r'\bPartial\s*<\s*TenantRequestOptions\b',
                r'\bTenantRequestOptions\s*\|\s*(?:null\s*\|\s*)?undefined\b',
                r'\bundefined\s*\|\s*(?:null\s*\|\s*)?TenantRequestOptions\b'):
        for m in re.finditer(pat, s):
            n = s.count('\n', 0, m.start()) + 1
            if n not in seen:
                seen.add(n)
    for n in sorted(seen):
        print('%d:%s' % (n, lines[n - 1]))
    raise SystemExit(0)
if os.environ["OLIVARES_TBW_MODE"] == "apifetch":
    # `<line>:<source line>` of each apiFetch/apiFetchRaw/apiFetchWithMeta call whose options carry
    # a write method. The call ends at its closing parenthesis, so a method lines below counts.
    # No method, or a literal GET/HEAD, is a read; a method the check cannot read is a write.
    lines = raw.split('\n')
    for m in re.finditer(r'\bapiFetch(?:Raw|WithMeta)?\s*(?:<[^()]*?>)?\s*\(', s):
        i, depth, q = m.end(), 1, None
        while i < len(s) and depth:
            c = s[i]
            if q:
                if c == '\\':
                    i += 1
                elif c == q:
                    q = None
            elif c in '\'"`':
                q = c
            elif c == '(':
                depth += 1
            elif c == ')':
                depth -= 1
            i += 1
        method = re.search(r'\bmethod\b\s*(?::\s*([^,}\n]*))?', s[m.end():i])
        if not method:
            continue
        if re.fullmatch(r'\s*[\'"`](GET|HEAD)[\'"`]\s*', method.group(1) or ''):
            continue
        n = s.count('\n', 0, m.start()) + 1
        print('%d:%s' % (n, lines[n - 1]))
    raise SystemExit(0)
def carries(body):
    body = re.sub(r'Omit\s*<\s*TenantRequestOptions\b[^>]*>', '', body)
    body = re.sub(r"Pick\s*<\s*TenantRequestOptions\s*,(?![^>]*['\"]tenant['\"])[^>]*>", '', body)
    return re.search(r'\bTenantRequestOptions\b', body) is not None
names = set()
for m in re.finditer(r'^(?:export\s+)?type\s+(\w+)\b[^=\n]*=', s, re.M):
    rest = s[m.end():]
    end = re.search(r'\n(?=[^\s&|}\])>])', rest)
    body = rest[:end.start()] if end else rest
    if carries(body):
        names.add(m.group(1))
for m in re.finditer(r'^(?:export\s+)?interface\s+(\w+)[^{]*\{', s, re.M):
    i, depth = m.end(), 1
    while i < len(s) and depth:
        if s[i] == '{':
            depth += 1
        elif s[i] == '}':
            depth -= 1
        i += 1
    if carries(s[m.start():i]):
        names.add(m.group(1))
names.discard('TenantRequestOptions')
print('\n'.join(sorted(names)))
PY
}
mechanism_aliases() { tbw_read aliases "$1"; }

# Each write call of a file as `<line>:<source line>`, in line order: the `http.*` writes, and the
# direct `apiFetch*` calls with a write method (knowledge `importMemory` posts its bundle through
# `apiFetch`, console `fetchSupportBundle` through `apiFetchRaw`; the `http.*` pattern saw neither).
write_lines() {
	{
		grep -nE "$WRITE_CALL" "$1" 2>/dev/null
		tbw_read apifetch "$1"
	} | sort -t: -k1,1n -u
}

# Does the signature carry the mechanism, or a local alias of it? `$1` signature, `$2` aliases (one per line).
signature_bound() {
	case "$1" in *"$MECHANISM"*) return 0 ;; esac
	local a
	while IFS= read -r a; do
		[ -n "$a" ] || continue
		[[ "$1" =~ (^|[^A-Za-z0-9_])${a}([^A-Za-z0-9_]|$) ]] && return 0
	done <<< "$2"
	return 1
}

# Walks a source directory and lists `file:line:name` for each unbound write
# inside a file that ALREADY uses the mechanism.
census() {
	local root="$1"
	[ -d "$root" ] || { printf 'missing %s\n' "$root" >&2; return 2; }
	local f rel n line name findings=0 seen=0 files_with_mechanism=0
	while IFS= read -r f; do
		[ -n "$f" ] || continue
		case "$f" in *.test.ts|*.test.tsx|*/client.ts) continue ;; esac
		rel="${f#"$root"/}"
		# only files that ALREADY bind, or that must have
		grep -q "$MECHANISM" "$f" 2>/dev/null || must_adopt "$rel" || continue
		files_with_mechanism=$((files_with_mechanism + 1))
		local file_aliases
		file_aliases="$(mechanism_aliases "$f")"
		# each write line, with the name of the property that contains it further up
		while IFS= read -r line; do
			[ -n "$line" ] || continue
			n="${line%%:*}"
			# A comment that NAMES a call is not a call (compliance/api.ts explains
			# «`http.post(path, <string>)` JSON-encodes its body» in a doc comment, and that line was
			# counted as a write of the property above it).
			[[ "${line#*:}" =~ ^[[:space:]]*(\*|//|/\*) ]] && continue
			seen=$((seen + 1))
			# the function signature: from its declaration to the line of the write.
			# If the mechanism appears in that stretch, it is bound.
			# ⛔ TWO LITERAL SPACES, NOT `{2}`. The awk on this box is mawk and does NOT support
			# interval expressions: `/^[[:space:]]{2}…/` matches NOTHING, `nom` stays empty,
			# the `[ -n "$name" ] || continue` below swallows ALL the writes and the gate
			# prints CLEAN over a tree full of survivors. It did: the first version
			# said «CLEAN» on the tip of, where `createBudget` is unbound and verified.
			name="$(owner_of "$f" "$n")"
			[ -n "$name" ] || continue
			local ini="${name%%:*}" prop="${name##*:}" signature
			# ⛔ NO PIPELINE into `grep -q`: under pipefail it returns 141 ON SUCCESS when the
			# producer is still writing. `lint:sigpipe-booleans` catches it, and it caught ME
			# in this very file: it was the only one left, and I wrote it after having
			# fixed the same class twice today in the sibling script.
			signature="$(sed -n "${ini},${n}p" "$f" 2>/dev/null)"
			signature_bound "$signature" "$file_aliases" && continue
			exempt "${rel}:${prop}" && continue
			printf '%s:%s:%s\n' "$rel" "$n" "$prop"
			findings=$((findings + 1))
		done < <(write_lines "$f")
	done < <(find "$root" -type f \( -name '*.ts' -o -name '*.tsx' \) 2>/dev/null | LC_ALL=C sort)
	# ⛔ THREE STATES, NOT TWO, and the difference is the reason for this block to exist.
	# `TenantRequestOptions` is BORN in a later change: on `main` TODAY it exists in no file. A gate that
	# does not find the mechanism and answers «clean» is the class «a blind gate does not fail: it CERTIFIES»
	# — it would read as «every write binds» exactly on the tree where none does. So:
	#   · the mechanism is not in the tree  -> 3, NOT YET APPLICABLE (the caller translates it to 0
	#     with its reason printed; it arms itself the day lands)
	#   · the mechanism is there but I saw no writes -> 2, COULD NOT CHECK
	if [ "$files_with_mechanism" -eq 0 ]; then
		return 3
	fi
	if [ "$seen" -eq 0 ]; then
		printf 'no writes found in %s\n' "$root" >&2
		return 2
	fi
	[ "$findings" -eq 0 ] && return 0 || return 1
}

# ─────────────────────────────────────────────────────────────────────────────────────────────
# THE CALLERS: a call that tsc cannot hold must name its tenant.
#
# ⛔ THE CENSUS ABOVE READS DEFINITIONS, AND TWO KINDS OF WRITE COMPILE WITHOUT A TENANT:
#   · an OPTIONAL `request?: TenantRequestOptions`, kept so the Business overlay compiles until
#     it passes one (the comment beside each names the overlay file);
#   · a write in a must-adopt file that takes no tenant at all (main, before the fix).
# A required parameter needs no reading here: tsc refuses a call without it. For the other two
# only the call shows whether the tenant travels, so the call is read: its arguments name a
# `tenant` or a `request`, or it is reported. A write handed over uncalled (`mutationFn:
# xApi.write`) is reported too: whatever calls it later, its tenant cannot be seen.
#
# `callees API_ROOT` lists `Object.name` for each such write in API_ROOT (this tree's web/src,
# also when the overlay runs the check over its own sources).
callees() {
	local root="$1"
	[ -d "$root" ] || { printf 'missing %s\n' "$root" >&2; return 2; }
	local f rel n line decl ini obj prop signature
	load_callee_exemptions
	while IFS= read -r f; do
		[ -n "$f" ] || continue
		case "$f" in *.test.ts|*.test.tsx|*/client.ts) continue ;; esac
		rel="${f#"$root"/}"
		grep -q "$MECHANISM" "$f" 2>/dev/null || must_adopt "$rel" || continue
		while IFS= read -r line; do
			[ -n "$line" ] || continue
			n="${line%%:*}"
			[[ "${line#*:}" =~ ^[[:space:]]*(\*|//|/\*) ]] && continue
			# the property that holds the write, and the exported object that holds the property
			decl="$(awk -v last="$n" '
				NR > last { exit }
				/^export const [A-Za-z_][A-Za-z0-9_]*[^=]*= *\{/ {
					o = $0; sub(/^export const /, "", o); sub(/[^A-Za-z0-9_].*/, "", o); obj = o
				}
				/^  [a-zA-Z_][a-zA-Z0-9_]*:/ { at = NR; p = $0; sub(/^[[:space:]]*/, "", p); sub(/:.*/, "", p); prop = p }
				END { if (obj != "" && prop != "") print at ":" obj ":" prop }
			' "$f")"
			[ -n "$decl" ] || continue
			ini="${decl%%:*}"; obj="${decl#*:}"; prop="${obj#*:}"; obj="${obj%%:*}"
			signature="$(sed -n "${ini},${n}p" "$f" 2>/dev/null)"
			case "$signature" in
			*"?: $MECHANISM"*) ;;
			*"$MECHANISM"*) continue ;;
			*) must_adopt "$rel" || continue ;;
			esac
			callee_exempt "${rel}:${prop}" && continue
			printf '%s.%s\n' "$obj" "$prop"
		done < <(grep -nE "$WRITE_CALL" "$f" 2>/dev/null)
	done < <(find "$root" -type f -name '*.ts' 2>/dev/null | LC_ALL=C sort)
}

# `callers SRC_ROOT INDEX` lists `file:line:Object.name` for each call of an indexed write in
# SRC_ROOT whose arguments name neither a `tenant` nor a `request`.
callers() {
	local root="$1" index="$2" f rel
	[ -d "$root" ] || { printf 'missing %s\n' "$root" >&2; return 2; }
	# An empty index is not «every call names its tenant»: it is a check that read nothing.
	[ -n "${index//[[:space:]]/}" ] || { printf 'no callee to read in %s\n' "$root" >&2; return 2; }
	local names
	names="$(printf '%s\n' "$index" | LC_ALL=C sort -u | tr '\n' ' ')"
	while IFS= read -r f; do
		[ -n "$f" ] || continue
		case "$f" in *.test.ts|*.test.tsx) continue ;; esac
		rel="${f#"$root"/}"
		# ⛔ mawk: no interval expressions and no gensub; the whole file is one record, read
		# with index() and substr() only. RS is a byte no source file holds.
		awk -v names="$names" -v rel="$rel" '
			BEGIN { RS = "\001"; n = split(names, N, " ") }
			{
				text = $0
				len = length(text)
				for (i = 1; i <= n; i++) {
					name = N[i]
					if (name == "") continue
					off = 0
					while ((p = index(substr(text, off + 1), name)) > 0) {
						pos = off + p
						off = pos + length(name) - 1
						before = pos > 1 ? substr(text, pos - 1, 1) : ""
						after = substr(text, pos + length(name), 1)
						if (before ~ /[A-Za-z0-9_$.]/ || after ~ /[A-Za-z0-9_$]/) continue
						head = substr(text, 1, pos - 1)
						ls = 0
						for (q = pos - 1; q > 0; q--) if (substr(text, q, 1) == "\n") { ls = q; break }
						if (substr(text, ls + 1, pos - ls - 1) ~ /^[ \t]*(\/\/|\*|\/\*)/) continue
						lineno = gsub(/\n/, "", head) + 1
						j = pos + length(name)
						while (j <= len && substr(text, j, 1) ~ /[ \t\n]/) j++
						if (substr(text, j, 1) != "(") {
							print rel ":" lineno ":" name
							continue
						}
						depth = 0
						for (k = j; k <= len; k++) {
							c = substr(text, k, 1)
							if (c == "(") depth++
							else if (c == ")") { depth--; if (depth == 0) break }
						}
						args = substr(text, j + 1, k - j - 1)
						if (args ~ /(^|[^A-Za-z0-9_$])(tenant|request)([^A-Za-z0-9_$]|$)/) continue
						print rel ":" lineno ":" name
					}
				}
			}
		' "$f"
	done < <(find "$root" -type f \( -name '*.ts' -o -name '*.tsx' \) 2>/dev/null | LC_ALL=C sort)
}

# ─────────────────────────────────────────────────────────────────────────────────────────────
# A TENANT THAT A CALL MAY LEAVE OUT, anywhere in the tree.
#
# Every write parameter of TenantRequestOptions is required: a call that names no tenant does not
# compile, so no paused write can resume under whatever tenant is active when it goes out. The
# optional ones that kept the Business overlay compiling are gone, and this keeps a new one from
# reopening the hole: a declaration that lets a call leave the tenant out (`request?:`, a
# `Partial<TenantRequestOptions>`, the mechanism widened with `undefined`) is a finding in any
# file, adopted or not, and it is never exempt. A write that holds no tenant data takes no
# TenantRequestOptions at all and is listed in the exemptions with its reason.
#
# `optional_tenants ROOT` lists `file:line` for each one in ROOT, tests excluded.
optional_tenants() {
	local root="$1" f rel line
	[ -d "$root" ] || { printf 'missing %s\n' "$root" >&2; return 2; }
	while IFS= read -r f; do
		[ -n "$f" ] || continue
		case "$f" in *.test.ts|*.test.tsx) continue ;; esac
		grep -q "$MECHANISM" "$f" 2>/dev/null || continue
		rel="${f#"$root"/}"
		while IFS= read -r line; do
			[ -n "$line" ] || continue
			printf '%s:%s\n' "$rel" "${line%%:*}"
		done < <(tbw_read optional "$f")
	done < <(find "$root" -type f \( -name '*.ts' -o -name '*.tsx' \) 2>/dev/null | LC_ALL=C sort)
}

# ─────────────────────────────────────────────────────────────────────────────────────────────
# SECOND QUESTION: THE IRREVERSIBLE ONES, and it is asked OUTSIDE the adoption scope on purpose.
#
# ⛔ THE SCOPE ABOVE HAS A BLIND SPOT AND IT IS THE WORST POSSIBLE ONE. `census` only looks at files
# that ALREADY import the mechanism (line of the `grep -q "$MECHANISM"`), and that is correct for the
# ratchet -- it grows with the work and is not born with 330 exemptions. But it means that a file
# that NEVER adopts it is invisible FOREVER, and measured on 2026-08-24 that is exactly where the
# writes that cannot be undone live:
#
#   web/src/features/compliance/api.ts   ->  ZERO mentions of TenantRequestOptions
#     releaseHold        POST .../holds/{id}/release      releases a legal hold
#     executeErasure     POST .../erasure/{id}/execute    executes a deletion
#     eraseDataSubject   POST .../data-subjects/{id}/erase erases a person
#
# All three use `postWithMeta` -- they are dual-control writes, with the STATE as contract --
# and none binds the tenant. A paused resumption of any of the three landing on
# another tenant is not an incomplete list: it is a legal hold lifted where it should not be, or
# a deletion executed on the wrong subject. No screen undoes it.
#
# That is why this section does NOT filter by adoption: it filters by CONSEQUENCE. It is a short list
# chosen by hand, not a sweep -- exactly the opposite of the 330 exemptions that the scope
# above avoids.
IRREVERSIBLE='/release|/execute|/erase'

irreversible_writes() {
	local root="$1"
	[ -d "$root/features" ] || { printf 'missing %s/features\n' "$root" >&2; return 2; }
	local f rel n line name
	while IFS= read -r f; do
		[ -n "$f" ] || continue
		case "$f" in *.test.ts|*.test.tsx|*/client.ts) continue ;; esac
		while IFS= read -r line; do
			[ -n "$line" ] || continue
			n="${line%%:*}"
			[[ "${line#*:}" =~ ^[[:space:]]*(\*|//|/\*) ]] && continue
			rel="${f#"$root"/}"
			name="$(owner_of "$f" "$n")"
			[ -n "$name" ] || continue
			local ini="${name%%:*}" prop="${name##*:}" signature
			# ⛔ THE BODY, NOT THE LINE. The write and its PATH live on different lines when
			# the call is multiline, which is how precisely the three that matter are written:
			#   releaseHold: (id, body) =>
			#     http.postWithMeta<...>(
			#       `${BASE}/holds/${...}/release`,      <- the path, TWO lines further down
			# My first version grepped the SAME line looking for the write AND the path, it matched
			# nothing, and the gate exited `rc=0` without naming anything. A blind gate does not fail: it certifies.
			# ⛔ THE WINDOW ENDS AT THE NEXT PROPERTY. Eight lines past the write
			#    ran into the next function: createHold was reported for releaseHold's `/release`,
			#    agent-tools `pin` for its sibling's path.
			local next_prop last
			next_prop="$(awk -v n="$n" 'NR>n && /^  [a-zA-Z_][a-zA-Z0-9_]*:/ { print NR; exit }' "$f")"
			last=$((n + 8))
			[ -n "$next_prop" ] && [ "$((next_prop - 1))" -lt "$last" ] && last=$((next_prop - 1))
			signature="$(sed -n "${ini},${last}p" "$f" 2>/dev/null)"
			case "$signature" in *"$MECHANISM"*) continue ;; esac
			# The consequence is the path SEGMENT: `/releases` (an installed tool's versions) is not
			# `/release` (a hold's), so the word must end the segment.
			[[ "$signature" =~ /(release|execute|erase)([^A-Za-z0-9_-]|$) ]] || continue
			printf '%s:%s:%s\n' "$rel" "$n" "$prop"
		done < <(write_lines "$f" || true)
	done < <(
		{
			find "$root/features" -type f -name 'api.ts' 2>/dev/null
			# ⛔ AND THE SHARED LAYER, which is the blind spot this script had with
			#    `check-list-truncation-witness.sh`: BOTH walked `features/` and neither
			#    looked at `lib/api/`. A blind spot shared by the only two probes is not the
			#    same defect twice: it is one that NEITHER can catch, by construction.
			#
			# ⛔ TODAY THERE IS NOTHING TO CATCH HERE, AND I SAY SO INSTEAD OF PRETENDING. Measured on
			#    2026-08-24: `lib/api/` has THIRTEEN writes, ZERO use `*WithMeta` (the
			#    dual-control mechanism that can be resumed) and ZERO fit the consequence
			#    pattern. So this branch returns zero TODAY. **A gate that has only
			#    returned zero has not shown it knows how to return one**, and that is why the
			#    `SHARED LAYER` cell of the selftest plants an irreversible write there and requires that it
			#    come out: without it, this would be a blind gate certifying.
			#
			#    It goes in as a TRIPWIRE, not as a census: the day someone mounts a `/release` in the
			#    shared layer —which is exactly where most is inherited without deciding— it comes out named.
			find "$root/lib/api" -maxdepth 1 -type f -name '*.ts' 2>/dev/null
		} | LC_ALL=C sort
	)
}

if [ "${1:-}" = "--selftest" ]; then
	fail=0
	runs=0
	skipped=0
	T="$(mktemp -d "${TMPDIR:-/tmp}/tbw.XXXXXX")" || cannot_check "mktemp failed"
	trap 'rm -rf "$T"' EXIT
	mkdir -p "$T/src/f"

	# A file that BINDS one and leaves another: the missing one has to come out, the bound one not.
	cat > "$T/src/f/api.ts" <<'TS'
import { http, type TenantRequestOptions } from '@/lib/api/client'
export const api = {
  bound: (body: X, request: TenantRequestOptions) =>
    http.post<Y>(`${BASE}/bound`, body, request),
  loose: (body: X) =>
    http.post<Y>(`${BASE}/loose`, body),
}
TS
	output="$(census "$T/src" || true)"
	case $'\n'"$output"$'\n' in
	*:loose$'\n'*) runs=$((runs+1)); echo "  ok    NEGATIVE CONTROL: a write without tenant binding is detected" ;;
	*) runs=$((runs+1)); echo "  FAIL  NEGATIVE CONTROL: misses a write without tenant binding"; fail=1 ;;
	esac
	case $'\n'"$output"$'\n' in
	*:bound$'\n'*) runs=$((runs+1)); echo "  FAIL  POSITIVE CONTROL: reports a write that binds the tenant"; fail=1 ;;
	*) runs=$((runs+1)); echo "  ok    POSITIVE CONTROL: a write with tenant binding is not a finding" ;;
	esac

	# A doc comment that names a call is not a write. It sits under a READ with no tenant, as in
	# compliance/api.ts: above the first property the name lookup drops it anyway, and the cell
	# would pass with or without the comment skip.
	cat > "$T/src/f/api.ts" <<'TS'
import { http, type TenantRequestOptions } from '@/lib/api/client'
export const api = {
  list: () => http.get<Y>(`${BASE}/list`),
  /** The thin client: `http.post(path, body)` discards the status. */
  bound: (body: X, request: TenantRequestOptions) =>
    http.post<Y>(`${BASE}/bound`, body, request),
}
TS
	output="$(census "$T/src" || true)"
	case "$output" in
	*api.ts:*) runs=$((runs+1)); echo "  FAIL  a doc comment that names http.post is counted as a write"; fail=1 ;;
	*) runs=$((runs+1)); echo "  ok    a doc comment that names http.post is not a write" ;;
	esac

	# A local alias of the mechanism carries the tenant; an unrelated type does not.
	cat > "$T/src/f/api.ts" <<'TS'
import { http, type TenantRequestOptions } from '@/lib/api/client'
export type MutationOptions = TenantRequestOptions & {
  guard?: () => void
}
export interface WorkIntent {
  readonly key: string
  readonly tenant: TenantRequestOptions['tenant']
}
type Unrelated = { signal?: AbortSignal }
export const api = {
  byAlias: (body: X, options: MutationOptions) =>
    http.post<Y>(`${BASE}/a`, body, options),
  byIntent: (intent: WorkIntent, body: X) =>
    http.post<Y>(`${BASE}/i`, body, { tenant: intent.tenant }),
  unrelated: (body: X, opts: Unrelated) =>
    http.post<Y>(`${BASE}/u`, body, opts),
}
TS
	output="$(census "$T/src" || true)"
	case $'\n'"$output"$'\n' in
	*:byAlias$'\n'*|*:byIntent$'\n'*) runs=$((runs+1)); echo "  FAIL  a local alias of the mechanism is not read as binding"; fail=1 ;;
	*) runs=$((runs+1)); echo "  ok    a local alias of the mechanism (type or interface field) carries the tenant" ;;
	esac
	case $'\n'"$output"$'\n' in
	*:unrelated$'\n'*) runs=$((runs+1)); echo "  ok    an unrelated local type does not pass as the mechanism" ;;
	*) runs=$((runs+1)); echo "  FAIL  an unrelated local type passes as the mechanism"; fail=1 ;;
	esac

	# A local type counts only when it CARRIES the tenant: a comment that names the mechanism, an
	# `Omit<TenantRequestOptions, 'tenant'>` (its only key, so nothing is left) and a doc comment of
	# the NEXT declaration (no blank line between them) all used to pass as an alias.
	cat > "$T/src/f/api.ts" <<'TS'
import { http, type TenantRequestOptions } from '@/lib/api/client'
type InComment = {
  // unlike TenantRequestOptions, carries no tenant
  signal?: AbortSignal
}
type NoTenant = Omit<TenantRequestOptions, 'tenant'> & { signal?: AbortSignal }
interface InterfaceWithout extends Omit<TenantRequestOptions, 'tenant'> {
  /** Not a TenantRequestOptions: the tenant comes from the session. */
  signal?: AbortSignal
}
type Neighbor = { signal?: AbortSignal }
/** The bound variant takes TenantRequestOptions. */
export const api = {
  byComment: (b: X, o: InComment) =>
    http.post<Y>(`${BASE}/c`, b, o),
  byOmit: (b: X, o: NoTenant) =>
    http.post<Y>(`${BASE}/o`, b, o),
  byInterface: (b: X, o: InterfaceWithout) =>
    http.post<Y>(`${BASE}/n`, b, o),
  byNeighbor: (b: X, o: Neighbor) =>
    http.post<Y>(`${BASE}/v`, b, o),
}
TS
	output="$(census "$T/src" || true)"
	for p in byComment byOmit byInterface byNeighbor; do
		case $'\n'"$output"$'\n' in
		*:$p$'\n'*) runs=$((runs+1)); echo "  ok    a local type that does not carry the tenant is no alias ($p)" ;;
		*) runs=$((runs+1)); echo "  FAIL  a local type that does not carry the tenant passes as an alias ($p)"; fail=1 ;;
		esac
	done

	# A top-level function without a body closed by `}` at column 0 (an empty one-liner, an
	# overload, a `declare`) ends at the next top-level declaration; it must not own later writes.
	cat > "$T/src/f/api.ts" <<'TS'
import { http, type TenantRequestOptions } from '@/lib/api/client'
export function noop(_r: TenantRequestOptions) {}
export declare function external(r: TenantRequestOptions): void
export function over(r: TenantRequestOptions): void
export const api = {
  afterEmptyFunction: (b: X) =>
    http.post<Y>(`${BASE}/a`, b),
}
TS
	output="$(census "$T/src" || true)"
	case $'\n'"$output"$'\n' in
	*:afterEmptyFunction$'\n'*) runs=$((runs+1)); echo "  ok    a bodiless top-level function does not own the writes after it" ;;
	*) runs=$((runs+1)); echo "  FAIL  a bodiless top-level function swallows the writes after it"; fail=1 ;;
	esac

	# A write inside a top-level helper belongs to the helper, whose signature carries the tenant.
	cat > "$T/src/f/api.ts" <<'TS'
import { http, type TenantRequestOptions } from '@/lib/api/client'
async function send<T>(
  request: TenantRequestOptions,
  path: string,
  headers: Record<string, string>,
): Promise<T> {
  return http.post<T>(path, undefined, { tenant: request.tenant, headers })
}
async function loose<T>(
  path: string,
  headers: Record<string, string>,
): Promise<T> {
  return http.post<T>(path, undefined, { headers })
}
TS
	output="$(census "$T/src" || true)"
	case $'\n'"$output"$'\n' in
	*:send$'\n'*|*:headers$'\n'*) runs=$((runs+1)); echo "  FAIL  a write inside a bound helper is blamed on a parameter line"; fail=1 ;;
	*:loose$'\n'*) runs=$((runs+1)); echo "  ok    a write inside a helper is the helper's: bound when its signature is, named when not" ;;
	*) runs=$((runs+1)); echo "  FAIL  a write inside an unbound helper is not reported"; fail=1 ;;
	esac

	# A direct `apiFetch`/`apiFetchRaw`/`apiFetchWithMeta` call with a write method is a write too.
	# knowledge `importMemory` posts the memory bundle this way (`rawBody`, no `http.*` wrapper) and
	# console `fetchSupportBundle` posts through `apiFetchRaw`: the `http.*` pattern saw neither.
	# The method may sit lines below the call; a GET (written or by default) is no write; a comment
	# that names the call is no write; a method the check cannot read counts as one (deny closed).
	cat > "$T/src/f/api.ts" <<'TS'
import { apiFetch, apiFetchRaw, apiFetchWithMeta, type TenantRequestOptions } from '@/lib/api/client'
export const api = {
  list: () => apiFetch<Y>(`${BASE}/list`),
  /** Posts like `apiFetch(path, { method: 'POST', rawBody })`. */
  importLoose: (raw: string) =>
    apiFetch<unknown>(`${BASE}/import`, {
      method: 'POST',
      rawBody: raw,
    }),
  importBound: (raw: string, request: TenantRequestOptions) =>
    apiFetch<unknown>(`${BASE}/import`, {
      method: 'POST',
      rawBody: raw,
      ...request,
    }),
  readExplicit: () =>
    apiFetchRaw(`${BASE}/export`, { method: 'GET', headers: { Accept: 'text/csv' } }),
  putWithMeta: (b: X) =>
    apiFetchWithMeta<Y>(`${BASE}/m`, { method: 'PUT', body: b }),
  unreadMethod: (b: X, method: 'POST' | 'DELETE') =>
    apiFetch<Y>(`${BASE}/u`, { method, body: b }),
}
export async function bundleLoose(): Promise<Blob> {
  const response = await apiFetchRaw('/v1/console/bundle', {
    method: 'POST',
    headers: { Accept: 'application/octet-stream' },
  })
  return response.blob()
}
TS
	output="$(census "$T/src" || true)"
	for p in importLoose putWithMeta unreadMethod bundleLoose; do
		case $'\n'"$output"$'\n' in
		*:$p$'\n'*) runs=$((runs+1)); echo "  ok    APIFETCH: a direct apiFetch write without tenant binding is detected ($p)" ;;
		*) runs=$((runs+1)); echo "  FAIL  APIFETCH: misses a direct apiFetch write without tenant binding ($p)"; fail=1 ;;
		esac
	done
	for p in importBound readExplicit list; do
		case $'\n'"$output"$'\n' in
		*:$p$'\n'*) runs=$((runs+1)); echo "  FAIL  APIFETCH: reports a call that is bound or is no write ($p)"; fail=1 ;;
		*) runs=$((runs+1)); echo "  ok    APIFETCH: a bound write, a read or a comment is not a finding ($p)" ;;
		esac
	done

	# A file that does NOT use the mechanism stays OUTSIDE the scope, whether or not it has loose writes.
	mkdir -p "$T/src/g"
	cat > "$T/src/g/api.ts" <<'TS'
import { http } from '@/lib/api/client'
export const api = { loose: (b: X) => http.post<Y>(`${BASE}/x`, b) }
TS
	output="$(census "$T/src" || true)"
	case $'\n'"$output"$'\n' in
	*g/api.ts*) runs=$((runs+1)); echo "  FAIL  a file that has not adopted tenant binding should be outside the scope"; fail=1 ;;
	*) runs=$((runs+1)); echo "  ok    a file that has not adopted tenant binding remains outside the scope" ;;
	esac

	# A tree that DOES use the mechanism but where not a single write is seen is 2, not 0:
	# if it saw nothing, it cannot say «clean».
	# ── THE IRREVERSIBLE ONES: seen even if their file does NOT adopt the mechanism ──────
	# Without these two cells, the new section could be blind and nobody would notice: my first
	# version grepped the write and the path on the SAME line, matched nothing, and the gate
	# exited rc=0 «with no findings». A blind gate does not fail: it certifies.
	mkdir -p "$T/irr/features/x"
	printf 'export const xApi = {\n  releaseHold: (id: string, body: unknown) =>\n    http.postWithMeta<unknown>(\n      `${BASE}/holds/${id}/release`,\n      body,\n    ),\n}\n' > "$T/irr/features/x/api.ts"
	output="$(irreversible_writes "$T/irr" || true)"
	case $'\n'"$output"$'\n' in
	*releaseHold*) runs=$((runs+1)); echo "  ok    IRREVERSIBLE: a release without tenant binding is detected even before the file adopts binding" ;;
	*) runs=$((runs+1)); echo "  FAIL  IRREVERSIBLE: misses a release without tenant binding"; fail=1 ;;
	esac

	printf 'export const xApi = {\n  releaseHold: (id: string, body: unknown, opts?: TenantRequestOptions) =>\n    http.postWithMeta<unknown>(\n      `${BASE}/holds/${id}/release`,\n      body,\n      opts,\n    ),\n}\n' > "$T/irr/features/x/api.ts"
	output="$(irreversible_writes "$T/irr" || true)"
	case $'\n'"$output"$'\n' in
	*releaseHold*) runs=$((runs+1)); echo "  FAIL  IRREVERSIBLE: reports a release that binds the tenant"; fail=1 ;;
	*) runs=$((runs+1)); echo "  ok    IRREVERSIBLE: a release with tenant binding is not a finding" ;;
	esac

	# ── THE SHARED LAYER: today it returns ZERO, and this cell proves it is not because it is blind ──
	# `lib/api/` has NO irreversible write TODAY (measured: 13 writes, 0 with
	# `*WithMeta`, 0 in the consequence pattern). A gate that has only returned zero has not
	# shown it knows how to return one, so here one is planted and it is required to come out.
	mkdir -p "$T/irr/lib/api"
	printf 'export const sharedApi = {\n  executeErasure: (id: string, body: unknown) =>\n    http.postWithMeta<unknown>(\n      `${BASE}/erasure/${id}/execute`,\n      body,\n    ),\n}\n' > "$T/irr/lib/api/endpoints.ts"
	output="$(irreversible_writes "$T/irr" || true)"
	case $'\n'"$output"$'\n' in
	*executeErasure*) runs=$((runs+1)); echo "  ok    SHARED LAYER: an irreversible write in lib/api is detected (the blind spot of both probes)" ;;
	*) runs=$((runs+1)); echo "  FAIL  SHARED LAYER: misses an irreversible write in lib/api"; fail=1 ;;
	esac

	printf 'export const sharedApi = {\n  executeErasure: (id: string, body: unknown, opts?: TenantRequestOptions) =>\n    http.postWithMeta<unknown>(\n      `${BASE}/erasure/${id}/execute`,\n      body,\n      opts,\n    ),\n}\n' > "$T/irr/lib/api/endpoints.ts"
	output="$(irreversible_writes "$T/irr" || true)"
	case $'\n'"$output"$'\n' in
	*executeErasure*) runs=$((runs+1)); echo "  FAIL  SHARED LAYER: reports an irreversible write that binds the tenant"; fail=1 ;;
	*) runs=$((runs+1)); echo "  ok    SHARED LAYER: a tenant-bound write is not a finding; the check distinguishes cases" ;;
	esac
	rm -f "$T/irr/lib/api/endpoints.ts"

	# ── the window ends at the next property, and the path segment decides ──
	# Both siblings unbound, as on main 29035897: the old eight-line window blamed createHold for
	# releaseHold's `/release`. (With a BOUND sibling the old window skipped createHold too, because
	# it also swallowed the sibling's TenantRequestOptions, so that fixture could not tell the two
	# readings apart.)
	printf 'export const xApi = {\n  createHold: (body: unknown) =>\n    http.postWithMeta<unknown>(`${BASE}/holds`, body),\n  releaseHold: (id: string, body: unknown) =>\n    http.postWithMeta<unknown>(\n      `${BASE}/holds/${id}/release`,\n      body,\n    ),\n}\n' > "$T/irr/features/x/api.ts"
	output="$(irreversible_writes "$T/irr" || true)"
	case $'\n'"$output"$'\n' in
	*createHold*) runs=$((runs+1)); echo "  FAIL  IRREVERSIBLE: a write is blamed for the next property's path"; fail=1 ;;
	*releaseHold*) runs=$((runs+1)); echo "  ok    IRREVERSIBLE: the window ends at the next property" ;;
	*) runs=$((runs+1)); echo "  FAIL  IRREVERSIBLE: the unbound release itself is no longer reported"; fail=1 ;;
	esac
	# The other side of the same window: an unbound release followed by a BOUND sibling. The old
	# window read the sibling's TenantRequestOptions as the release's own and skipped it.
	printf 'export const xApi = {\n  releaseHold: (id: string) =>\n    http.postWithMeta<unknown>(`${BASE}/holds/${id}/release`, {}),\n  other: (b: unknown, request: TenantRequestOptions) =>\n    http.post<unknown>(`${BASE}/other`, b, request),\n}\n' > "$T/irr/features/x/api.ts"
	output="$(irreversible_writes "$T/irr" || true)"
	case $'\n'"$output"$'\n' in
	*releaseHold*) runs=$((runs+1)); echo "  ok    IRREVERSIBLE: a bound sibling does not lend its tenant to an unbound release" ;;
	*) runs=$((runs+1)); echo "  FAIL  IRREVERSIBLE: an unbound release passes on its sibling's TenantRequestOptions"; fail=1 ;;
	esac
	# The same consequence through a direct `apiFetch`, in a file that has not adopted binding.
	printf 'export const xApi = {\n  executeErasure: (id: string) =>\n    apiFetch<unknown>(`${BASE}/erasure/${id}/execute`, {\n      method: '"'"'POST'"'"',\n    }),\n}\n' > "$T/irr/features/x/api.ts"
	output="$(irreversible_writes "$T/irr" || true)"
	case $'\n'"$output"$'\n' in
	*executeErasure*) runs=$((runs+1)); echo "  ok    IRREVERSIBLE: an execute through a direct apiFetch is detected" ;;
	*) runs=$((runs+1)); echo "  FAIL  IRREVERSIBLE: misses an execute through a direct apiFetch"; fail=1 ;;
	esac
	printf 'export const xApi = {\n  remove: (driver: string) =>\n    http.delete<unknown>(`${ROOT}/releases`, { driver }),\n}\n' > "$T/irr/features/x/api.ts"
	output="$(irreversible_writes "$T/irr" || true)"
	case $'\n'"$output"$'\n' in
	*remove*) runs=$((runs+1)); echo "  FAIL  IRREVERSIBLE: /releases is read as /release"; fail=1 ;;
	*) runs=$((runs+1)); echo "  ok    IRREVERSIBLE: /releases is not /release (the path segment decides)" ;;
	esac

	# ── the exemptions file — a reason exempts, a reasonless line does not ──
	mkdir -p "$T/ex/f"
	printf 'import { http, type TenantRequestOptions } from "@/lib/api/client"\nexport const api = {\n  bound: (b: X, request: TenantRequestOptions) =>\n    http.post<Y>(`${BASE}/a`, b, request),\n  loose: (b: X) =>\n    http.post<Y>(`${BASE}/s`, b),\n}\n' > "$T/ex/f/api.ts"
	printf '# header\nf/api.ts:loose\tsystemRoute: core/api/server.go:1\n' > "$T/ex.txt"
	OLIVARES_WEB_SRC="$T/ex" OLIVARES_TBW_EXEMPTIONS="$T/ex.txt" bash "$0" >/dev/null 2>&1
	case $? in
	0) runs=$((runs+1)); echo "  ok    EXEMPTIONS: an entry with a reason exempts its write" ;;
	*) runs=$((runs+1)); echo "  FAIL  EXEMPTIONS: an entry with a reason does not exempt"; fail=1 ;;
	esac
	printf 'f/api.ts:loose\n' > "$T/ex.txt"
	output="$(OLIVARES_WEB_SRC="$T/ex" OLIVARES_TBW_EXEMPTIONS="$T/ex.txt" bash "$0" 2>&1)"; rc=$?
	case "$rc:$output" in
	1:*"without a reason"*) runs=$((runs+1)); echo "  ok    EXEMPTIONS: a reasonless entry exempts nothing and is named" ;;
	*) runs=$((runs+1)); echo "  FAIL  EXEMPTIONS: a reasonless entry was accepted (rc $rc)"; fail=1 ;;
	esac

	# ── THE FILES THAT MUST HAVE ADOPTED IT: in scope before they name the mechanism ──
	# On main the red-team, governance, identity, capabilities and claude-policy clients
	# named no TenantRequestOptions, so the census never opened them and said CLEAN over
	# writes the Business overlay calls from paused mutations.
	mkdir -p "$T/must/f"
	printf 'import { http } from "@/lib/api"\nexport const fApi = {\n  revoke: (id: string) =>\n    http.post<Y>(`${BASE}/x/${id}/revoke`),\n}\n' > "$T/must/f/api.ts"
	output="$(OLIVARES_TBW_MUST_ADOPT='f/api.ts' census "$T/must" || true)"
	case $'\n'"$output"$'\n' in
	*'f/api.ts:4:revoke'$'\n'*) runs=$((runs+1)); echo "  ok    MUST ADOPT: a listed file's unbound write is reported before the file adopts binding" ;;
	*) runs=$((runs+1)); echo "  FAIL  MUST ADOPT: a listed file that names no TenantRequestOptions is still skipped"; fail=1 ;;
	esac
	output="$(OLIVARES_TBW_MUST_ADOPT='' census "$T/must" 2>/dev/null)"; rc=$?
	case "$rc:$output" in
	3:) runs=$((runs+1)); echo "  ok    MUST ADOPT: an unlisted file that names no TenantRequestOptions stays outside the scope" ;;
	*) runs=$((runs+1)); echo "  FAIL  MUST ADOPT: an unlisted, unadopted file entered the scope (rc $rc)"; fail=1 ;;
	esac

	# ── THE CALLERS: a call tsc cannot hold must name its tenant ──
	# An optional `request?: TenantRequestOptions` (kept so the Business overlay compiles
	# until it passes one) and a write in a must-adopt file that takes no tenant at all
	# both compile without a tenant. The census of the definitions cannot see the call,
	# so the call is read: its arguments name a `tenant` or a `request`, or it is reported.
	mkdir -p "$T/api/features/g" "$T/use/views"
	cat > "$T/api/features/g/api.ts" <<'TS'
import { http, type TenantRequestOptions } from '@/lib/api/client'
export const gApi = {
  optional: (id: string, request?: TenantRequestOptions) =>
    http.post<Y>(`${BASE}/o/${id}`, undefined, request),
  required: (id: string, request: TenantRequestOptions) =>
    http.post<Y>(`${BASE}/r/${id}`, undefined, request),
  unbound: (id: string) => http.post<Y>(`${BASE}/u/${id}`),
  pair: (name: string) => http.post<Y>(`/v1/auth/pair`, { name }),
  read: (id: string) => http.get<Y>(`${BASE}/o/${id}`),
}
TS
	cat > "$T/use/views/view.tsx" <<'TS'
export function View() {
  const a = useMutation({ mutationFn: () => gApi.optional(id) })
  const b = useMutation({
    mutationFn: ({ tenant }: V) =>
      gApi.optional(
        id,
        { tenant },
      ),
  })
  const c = useMutation({ mutationFn: () => gApi.required(id, request) })
  const d = useMutation({ mutationFn: () => gApi.unbound(id) })
  const e = useMutation({ mutationFn: gApi.optional })
  const f = useMutation({ mutationFn: () => gApi.pair(name) })
  const g = useQuery({ queryFn: () => gApi.read(id) })
  // gApi.optional(id) in a comment is not a call
  const h = useMutation({ mutationFn: () => gApi.required(id) })
}
TS
	printf 'features/g/api.ts:pair\tsessionRoute: core/api/core_routes.go:1\n' > "$T/callee-ex.txt"
	idx="$(OLIVARES_TBW_MUST_ADOPT='features/g/api.ts' OLIVARES_TBW_CALLEE_EXEMPTIONS="$T/callee-ex.txt" callees "$T/api" || true)"
	output="$(callers "$T/use" "$idx" || true)"
	case $'\n'"$output"$'\n' in
	*$'\n''views/view.tsx:2:gApi.optional'$'\n'*) runs=$((runs+1)); echo "  ok    CALLERS: a call into an optional TenantRequestOptions without a tenant is reported" ;;
	*) runs=$((runs+1)); echo "  FAIL  CALLERS: a call into an optional TenantRequestOptions without a tenant passes"; fail=1 ;;
	esac
	case $'\n'"$output"$'\n' in
	*$'\n''views/view.tsx:5:'*) runs=$((runs+1)); echo "  FAIL  CALLERS: a multi-line call that names { tenant } is reported"; fail=1 ;;
	*) runs=$((runs+1)); echo "  ok    CALLERS: a multi-line call that names { tenant } is not a finding" ;;
	esac
	case $'\n'"$output"$'\n' in
	*$'\n''views/view.tsx:11:gApi.unbound'$'\n'*) runs=$((runs+1)); echo "  ok    CALLERS: a call into a must-adopt file's write that takes no tenant is reported" ;;
	*) runs=$((runs+1)); echo "  FAIL  CALLERS: a call into a must-adopt file's unbound write passes"; fail=1 ;;
	esac
	case $'\n'"$output"$'\n' in
	*$'\n''views/view.tsx:12:gApi.optional'*) runs=$((runs+1)); echo "  ok    CALLERS: a write handed over uncalled (its tenant cannot be seen) is reported" ;;
	*) runs=$((runs+1)); echo "  FAIL  CALLERS: a write handed over uncalled passes"; fail=1 ;;
	esac
	case "$output" in
	*gApi.pair*|*gApi.read*|*gApi.required*|*':15:'*) runs=$((runs+1)); echo "  FAIL  CALLERS: an exempt write, a read, a required parameter or a comment is reported: $output"; fail=1 ;;
	*) runs=$((runs+1)); echo "  ok    CALLERS: an exempt write, a read, a required parameter (tsc holds it) and a comment are not findings" ;;
	esac
	output="$(callers "$T/use" "" 2>/dev/null)"; rc=$?
	if [ "$rc" = "2" ]; then runs=$((runs+1)); echo "  ok    CALLERS: an empty index is 2 (COULD NOT CHECK), not clean"
	else runs=$((runs+1)); echo "  FAIL  CALLERS: an empty index returned $rc; expected 2"; fail=1; fi
	# The end state: every tenant parameter is required and every must-adopt write is bound, so
	# tsc holds every call and the index is empty. That is clean, not a check that read nothing;
	# a client tree that is not there is.
	mkdir -p "$T/held/features/h"
	printf 'import { http, type TenantRequestOptions } from "@/lib/api/client"\nexport const hApi = {\n  save: (b: X, request: TenantRequestOptions) =>\n    http.post<Y>(`${BASE}/h`, b, request),\n}\n' > "$T/held/features/h/api.ts"
	OLIVARES_WEB_SRC="$T/held" OLIVARES_TBW_API_SRC="$T/held" OLIVARES_TBW_MUST_ADOPT='' OLIVARES_TBW_EXEMPTIONS="$T/none.txt" bash "$0" >/dev/null 2>&1; rc=$?
	if [ "$rc" = "0" ]; then runs=$((runs+1)); echo "  ok    CALLERS: no optional tenant left (tsc holds every call) is clean"
	else runs=$((runs+1)); echo "  FAIL  CALLERS: no optional tenant left returned $rc; expected 0"; fail=1; fi
	OLIVARES_WEB_SRC="$T/held" OLIVARES_TBW_API_SRC="$T/no-such-tree" OLIVARES_TBW_EXEMPTIONS="$T/none.txt" bash "$0" >/dev/null 2>&1; rc=$?
	if [ "$rc" = "2" ]; then runs=$((runs+1)); echo "  ok    CALLERS: a client tree that is not there is 2 (COULD NOT CHECK)"
	else runs=$((runs+1)); echo "  FAIL  CALLERS: a missing client tree returned $rc; expected 2"; fail=1; fi

	# ── A TENANT THAT A CALL MAY LEAVE OUT: every spelling of it is a finding, in any file ──
	mkdir -p "$T/opt/features/o" "$T/opt/views"
	cat > "$T/opt/features/o/api.ts" <<'TS'
import { http, type RequestOptions, type TenantRequestOptions } from '@/lib/api/client'
export const oApi = {
  a: (id: string, request?: TenantRequestOptions) =>
    http.post<Y>(`${BASE}/a/${id}`, undefined, request),
  b: (id: string, request?: TenantRequestOptions & Pick<RequestOptions, 'signal'>) =>
    http.post<Y>(`${BASE}/b/${id}`, undefined, request),
  c: (id: string, request: Partial<TenantRequestOptions>) =>
    http.post<Y>(`${BASE}/c/${id}`, undefined, request),
  d: (id: string, request: TenantRequestOptions | undefined) =>
    http.post<Y>(`${BASE}/d/${id}`, undefined, request),
  e: (id: string, note: string | undefined, request: TenantRequestOptions) =>
    http.post<Y>(`${BASE}/e/${id}`, { note }, request),
  // f: (id: string, request?: TenantRequestOptions) — a comment declares nothing
}
TS
	printf 'import type { TenantRequestOptions } from "@/lib/api/client"\nexport interface Hook {\n  scope?: TenantRequestOptions\n}\n' > "$T/opt/views/hook.ts"
	printf 'import type { TenantRequestOptions } from "@/lib/api/client"\nexport const t = (r?: TenantRequestOptions) => r\n' > "$T/opt/views/fixture.test.ts"
	output="$(optional_tenants "$T/opt")"
	want=$'features/o/api.ts:3\nfeatures/o/api.ts:5\nfeatures/o/api.ts:7\nfeatures/o/api.ts:9\nviews/hook.ts:3'
	if [ "$output" = "$want" ]; then runs=$((runs+1)); echo "  ok    OPTIONAL: request?:, an optional intersection, Partial, | undefined and an optional field are found; a required one, a comment and a test are not"
	else runs=$((runs+1)); echo "  FAIL  OPTIONAL: found <$output>; expected <$want>"; fail=1; fi
	OLIVARES_WEB_SRC="$T/opt" OLIVARES_TBW_API_SRC="$T/held" OLIVARES_TBW_MUST_ADOPT='' OLIVARES_TBW_EXEMPTIONS="$T/none.txt" bash "$0" >/dev/null 2>&1; rc=$?
	if [ "$rc" = "1" ]; then runs=$((runs+1)); echo "  ok    OPTIONAL: an optional tenant in the tree under check fails the run"
	else runs=$((runs+1)); echo "  FAIL  OPTIONAL: an optional tenant in the tree under check returned $rc; expected 1"; fail=1; fi
	OLIVARES_WEB_SRC="$T/held" OLIVARES_TBW_API_SRC="$T/opt" OLIVARES_TBW_MUST_ADOPT='' OLIVARES_TBW_EXEMPTIONS="$T/none.txt" bash "$0" >/dev/null 2>&1; rc=$?
	if [ "$rc" = "1" ]; then runs=$((runs+1)); echo "  ok    OPTIONAL: an optional tenant in the client tree the calls read fails the run"
	else runs=$((runs+1)); echo "  FAIL  OPTIONAL: an optional tenant in the client tree returned $rc; expected 1"; fail=1; fi
	printf 'features/o/api.ts:a\tholds no tenant data: core/api/x.go:1\n' > "$T/opt-ex.txt"
	output="$(OLIVARES_WEB_SRC="$T/opt" OLIVARES_TBW_API_SRC="$T/held" OLIVARES_TBW_MUST_ADOPT='' OLIVARES_TBW_EXEMPTIONS="$T/opt-ex.txt" bash "$0" 2>&1)"
	case "$output" in
	*'features/o/api.ts:3'*) runs=$((runs+1)); echo "  ok    OPTIONAL: an exemption does not excuse an optional tenant" ;;
	*) runs=$((runs+1)); echo "  FAIL  OPTIONAL: an exemption excused an optional tenant"; fail=1 ;;
	esac

	mkdir -p "$T/silent"
	printf 'import { type TenantRequestOptions } from "@/lib/api/client"\nexport type Z = TenantRequestOptions\n' > "$T/silent/api.ts"
	census "$T/silent" >/dev/null 2>&1; rc=$?
	if [ "$rc" = "2" ]; then runs=$((runs+1)); echo "  ok    mechanism present with no writes: 2 (COULD NOT CHECK), not 0"
	else runs=$((runs+1)); echo "  FAIL  mechanism present with no writes returned $rc; expected 2"; fail=1; fi

	# And a tree where the mechanism does NOT exist is 3 (NOT YET APPLICABLE), which is not a bare 0 either.
	mkdir -p "$T/nomechanism"
	printf 'export const a = { x: (b) => http.post("/v1/x", b) }\n' > "$T/nomechanism/api.ts"
	census "$T/nomechanism" >/dev/null 2>&1; rc=$?
	if [ "$rc" = "3" ]; then runs=$((runs+1)); echo "  ok    mechanism absent from tree: 3 (NOT YET APPLICABLE), distinct from clean"
	else runs=$((runs+1)); echo "  FAIL  mechanism absent returned $rc; expected 3"; fail=1; fi

	# CALIBRATION AGAINST A REAL TREE THAT HAS THE MECHANISM.
	# ⛔ AND IF IT CANNOT BE DONE, SAY IT LOUDLY. `TenantRequestOptions` does not exist on `main` (it is born in
	#), so on `main` these two cells CANNOT run. A silent `skip` here would be a
	# silent pass: the battery would say «all green» without ever having calibrated against real code,
	# which is exactly how this version came to print CLEAN on a tree full of survivors.
	REALS="${OLIVARES_SELFTEST_SRC:-$ROOT/web/src}"
	if [ -d "$REALS" ] && [ -f "$REALS/features/finops/api.ts" ] && grep -rqs "$MECHANISM" "$REALS" --include='*.ts' 2>/dev/null; then
		# The REAL finops/api.ts, plus one planted unbound write. It used to name createBudget, an
		# unbound write that lived there; the tenant-binding fix binds every write, so the negative
		# control is planted in a copy of the real file rather than waiting for a real survivor.
		mkdir -p "$T/real/features/finops"
		cp "$REALS/features/finops/api.ts" "$T/real/features/finops/api.ts"
		printf '\nexport const plantedApi = {\n  plantedUnbound: (body: unknown) =>\n    http.post<unknown>(`/v1/m/finops/planted`, body),\n}\n' >> "$T/real/features/finops/api.ts"
		output="$(census "$T/real" || true)"
		case "$output" in
		*plantedUnbound*) runs=$((runs+1)); echo "  ok    actual finops/api.ts: a planted unbound write is reported" ;;
		*) runs=$((runs+1)); echo "  FAIL  actual finops/api.ts: a planted unbound write is not reported"; fail=1 ;;
		esac
		case "$output" in
		*ingestOutcome*) runs=$((runs+1)); echo "  FAIL  real tree: ingestOutcome is tenant-bound and should not be reported"; fail=1 ;;
		*) runs=$((runs+1)); echo "  ok    actual finops/api.ts: ingestOutcome (tenant-bound) is not reported" ;;
		esac
	else
		echo "  ⚠ NOT CALIBRATED against the actual tree: '$REALS' does not contain '$MECHANISM'."
		echo "    This is expected in \`main\` before #1613 introduces the mechanism, but these"
		echo "    two cases have not been checked. To calibrate, point to a tree containing it:"
		echo "      OLIVARES_SELFTEST_SRC=<worktree-for-1613>/web/src bash \$0 --selftest"
		echo "    (This is unmeasured, not a failure; reported explicitly.)"
		skipped=$((skipped + 2))
	fi

	# ⛔ The summary says how many RAN, not how many are written. A «7 passed» with two
	# skipped cells is the same lie as a blind gate that says CLEAN.
	#
	# ⛔ AND THE TOTAL IS DERIVED, which is the correction of 2026-08-24. Here it said a LITERAL `/7`, and
	#    the two new cells of the SHARED LAYER were enough for it to age: with nine
	#    runs, `$((7 - runs))` would have printed «-2 NOT RUN». It is exactly the defect
	#    that `check-list-truncation-witness.sh` already documents in its own summary — the same mistake,
	#    in the house next door, and so it is fixed the same way: counting the skipped ones WHERE they are skipped.
	if [ "$fail" = "0" ]; then
		if [ "$skipped" -gt 0 ]; then
			echo "check-tenant-bound-writes selftest: ${runs}/$((runs + skipped)) passed, 0 failed; ${skipped} NOT RUN (see calibration warning)"
		else
			echo "check-tenant-bound-writes selftest: ${runs} passed, 0 failed"
		fi
		exit 0
	fi
	echo "check-tenant-bound-writes selftest: FAILED (${runs} runs)"; exit 1
fi


SOURCES="${OLIVARES_WEB_SRC:-$ROOT/web/src}"
if [ -n "$REASONLESS" ]; then
	echo "check-tenant-bound-writes: ⛔ exemption(s) without a reason in $EXEMPTIONS (they exempt nothing):" >&2
	printf '%s' "$REASONLESS" | sed 's/^/    /' >&2
	echo >&2
fi
irrev="$(irreversible_writes "$SOURCES" || true)"
n_irrev="$(printf '%s\n' "$irrev" | grep -c . || true)"
# `blocking`: what fails the run whatever the adoption scope says, an irreversible write without
# the tenant or an exemption without a reason.
blocking=0
[ "${n_irrev:-0}" -gt 0 ] && blocking=1
[ -n "$REASONLESS" ] && blocking=1
if [ "${n_irrev:-0}" -gt 0 ]; then
	echo "check-tenant-bound-writes: ⛔ ${n_irrev} irreversible write(s) without tenant binding:" >&2
	printf '%s\n' "$irrev" | sed 's/^/    /' >&2
	echo "  These are checked outside the adoption scope because resuming under another tenant" >&2
	echo "  could release a legal hold or erase data in the wrong tenant." >&2
	echo >&2
fi

# A tenant that a call may leave out, in the tree under check and in the client tree its calls
# read (they are one tree when this repository checks itself).
optional="$(optional_tenants "$SOURCES")" || cannot_check "the declarations could not be read in $SOURCES"
api_src_optional="${OLIVARES_TBW_API_SRC:-$ROOT/web/src}"
if [ -d "$api_src_optional" ] && [ "$(cd "$api_src_optional" && pwd)" != "$(cd "$SOURCES" && pwd)" ]; then
	optional="$(printf '%s\n%s' "$optional" "$(optional_tenants "$api_src_optional")")" || cannot_check "the declarations could not be read in $api_src_optional"
fi
n_optional="$(printf '%s\n' "$optional" | grep -c . || true)"
if [ "${n_optional:-0}" -gt 0 ]; then
	blocking=1
	echo "check-tenant-bound-writes: ⛔ ${n_optional} declaration(s) let a call leave its tenant out:" >&2
	printf '%s\n' "$optional" | grep . | sed 's/^/    /' >&2
	echo "  Make the TenantRequestOptions required (\`request: TenantRequestOptions\`), so a call" >&2
	echo "  without the tenant of the click does not compile." >&2
	echo >&2
fi

# The callers, read against this tree's write functions (also when the overlay runs the check
# over its own sources with OLIVARES_WEB_SRC).
# A client tree that is not there is a check that read nothing. An EMPTY index is the end
# state: every tenant parameter is required and every must-adopt write is bound, so tsc holds
# every call and there is nothing here to read.
api_src="${OLIVARES_TBW_API_SRC:-$ROOT/web/src}"
index="$(callees "$api_src")" || cannot_check "the write functions could not be read in $api_src"
uncarried=""
if [ -n "$index" ]; then
	uncarried="$(callers "$SOURCES" "$index")" || cannot_check "the callers of the tenant-bound writes could not be read in $SOURCES"
fi
n_uncarried="$(printf '%s\n' "$uncarried" | grep -c . || true)"
if [ "${n_uncarried:-0}" -gt 0 ]; then
	blocking=1
	echo "check-tenant-bound-writes: ⛔ ${n_uncarried} call(s) of a write that tsc cannot hold name no tenant:" >&2
	printf '%s\n' "$uncarried" | sed 's/^/    /' >&2
	echo "  The write's tenant parameter is optional, or it takes none yet. Pass the tenant captured" >&2
	echo "  at the click ({ tenant } from the mutation's variables) as its TenantRequestOptions." >&2
	echo >&2
fi

output="$(census "$SOURCES")"; rc=$?
[ "$rc" = "2" ] && cannot_check "the scan could not traverse $SOURCES"
if [ "$rc" = "3" ]; then
	echo "check-tenant-bound-writes: NOT YET APPLICABLE — no file in $SOURCES uses"
	echo "  \`$MECHANISM\`. The mechanism is introduced in #1613; there is nothing to check before it lands."
	echo "  This is not CLEAN: the protected behavior is not yet present in this tree."
	[ "$blocking" = 1 ] && exit 1
	exit 0
fi
n="$(printf '%s\n' "$output" | grep -c . || true)"
if [ "${n:-0}" -eq 0 ]; then
	[ "$blocking" = 1 ] && exit 1
	echo "check-tenant-bound-writes: CLEAN — every write binds the tenant in files that have adopted binding."
	exit 0
fi
echo "check-tenant-bound-writes: ${n} write(s) without tenant binding in files that have already adopted it:" >&2
printf '%s\n' "$output" | sed 's/^/    /' >&2
echo >&2
echo "  Each must accept TenantRequestOptions, or be listed in $EXEMPTIONS with its reason" >&2
echo "  and the engine line that shows it holds no tenant data." >&2
exit 1
