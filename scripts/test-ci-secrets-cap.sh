#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# That the `gitleaks` step of mainline-ci turns running out of time into a RED WITH A REASON,
# and not into the death of the job that GitHub labels `cancelled`.
#
# Why it exists: on 2026-08-22, NINE of the last fourteen runs died at 45.4 min
# on the dot —the job's ceiling— and all nine read as supersession. A blocking secrets
# gate had gone days without giving a verdict and no red said so. The step's inner bound
# exists so that not fitting is the THIRD answer of the contract (2 = COULD NOT LOOK).
#
# The REAL `run:` of the workflow is extracted and executed with `task` substituted, so that what is tested
# is the script that runs in CI and not a copy that can drift.
set -uo pipefail
box=   # cleared before the trap: an exit before the assignment removes nothing of the caller's
trap 'rm -rf -- "${box:-}"' EXIT   # every exit, success or not

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
WF="$ROOT/.github/workflows/mainline-ci.yml"
failures=0
ok() { printf '  ok    %s\n' "$1"; }
bad() { printf '  FAIL  %s — %s\n' "$1" "$2"; failures=$((failures + 1)); }

[ -r "$WF" ] || { echo "test-ci-secrets-cap: 2 COULD NOT LOOK — missing $WF" >&2; exit 2; }
command -v python3 >/dev/null 2>&1 || { echo "test-ci-secrets-cap: 2 COULD NOT LOOK — missing python3" >&2; exit 2; }

# ⛔ FALLBACK PATH WITHOUT PyYAML, AND IT IS NOT A CONVENIENCE. This script runs in the FAST lane
# (`.githooks/pre-push`), that is, on EVERY branch, and with `import yaml` as the only route it returned 2 as soon as
# the library was missing => it rejected any push from a container without it, where
# there is also no `pip` in any form. It is the THIRD time that the same dependency blocks the
# lane: `taskfile-shape.py` closed it on 2026-08-20, `check-ci-timeout-arithmetic.sh` on
# 2026-08-23, and this one was right BEHIND the second, so fixing one uncovered the next.
#
# The fallback reading is CONSERVATIVE and recognizes ONE shape: `id: gitleaks` alone on its line at
# eight spaces and, inside the SAME item, a `run: |` whose body is at ten. Faced with anything else it
# does NOT guess: it returns empty, and the guard below turns that into the same old 2.
# A false green in a secrets gate is worse than staying blocked.
STEP="$(python3 - "$WF" <<'STEPEOF'
import sys, io, os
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
    for st in d["jobs"]["secrets"]["steps"]:
        if st.get("id") == "gitleaks":
            return st["run"]
    return ""
def via_flat_read():
    idx = None
    for i, l in enumerate(lines):
        if l == "        id: gitleaks":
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
	# ⛔ THE MESSAGE MISATTRIBUTED ITS OWN CAUSE, and it is not cosmetic. This `||` catches ANY
	# failure of the interpreter —missing module included— and reported it as «I cannot extract the gitleaks
	# step», that is, as a problem with the SHAPE of the workflow. Whoever debugs it goes to
	# `.github/workflows/`, which is fine, instead of to the dependency, which is what fails.
	#
	# It is not a hypothesis: it happened to ANOTHER LANE this early morning. It saw that message, was about to
	# publish that the cause was something else, and only avoided it by running the script by hand to see the
	# traceback that was left above, loose. The defect came in with `d2f21c592` (2026-08-22) and is still
	# LIVE in `main`, so it misleads anyone who pushes today.
	#
	# The two halves send you to look at different places, so they are written differently — which is the
	# three-answer contract that this script already declares above.
	echo "test-ci-secrets-cap: 2 COULD NOT LOOK — could not EXECUTE the workflow reader (interpreter or environment), so its shape cannot be assessed" >&2
	exit 2
}
[ -n "$STEP" ] || { echo "test-ci-secrets-cap: 2 COULD NOT LOOK — reader RAN but did not find the gitleaks step: either the workflow has an unexpected shape or the fallback reader could not read it" >&2; exit 2; }

case "$STEP" in
*PIPESTATUS*) : ;;
*) echo "test-ci-secrets-cap: 2 COULD NOT LOOK — extracted step does not read PIPESTATUS" >&2; exit 2 ;;
esac

# The job's ceiling has to stay ABOVE the inner bound, or the bound never gets to fire
# and all of this is decorative.
# The job's ceiling comes from `scripts/ci-timeouts.py`, which ALREADY has its path without PyYAML and is already the
# reader of ceilings of this repository. Reusing it avoids a THIRD copy of the same reading,
# which is how two guards of the same fact end up disagreeing.
CEILING="$(python3 "$(dirname "${BASH_SOURCE[0]:-$0}")/ci-timeouts.py" "$(dirname "$WF")" 2>/dev/null \
	| awk -F'\t' '$1=="JOB" && $2=="mainline-ci.yml" && $3=="secrets" {print $4}')"
BOUND="$(printf '%s' "$STEP" | grep -oE '[0-9]+m \\?$|[0-9]+m ' | grep -oE '[0-9]+' | head -1)"
if [ -n "${BOUND:-}" ] && [ -n "${CEILING:-}" ] && [ "$BOUND" -lt "$CEILING" ]; then
	ok "internal limit (${BOUND}m) is below the job limit (${CEILING}m)"
else
	bad "internal limit vs job limit" "internal='${BOUND:-?}' job='${CEILING:-?}': internal limit cannot trigger first"
fi

# ⛔ THE SUBSTITUTE FOR `task` HAS TO BE ABLE TO EXECUTE, and in this container /tmp is mounted
# noexec. Without this search, `mktemp -d` falls in /tmp, bash SKIPS the substitute because it cannot
# execute it and runs the REAL `task`: the test came to measure the real gitleaks sweep instead of
# the step's script. It came out red for the wrong reason, and could have come out green.
EXEC_DIR=""
for cand in "${TMPDIR:-}" /workspace/.olivares-tmptest "$ROOT/.ci-secrets-cap-tmp"; do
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
	echo "test-ci-secrets-cap: 2 COULD NOT LOOK — no working directory allows execution;" >&2
	echo "test-ci-secrets-cap:   without it, the \`task\` substitute is skipped and the real scan is measured." >&2
	exit 2
fi

run_task() { # $1 = behavior of the substituted `task`; prints "<rc>|<output>"
	local mode="$1" box rc out
	box="$(mktemp -d "$EXEC_DIR/ci-secrets-cap.XXXXXX")"
	mkdir -p "$box/bin"
	case "$mode" in
	hangs) printf '#!/usr/bin/env bash\nsleep 30\n' > "$box/bin/task" ;;
	clean) printf '#!/usr/bin/env bash\necho "check-secrets: CLEAN"\nexit 0\n' > "$box/bin/task" ;;
	dirty) printf '#!/usr/bin/env bash\necho "check-secrets: DIRTY"\nexit 1\n' > "$box/bin/task" ;;
	esac
	chmod +x "$box/bin/task"
	# The real bound is minutes; here it is reduced to 2s so that the case can be tested.
	printf '%s\n' "$STEP" | sed -E 's/(--kill-after=)[0-9]+s ([0-9]+m)/\13s 2s/' > "$box/step.sh"
	out="$(PATH="$box/bin:$PATH" RUNNER_TEMP="$box" bash -e "$box/step.sh" 2>&1)" && rc=0 || rc=$?
	rm -rf -- "$box"
	printf '%s|%s' "$rc" "$(printf '%s' "$out" | tr '\n' ' ')"
}

echo "test-ci-secrets-cap: running out of time is a failure WITH A REASON, not cancelled"

r="$(run_task hangs)"
if [ "${r%%|*}" = "2" ] && case "${r#*|}" in *"UNVERIFIED"*) true ;; *) false ;; esac; then
	ok "reaching the limit returns 2 and NAMES the inability to inspect"
else
	bad "reaching the limit" "rc=${r%%|*} output='${r#*|}'"
fi

r="$(run_task clean)"
[ "${r%%|*}" = "0" ] && ok "a clean scan still returns 0" || bad "clean scan" "rc=${r%%|*}"

r="$(run_task dirty)"
[ "${r%%|*}" = "1" ] && ok "a real finding still returns 1, not swallowed by the limit" \
	|| bad "real finding" "rc=${r%%|*} — scan exit code is not preserved"

# NEGATIVE CONTROL: read the PIPE's code instead of PIPESTATUS. An exhausted sweep has to
# turn green; if it does not, this test does not distinguish the two forms and proves nothing.
STEP_OLD="$(printf '%s\n' "$STEP" | sed 's/rc=\${PIPESTATUS\[0\]}/rc=$?/')"
if [ "$STEP_OLD" = "$STEP" ]; then
	bad "NEGATIVE CONTROL" "could not construct the old form: mutant does not apply"
else
	STEP_ORIG="$STEP"; STEP="$STEP_OLD"
	r="$(run_task hangs)"
	STEP="$STEP_ORIG"
	[ "${r%%|*}" = "0" ] && ok "NEGATIVE CONTROL: reading the pipe status makes a timed-out scan GREEN" \
		|| bad "NEGATIVE CONTROL" "old form returned rc=${r%%|*}, expected 0: this test cannot distinguish them"
fi

if [ "$failures" -eq 0 ]; then
	echo "test-ci-secrets-cap: 0 CLEAN — 5 cases"
	exit 0
fi
echo "test-ci-secrets-cap: 1 — $failures failed case(s)"
exit 1
