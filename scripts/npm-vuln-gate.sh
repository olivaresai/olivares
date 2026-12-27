#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# npm-vuln-gate.sh — fail-closed dependency-vulnerability gate for the JavaScript surface.
#
# WHY IT EXISTS. Until 2026-08-07 this repository had a release-blocking gate for Go
# dependencies (scripts/govulncheck-gate.sh) and NOTHING AT ALL for npm: measured, zero
# occurrences of `npm audit|pnpm audit|osv-scanner|dependency-review|snyk` across
# .github/workflows and the Taskfile. That is not a small hole. The console is BUILT by these
# packages and then EMBEDDED in the published binary (core/internal/webui/dist), so a
# compromised build-time dependency travels inside the artifact whose signature the README
# advertises — the one surface the supply-chain story claims to cover.
#
# THE THREE QUESTIONS. An advisory is published when somebody finds it, not when we change something, so one gate that
# refused every pull request for every advisory stopped all work on the day one appeared (2026-12-21: a test-only package).
#   npm-vuln-gate.sh --since REV   a pull request: asks about REV's lockfiles too, and refuses what REV does not have: a
#                                  vulnerable package version, or one that did not ship there and ships now. A change that
#                                  touches no lockfile adds no package and passes without asking the registry.
#   npm-vuln-gate.sh --release     a release: refuses an advisory in a package that ships. In one that only builds or
#                                  tests it is a warning, except malicious code: what builds the product can alter it.
#   npm-vuln-gate.sh               the census: every tracked lockfile. It runs every night and opens one issue by itself.
#
# WHAT IT IS NOT. `npm audit` has no reachability analysis: unlike govulncheck it cannot say
# "your code calls it". So severity is the only lever there is, and this gate says so out loud
# rather than implying a precision it does not have. It blocks on HIGH and CRITICAL and
# REPORTS everything else, and it prints the whole census on every run so nothing hides behind
# the threshold.
#
# THE THREE ANSWERS, and this is the part that matters. A scan that did not happen is not a
# scan that found nothing. Every failure to run — tool missing, workspace that will not
# resolve, registry unreachable, JSON that does not parse — exits 2 and says the gate certifies
# NOTHING. It never degrades into a green. The Go gate learned this the hard way in 2026-08-01
# (a `|| true` made a release-blocking gate print "no called vulnerabilities" with exit 0 when
# the binary was missing), and this one is built with that lesson already applied.
set -euo pipefail

# GIT_DIR OUTRANKS THE `cd` BELOW, and this gate's whole workspace list comes from `git ls-files`.
# git exports GIT_DIR to hooks from a LINKED WORKTREE, so run from one — which is how every
# parallel session works here — this gate would enumerate the lockfiles of the repository it was
# invoked FROM rather than the one it just cd'd into, and then report that tree's verdict as this
# one's. It also pairs that git call with a `mktemp -d` sandbox, which is the second half of the
# same hazard: the session-numbers battery was measured in 2026-08-06 driving throwaway git
# commands straight into the live repository and leaving PR's branch on a fixture commit.
# Fail closed: a missing sanitiser is "I could not isolate", never "isolation was not needed".
#
# The derived ratchet in the git-env isolation gate found this file the moment it landed —
# it computes the class (git + mktemp) instead of carrying a hand-written list, so a new member
# cannot join quietly. It was right, and this is not merely compliance: without it the gate
# measures the wrong tree.
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "FATAL: cannot source $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
unset _olivares_git_env

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "${ROOT}"

MODE=census SINCE=
case "${1:-}" in
	'') ;;
	--release) MODE=release ;;
	--since)
		MODE=since
		SINCE="$(git rev-parse --verify --quiet "${2:-}^{commit}")" || {
			echo "npm-vuln-gate: --since needs a commit of this checkout, not '${2:-}'; the gate certifies nothing." >&2
			exit 2
		}
		;;
	*)
		echo "usage: npm-vuln-gate.sh [--since REV | --release]" >&2
		exit 2
		;;
esac

# The workspaces whose packages never reach an artifact, whatever their package.json calls them: the documentation site is
# published as the pages it renders. A workspace that is not named here ships what it does not list as a dev dependency.
BUILD_ONLY="${NPM_VULN_BUILD_ONLY:-docs-site}"

ALLOW="${NPM_VULN_ALLOW:-${ROOT}/.github/linters/npm-vuln-allow.yaml}"
TODAY="${NPM_VULN_TODAY:-$(date -u +%Y-%m-%d)}"
BLOCKING_SEVERITIES="${NPM_VULN_BLOCK:-high critical}"

# The audit binaries are INJECTABLE for the same reason govulncheck is in its gate: the only
# honest way to prove a gate fails closed is to break its tool on purpose and watch it refuse.
# scripts/test-gates-failclosed.sh does exactly that with /bin/false.
PNPM_BIN="${NPM_VULN_PNPM:-pnpm}"
NPM_BIN="${NPM_VULN_NPM:-npm}"

command -v python3 >/dev/null 2>&1 || {
	echo "npm-vuln-gate: python3 not found — the gate certifies nothing." >&2
	exit 2
}

# DERIVED, never hand-written. A hand-maintained list of workspaces is a list that goes stale
# the day somebody adds one, and the whole point of a supply-chain gate is that it cannot be
# silently narrowed. Every tracked lockfile in the repository is a workspace this gate covers.
# `git ls-files` rather than `find` so untracked scratch trees and node_modules cannot inject
# or hide a workspace.
mapfile -t LOCKFILES < <(git ls-files -- '*pnpm-lock.yaml' '*package-lock.json' | sort)
if [ "${#LOCKFILES[@]}" -eq 0 ]; then
	echo "npm-vuln-gate: no tracked lockfile found at all; refusing to grade nothing." >&2
	exit 2
fi

# pnpm leaves out of its answer what `auditConfig` names, so nobody would see it: an exception is a dated entry of the allowlist.
hiding=0
git grep -l auditConfig -- '*package.json' '*pnpm-workspace.yaml' >&2 || hiding=$?
if [ "${hiding}" -ne 1 ]; then
	echo "npm-vuln-gate: auditConfig in a file above (git grep rc=${hiding}) hides advisories; the gate certifies nothing." >&2
	exit 2
fi

tmp="$(mktemp -d)"
trap 'rm -rf "${tmp}"' EXIT

# Against the working tree, so a run by hand sees what is not committed yet. A new lockfile is a changed one.
if [ "${MODE}" = since ] && git diff --quiet "${SINCE}" -- "${LOCKFILES[@]}" .github/linters/npm-vuln-allow.yaml; then
	echo "npm-vuln-gate: no lockfile differs from ${SINCE}: this change adds no package. The census runs every night."
	exit 0
fi

echo "npm-vuln-gate: ${#LOCKFILES[@]} tracked lockfile(s); blocking severities: ${BLOCKING_SEVERITIES}"

# Empty stdout is "could not look", never clean. GitHub-hosted runners have produced
# that for docs-site (11 min, then zero bytes), and a registry that is
# busy answers with an error document. Neither is a finding or a pass: retry a bounded
# number of times, then refuse with the attempt count named. Override in batteries; never lower the
# refusal.
ATTEMPTS="${NPM_VULN_AUDIT_ATTEMPTS:-3}"
RETRY_SLEEP_S="${NPM_VULN_AUDIT_RETRY_SLEEP_S:-2}"
case "${ATTEMPTS}" in
	'' | *[!0-9]*) echo "npm-vuln-gate: NPM_VULN_AUDIT_ATTEMPTS is not a positive integer; refusing." >&2; exit 2 ;;
esac
[ "${ATTEMPTS}" -ge 1 ] || { echo "npm-vuln-gate: NPM_VULN_AUDIT_ATTEMPTS must be >= 1; refusing." >&2; exit 2; }
case "${RETRY_SLEEP_S}" in
	'' | *[!0-9]*) echo "npm-vuln-gate: NPM_VULN_AUDIT_RETRY_SLEEP_S is not a non-negative integer; refusing." >&2; exit 2 ;;
esac

# audit <dir> <tool> <out> [flag...]
audit() {
	local dir="$1" tool="$2" out="$3" try=1 audit_rc
	shift 3
	: >"${out}.err"
	while [ "${try}" -le "${ATTEMPTS}" ]; do
		: >"${out}"
		audit_rc=0
		( cd "${dir}" && timeout 300 "${tool}" audit --json "$@" ) >"${out}" 2>"${out}.err" || audit_rc=$?
		if grep -Eq '"(advisories|vulnerabilities|metadata)"' "${out}"; then
			return 0
		fi
		echo "npm-vuln-gate: ${tool} audit in ${dir} gave no advisory list on attempt ${try}/${ATTEMPTS} (tool rc=${audit_rc})." >&2
		if [ "${try}" -lt "${ATTEMPTS}" ]; then
			echo "npm-vuln-gate: retrying after ${RETRY_SLEEP_S}s; no list is not a clean scan." >&2
			sleep "${RETRY_SLEEP_S}"
		fi
		try=$((try + 1))
	done
	[ ! -s "${out}" ] || return 0   # an answer of another shape: the reader below says what it is and refuses it
	echo "npm-vuln-gate: ${tool} audit in ${dir} produced NO output after ${ATTEMPTS} attempt(s); the gate certifies nothing." >&2
	sed 's/^/    /' "${out}.err" >&2 || true
	exit 2
}

# ask <dir> <workspace> <tool> <out> <flag that leaves dev out>: what is there, and which part of it ships.
ask() {
	audit "$1" "$3" "$4.every"
	case " ${BUILD_ONLY} " in
		*" $2 "*) echo '{"advisories":{}}' >"$4.ships" ;;
		*) audit "$1" "$3" "$4.ships" "$5" ;;
	esac
}

i=0
for lock in "${LOCKFILES[@]}"; do
	dir="$(dirname "${lock}")"
	case "$(basename "${lock}")" in
		pnpm-lock.yaml) tool="${PNPM_BIN}" no_dev=--prod ;;
		package-lock.json) tool="${NPM_BIN}" no_dev=--omit=dev ;;
		*) echo "npm-vuln-gate: unrecognised lockfile ${lock}; refusing." >&2; exit 2 ;;
	esac
	i=$((i + 1))
	# `audit` exits NONZERO when it finds advisories, which is not an error — so the exit
	# status cannot be the health check here. The stream's SHAPE is: valid JSON carrying a
	# recognised advisory container. Anything else is "could not look".
	printf '%s\n' "${dir}" >"${tmp}/${i}.dir"
	cp -- "${lock}" "${tmp}/${i}.head.lock"
	ask "${dir}" "${dir}" "${tool}" "${tmp}/${i}.head" "${no_dev}"
	[ "${MODE}" = since ] || continue
	# The base's own answer, from its lockfile and manifest: nothing is installed. A lockfile it does not have adds everything.
	mapfile -t files < <(git ls-tree --name-only "${SINCE}" -- "${lock}" "${dir}/package.json" "${dir}/pnpm-workspace.yaml" "${dir}/.npmrc")
	[[ " ${files[*]} " == *" ${lock} "* ]] || continue
	mkdir "${tmp}/${i}.base"
	git archive "${SINCE}" -- "${files[@]}" | tar -x -C "${tmp}/${i}.base"
	cp -- "${tmp}/${i}.base/${lock}" "${tmp}/${i}.base.lock"
	ask "${tmp}/${i}.base/${dir}" "${dir}" "${tool}" "${tmp}/${i}.base" "${no_dev}"
done

python3 - "${tmp}" "${ALLOW}" "${TODAY}" "${BLOCKING_SEVERITIES}" "${MODE}" <<'PY'
import sys, json, glob, os, re
tmp, allowf, today, blocking, mode = sys.argv[1], sys.argv[2], sys.argv[3], sys.argv[4].split(), sys.argv[5]

# The dated allowlist, parsed without a YAML dependency — same controlled format as
# .govulncheck-allow.yaml so one reader understands both.
# ⛔ `reason` IS READ AND REQUIRED. Until 2026-09-03 this reader parsed ONLY `id:` and
# `expires:`, so the reason was decorative: the header of .npm-vuln-allow.yaml asks for it per
# entry and NOTHING enforced it — an unjustified exception got in just the same, which is how an
# allowlist stops being a decision and becomes a drawer. `check-export-closure` already requires 20
# characters for its most permissive class; here the same minimum applies and for the same reason.
#
# The file uses folded scalars (`reason: >-` with the text on the following lines), so
# the value is NOT on the key's line: it is accumulated until the next known key.
MIN_REASON = 20
allow, reasons, cur, in_reason = {}, {}, None, False
if os.path.exists(allowf):
    for line in open(allowf):
        s = line.strip()
        if not s or s.startswith('#'):
            continue
        m = re.match(r'-?\s*id:\s*(\S+)', s)
        if m:
            cur, in_reason = m.group(1), False
            continue
        m = re.match(r'expires:\s*(\S+)', s)
        if m and cur:
            allow[cur] = m.group(1).strip('"\'')
            in_reason = False
            continue
        m = re.match(r'reason:\s*(.*)$', s)
        if m and cur:
            rest = m.group(1).strip()
            # `>-`, `>`, `|`, `|-`… are the block INDICATOR, not the reason.
            if rest and rest not in ('>-', '>', '>+', '|', '|-', '|+'):
                reasons[cur], in_reason = rest, False
            else:
                reasons[cur], in_reason = '', True
            continue
        if in_reason and cur:
            reasons[cur] = (reasons.get(cur, '') + ' ' + s).strip()

GHSA = re.compile(r'GHSA-[0-9a-z]{4}-[0-9a-z]{4}-[0-9a-z]{4}')
SEVERITIES = ('info', 'low', 'moderate', 'high', 'critical')

def unreadable(d, why):
    print(f"npm-vuln-gate: the audit stream for {d} {why}; refusing to call it clean.", file=sys.stderr)
    sys.exit(2)

def answer(d, name, part):
    """{GHSA: (severity, malicious code?, {"package version"})} of one stream, from both shapes, because pnpm and npm
    disagree and the gate must read either.

    pnpm emits `advisories: {id: {...}}` (the npm v6 shape); npm 7+ emits
    `vulnerabilities: {name: {via: [...]}}`. A gate that understood only one would silently
    report a whole workspace as clean.
    """
    try:
        doc = json.loads(open(f'{name}.{part}').read())
    except json.JSONDecodeError as exc:
        unreadable(d, f'does not parse ({exc})')
    # SHAPE CHECK. An empty object, or one with neither container, is not a clean workspace —
    # it is a workspace nobody measured. Only a document that carries a recognised container
    # (even an EMPTY one, which is how a genuinely clean tree answers) may be graded.
    if not isinstance(doc, dict) or not {'advisories', 'vulnerabilities'} & set(doc):
        unreadable(d, 'carries no advisory container; it did not run')
    found = {}
    def add(entry, text, sev, packages):
        m = GHSA.search(text)
        if not m or sev not in SEVERITIES:
            unreadable(d, f'has an advisory without a number or a known severity ({json.dumps(entry)[:200]})')
        _, bad, have = found.get(m.group(0), (sev, False, set()))
        found[m.group(0)] = (sev, bad or 'CWE-506' in json.dumps(entry.get('cwe')), have | packages)
    for v in (doc.get('advisories') or {}).values():
        versions = [f.get('version') for f in v.get('findings') or []] or ['']
        ghsa = v.get('github_advisory_id') or ''
        add(v, ghsa if GHSA.search(ghsa) else json.dumps(v), v.get('severity'), {f"{v.get('module_name')} {n}" for n in versions})
    locked = json.load(open(name + '.lock')).get('packages', {}) if doc.get('vulnerabilities') else {}
    for package, v in (doc.get('vulnerabilities') or {}).items():
        packages = {f"{package} {locked.get(n, {}).get('version')}" for n in v.get('nodes') or ['']}
        for via in v.get('via') or []:
            if isinstance(via, dict):   # a name instead is another entry of this list
                add(via, via.get('url') or '', via.get('severity') or v.get('severity'), packages)
    return found

seen = {}      # ghsa -> severity
refused = set()  # the ones this question refuses: every one in the census, the added ones, the ones that ship
where = {}     # ghsa -> set("workspace: package version")
census = {}    # workspace -> {severity: n}
for f in sorted(glob.glob(os.path.join(tmp, '*.dir'))):
    d, name = open(f).read().strip(), f.removesuffix('.dir')
    every, ships = (answer(d, name + '.head', part) for part in ('every', 'ships'))
    both = {**ships, **every}   # an advisory published between the two answers is only in the second, and counts
    if mode == 'census':
        refused |= set(both)
    elif mode == 'release':
        refused |= set(ships) | {ghsa for ghsa, (_, malicious, _) in every.items() if malicious}
    else:
        for part, head in (('every', every), ('ships', ships)):
            base = answer(d, name + '.base', part) if os.path.exists(name + '.base.lock') else {}
            refused |= {ghsa for ghsa, (_, _, have) in head.items() if have - base.get(ghsa, (0, 0, set()))[2]}
    census[d] = {}
    for ghsa, (sev, _, packages) in both.items():
        seen[ghsa] = sev
        where.setdefault(ghsa, set()).update(f'{d}: {p}' for p in packages)
        census[d][sev] = census[d].get(sev, 0) + 1

# THE CENSUS IS ALWAYS PRINTED, clean or not. A gate that only speaks when it fails teaches
# its readers that silence means "covered", and silence is exactly what the absence of this
# gate looked like for the whole life of the repository.
print(f"npm-vuln-gate: census across {len(census)} workspace(s)")
for d in sorted(census):
    c = census[d]
    print(f"  {d:<34} " + (", ".join(f"{k}={v}" for k, v in sorted(c.items())) if c else "clean"))

fail = False

# ⛔ AN EXCEPTION WITHOUT A REASON IS NOT AN EXCEPTION. It is checked BEFORE honoring anything: an entry
# without `reason`, or with one shorter than MIN_REASON characters, does NOT exempt — and it says why, instead
# of letting the advisory come out later as «not allowlisted», which sends people to read the
# wrong place. ALL of them are named in one pass: fixing them one at a time costs one run per row.
unjustified = sorted(g for g in allow if len((reasons.get(g) or '').strip()) < MIN_REASON)
for g in unjustified:
    length = len((reasons.get(g) or '').strip())
    print(f"npm-vuln-gate: BLOCKING — allowlist entry {g} carries no real reason "
          f"({length} chars; the minimum is {MIN_REASON}). An exception nobody justified is a "
          f"drawer, not a decision.")
    fail = True
for g in unjustified:
    allow.pop(g, None)

blockers = sorted(g for g, s in seen.items() if s in blocking)
for ghsa in blockers:
    exp = allow.get(ghsa)
    ws = ", ".join(sorted(where[ghsa]))
    if ghsa not in refused:
        reason = 'this change does not add it' if mode == 'since' else 'it builds or tests the product and does not ship'
        print(f"::warning::npm-vuln-gate: {seen[ghsa]} advisory {ghsa} ({ws}): {reason}. "
              f"The nightly census has an issue with the date to fix it by.")
    elif not exp:
        print(f"npm-vuln-gate: BLOCKING — {seen[ghsa]} advisory {ghsa} is not allowlisted ({ws})")
        fail = True
    elif exp < today:
        print(f"npm-vuln-gate: BLOCKING — allowlist entry {ghsa} EXPIRED {exp} (today {today}); re-review.")
        fail = True
    else:
        print(f"npm-vuln-gate: {ghsa} temporarily accepted (allowlist expires {exp}).")

# ⛔ ABSENT FROM THE CENSUS ⇒ IT IS DELETED, EXPIRED OR NOT. Until 2026-09-03 this note required BOTH
# things (`not in seen` AND `exp < today`), so a CURED entry —the advisory no longer appears
# because the dependency was bumped— stayed quiet until its date, and in practice forever:
# nobody looks again at a line that does not complain. The allowlist filled up with exceptions
# for problems that no longer exist, which is the silent way for it to stop meaning anything.
for ghsa, exp in sorted(allow.items()):
    if ghsa not in seen:
        expiry = f"expired {exp}" if exp < today else f"expires {exp}"
        print(f"npm-vuln-gate: note — allowlist entry {ghsa} ({expiry}) is no longer present in any "
              f"workspace; remove it.")

if not blockers:
    print(f"npm-vuln-gate: no {'/'.join(blocking)} advisories across {len(census)} workspaces.")
sys.exit(1 if fail else 0)
PY
