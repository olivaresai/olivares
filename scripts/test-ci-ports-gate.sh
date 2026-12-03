#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Mutation matrix for the CI port policy gate
# (cmd/olivares/tools/checkciports, invoked through scripts/check-ci-ports.sh).
#
# WHY THIS EXISTS. The gate protects two properties: no workflow in this repository may map
# a fixed HOST port — the shape that killed a job in "Initialize containers" with "Bind
# for :::5432 failed: port is already allocated" the moment a second job ran on the same
# runner host — and none may publish beyond loopback: a bare `5432` is every interface of
# the self-hosted host. The repository's own history (see scripts/test-cosign-pins-gate.sh) shows
# how YAML gates rot: a gate that has only ever been seen passing has never been seen
# working. Every red row below is a form the policy must refuse; every green row is a
# form it must not flag — including the Kubernetes `ports:` heredoc that a text scanner
# would false-positive on.
#
# Red rows assert a SEMANTIC diagnostic substring, not just a nonzero exit: the gate also
# exits nonzero on usage errors, and a rejection case satisfied by the wrong failure is a
# scope regression wearing a green coat. Green rows assert the reported PORT ENTRY COUNT,
# so a gate that silently stopped seeing entries cannot stay green.
set -uo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
GATE="$ROOT/scripts/check-ci-ports.sh"
WORK="$(mktemp -d "${TMPDIR:-/tmp}/olivares-ci-ports.XXXXXX")" || exit 1
cleanup() { rm -rf "$WORK"; rm -rf -- "${CASE_DIR:-}" "${_d:-}"; }
CASE_DIR= _d=   # cleared before the trap: an exit before the assignment removes nothing of the caller's
trap cleanup EXIT HUP INT TERM

pass=0
fail=0
CASE_DIR=""

begin() {
	CASE_DIR="$(mktemp -d "$WORK/case.XXXXXX")"
	mkdir -p "$CASE_DIR/.github/workflows"
}

add() { # add <relative-path>  (body on stdin)
	local p="$CASE_DIR/$1"
	mkdir -p "$(dirname "$p")"
	cat >"$p"
}

check() {
	if [ "$3" -eq 0 ]; then
		pass=$((pass + 1))
		printf '  ok    %-64s %s\n' "$1" "$2"
	else
		fail=$((fail + 1))
		printf '  FAIL  %-64s %s\n' "$1" "$2"
	fi
}

# run_gate <expected: red|green> <diagnostic-or-count-substring> <label>
run_gate() {
	local expect="$1" needle="$2" label="$3" rc out
	out="$(CI_PORTS_ROOT="$CASE_DIR" bash "$GATE" 2>&1)"
	rc=$?
	case "$expect" in
	red)
		[ "$rc" -ne 0 ] && grep -q "$needle" <<<"$out"
		check "$label" "red + diagnostic" $?
		;;
	green)
		[ "$rc" -eq 0 ] && grep -q "$needle" <<<"$out"
		check "$label" "green + counted" $?
		;;
	esac
}

# Readiness commands must name a user in that command, not a neighboring one.
for command in 'pg_isready -d postgres' 'pg_isready -U' 'pg_isready -U -d postgres' 'pg_isready; echo -U postgres' 'pg_isready && pg_isready -U postgres'; do
    begin
    add .github/workflows/wf.yml <<YAML
jobs:
  j:
    services:
      pg:
        options: --health-cmd "$command"
YAML
    run_gate red "pg_isready names no user" "$command"
done
for command in 'pg_isready -U postgres -d postgres' 'pg_isready -h 127.0.0.1 -U postgres'; do
    begin
    add .github/actions/pg/action.yml <<YAML
runs:
  using: composite
  steps:
    - run: $command
YAML
    run_gate green "0 port entries" "$command"
done

echo "ci-ports gate — mutation matrix"

# --- RED: every fixed-host-port form must be refused ------------------------------------

begin
add .github/workflows/wf.yml <<'YAML'
jobs:
  j:
    runs-on: x
    services:
      pg:
        image: img
        ports:
          - 5432:5432
YAML
run_gate red "only a loopback ephemeral port" "block host mapping 5432:5432 is refused"

begin
add .github/workflows/wf.yml <<'YAML'
jobs:
  j:
    runs-on: x
    services:
      pg:
        image: img
        ports:
          - "5432:5432"
YAML
run_gate red "only a loopback ephemeral port" "quoted host mapping \"5432:5432\" is refused"

begin
add .github/workflows/wf.yml <<'YAML'
jobs:
  j:
    runs-on: x
    services:
      pg:
        image: img
        ports: ["5432:5432"]
YAML
run_gate red "only a loopback ephemeral port" "flow-sequence host mapping is refused"

begin
add .github/workflows/wf.yml <<'YAML'
jobs:
  j:
    runs-on: x
    services:
      pg:
        image: img
        ports:
          - 127.0.0.1:5432:5432
YAML
run_gate red "only a loopback ephemeral port" "ip-qualified host mapping is refused"

begin
add .github/workflows/wf.yml <<'YAML'
jobs:
  j:
    runs-on: x
    services:
      pg:
        image: img
        ports:
          - 5432:5432/tcp
YAML
run_gate red "only a loopback ephemeral port" "protocol-suffixed host mapping is refused"

# The bad entry arrives through an ALIAS anchored in an unvalidated spot (the service
# env). A walker that skips aliases either misses it or trips on the AliasNode; both
# must end red with the semantic diagnostic, so alias handling is proven, not assumed.
begin
add .github/workflows/wf.yml <<'YAML'
jobs:
  j:
    runs-on: x
    services:
      pg:
        image: img
        env:
          SEED: &hostmap "5432:5432"
        ports:
          - *hostmap
YAML
run_gate red "only a loopback ephemeral port" "host mapping smuggled through an alias is refused"

begin
add .github/workflows/wf.yml <<'YAML'
jobs:
  j:
    runs-on: x
    services:
      pg:
        image: img
        ports:
          - ${{ vars.PGPORT }}:5432
YAML
run_gate red "only a loopback ephemeral port" "expression-built host mapping is refused"

begin
add .github/workflows/wf.yml <<'YAML'
jobs:
  j:
    runs-on: x
    container:
      image: img
      ports:
        - 5432:5432
YAML
run_gate red "only a loopback ephemeral port" "container.ports host mapping is refused"

# `- 5432: 5432` (with the space) is a genuine YAML MAPPING entry, not a scalar: an
# unmodelled construct must be refused, never silently skipped.
begin
add .github/workflows/wf.yml <<'YAML'
jobs:
  j:
    runs-on: x
    services:
      pg:
        image: img
        ports:
          - 5432: 5432
YAML
run_gate red "not a scalar" "a mapping ports entry is refused (fail-closed)"

# The offence hides in the SECOND YAML document; a gate that decodes only the first
# certifies half a file.
begin
add .github/workflows/wf.yml <<'YAML'
jobs:
  j:
    runs-on: x
---
jobs:
  k:
    runs-on: x
    services:
      pg:
        image: img
        ports:
          - 5432:5432
YAML
run_gate red "only a loopback ephemeral port" "a second YAML document is inspected too"

# A merge key inside a walked mapping could carry a ports block the walker never visits.
begin
add .github/workflows/wf.yml <<'YAML'
jobs:
  j:
    runs-on: x
    services:
      pg: &svc
        image: img
        ports:
          - 5432:5432
      pg2:
        <<: *svc
        image: img2
YAML
run_gate red "merge key" "a YAML merge key in a service mapping is refused"

# An empty fixture tree must be a loud error, not a vacuous pass.
begin
run_gate red "no workflow files" "an empty tree cannot pass vacuously"

# --- GREEN: the closed allowlist, and the false-positive the grep design would have -----

begin
add .github/workflows/wf.yml <<'YAML'
jobs:
  j:
    runs-on: x
    services:
      pg:
        image: img
        ports:
          - 5432
YAML
run_gate red "publishes on every interface" "a bare container port (every interface of the host) is refused"

begin
add .github/workflows/wf.yml <<'YAML'
jobs:
  j:
    runs-on: x
    services:
      pg:
        image: img
        ports:
          - 127.0.0.1::5432
YAML
run_gate green "1 port entries" "a loopback ephemeral port passes"

begin
add .github/workflows/wf.yml <<'YAML'
jobs:
  j:
    runs-on: x
    services:
      pg:
        image: img
        ports:
          - "[::1]::5432"
YAML
run_gate green "1 port entries" "an IPv6 loopback ephemeral port passes"

begin
add .github/workflows/wf.yml <<'YAML'
jobs:
  j:
    runs-on: x
    services:
      pg:
        image: img
        ports:
          - "5432"
YAML
run_gate red "publishes on every interface" "a quoted bare container port is refused"

begin
add .github/workflows/wf.yml <<'YAML'
jobs:
  j:
    runs-on: x
    services:
      pg:
        image: img
        ports:
          - 0.0.0.0::5432
YAML
run_gate red "only a loopback ephemeral port" "an all-interfaces ephemeral port is refused"

begin
add .github/workflows/wf.yml <<'YAML'
jobs:
  j:
    runs-on: x
    services:
      pg:
        image: img
        ports:
          - "[::]::5432"
YAML
run_gate red "only a loopback ephemeral port" "an IPv6 all-interfaces ephemeral port is refused"

begin
add .github/workflows/wf.yml <<'YAML'
jobs:
  j:
    runs-on: x
    services:
      pg:
        image: img
        ports:
          - 127.0.0.1::5432/tcp
YAML
run_gate green "1 port entries" "a protocol-suffixed loopback port passes"

begin
add .github/workflows/wf.yml <<'YAML'
jobs:
  j:
    runs-on: x
    services:
      pg:
        image: img
YAML
run_gate green "0 port entries" "a service without ports passes"

# The pg-majors shape (§2.7 of the PostgreSQL CI matrix specification): flow style, bare.
begin
add .github/workflows/wf.yml <<'YAML'
jobs:
  j:
    runs-on: x
    services:
      pg15:
        image: img
        ports: [127.0.0.1::5432]
      pg16:
        image: img
        ports: ["[::1]::5432"]
YAML
run_gate green "2 port entries" "flow-style loopback ports pass (pg-majors shape)"

# The false positive a key scanner is born with: Kubernetes `ports:` inside a run: |
# heredoc (e2e-operator-kind.yml). A block scalar is a value, not a mapping.
begin
add .github/workflows/wf.yml <<'YAML'
jobs:
  e2e:
    runs-on: x
    steps:
      - name: apply manifests
        run: |
          kubectl apply -f - <<'MANIFEST'
          apiVersion: v1
          kind: Service
          spec:
            ports:
              - port: 8081
                targetPort: 8081
          MANIFEST
YAML
run_gate green "0 port entries" "k8s ports heredoc inside run is NOT flagged"

echo
# --- ⛔ THE THIRD ANSWER, AND THIS MATRIX COULD NOT SEE IT. `run_gate` judges «red» with
# `rc -ne 0`, so a 2 («could not look») and a 1 («it is broken») gave it the same thing, and through
# there it slipped in that the wrapper degraded the 2 to 1: `go run` does NOT propagate the program's code
# (measured in isolation with an `os.Exit(2)`: it prints «exit status 2» and exits 1). The tool said
# the truth and the wrapper degraded it to red, which is the distinction this tree has been defending
# all day. This box demands the EXACT code.
begin
_out="$(CI_PORTS_ROOT="$CASE_DIR" bash "$GATE" 2>&1)"; _rc=$?
[ "$_rc" -eq 2 ]
check "an EMPTY subject returns 2 (could not check), not 1" "rc=$_rc" $?

# ⛔ NEGATIVE CONTROL: without it, the box above would be satisfied by making the gate return
#    2 ALWAYS. A valid fixture has to keep giving an exact 0.
begin
add .github/workflows/ok.yml <<'YAML'
jobs:
  j:
    runs-on: x
    services:
      pg:
        image: img
        ports:
          - 127.0.0.1::5432
YAML
_out="$(CI_PORTS_ROOT="$CASE_DIR" bash "$GATE" 2>&1)"; _rc=$?
[ "$_rc" -eq 0 ]
check "and a valid fixture still returns exactly 0" "rc=$_rc" $?

# --- ⛔ THE GUARD THAT COULD NOT BE REACHED. This box is ACROSS the three Go wrappers
# because they share a shape. `checkciports` already knew how to refuse properly («no workflow files under … —
# wrong CI_PORTS_ROOT? refusing to report a vacuous pass», rc 2) but if the layout is not there, the
# `cd "$ROOT/cmd/olivares"` failed BEFORE and `set -e` cut with the shell's raw error
# (`line 29: cd: …: No such file or directory`, rc 1). A perfect verdict, unreachable by the
# line in front of it. The integration lane measured it by copying the script into an empty tree, which is
# the only way to blind it, because the root is resolved from `$0` and a caller's `cd` does not
# affect it.
_repo="$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
for _g in check-ci-ports check-cosign-pins check-cosign-wiring; do
	_d="$(mktemp -d "$WORK/solo.XXXXXX")"; mkdir -p "$_d/scripts"
	cp "$_repo/scripts/$_g.sh" "$_d/scripts/"
	( cd "$_d" && bash "scripts/$_g.sh" >/dev/null 2>&1 ); _rc=$?
	[ "$_rc" -eq 2 ]
	check "$_g without its layout returns 2, not the raw shell error" "rc=$_rc" $?
	rm -rf -- "$_d"
done

# ⛔ NEGATIVE CONTROL of the previous box: without it, it would be satisfied by making the wrappers
#    return 2 ALWAYS. On the real repository they have to keep giving 0.
for _g in check-ci-ports check-cosign-pins check-cosign-wiring; do
	bash "$_repo/scripts/$_g.sh" >/dev/null 2>&1; _rc=$?
	[ "$_rc" -eq 0 ]
	check "$_g on the real tree still returns 0" "rc=$_rc" $?
done

echo "ci-ports gate: ${pass} passed, ${fail} failed"
[ "$fail" -eq 0 ] || exit 1
