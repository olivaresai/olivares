#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# ci-community-golangci-lint.sh — run golangci-lint inside an exported Community
# tree on only the Go packages touched by the pull request.
#
# WHY: static runs golangci-lint over the development tree, where a helper in a
# shipped file may be called only from a withheld paid file. When export-public.sh
# removes the paid file, go build and go vet can still pass while golangci-lint's
# unused analyzer fails in the public Community repository. Linting only the PR's
# changed Go package directories inside the exported tree catches those regressions
# before merge in seconds (and does zero work when no shipped Go package changed).
#
# Usage:
#   scripts/ci-community-golangci-lint.sh --community <dir> [--base <ref>] [--changed-file <path>]
set -euo pipefail
# This script runs git beside a temporary directory: it isolates from the ambient git environment first
# (scripts/lib/git-env.sh; lint:git-env).
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "FATAL: cannot source $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
unset _olivares_git_env

COMMUNITY=""
BASE="HEAD^1"
CHANGED_FILE=""
GOLANGCI_LINT_VERSION="${OLIVARES_GOLANGCI_LINT_VERSION:-v2.16.0}"

while [ "$#" -gt 0 ]; do
  case "$1" in
    --community)
      COMMUNITY="${2:-}"
      shift 2
      ;;
    --base)
      BASE="${2:-}"
      shift 2
      ;;
    --changed-file)
      CHANGED_FILE="${2:-}"
      shift 2
      ;;
    *)
      echo "ci-community-golangci-lint: unknown argument: $1" >&2
      exit 2
      ;;
  esac
done

if [ -z "$COMMUNITY" ] || [ ! -d "$COMMUNITY" ]; then
  echo "ci-community-golangci-lint: --community directory is missing: ${COMMUNITY:-<empty>}" >&2
  exit 2
fi

COMMUNITY_ABS="$(cd "$COMMUNITY" && pwd)"
CFG="${COMMUNITY_ABS}/.github/linters/golangci.yml"
if [ ! -f "${COMMUNITY_ABS}/go.work" ] || [ ! -f "$CFG" ]; then
  echo "ci-community-golangci-lint: ${COMMUNITY_ABS} lacks go.work or .github/linters/golangci.yml" >&2
  exit 2
fi

if [ -n "$CHANGED_FILE" ]; then
  changed_files="$(cat "$CHANGED_FILE")"
else
  git rev-parse --verify --quiet "${BASE}^{commit}" >/dev/null || { echo "ci-community-golangci-lint: base $BASE is not a commit" >&2; exit 2; }
  changed_files="$(git diff --name-only "$BASE" HEAD)"
fi

if [ -z "${changed_files//[[:space:]]/}" ]; then
  echo "ci-community-golangci-lint: no files changed; skipping Community golangci-lint"
  exit 0
fi

CHANGED_TMP=""
LOG_DIR=""
cleanup_tmp() {
  [ -z "$CHANGED_TMP" ] || rm -f -- "$CHANGED_TMP"
  [ -z "$LOG_DIR" ] || rm -rf -- "$LOG_DIR"
}
trap cleanup_tmp EXIT

CHANGED_TMP="$(mktemp "${TMPDIR:-/tmp}/olivares-comm-gcl-files.XXXXXX")"
printf '%s\n' "$changed_files" > "$CHANGED_TMP"

# Map changed Go file directories to their exported go.work module + relative
# package path, keeping only directories that still exist with .go files in the
# exported Community tree. If export-public.sh or edition-paths.tsv changed,
# lint every exported Go module even when zero .go files changed.
plan="$(python3 - "$COMMUNITY_ABS" "$CHANGED_TMP" <<'PY'
import os, sys

comm = sys.argv[1]
work_text = open(os.path.join(comm, "go.work"), encoding="utf-8").read()

modules = []
in_block = False
for raw in work_text.splitlines():
    line = raw.split("//", 1)[0].strip()
    if not line:
        continue
    if line.startswith("use ("):
        in_block = True
        continue
    if in_block:
        if line == ")":
            in_block = False
            continue
        mod = line.strip('"').removeprefix("./")
        if mod:
            modules.append(mod)
    elif line.startswith("use "):
        mod = line[4:].strip().strip('"').removeprefix("./")
        if mod:
            modules.append(mod)

# Longest module path first so nested modules (e.g. sdk/plugin) win over sdk.
modules = sorted(set(modules), key=lambda m: (-len(m), m))

changed_lines = [
    line.strip()
    for line in open(sys.argv[2], encoding="utf-8").read().splitlines()
    if line.strip()
]

if any(os.path.basename(p) in {"export-public.sh", "edition-paths.tsv"} for p in changed_lines):
    for mod in sorted(modules):
        target = comm if mod == "." else os.path.join(comm, mod)
        if os.path.isdir(target):
            print(mod + "\t./...")
    sys.exit(0)

dirs = sorted({
    os.path.dirname(line)
    for line in changed_lines
    if line.endswith(".go")
})
by_mod: dict[str, list[str]] = {}
for d in dirs:
    target = os.path.join(comm, d) if d else comm
    if not os.path.isdir(target):
        continue
    if not any(name.endswith(".go") for name in os.listdir(target)):
        continue
    for mod in modules:
        if mod == ".":
            rel = "." if not d else "./" + d
            by_mod.setdefault(mod, []).append(rel)
            break
        if d == mod:
            by_mod.setdefault(mod, []).append(".")
            break
        if d.startswith(mod + "/"):
            rel = "./" + d[len(mod) + 1:]
            by_mod.setdefault(mod, []).append(rel)
            break

# Priority order for parallel scheduling: heaviest workspace modules first (LPT)
# so modules and cmd/olivares overlap instead of tailing sequentially.
HEAVY_RANK = {"modules": 0, "cmd/olivares": 1, "core": 2}
for mod in sorted(by_mod, key=lambda m: (HEAVY_RANK.get(m, 10), m)):
    pkgs = sorted(set(by_mod[mod]))
    print(mod + "\t" + " ".join(pkgs))
PY
)"

if [ -z "${plan//[[:space:]]/}" ]; then
  echo "ci-community-golangci-lint: no exported Community Go packages changed; skipping"
  exit 0
fi

LINT_JOBS="${OLIVARES_COMMUNITY_LINT_JOBS:-2}"
if ! [[ "$LINT_JOBS" =~ ^[1-9][0-9]*$ ]]; then
  echo "ci-community-golangci-lint: OLIVARES_COMMUNITY_LINT_JOBS must be a positive integer (got '$LINT_JOBS')" >&2
  exit 2
fi

resolve_golangci_lint() {
  if [ -n "${OLIVARES_GOLANGCI_LINT_BIN:-}" ] && [ -x "$OLIVARES_GOLANGCI_LINT_BIN" ]; then
    printf '%s' "$OLIVARES_GOLANGCI_LINT_BIN"
    return 0
  fi
  if command -v golangci-lint >/dev/null 2>&1; then
    command -v golangci-lint
    return 0
  fi
  local cache_dir="${RUNNER_TOOL_CACHE:-${RUNNER_TEMP:-${TMPDIR:-/tmp}}}/olivares-golangci-lint/${GOLANGCI_LINT_VERSION}"
  if [ -x "${cache_dir}/golangci-lint" ]; then
    printf '%s' "${cache_dir}/golangci-lint"
    return 0
  fi
  mkdir -p "$cache_dir"
  echo "==> installing golangci-lint@${GOLANGCI_LINT_VERSION} into ${cache_dir}" >&2
  GOBIN="$cache_dir" go install "github.com/golangci/golangci-lint/v2/cmd/golangci-lint@${GOLANGCI_LINT_VERSION}"
  printf '%s' "${cache_dir}/golangci-lint"
}

GCL="$(resolve_golangci_lint)"
export GOGC="${GOGC:-50}"

mods=()
pkg_lists=()
while IFS=$'\t' read -r mod pkgs; do
  [ -n "$mod" ] || continue
  mods+=("$mod")
  pkg_lists+=("$pkgs")
done <<< "$plan"

if [ "${#mods[@]}" -le 1 ] || [ "$LINT_JOBS" -le 1 ]; then
  export GOMEMLIMIT="${GOMEMLIMIT:-10GiB}"
  rc=0
  for idx in "${!mods[@]}"; do
    mod="${mods[$idx]}"
    pkgs="${pkg_lists[$idx]}"
    echo "==> community golangci-lint: ${mod} (${pkgs})"
    # shellcheck disable=SC2086 # $pkgs is a space-separated list of relative Go package paths.
    ( cd "${COMMUNITY_ABS}/${mod}" && "$GCL" run -c "$CFG" $pkgs ) || rc=1
  done
  exit "$rc"
fi

# Bounded parallel execution across modules: keep combined soft heap ceiling
# around 12 GiB (default 2 workers x 6 GiB) unless caller set GOMEMLIMIT.
export GOMEMLIMIT="${GOMEMLIMIT:-6GiB}"
LOG_DIR="$(mktemp -d "${TMPDIR:-/tmp}/olivares-comm-gcl-logs.XXXXXX")"

running=0
for idx in "${!mods[@]}"; do
  mod="${mods[$idx]}"
  pkgs="${pkg_lists[$idx]}"
  (
    mod_rc=0
    # shellcheck disable=SC2086 # $pkgs is a space-separated list of relative Go package paths.
    ( cd "${COMMUNITY_ABS}/${mod}" && "$GCL" run -c "$CFG" $pkgs ) > "${LOG_DIR}/${idx}.log" 2>&1 || mod_rc=$?
    printf '%s\n' "$mod_rc" > "${LOG_DIR}/${idx}.rc"
    exit "$mod_rc"
  ) &
  running=$((running + 1))
  if [ "$running" -ge "$LINT_JOBS" ]; then
    wait -n || true
    running=$((running - 1))
  fi
done
wait || true

rc=0
for idx in "${!mods[@]}"; do
  echo "==> community golangci-lint: ${mods[$idx]} (${pkg_lists[$idx]})"
  [ ! -f "${LOG_DIR}/${idx}.log" ] || cat "${LOG_DIR}/${idx}.log"
  mod_rc="$(cat "${LOG_DIR}/${idx}.rc" 2>/dev/null || echo 1)"
  if ! [[ "$mod_rc" =~ ^[0-9]+$ ]] || [ "$mod_rc" -ne 0 ]; then
    rc=1
  fi
done

exit "$rc"
