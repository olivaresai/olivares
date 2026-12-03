#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# test-cosign-contract-verdicts.sh — proves that check-cosign-contract.sh tells its THREE
# answers apart, not two (C15-P6).
#
# ⛔ WHY THIS BATTERY AND NOT A LINE IN THE GATE. Until 2026-08-18 the gate exited **1**
#    when cosign was not on PATH. The written argument was good (the signing pipeline
#    needs it, so it is not a «skip») and the encoding was bad: a 1 says «the signing
#    contract is BROKEN» when the truth is that **it could not be tested**. A gate that answers
#    «broken» to an absence teaches people to ignore it, and an ignored gate stops being a control.
#
#    The policy did NOT change: 2 is still non-zero and still fails the job the same. What changed is
#    that the code says WHICH of the two things happened. This battery is what keeps them from
#    merging again, because no form lint sees the difference between 1 and 2.
#
# ⛔ THE DECOYS GO OUTSIDE /tmp, AND THAT IS A MEASUREMENT, NOT A PREFERENCE: on this box `/tmp`
#    is mounted NOEXEC, so a fake `cosign` created there returns **126** and the cell
#    would measure the mount instead of the gate. They go under the working tree.
#
# Exit: 0 all pass · 1 some fail · 2 the test bench could not be set up.
set -uo pipefail
LC_ALL=C
export LC_ALL

REPO_ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd -P)"
GATE="$REPO_ROOT/scripts/check-cosign-contract.sh"
[ -r "$GATE" ] || {
	echo "test-cosign-contract-verdicts: ⛔ COULD NOT LOOK: $GATE does not exist" >&2
	exit 2
}

BENCH="$(mktemp -d "$REPO_ROOT/.cosign-verdicts-XXXXXX")" || {
	echo "test-cosign-contract-verdicts: ⛔ COULD NOT LOOK: could not create the test directory" >&2
	exit 2
}
trap 'rm -rf "$BENCH"' EXIT

# ── The PATH without cosign ──────────────────────────────────────────────────────
# «This box has no cosign» is not enough: the cell must hold also where it IS present.
# A PATH is built with links only to what the gate uses before deciding.
NOCOSIGN="$BENCH/no-cosign"
mkdir -p "$NOCOSIGN"
for h in dirname awk sed mktemp cat rm grep printf env sh bash; do
	bin_path="$(command -v "$h" 2>/dev/null)" || continue
	ln -sf "$bin_path" "$NOCOSIGN/$h" 2>/dev/null || true
done
if [ -n "$(command -v cosign 2>/dev/null)" ] && [ -e "$NOCOSIGN/cosign" ]; then
	echo "test-cosign-contract-verdicts: ⛔ COULD NOT LOOK: decoy PATH included cosign" >&2
	exit 2
fi

pass_count=0
fail_count=0

assert_rc() {
	label="$1"
	expected="$2"
	actual="$3"
	if [ "$actual" -eq "$expected" ]; then
		printf '  ok    %-58s rc=%s\n' "$label" "$actual"
		pass_count=$((pass_count + 1))
	else
		printf '  FAIL  %-58s rc=%s (expected %s)\n' "$label" "$actual" "$expected"
		fail_count=$((fail_count + 1))
	fi
}

# ── 1 · No binary to test ⇒ COULD NOT LOOK (2), never «broken» nor «clean» ─────────
PATH="$NOCOSIGN" bash "$GATE" >"$BENCH/1.log" 2>&1
assert_rc "cosign absent from PATH is COULD NOT LOOK" 2 "$?"

# ── 2 · OLIVARES_COSIGN_BIN pointing at something non-executable ⇒ could not look either ────────
printf 'I am not executable\n' >"$BENCH/no-exec"
chmod -x "$BENCH/no-exec"
OLIVARES_COSIGN_BIN="$BENCH/no-exec" bash "$GATE" >"$BENCH/2.log" 2>&1
assert_rc "nonexecutable OLIVARES_COSIGN_BIN is COULD NOT LOOK" 2 "$?"

# ── 3 · A cosign that IS present and reports another version ⇒ that is a finding (1) ───────────────
# ⛔ THE DIRECTION THAT MAKES THE TWO ABOVE VALID. Without it, a gate that returned 2
#    ALWAYS would pass both of them and would distinguish nothing.
mkdir -p "$BENCH/other-version"
cat >"$BENCH/other-version/cosign" <<'EOF'
#!/usr/bin/env bash
[ "${1:-}" = "version" ] && { echo "GitVersion:    v9.9.9"; exit 0; }
exit 0
EOF
chmod +x "$BENCH/other-version/cosign"
PATH="$BENCH/other-version:$NOCOSIGN" bash "$GATE" >"$BENCH/3.log" 2>&1
assert_rc "cosign present with a different version is a FINDING" 1 "$?"

# ── 4 · A cosign that resolves and does not start ⇒ finding (1), not absence ───────────────────
# This is the case measured on 2026-07-25: a containment shim with no binary behind it. It is PRESENT, so
# it is not «could not look»: it is an unusable cosign, which is a measured fact.
mkdir -p "$BENCH/broken"
cat >"$BENCH/broken/cosign" <<'EOF'
#!/usr/bin/env bash
echo "shim with no binary behind it" >&2
exit 127
EOF
chmod +x "$BENCH/broken/cosign"
PATH="$BENCH/broken:$NOCOSIGN" bash "$GATE" >"$BENCH/4.log" 2>&1
assert_rc "cosign present but unusable is a FINDING" 1 "$?"

# ── 5 · The message NAMES the answer, or the operator cannot act on it ──────────
if grep -q "UNVERIFIED" "$BENCH/1.log" 2>/dev/null; then
	printf '  ok    %-58s\n' "exit 2 is explained by UNVERIFIED in the message"
	pass_count=$((pass_count + 1))
else
	printf '  FAIL  %-58s\n' "exit 2 did not state that verification was impossible"
	fail_count=$((fail_count + 1))
fi
# And it cannot read as a pass: a non-zero rc with a message that sounds like a «skip» is
# exactly what this separation came to prevent.
if grep -qiE "\bskipp?(ed|ing)\b" "$BENCH/1.log" 2>/dev/null; then
	printf '  FAIL  %-58s\n' "exit 2 message reads as a SKIP"
	fail_count=$((fail_count + 1))
else
	printf '  ok    %-58s\n' "exit 2 message does not read as a skip"
	pass_count=$((pass_count + 1))
fi

echo "test-cosign-contract-verdicts: $pass_count passed, $fail_count failed"
[ "$fail_count" -eq 0 ] || exit 1
exit 0
