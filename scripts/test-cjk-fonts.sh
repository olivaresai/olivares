#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# The console names its languages in their own script (Settings > Language: 日本語, 한국어, 中文). A
# capture host with no Japanese, Korean or Chinese font draws those names blank, and the picture shows
# text the product draws and the host cannot. scripts/docs-captures.sh refuses such a host before it
# starts an engine (scripts/lib/cjk-fonts.sh); this test pins the refusal with a stand-in fc-list.
set -u -o pipefail

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")/.." && pwd)"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
ok=0
fail=0
paso() { printf 'ok   %s\n' "$1"; ok=$((ok + 1)); }
malo() { printf 'FAIL %s\n' "$1"; fail=$((fail + 1)); }

if [ ! -f "$ROOT/scripts/lib/cjk-fonts.sh" ]; then
	malo "scripts/lib/cjk-fonts.sh does not exist"
	printf '\ntest-cjk-fonts: %d passed, %d failed\n' "$ok" "$fail"
	exit 1
fi

# A stand-in fc-list that knows the languages in $FONT_LANGS: `fc-list :lang=xx family` prints one family
# for a known language and nothing otherwise, as fontconfig does.
mkdir -p "$WORK/bin"
cat >"$WORK/bin/fc-list" <<'SH'
#!/usr/bin/env bash
lang="${1#:lang=}"
case " ${FONT_LANGS:-} " in *" $lang "*) echo "Noto Sans CJK $lang" ;; esac
exit 0
SH
chmod +x "$WORK/bin/fc-list"

check() { # want-rc, FONT_LANGS, name
	local got out
	out="$(FONT_LANGS="$2" PATH="$WORK/bin:$PATH" bash -c '. "$1/scripts/lib/cjk-fonts.sh" && require_cjk_fonts' _ "$ROOT" 2>&1)"
	got=$?
	if [ "$got" = "$1" ]; then
		paso "$3 (rc $got)"
	else
		malo "$3: rc $got, expected $1: $out"
	fi
	printf '%s' "$out" >"$WORK/last.txt"
}
check 0 "ja ko zh" "a host with Japanese, Korean and Chinese fonts passes"
check 1 "" "a host with no CJK font is refused"
grep -q 'ja ko zh' "$WORK/last.txt" && paso "the refusal names the three missing languages in one line" ||
	malo "the refusal does not name the missing languages: $(cat "$WORK/last.txt")"
check 1 "ja ko" "a host without a Chinese font is refused"
check 1 "zh" "a host with only a Chinese font is refused"
# No fc-list at all: the host cannot be asked, so it is refused too.
out="$(PATH="/nonexistent" /bin/bash -c '. "$1/scripts/lib/cjk-fonts.sh" && require_cjk_fonts' _ "$ROOT" 2>&1)"
rc=$?
[ "$rc" = 1 ] && paso "a host without fc-list is refused (rc 1)" || malo "a host without fc-list gave rc $rc: $out"
# The harness asks before it starts an engine, not after the captures.
if python3 - "$ROOT/scripts/docs-captures.sh" <<'PY'; then
import sys
text = open(sys.argv[1], encoding="utf8").read()
asked = text.find("require_cjk_fonts ||")
engine = text.find('"$BIN" serve')
sys.exit(0 if 0 <= asked < engine else 1)
PY
	paso "docs-captures.sh refuses a host without CJK fonts before it starts an engine"
else
	malo "docs-captures.sh does not call require_cjk_fonts before the first engine"
fi

printf '\ntest-cjk-fonts: %d passed, %d failed\n' "$ok" "$fail"
[ "$fail" -eq 0 ] || exit 1
exit 0
