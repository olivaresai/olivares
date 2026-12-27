#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# govulncheck-gate.sh — fail-closed dependency-vulnerability gate (E4).
#
# A plain govulncheck run reports; this is the RELEASE-BLOCKING form.
# It scans every module, isolates the CALLED vulnerabilities (a trace that
# reaches a vulnerable symbol — govulncheck's own "your code calls it" verdict),
# and fails unless each is covered by a dated, justified entry in
# .govulncheck-allow.yaml. Every entry needs a `reason` and an `expires` date, or
# the gate refuses (2). An EXPIRED allowlist entry fails the gate (1), whether or not
# a finding still needs it, so a temporary exception can never become a silent
# forever-exception: it is renewed with a new reason and date, or removed. A vulnerability WITH an
# upstream fix is never allowlisted — the dependency is bumped instead. Reviewed
# scanner false positives require an exact, dated scope for EVERY called finding.
#
# It answers two questions, like scripts/npm-vuln-gate.sh:
#   govulncheck-gate.sh --since REV   a pull request: refuses a called vulnerability in a module version that REV does not
#                                     use. A change that touches no go.mod, go.sum or go.work adds none and passes.
#   govulncheck-gate.sh               a release, and every night: every module and every entry of the allowlist.
#
# go.work caveat (golang/go#50745): govulncheck ./... only covers the current
# module, so this runs it per workspace module plus cloud/control-plane.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "${ROOT}"

SINCE=
case "${1:-}" in
	'') ;;
	--since)
		# git exports GIT_DIR to hooks, and it outranks the cd above: without this the base would be another checkout's.
		# shellcheck source=lib/git-env.sh
		. "${ROOT}/scripts/lib/git-env.sh" || { echo "govulncheck-gate: cannot isolate git; the gate certifies nothing." >&2; exit 2; }
		SINCE="$(git rev-parse --verify --quiet "${2:-}^{commit}")" || {
			echo "govulncheck-gate: --since needs a commit of this checkout, not '${2:-}'; the gate certifies nothing." >&2
			exit 2
		}
		if git diff --quiet "${SINCE}" -- '*go.mod' '*go.sum' go.work go.work.sum .github/linters/govulncheck-allow.yaml; then
			echo "vuln:gate: no go.mod, go.sum or go.work differs from ${SINCE}: this change adds no module. The census runs every night."
			exit 0
		fi
		;;
	*)
		echo "usage: govulncheck-gate.sh [--since REV]" >&2
		exit 2
		;;
esac

GOVC="${GOVULNCHECK:-govulncheck}"
if ! command -v "${GOVC}" >/dev/null 2>&1; then
	# `go install` honours GOBIN when set — runner installations define a
	# per-runner GOBIN (e.g. /home/runner/actions-runner-3/gobin) precisely so
	# parallel runners do not race on a shared bin dir, and the binary lands
	# THERE, not in GOPATH/bin (measured: "not found" seconds
	# after a successful install). Check GOBIN first, then the GOPATH default.
	GOBIN_DIR="$(go env GOBIN)"
	if [ -n "${GOBIN_DIR}" ] && [ -x "${GOBIN_DIR}/govulncheck" ]; then
		GOVC="${GOBIN_DIR}/govulncheck"
	elif [ -x "$(go env GOPATH)/bin/govulncheck" ]; then
		GOVC="$(go env GOPATH)/bin/govulncheck"
	else
		echo "govulncheck-gate: govulncheck not found — run 'task tools'." >&2
		exit 1
	fi
fi

ALLOW="${ROOT}/.github/linters/govulncheck-allow.yaml"
TODAY="$(date -u +%Y-%m-%d)"

mapfile -t MODULES < <(go work edit -json | sed -n 's/.*"DiskPath": "\(.*\)".*/\1/p')
tmp="$(mktemp -d)"
trap 'rm -rf "${tmp}"' EXIT

# A scan that did not happen is not a scan that found nothing. Until 2026-08-01 both
# lines below ended in `2>/dev/null || true`, so govulncheck failing for ANY reason —
# binary missing, module that does not build, network gone while it fetches the vuln
# database, OOM kill mid-write — left an empty file that the parser read as zero
# findings, and this release-blocking gate printed "no called vulnerabilities" and
# exited 0. Demonstrated: `GOVULNCHECK=/bin/false bash scripts/govulncheck-gate.sh`
# printed exactly that, exit 0.
#
# Measured 2026-08-01 with the pinned govulncheck v1.3.0, and unlike gosec the exit
# status here IS informative: 0 on a successful scan (clean or not), 1 when the tool
# cannot run and 1 when the module does not compile. A broken module also emits a
# stream containing ONLY the `config` header — no `progress`, no `SBOM` — which is why
# the parser additionally insists on a well-formed stream rather than trusting rc alone.
scan() { # scan <label> <dir> <outfile> [env-assignment]
	local label="$1" dir="$2" out="$3" goenv="${4:-}" rc=0
	( cd "${dir}" && env ${goenv} "${GOVC}" -json ./... ) >"${out}" 2>"${out}.err" || rc=$?
	if [ "${rc}" -ne 0 ]; then
		echo "govulncheck-gate: scan of ${label} FAILED (exit ${rc}); the gate certifies nothing." >&2
		sed 's/^/    /' "${out}.err" >&2
		exit 2
	fi
	printf '%s\n' "${label}" >"${out}.label"
}

i=0
for m in "${MODULES[@]}"; do
	i=$((i + 1))
	scan "${m}" "${m}" "${tmp}/${i}.json"
done
# THE MODULES go.work DOES NOT LIST, and they are not an afterthought: this gate blocks a
# RELEASE, and `go work edit -json` only ever named the eleven modules in the workspace. Every
# Go module outside it was invisible — the scan reported "no called vulnerabilities" about code
# it had never opened, which is the same class of unearned green the fail-closed work above
# exists to remove.
#
# `commercial/commerce` is the sharpest omission: it is the MONEY path — the commerce module
# behind licence issue and delivery — and it is a module of its own
# (module github.com/olivaresai/olivares-commerce), so it was never scanned once.
#
# Each is OPTIONAL BY TREE, not by convenience: the curated public export legitimately carries
# neither cloud/ nor commercial/, so an absent directory is only forgiven when this tree says
# it is that export. Absent without the marker is a REFUSAL — "the directory is not here" must
# never be spelled the same way as "it is here and it is clean".
# scripts/check-go-toolchain.sh reads this line: a workspace member listed here must not sit below
# go.work, since GOWORK=off lets its own go line pick the toolchain.
STANDALONE_MODULES="cloud/control-plane commercial/commerce commercial/commerce-lint"
for extra in ${STANDALONE_MODULES}; do
	if [ -d "${extra}" ]; then
		# GOWORK=off so each resolves against its OWN go.mod. Without it the workspace's
		# module set wins and the scan silently measures the wrong dependency graph.
		scan "${extra}" "${extra}" "${tmp}/extra-$(echo "${extra}" | tr '/' '-').json" "GOWORK=off"
	elif [ -f .olivares-public-export ]; then
		echo "govulncheck-gate: no ${extra} (curated public export) — skipped."
	else
		echo "govulncheck-gate: ${extra} is MISSING and this tree carries no public-export marker; refusing." >&2
		exit 2
	fi
done

# What the base used, per scan: the workspace resolves as one, a standalone module by itself, both on go.work's toolchain.
base_files() { local f; for f in "$@"; do git show "${SINCE}:${f#./}" 2>/dev/null || true; done; }
if [ -n "${SINCE}" ]; then
	base_files go.work "${MODULES[@]/%//go.mod}" >"${tmp}/base"
	for extra in ${STANDALONE_MODULES}; do
		base_files go.work "${extra}/go.mod" >"${tmp}/base-${extra//\//-}"
	done
fi

python3 - "${tmp}" "${ALLOW}" "${TODAY}" "${SINCE}" <<'PY'
import sys, json, glob, os, re, hashlib, datetime
tmp, allowf, today, since = sys.argv[1:]

# Parse the dated allowlist without a YAML dependency (controlled, simple format).
allow = {}  # osv id -> dated entry, optionally scoped to a scanner false positive
cur = None
if os.path.exists(allowf):
    for line in open(allowf):
        s = line.strip()
        if not s or s.startswith('#'):
            continue
        m = re.match(r'-?\s*id:\s*(\S+)', s)
        if m:
            cur = m.group(1)
            if cur in allow:
                print(f"vuln:gate: duplicate exception {cur}; refusing.", file=sys.stderr)
                sys.exit(2)
            allow[cur] = {}
            continue
        m = re.match(r'(expires|kind|scan|module|version|packages|osv-sha256|reason|added):\s*(.+)', s)
        if m and cur:
            allow[cur][m.group(1)] = m.group(2).strip('"\'')

scope_fields = {'scan', 'module', 'version', 'packages', 'osv-sha256'}
# Every entry, of any kind: a reason a reader can check and an expiry the gate enforces (owner, 2026-11-15).
for osv, entry in allow.items():
    if not entry.get('reason', '').strip():
        print(f"vuln:gate: allowlist entry {osv} has no reason; refusing.", file=sys.stderr)
        sys.exit(2)
    try:
        datetime.date.fromisoformat(entry.get('expires', ''))
    except ValueError:
        print(f"vuln:gate: allowlist entry {osv} has no valid expires date (YYYY-MM-DD); refusing.", file=sys.stderr)
        sys.exit(2)
for osv, entry in allow.items():
    kind = entry.get('kind', '')
    if kind or scope_fields.intersection(entry):
        try:
            valid = (kind == 'false-positive'
                     and all(entry.get(k) for k in scope_fields | {'reason', 'added', 'expires'})
                     and re.fullmatch(r'[0-9a-f]{64}', entry['osv-sha256'])
                     and all(entry['packages'].split(','))
                     and datetime.date.fromisoformat(entry['added']) <= datetime.date.fromisoformat(entry['expires']))
        except ValueError:
            valid = False
        if not valid:
            print(f"vuln:gate: invalid false-positive scope for {osv}; refusing.", file=sys.stderr)
            sys.exit(2)

def in_scope(record, entry):
    label, finding, advisory = record
    trace = finding.get('trace') or []
    packages = entry['packages'].split(',')
    first = trace[0] if trace else {}
    return (label == entry['scan'] and advisory is not None
            and hashlib.sha256(json.dumps(advisory, sort_keys=True, separators=(',', ':')).encode()).hexdigest()
            == entry['osv-sha256']
            and first.get('function') and first.get('module') == entry['module']
            and first.get('version') == entry['version'] and first.get('package') in packages
            and all(fr.get('version') == entry['version'] and fr.get('package') in packages
                    for fr in trace if fr.get('module') == entry['module']))

def order(version):
    release, _, pre = version.partition('-')
    return [int(n) for n in re.findall(r'\d+', release)], not pre, pre

def used(label):
    """{module: version} the base built this scan with: the highest version its go.mod files name, or what replaces it, and
    its Go toolchain as govulncheck names the standard library."""
    path = os.path.join(tmp, 'base-' + label.replace('/', '-'))
    have, replaced, block = {}, [], []
    for line in open(path if os.path.exists(path) else os.path.join(tmp, 'base')):
        words = line.split('//')[0].split()
        if words[-1:] == ['(']:
            block = words[:1]
        elif words == [')']:
            block = []
        elif words:
            words = block + words
            if words[0] == 'replace':
                replaced.append(words)
            elif words[0] in ('require', 'go', 'toolchain'):
                module, version = words[1:] if words[0] == 'require' else ('stdlib', 'v' + words[1].removeprefix('go'))
                have[module] = max(have.get(module, version), version, key=order)
    for _, module, *words in replaced:
        only, target = words[:words.index('=>')], words[words.index('=>') + 1]
        if only in ([], [have.get(module)]):
            have[module] = have[target] = words[-1]   # a version, or the directory of a local copy, which no finding names
    return have

def refused(label, finding):
    """Whether this question refuses the finding: every one, or on a pull request the ones the base does not have."""
    first = (finding.get('trace') or [{}])[0]
    return not since or used(label).get(first.get('module')) != first.get('version')

# Collect CALLED vulnerabilities from the govulncheck JSON streams.
#
# Every stream is checked for SHAPE before it is graded. A govulncheck run emits a
# `config` header object first; a module that failed to load emits that header and
# nothing else. Grading a stream without a header — or one that stops mid-object
# because the tool was killed — would silently drop every finding after the cut, so
# both refuse rather than report a clean workspace. The old code did `except
# json.JSONDecodeError: break`, which is precisely the silent drop.
called = {}
dec = json.JSONDecoder()
streams = sorted(glob.glob(os.path.join(tmp, '*.json')))
if not streams:
    print("vuln:gate: no govulncheck output at all; refusing to grade nothing.",
          file=sys.stderr)
    sys.exit(2)
for f in streams:
    label = f
    if os.path.exists(f + '.label'):
        with open(f + '.label') as fh:
            label = fh.read().strip() or f
    txt = open(f).read()
    idx, n = 0, len(txt)
    advisories, findings, kinds = {}, [], set()
    while idx < n:
        while idx < n and txt[idx] in ' \t\r\n':
            idx += 1
        if idx >= n:
            break
        try:
            obj, idx = dec.raw_decode(txt, idx)
        except json.JSONDecodeError as exc:
            print(f"vuln:gate: the govulncheck stream for {label} is truncated at byte "
                  f"{idx} ({exc}); refusing to grade a partial scan.", file=sys.stderr)
            sys.exit(2)
        kinds.update(obj.keys())
        if isinstance(obj.get('osv'), dict):
            o = obj['osv']
            advisories[o.get('id', '')] = o
        if isinstance(obj.get('finding'), dict):
            findings.append(obj['finding'])
    if 'config' not in kinds:
        print(f"vuln:gate: the govulncheck stream for {label} has no config header; "
              f"it did not run. Refusing to call it clean.", file=sys.stderr)
        sys.exit(2)
    for fd in findings:
        trace = fd.get('trace') or []
        if any(fr.get('function') for fr in trace):  # reaches a vulnerable symbol
            osv = fd.get('osv', '')
            called.setdefault(osv, []).append((label, fd, advisories.get(osv)))

fail = False
if not called:
    print(f"vuln:gate: no called vulnerabilities across {len(streams)} scanned modules.")
for osv, records in sorted(called.items()):
    summ = ((records[0][2] or {}).get('summary') or '').strip()
    entry = allow.get(osv, {})
    exp = entry.get('expires')
    if not any(refused(label, fd) for label, fd, _ in records):
        print(f"::warning::vuln:gate: called vulnerability {osv} ({summ}): this change does not add it. "
              f"The nightly census has an issue with the date to fix it by.")
    elif not exp:
        print(f"vuln:gate: BLOCKING — called vulnerability {osv} is not allowlisted: {summ}")
        fail = True
    elif exp < today:
        print(f"vuln:gate: BLOCKING — allowlist entry {osv} EXPIRED {exp} (today {today}); re-review.")
        fail = True
    elif entry.get('kind') == 'false-positive' and not all(in_scope(r, entry) for r in records):
        print(f"vuln:gate: BLOCKING — {osv} has a called finding outside its reviewed false-positive scope.")
        fail = True
    else:
        print(f"vuln:gate: {osv} temporarily accepted (allowlist expires {exp}).")

for osv, entry in sorted(allow.items()):
    exp = entry.get('expires', '')
    if not since and osv not in called and exp < today:
        print(f"vuln:gate: BLOCKING — allowlist entry {osv} EXPIRED {exp} (today {today}) and no finding needs it; remove it.")
        fail = True

sys.exit(1 if fail else 0)
PY
