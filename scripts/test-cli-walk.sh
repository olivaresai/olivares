#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# Battery for scripts/cli-walk.mjs. Each case BUILDS a fake binary with the shape it claims;
# none reads the real binary, and none accepts a verdict it did not provoke.
set -uo pipefail
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SUT="$HERE/scripts/cli-walk.mjs"
BASH_BIN="$(command -v bash)"
# THE SCRATCH IS CHOSEN, NOT IMPOSED. The `sol max` contrast of pointed out that pinning the scratch under
# ROOT_DIR without looking fails on a non-writable root (a read-only CI checkout) and also OVERRIDES
# a good TMPDIR the runner might supply. So candidates are tried in order and the first
# one that really works wins: writable AND executable, which is what these cases need. If
# none works, it is 2 COULD NOT LOOK and not a red. The caller's choice is respected first.
pick_scratch() {
	local base d
	for base in "${TMPDIR:-}" "$HERE/.cli-walk-tmp" /var/tmp; do
		[ -n "$base" ] || continue
		mkdir -p "$base" 2>/dev/null || continue
		d="$(TMPDIR="$base" mktemp -d 2>/dev/null)" || continue
		printf '#!/bin/sh\nexit 0\n' > "$d/.probe" 2>/dev/null
		chmod +x "$d/.probe" 2>/dev/null
		if "$d/.probe" >/dev/null 2>&1; then rm -f "$d/.probe"; printf '%s' "$d"; return 0; fi
		rm -rf "$d" 2>/dev/null
	done
	return 1
}
W="$(pick_scratch)" || W=""
if [ -z "$W" ]; then
	echo "test-cli-walk: 2 COULD NOT LOOK — no usable scratch directory (tried TMPDIR=${TMPDIR:-unset}, $HERE/.cli-walk-tmp, /var/tmp): no writable executable location" >&2
	exit 2
fi
trap 'rm -rf "$W"' EXIT

# All the cases BUILD a decoy binary and EXECUTE it. If $W lands on a
# noexec mount (normal for /tmp in these containers) cli-walk does not start even one and the
# fifteen exit rc=2. Measured on 2026-08-23: it was reported as «3 pass, 12 fail», that is,
# an ENVIRONMENT problem disguised as twelve product findings, which is worse than not
# running: it sends people to debug twelve defects that do not exist. A bench that cannot look
# SAYS SO. With TMPDIR under an executable mount all fifteen pass.
# ⛔ AND THE PROBE ABOVE IS NOT ENOUGH, because it is not representative of the subject. The `sol max` contrast
# of this same branch proved it: the SUT is `scripts/cli-walk.mjs`, which needs NODE, and a probe that
# only shows a `#!/bin/sh` starts passes on a box without node. Measured on 2026-08-23 removing
# node from PATH: `0 pass, 15 fail`, all with rc=127 -- FIFTEEN false reds, which is exactly the
# disease this block exists to cure, only worse than the original. A probe is calibrated
# against what the subject does, not against what is convenient to check.
printf 'process.exit(0)\n' > "$W/.probe.mjs" 2>/dev/null
if ! command -v node >/dev/null 2>&1 || ! node "$W/.probe.mjs" >/dev/null 2>&1; then
	echo "test-cli-walk: 2 COULD NOT LOOK — subject is $SUT and node cannot execute in this environment" >&2
	exit 2
fi
rm -f "$W/.probe.mjs"
passes=0; failures=0; infra=0
check() { # <name> <expected rc> <actual rc> [text that MUST appear] [output]
	local n="$1" e="$2" o="$3" t="${4:-}" s="${5:-}"
	# ⛔ 127 IS NOT A VERDICT. It is «command not found»: node broken halfway, a `grep` that is not there.
	# The contrast caught it — the probe passes and the infrastructure can still fall over AFTERWARDS,
	# and without this every fall was counted as a product finding and the push was rejected because of it.
	[ "$o" = 127 ] && infra=$((infra+1))
	if [ "$e" != "$o" ]; then printf '  FAIL  %-56s rc=%s (expected %s)\n' "$n" "$o" "$e"; failures=$((failures+1)); return; fi
	if [ -n "$t" ] && ! grep -qF "$t" <<<"$s"; then printf '  FAIL  %-56s does not report «%s»\n' "$n" "$t"; failures=$((failures+1)); return; fi
	printf '  ok    %-56s rc=%s\n' "$n" "$o"; passes=$((passes+1))
}

# fake_binary <file> <broken_help:0|1> <flag_rc> <extra_body>
fake_binary() {
	local f="$1" broken="$2" rcflag="$3" extra="${4:-}"
	cat >"$f" <<FAKE
#!/usr/bin/env bash
last="\${@: -1}"
if [ "\$last" = "--help" ]; then
  if [ "$broken" = "1" ] && [ "\$1" = "broken" ]; then echo "no usage"; exit 0; fi
  if [ \$# -eq 1 ]; then
    printf 'Commands:\n  alpha   first\n  broken  second\n  ls      third\n\nUsage:\n  x [command]\n'
  else
    # The decoy DECLARES --server: without it the walk classifies it as LOCAL and does not take it to the
    # engine, which is exactly the distinction the LOCAL vs NETWORK section checks further down.
    printf 'Usage:\n  x %s\n\nFlags:\n      --server string   base\n' "\$1"
  fi
  exit 0
fi
case "\$last" in --esta-bandera-no-existe-jamas) exit $rcflag ;; esac
$extra
exit 0
FAKE
	chmod +x "$f"
}

echo "CLEAN — a binary meeting its own contract passes"
fake_binary "$W/ok" 0 2
s="$(OLIVARES_CLI_BIN="$W/ok" node "$SUT" 2>&1)"; rc=$?
check "a consistent binary is clean" 0 "$rc" "CLEAN" "$s"
check "discovers commands from the binary itself" 0 "$rc" "command(s) discovered" "$s"
check "SAYS that no engine was traversed" 0 "$rc" "NO OLIVARES_CLI_BASE" "$s"

echo "RED — contract violations are NAMED"
fake_binary "$W/help" 1 2
s="$(OLIVARES_CLI_BIN="$W/help" node "$SUT" 2>&1)"; rc=$?
check "help without 'Usage:' is a finding" 1 "$rc" "[help] broken" "$s"
fake_binary "$W/flag" 0 1
s="$(OLIVARES_CLI_BIN="$W/flag" node "$SUT" 2>&1)"; rc=$?
check "unknown flag that does NOT return 2 is a finding" 1 "$rc" "the binary promises 2" "$s"
check "names the returned exit code" 1 "$rc" "returned 1" "$s"

echo "ENGINE — 404 is a finding; usage errors are NOT coverage"
fake_binary "$W/e404" 0 2 'case "$1" in ls) echo "GET /v1/m/x: 404 not found" ; exit 6 ;; esac'
s="$(OLIVARES_CLI_BIN="$W/e404" OLIVARES_CLI_BASE=https://127.0.0.1:1 node "$SUT" 2>&1)"; rc=$?
check "an engine 404 is a finding" 1 "$rc" "[route] ls" "$s"
fake_binary "$W/e401" 0 2 'case "$1" in ls) echo "401 unauthorized" ; exit 3 ;; esac'
s="$(OLIVARES_CLI_BIN="$W/e401" OLIVARES_CLI_BASE=https://127.0.0.1:1 node "$SUT" 2>&1)"; rc=$?
check "a 401 is NOT a finding: the guard works" 0 "$rc" "CLEAN" "$s"
check "scope is declared" 0 "$rc" "NETWORK command(s) reached" "$s"

echo "LOCAL vs NETWORK — a command without --server is not a traversal failure"
#    Measured on 2026-08-19: the first version passed --server to EVERY read command, and
#    `audit ls`, `connector ls`, `keys ls` and `migrate status` answered «unknown flag: --server».
#    They are LOCAL. Counting them as «missing arguments» invented the cause: the argument was EXTRA.
cat >"$W/mixed" <<'FAKE2'
#!/usr/bin/env bash
last="${@: -1}"
if [ "$last" = "--help" ]; then
  if [ $# -eq 1 ]; then printf 'Commands:
  ls      network
  status  local

Usage:
  x [command]
'; exit 0; fi
  case "$1" in
    ls)     printf 'Usage:
  x ls

Flags:
      --server string   base
' ;;
    status) printf 'Usage:
  x status

Flags:
      --data-dir string   local
' ;;
    *)      printf 'Usage:
  x %s
' "$1" ;;
  esac
  exit 0
fi
case "$last" in --esta-bandera-no-existe-jamas) exit 2 ;; esac
case "$1" in
  ls)     echo "401 unauthorized"; exit 3 ;;
  status) echo "Error: unknown flag: --server"; exit 2 ;;
esac
exit 0
FAKE2
chmod +x "$W/mixed"
s="$(OLIVARES_CLI_BIN="$W/mixed" OLIVARES_CLI_BASE=https://127.0.0.1:1 node "$SUT" 2>&1)"; rc=$?
check "local command is NOT counted as a traversal usage error" 0 "$rc" "1 read command(s) are LOCAL" "$s"
check "network command DOES reach the engine" 0 "$rc" "1 of 1 NETWORK command(s) reached" "$s"

echo "⛔ THE CASE THIS SCRIPT PREVENTS FROM RECURRING"
#    All the read commands exit with a usage error: they did NOT reach the engine. Counting that as
#    coverage was the error measured on 2026-08-19 («0 findings in 33», 25 of them without reaching).
cat >"$W/empty" <<'FAKE3'
#!/usr/bin/env bash
last="${@: -1}"
if [ "$last" = "--help" ]; then
  if [ $# -eq 1 ]; then printf 'Commands:
  ls      network

Usage:
  x [command]
'; exit 0; fi
  printf 'Usage:
  x %s

Flags:
      --server string   base
' "$1"; exit 0
fi
case "$last" in --esta-bandera-no-existe-jamas) exit 2 ;; esac
case "$1" in ls) exit 2 ;; esac
exit 0
FAKE3
chmod +x "$W/empty"
s="$(OLIVARES_CLI_BIN="$W/empty" OLIVARES_CLI_BASE=https://127.0.0.1:1 node "$SUT" 2>&1)"; rc=$?
check "with an engine but ZERO commands reaching it, returns 2, not 0" 2 "$rc" "COULD NOT LOOK" "$s"

echo "COULD NOT LOOK — never a pass"
s="$(node "$SUT" 2>&1)"; rc=$?
check "missing OLIVARES_CLI_BIN returns 2" 2 "$rc" "missing OLIVARES_CLI_BIN" "$s"
s="$(OLIVARES_CLI_BIN="$W/no-such-binary" node "$SUT" 2>&1)"; rc=$?
check "a nonexistent binary returns 2" 2 "$rc" "does not exist" "$s"
printf '#!/usr/bin/env bash\nprintf "Usage:\\n  x\\n"\nexit 0\n' >"$W/nochildren"; chmod +x "$W/nochildren"
s="$(OLIVARES_CLI_BIN="$W/nochildren" node "$SUT" 2>&1)"; rc=$?
check "zero discovered commands returns 2, not 0" 2 "$rc" "does not demonstrate a clean result" "$s"

echo
echo "cli-walk self-test: $passes passed, $failures failed"
if [ "$infra" -gt 0 ]; then
	echo "test-cli-walk: 2 COULD NOT LOOK — $infra case(s) returned 127 (command not found): host issue, not product issue" >&2
	exit 2
fi
[ "$failures" -eq 0 ]
