#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# json-parity.sh's own decision, with a stand-in `go` that builds nothing and answers as the parity test would:
# a comparison that wrote no report could not look (exit 1, said so), never a pass; a report with a clean exit passes;
# a broken contract stays red. Each case also checks what the job's summary says.
set -euo pipefail
HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=/dev/null
. "$HERE/lib/git-env.sh"
ROOT="$(cd "$HERE/.." && pwd)"
WORK="$(mktemp -d "${TMPDIR:-$ROOT}/.json-parity.XXXXXX")"
trap 'rm -rf "$WORK"' EXIT
export LC_ALL=C
git init -q "$WORK/repo"
mkdir -p "$WORK/repo/scripts/lib" "$WORK/bin"
cp "$HERE/json-parity.sh" "$WORK/repo/scripts/"
cp "$HERE/lib/git-env.sh" "$WORK/repo/scripts/lib/"
cd "$WORK/repo"
git add -A
git -c user.name=Test -c user.email=test@example.invalid -c commit.gpgsign=false -c core.hooksPath=/dev/null \
  commit -q -m 'chore: seed'
base=$(git rev-parse HEAD)
# The stand-in: `go build -o X` writes X; `go test` answers as STUB says.
cat > "$WORK/bin/go" <<'EOF'
#!/usr/bin/env bash
if [[ $1 == build ]]; then
  while [[ $# -gt 0 && $1 != -o ]]; do shift; done
  : > "$2"
  exit 0
fi
case $STUB in
  skipped) echo '--- SKIP: TestJSONOutputIsUnchangedAgainstABaseBinary'; exit 0 ;;
  skipped-red) exit 1 ;;
  clean) printf 'no difference: every command answered the same JSON\n' > "$OLIVARES_JSON_PARITY_REPORT"; exit 0 ;;
  added) printf 'doctor: added checks[name=selinux-confinement]\n' > "$OLIVARES_JSON_PARITY_REPORT"; exit 0 ;;
  broken) printf 'doctor: removed checks[name=binary]\n' > "$OLIVARES_JSON_PARITY_REPORT"; exit 1 ;;
esac
exit 3
EOF
chmod +x "$WORK/bin/go"
fails=0
check() {
  local stub=$1 want=$2 said=$3 summary=$4 rc=0
  : > "$WORK/summary.md"
  STUB=$stub PATH="$WORK/bin:$PATH" GITHUB_STEP_SUMMARY="$WORK/summary.md" \
    bash scripts/json-parity.sh "$base" > "$WORK/out.txt" 2>&1 || rc=$?
  if [[ $rc != "$want" ]]; then
    echo "FAIL $stub: exit $rc, want $want"; cat "$WORK/out.txt"; fails=$((fails + 1))
  fi
  if ! grep -qF -- "$said" "$WORK/out.txt"; then
    echo "FAIL $stub: the output does not say «$said»"; cat "$WORK/out.txt"; fails=$((fails + 1))
  fi
  if ! grep -qF -- "$summary" "$WORK/summary.md"; then
    echo "FAIL $stub: the summary does not say «$summary»"; cat "$WORK/summary.md"; fails=$((fails + 1))
  fi
}
check skipped 1 'could not look: the comparison wrote no report' '**Could not look** (exit 1): not a pass.'
check skipped-red 1 'could not look: the comparison wrote no report' '**Could not look** (exit 1): not a pass.'
check clean 0 'no difference: every command answered the same JSON' 'The contract holds.'
check added 0 'added checks[name=selinux-confinement]' '- doctor: added checks[name=selinux-confinement]'
check broken 1 'removed checks[name=binary]' '**The contract is broken** (exit 1).'
if ((fails)); then
  echo "test-json-parity: $fails failure(s)"
  exit 1
fi
echo 'test-json-parity: PASS (5 cases: no report is could not look and red; a clean or additive report passes; a break is red)'
