#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# sast.sh — static application security testing (SAST) over every Go module.
#
# WHY: the gate had structural lints, govulncheck (dependency CVEs) and gitleaks
# (secrets), but NO source-level SAST — nothing flagged a new SQL-injection,
# command-injection, SSRF or weak-crypto sink. This closes that gap with gosec
# (E1). gosec is a pure-Go tool installed via `go install` (task tools),
# checksum-verified through the module proxy — no curl|bash, consistent with the
# rest of the toolchain.
#
# Two modes:
#   scripts/sast.sh                 # BLOCKING gate: only the high-signal rules in
#                                   # .gosec.json block_rules; ANY finding fails.
#   scripts/sast.sh --report FILE   # INFORMATIONAL full scan (every rule) to a
#                                   # JSON file; never fails (feeds security:report).
#   scripts/sast.sh --packages ./dir...
#                                   # The BLOCKING gate over just those workspace package
#                                   # directories (same rules, flags and fail-closed checks).
#                                   # The pre-push hook runs it on the packages a push
#                                   # changes, so a new subprocess with variable arguments
#                                   # meets the gate before CI does. A whole-module scan of
#                                   # cmd/olivares needs more than 4 GiB; a package does not.
#
# The blocking gate runs one curated set of rules (SQL/command/template injection,
# SSRF, weak crypto, TLS misconfig) and requires ZERO findings. Every genuine
# exception carries a dedicated `// #nosec Gxxx -- <reason>` comment: the flags
# -nosec-require-rules and -nosec-require-justification make a bare or reason-less
# #nosec fail, so a suppression can never be a silent blanket. The high-false-
# positive rules (name-matched credentials, unhandled errors, integer overflow,
# file-path-from-variable, permissions) are non-blocking but stay visible in the
# --report scan. Rationale per rule class: docs/security/SECURITY-GATE.md.
#
# go.work caveat (golang/go#50745): `gosec ./...` only covers the current module,
# so — like vuln/build/test — this runs gosec once per workspace module, plus the
# out-of-workspace cloud/control-plane module (GOWORK=off).
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "${ROOT}"

GOSEC="${GOSEC:-gosec}"
if ! command -v "${GOSEC}" >/dev/null 2>&1; then
	if [ -x "$(go env GOPATH)/bin/gosec" ]; then
		GOSEC="$(go env GOPATH)/bin/gosec"
	else
		echo "sast: gosec not found — run 'task tools' (installs the pinned gosec)." >&2
		exit 1
	fi
fi

# The blocking rule set lives in .gosec.json (block_rules): the single, reviewed
# source of truth for what the SAST gate treats as release-blocking.
mapfile -t BLOCK_RULES < <(python3 -c '
import json,sys
with open(".github/linters/gosec.json") as f: d=json.load(f)
print("\n".join(d["block_rules"]))
')
[ "${#BLOCK_RULES[@]}" -gt 0 ] || { echo "sast: no block_rules in .github/linters/gosec.json" >&2; exit 1; }
INCLUDE="$(IFS=,; echo "${BLOCK_RULES[*]}")"

# Enumerate workspace modules from go.work, then append the out-of-workspace cloud
# module (built with GOWORK=off, same as build:cloud / test:cloud).
mapfile -t MODULES < <(go work edit -json | sed -n 's/.*"DiskPath": "\(.*\)".*/\1/p')
[ "${#MODULES[@]}" -gt 0 ] || { echo "sast: no modules in go.work" >&2; exit 1; }

# BOUNDED (a train's battery, 2026-11-24: one whole-module `gosec ./...` grew to 857 tasks and 22.8 GiB of resident memory and
# held a CI host's runner slice for 75 minutes). gosec loads every package it is given, with its syntax and types, at
# once, and `go list -export` under it compiles with as many workers as GOMAXPROCS. So every run gets a bounded
# GOMAXPROCS and a soft heap limit (GOMEMLIMIT, which gosec and the go command both honour), and a module is scanned in
# groups of SAST_GROUP packages, one group after the other. gosec's rules judge one package at a time, so the findings
# are the module's; the measure printed at the end (files, lines) is the sum over the groups, and a group that does
# not compile, reads no file or gives no readable output still refuses the whole gate.
# A GOMAXPROCS the caller already set lower (a build host's share) is kept.
sast_procs="${SAST_GOMAXPROCS:-4}"
case "${GOMAXPROCS:-}" in '' | *[!0-9]* | 0) ;; *) [ "${GOMAXPROCS}" -ge "${sast_procs}" ] || sast_procs="${GOMAXPROCS}" ;; esac
export GOMAXPROCS="${sast_procs}"
export GOMEMLIMIT="${SAST_GOMEMLIMIT:-3GiB}"
SAST_GROUP="${SAST_GROUP:-40}"
case "${SAST_GROUP}" in '' | *[!0-9]* | 0) echo "sast: SAST_GROUP must be a positive number of packages" >&2; exit 2 ;; esac

# warm_module DIR: compile the module's packages and their dependencies into the build cache first (`go list -export
# -deps`, bounded by the same GOMAXPROCS), so gosec reads its dependencies' types from export data instead of type
# checking them from source in its own heap. Measured on cmd/olivares (one build host, two threads): gosec on a cold
# cache peaked at 9.0 GiB with the 3GiB soft limit, the warming at 1.7 GiB, gosec after it at 2.4 GiB. A package that
# does not compile fails here and is left to gosec, whose package-level error refuses the gate as before.
warm_module() {
	local dir="$1" goenv=""
	case "${dir}" in
	cloud/control-plane) goenv="GOWORK=off" ;;
	esac
	( cd "${dir}" && env ${goenv} go list -e -export -deps -f '{{.ImportPath}}' ./... >/dev/null 2>&1 ) || true
}

# module_groups DIR: the module's packages as ./relative paths, SAST_GROUP to a line; nothing when it has none.
# `go list -e` names a package that does not compile too, so gosec still meets it and the gate still refuses it.
module_groups() {
	local dir="$1" goenv=""
	case "${dir}" in
	cloud/control-plane) goenv="GOWORK=off" ;;
	esac
	( cd "${dir}" && env ${goenv} go list -e -f '{{.Dir}}' ./... ) | python3 -c '
import os, sys
root, size = os.path.realpath(sys.argv[1]), int(sys.argv[2])
rels = ["./" + os.path.relpath(os.path.realpath(d), root) for d in sys.stdin.read().split()]
rels = [r[:-2] if r.endswith("/.") else r for r in rels]
for i in range(0, len(rels), size):
    print(" ".join(rels[i:i + size]))
' "${dir}" "${SAST_GROUP}"
}

REPORT=""
PKGS=()
case "${1:-}" in
--report) REPORT="${2:?--report needs an output path}" ;;
--packages)
	shift
	PKGS=("$@")
	[ "${#PKGS[@]}" -gt 0 ] || { echo "sast: --packages needs at least one ./dir" >&2; exit 1; }
	;;
esac

run_gosec_block() {
	# Blocking scan for one module dir. -exclude-generated drops go:generate'd files
	# (genpb, SDK op-layers). require-rules/justification enforce annotation quality.
	# cloud/control-plane is outside go.work, so it scans with GOWORK=off (as build:cloud).
	#
	# NOT -quiet. Measured 2026-08-01 with the pinned gosec v2.28.0: under -quiet a
	# CLEAN module and a module that DOES NOT COMPILE both produce exit 0 and zero
	# bytes on stdout — byte for byte the same thing — so the gate could not tell
	# "nothing to report" from "nothing was scanned". Without -quiet, gosec always
	# emits the JSON envelope (Issues, Stats, Golang errors), and the difference is
	# legible. The exit status discriminates nothing either way: with -no-fail it is
	# 0 in all three cases (clean, findings, broken module).
	local dir="$1"; shift
	local goenv=""
	case "${dir}" in
	cloud/control-plane) goenv="GOWORK=off" ;;
	esac
	local targets=("$@")
	[ "${#targets[@]}" -gt 0 ] || targets=(./...)
	( cd "${dir}" && env ${goenv} "${GOSEC}" -no-fail \
		-include="${INCLUDE}" \
		-exclude-generated \
		-nosec-require-rules \
		-nosec-require-justification \
		-fmt=json "${targets[@]}" )
}

if [ -n "${REPORT}" ]; then
	# INFORMATIONAL full scan: every rule, merged JSON, never fails the caller — but it
	# must not under-report in silence either. This used to drop both gosec's stderr
	# (`|| true`) and every unreadable scan (`except Exception: pass`), so a module that
	# stopped building simply vanished from the totals and the report looked BETTER.
	# Now a module that could not be scanned is named in the JSON (skipped_modules /
	# unreadable_scans) and on stderr; the exit status stays 0 because this feed is
	# advisory, but the number it publishes is qualified by what it could not read.
	#
	# -quiet is absent here for the same measured reason as in the blocking gate: it
	# collapses "clean" and "did not compile" into the same zero bytes, and the exit
	# status cannot separate them either (always 0 under -no-fail). The per-module
	# verdict therefore comes from the JSON body, keyed on package-level Golang errors.
	tmp="$(mktemp -d)"
	outfile= errfile=   # cleared before the trap: an exit before the assignment removes nothing of the caller's
	trap 'rm -rf -- "${outfile:-}" "${errfile:-}"; rm -rf "${tmp}"' EXIT
	i=0
	for m in "${MODULES[@]}" cloud/control-plane; do
		goenv=""
		[ "${m}" != cloud/control-plane ] || goenv="GOWORK=off"
		g=0
		warm_module "${m}"
		while read -r -a group; do
			[ "${#group[@]}" -gt 0 ] || continue
			i=$((i + 1)) g=$((g + 1))
			( cd "${m}" && env ${goenv} "${GOSEC}" -no-fail -exclude-generated -fmt=json "${group[@]}" ) \
				>"${tmp}/${i}.json" 2>"${tmp}/${i}.err" || true
			printf '%s (group %d)\n' "${m}" "${g}" >"${tmp}/${i}.name"
		done < <(module_groups "${m}" || echo)
		if [ "${g}" -eq 0 ]; then
			# No package listed: an empty scan, named below as unreadable, never a silent zero.
			i=$((i + 1))
			printf '%s\n' "${m}" >"${tmp}/${i}.name"
			: >"${tmp}/${i}.json"
		fi
	done
	python3 - "${tmp}" "${REPORT}" <<'PY'
import sys, json, glob, os
from collections import Counter

d, out = sys.argv[1], sys.argv[2]
issues = []
unreadable = []
skipped = []
for f in sorted(glob.glob(os.path.join(d, "*.json"))):
    namefile = f[:-len(".json")] + ".name"
    label = os.path.basename(f)
    if os.path.exists(namefile):
        with open(namefile) as fh:
            label = fh.read().strip() or label
    try:
        with open(f) as fh:
            doc = json.load(fh)
    except Exception as exc:
        unreadable.append("%s: %s" % (label, exc))
        continue
    if (doc.get("Golang errors") or {}).get(""):
        skipped.append(label)          # package-level failure: nothing was scanned
        continue
    issues += doc.get("Issues", [])
for label in skipped:
    print("sast --report: %s did not compile for gosec; recorded as skipped, not zero."
          % label, file=sys.stderr)
by = Counter((x["rule_id"], x["severity"]) for x in issues)
with open(out, "w") as fh:
    json.dump({"total": len(issues),
               "complete": not skipped and not unreadable,
               "skipped_modules": skipped,
               "unreadable_scans": unreadable,
               "by_rule": [{"rule": r, "severity": s, "count": n}
                           for (r, s), n in by.most_common()]},
              fh, indent=2)
print("sast --report: %d total informational findings -> %s" % (len(issues), out))
if skipped or unreadable:
    print("sast --report: INCOMPLETE — %d module(s) skipped, %d scan(s) unreadable; "
          "the total above is a floor, not a count."
          % (len(skipped), len(unreadable)), file=sys.stderr)
PY
	exit 0
fi

# BLOCKING gate: run every module, collect findings in the blocking rule set.
#
# FAIL CLOSED, and say what was found. Both properties were absent until 2026-08-01
# and both were load-bearing:
#
#   * The scan used to be `$(run_gosec_block ... 2>/dev/null || true)` and the count
#     `except Exception: print(0)`. Between them, ANY failure of gosec — a module that
#     does not build, a renamed flag, a missing binary — produced empty output, parsed
#     as zero findings, and the gate printed "sast: clean". A security gate that could
#     not run reported that it had passed. Dropping -quiet (see run_gosec_block) is
#     what makes that state observable at all; this loop then refuses to certify it.
#   * The per-finding printer was a python -c inside single quotes whose f-string used
#     escaped double quotes, so python saw literal backslashes and died with
#     "SyntaxError: f-string expression part cannot include a backslash" on EVERY run —
#     swallowed by `2>/dev/null || true`. The gate could only ever say "1 SAST
#     finding(s)" and never which one, on CI where the tree is not at hand. Measured
#     2026-07-31: run 30666187624 spent a red `sast` job saying exactly that. The
#     printer now uses %-formatting (no backslashes) and its errors are not discarded.
#   * "clean" is now reported WITH ITS MEASURE (modules, files, lines). A silent
#     collapse from 313 scanned files to 1 used to read the same as a healthy scan.
#
# What blocks and what does not, from the same measurements:
#   - Golang errors keyed by "" are PACKAGE-level load/compile failures: 0 across all
#     twelve real modules, 1 in a deliberately broken one. Those abort the gate.
#   - Golang errors keyed by a FILE path are type-resolution noise that depends on the
#     build cache — core reported 180 on a cold cache and 0 once warm, while scanning
#     its 313 files and finding the G404 both times. Those are summarised, never fatal.
echo "sast: gosec blocking rules = ${INCLUDE}"
findings=0
total_files=0
total_lines=0
scan_dir() {
	local label="$1" dir="$2"
	shift 2
	local outfile errfile rc=0
	outfile="$(mktemp)"
	errfile="$(mktemp)"
	run_gosec_block "${dir}" "$@" >"${outfile}" 2>"${errfile}" || rc=$?
	local report prc=0
	report="$(python3 - "${outfile}" "${label}" <<'PY'
import json, sys

path, label = sys.argv[1], sys.argv[2]
try:
    with open(path) as fh:
        doc = json.load(fh)
except Exception as exc:                       # empty or malformed: gosec did not run
    print("sast: %s produced no readable gosec output (%s); refusing to call it clean."
          % (label, exc), file=sys.stderr)
    sys.exit(3)

errs = doc.get("Golang errors") or {}
pkg_errs = errs.get("", [])
if pkg_errs:
    print("sast: %s did not compile for gosec; the gate certifies nothing." % label,
          file=sys.stderr)
    for e in pkg_errs[:5]:
        print("    %s" % (e.get("error", "") or "").replace("\n", "\n    "), file=sys.stderr)
    sys.exit(3)

stats = doc.get("Stats") or {}
files, lines = stats.get("files", 0), stats.get("lines", 0)
if not files:
    print("sast: %s reported zero scanned files; refusing to call it clean." % label,
          file=sys.stderr)
    sys.exit(3)

issues = doc.get("Issues", [])
print("%d %d %d" % (len(issues), files, lines))
for x in issues:
    print("   [%s %s/%s] %s:%s %s" % (
        x.get("rule_id", "?"), x.get("severity", "?"), x.get("confidence", "?"),
        x.get("file", "?"), x.get("line", "?"), (x.get("details") or "")[:70]))
file_errs = sum(len(v) for k, v in errs.items() if k)
if file_errs:
    print("   (%d type-resolution note(s) from gosec; not blocking)" % file_errs)
PY
	)" || prc=$?
	if [ "${prc}" -ne 0 ]; then
		# gosec's own stderr is worth seeing when the module could not be scanned.
		[ -s "${errfile}" ] && sed 's/^/    /' "${errfile}" >&2
		rm -f "${outfile}" "${errfile}"
		exit 2
	fi
	rm -f "${outfile}" "${errfile}"
	local head="${report%%$'\n'*}"
	local n files lines
	read -r n files lines <<<"${head}"
	total_files=$((total_files + files))
	total_lines=$((total_lines + lines))
	if [ "${n}" -gt 0 ]; then
		echo "==> ${label}: ${n} SAST finding(s) (of ${files} files scanned)"
		printf '%s\n' "${report#*$'\n'}"
		findings=$((findings + n))
	fi
}
if [ "${#PKGS[@]}" -gt 0 ]; then
	# Package mode: each ./dir goes to the longest-named module that holds it, as a path
	# relative to that module. A directory no module holds is named, never silently skipped.
	# One gosec run per package, so the zero-files, unreadable-output and compile-error
	# refusals judge each package: a package gosec did not scan cannot hide behind a sibling
	# that it did.
	for p in "${PKGS[@]}"; do
		p="${p#./}"
		best=""
		for m in "${MODULES[@]}" cloud/control-plane; do
			mm="${m#./}"
			case "${p}/" in
			"${mm}/"*) [ "${#mm}" -gt "${#best}" ] && best="${mm}" ;;
			esac
		done
		[ -n "${best}" ] || { echo "sast: ./${p} is in no workspace module; refusing." >&2; exit 2; }
		rel="${p#"${best}"}"
		scan_dir "${best}" "${best}" ".${rel}"
	done
	if [ "${findings}" -gt 0 ]; then
		echo ""
		echo "sast: ${findings} blocking SAST finding(s) in ${#PKGS[@]} package(s). Fix them, or if a" >&2
		echo "finding is a reviewed false positive add '// #nosec Gxxx -- <reason>' on the flagged line" >&2
		echo "(see docs/security/SECURITY-GATE.md#justifying-a-finding)." >&2
		exit 1
	fi
	echo "sast: clean — 0 blocking findings in ${#PKGS[@]} package(s), ${total_files} files, ${total_lines} lines."
	exit 0
fi
# scan_module DIR: its packages group by group (module_groups); a module that lists no package refuses, as a
# whole-module scan that read zero files did.
scan_module() {
	local m="$1" g=0 groups
	warm_module "${m}"
	groups="$(module_groups "${m}")" || { echo "sast: ${m}: go list could not enumerate its packages; refusing." >&2; exit 2; }
	while read -r -a group; do
		[ "${#group[@]}" -gt 0 ] || continue
		g=$((g + 1))
		scan_dir "${m} (group ${g})" "${m}" "${group[@]}"
	done <<<"${groups}"
	[ "${g}" -gt 0 ] || { echo "sast: ${m} lists no package; refusing to call it clean." >&2; exit 2; }
}
for m in "${MODULES[@]}"; do
	scan_module "${m}"
done
if [ -d cloud/control-plane ]; then
	scan_module "cloud/control-plane"
	scanned_cloud=1
elif [ -f .olivares-public-export ]; then
	echo "sast: no cloud/control-plane (curated public export) — skipped."
	scanned_cloud=0
else
	echo "sast: cloud/control-plane is MISSING and this tree carries no public-export marker; refusing." >&2
	exit 2
fi

if [ "${findings}" -gt 0 ]; then
	echo ""
	echo "sast: ${findings} blocking SAST finding(s). Fix them, or if a finding is a"
	echo "reviewed false positive add '// #nosec Gxxx -- <reason>' on the flagged line"
	echo "(see docs/security/SECURITY-GATE.md#justifying-a-finding)." >&2
	exit 1
fi
echo "sast: clean — 0 blocking findings across $((${#MODULES[@]} + 1)) modules, ${total_files} files, ${total_lines} lines."
