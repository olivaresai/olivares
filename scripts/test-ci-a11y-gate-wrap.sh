#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Exit gate of the a11y wrapper (run 33926027726, f1f530e96).
#
# It extracts the REAL `run:` of `id: a11y-gate` in mainline-ci.yml and executes it with
# `pnpm` substituted, so that what is tested is the script that runs in CI and not a
# copy that can drift. The shell is GitHub Actions'
# (`bash --noprofile --norc -e -o pipefail`): without pipefail the defect does not exist.
#
# Contract, measured:
#   · a log WITHOUT the REL-69 line («N de M parejas miden fg == bg», the probe's own Spanish
#     output, which the wrapper greps) and rc=0
#     → the step comes out GREEN.
#   · the «remove the guard» mutant (the `if rc=0; exit 0` stops going BEFORE
#     `grep | head`) + the same log WITHOUT the line → the step comes out RED.
#     That is 33926027726: at:gate clean, wrapper red because grep does not find
#     a line that a clean log does not carry.
#
# A log WITH the line is not the false red: grep has a match and the old wrapper
# reached the `if rc=0`. That path is measured separately (REL-69, rc=3).
set -uo pipefail
box=   # cleared before the trap: an exit before the assignment removes nothing of the caller's
trap 'rm -rf -- "${box:-}"' EXIT   # every exit, success or not

NAME='test-ci-a11y-gate-wrap'
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
WF="$ROOT/.github/workflows/mainline-ci.yml"
failures=0
ok() { printf '  ok    %s\n' "$1"; }
bad() { printf '  FAIL  %s — %s\n' "$1" "$2"; failures=$((failures + 1)); }

[ -r "$WF" ] || { echo "$NAME: 2 COULD NOT LOOK — missing $WF" >&2; exit 2; }
command -v python3 >/dev/null 2>&1 || { echo "$NAME: 2 COULD NOT LOOK — missing python3" >&2; exit 2; }
command -v bash >/dev/null 2>&1 || { echo "$NAME: 2 COULD NOT LOOK — missing bash" >&2; exit 2; }

STEP="$(python3 - "$WF" <<'STEPEOF'
import io, os, sys
path_arg = sys.argv[1]
lines = io.open(path_arg, encoding="utf-8").read().split("\n")

def via_yaml():
    if os.environ.get("OLIVARES_CI_TIMEOUTS_NO_YAML") == "1":
        return None
    try:
        import yaml
    except Exception:
        return None
    d = yaml.safe_load(io.open(path_arg, encoding="utf-8"))
    for st in d["jobs"]["a11y"]["steps"]:
        if st.get("id") == "a11y-gate":
            return st["run"]
    return ""

def via_flat_read():
    idx = None
    for i, l in enumerate(lines):
        if l == "        id: a11y-gate":
            if idx is not None:
                return ""
            idx = i
    if idx is None:
        return ""
    run = None
    for i in range(idx + 1, len(lines)):
        l = lines[i]
        if l.startswith("      - "):
            break
        if l == "        run: |":
            run = i
            break
    if run is None:
        return ""
    body = []
    for i in range(run + 1, len(lines)):
        l = lines[i]
        if l.strip() == "":
            body.append("")
            continue
        if not l.startswith("          "):
            break
        body.append(l[10:])
    return "\n".join(body) + "\n" if body else ""

text = via_yaml()
if text is None:
    text = via_flat_read()
sys.stdout.write(text or "")
STEPEOF
)" || {
	echo "$NAME: 2 COULD NOT LOOK — could not EXECUTE the workflow reader (interpreter or environment)" >&2
	exit 2
}
[ -n "$STEP" ] || {
	echo "$NAME: 2 COULD NOT LOOK — reader RAN but did not find the a11y-gate step" >&2
	exit 2
}

case "$STEP" in
*"PIPESTATUS"*) : ;;
*) echo "$NAME: 2 COULD NOT LOOK — extracted step does not read PIPESTATUS" >&2; exit 2 ;;
esac
case "$STEP" in
*'if [ "$rc" = "0" ]'*) : ;;
*) echo "$NAME: 2 COULD NOT LOOK — extracted step lacks the rc=0 guard" >&2; exit 2 ;;
esac

MUTANT="$(STEP="$STEP" python3 - <<'MUTEOF'
import os, sys
step_text = os.environ["STEP"]
old_body = (
    'if [ "$rc" = "0" ]; then\n'
    '  rm -f "$RUNNER_TEMP/ci-fail-a11y.log"\n'
    '  exit 0\n'
    'fi\n'
)
if old_body not in step_text:
    sys.stderr.write("mutant: cannot find the rc=0 block in the extracted step\n")
    sys.exit(2)
mut = step_text.replace(old_body, "", 1)
src = (
    'degenerado=$(grep -oE \'[0-9]+ de [0-9]+ parejas miden fg == bg\' '
    '"$RUNNER_TEMP/ci-fail-a11y.log" || true)\n'
    "degenerado=${degenerado%%$'\\n'*}"
)
dst = (
    'degenerado=$(grep -oE \'[0-9]+ de [0-9]+ parejas miden fg == bg\' '
    '"$RUNNER_TEMP/ci-fail-a11y.log" | head -1)'
)
if src not in mut:
    sys.stderr.write("mutant: cannot find the safe degenerado line in the extracted step\n")
    sys.exit(2)
mut = mut.replace(src, dst, 1)
if mut == step_text:
    sys.stderr.write("mutant: text did not change\n")
    sys.exit(2)
sys.stdout.write(mut)
MUTEOF
)" || {
	echo "$NAME: 2 COULD NOT LOOK — could not construct the mutant (remove the guard)" >&2
	exit 2
}

if [ "$MUTANT" = "$STEP" ]; then
	echo "$NAME: 2 COULD NOT LOOK — mutant is identical to the step: this test cannot distinguish them" >&2
	exit 2
fi

EXEC_DIR=""
for cand in "${TMPDIR:-}" /workspace/.olivares-tmptest "$ROOT/.ci-a11y-gate-wrap-tmp"; do
	[ -n "$cand" ] || continue
	mkdir -p "$cand" 2>/dev/null || continue
	probe="$cand/.probe-exec-$$"
	printf '#!/usr/bin/env bash\nexit 7\n' > "$probe" 2>/dev/null || continue
	chmod +x "$probe" 2>/dev/null || { rm -f "$probe"; continue; }
	"$probe" >/dev/null 2>&1
	[ "$?" = "7" ] && { EXEC_DIR="$cand"; rm -f "$probe"; break; }
	rm -f "$probe"
done
if [ -z "$EXEC_DIR" ]; then
	echo "$NAME: 2 COULD NOT LOOK — no working directory allows execution;" >&2
	echo "$NAME:   without it, the pnpm substitute is skipped and real at:gate is measured." >&2
	exit 2
fi

LOG_WITHOUT='wrote __at__/at-report-dark.json — 0 blocking issue(s)
  /login          [dark] dark=true h1=1 skips=0 axeBlock=0
wrote __at__/at-report-light.json — 0 blocking issue(s)
'
# language-data-begin: Spanish probe output the wrapper under test must pass through
LOG_WITH='NO STYLESHEET APPLIED [dark] — no emito veredicto de contraste.
  motivo: 1247 de 1247 parejas miden fg == bg: la sonda no está leyendo el tema
  /login          [dark] dark=true h1=1 skips=0 axeBlock=0
'
# language-data-end

run_step() {
	# $1 = step script; $2 = pnpm rc; $3 = log body (pnpm stdout)
	local script="$1" rc_pnpm="$2" log="$3" box rc
	box="$(mktemp -d "$EXEC_DIR/ci-a11y-gate-wrap.XXXXXX")"
	mkdir -p "$box/bin"
	printf '%s\n' "$log" > "$box/fixture"
	printf '#!/usr/bin/env bash\ncat -- "$OLIVARES_A11Y_FIXTURE"\nexit "${OLIVARES_A11Y_RC}"\n' > "$box/bin/pnpm"
	chmod +x "$box/bin/pnpm"
	printf '%s\n' "$script" > "$box/step.sh"
	PATH="$box/bin:$PATH" RUNNER_TEMP="$box" \
		OLIVARES_A11Y_FIXTURE="$box/fixture" OLIVARES_A11Y_RC="$rc_pnpm" \
		bash --noprofile --norc -e -o pipefail "$box/step.sh" >/dev/null 2>&1
	rc=$?
	rm -rf -- "$box"
	printf '%s' "$rc"
}

echo "$NAME: a log WITHOUT the line → green step; remove the guard → same log turns red"

r="$(run_step "$STEP" 0 "$LOG_WITHOUT")"
[ "$r" = "0" ] && ok "log WITHOUT the line + rc=0 → green" \
	|| bad "log WITHOUT the line" "rc=$r (expected 0): the guard does not preserve a clean gate"

r="$(run_step "$MUTANT" 0 "$LOG_WITHOUT")"
[ "$r" != "0" ] && ok "MUTANT (remove the guard): log WITHOUT the line → red (rc=$r)" \
	|| bad "MUTANT" "removing the guard left rc=0: this test misses 33926027726"

r="$(run_step "$STEP" 0 "$LOG_WITH")"
[ "$r" = "0" ] && ok "log WITH the line + rc=0 remains green (the false red was caused by its ABSENCE)" \
	|| bad "log WITH the line rc=0" "rc=$r (expected 0)"

r="$(run_step "$STEP" 3 "$LOG_WITH")"
[ "$r" = "0" ] && ok "REL-69: rc=3 + log WITH the line + axe=0 → green with warnings" \
	|| bad "REL-69" "rc=$r (expected 0: warning, not a product failure)"

r="$(run_step "$STEP" 2 "$LOG_WITHOUT")"
[ "$r" = "2" ] && ok "at:gate rc=2 passes through the wrapper (product failure)" \
	|| bad "rc=2" "rc=$r (expected 2): wrapper swallows the verdict"

if [ "$failures" -eq 0 ]; then
	echo "$NAME: 0 CLEAN — 5 cases"
	exit 0
fi
echo "$NAME: 1 — $failures failed case(s)"
exit 1
