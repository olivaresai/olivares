#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# Battery for scripts/check-commerce-entity-fks.sh. It builds fake trees and checks
# the THREE verdicts, including a NEGATIVE CONTROL that must exit 0: a gate that is only
# tested with failing cases does not tell «finds the defect» from «always shouts».
#
# And the rc is captured on the SAME line that runs the script. Writing it in a separate command
# (`$?` or `${PIPESTATUS[0]}` after an echo) measures the echo. It is the class of defect this
# tree has already measured, and it is not repeated in a new file.
set -uo pipefail
d=   # cleared before the trap: an exit before the assignment removes nothing of the caller's
trap 'rm -rf -- "${d:-}"' EXIT   # every exit; d only ever holds a fake tree from make_tree

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SCRIPT="$REPO_ROOT/scripts/check-commerce-entity-fks.sh"
pass_count=0; fail_count=0

check() { # <name> <expected> <actual>
	if [ "$2" = "$3" ]; then printf '  ok    %-58s rc=%s\n' "$1" "$3"; pass_count=$((pass_count+1))
	else printf '  FAIL  %-58s expected=%s got=%s\n' "$1" "$2" "$3"; fail_count=$((fail_count+1)); fi
}

make_tree() { # -> prints the path of a complete, healthy fake tree
	local d; d="$(mktemp -d "${TMPDIR:-/tmp}/commfk-t.XXXXXX")"
	mkdir -p "$d/commercial/commerce/cmd/commerce" "$d/commercial/commerce/migrations"
	cp "$REPO_ROOT/commercial/commerce/migrations/"*.up.sql "$d/commercial/commerce/migrations/"
	cp "$REPO_ROOT/commercial/commerce/cmd/commerce/main.go" "$d/commercial/commerce/cmd/commerce/main.go"
	printf '%s' "$d"
}

# 1 · NEGATIVE CONTROL — the real tree, unmutated
rc=0; bash "$SCRIPT" "$REPO_ROOT" >/dev/null 2>&1 || rc=$?
check "the real tree is CLEAN (negative control)" 0 "$rc"

# 2 · an FK in the migrations that the list does not declare
d="$(make_tree)"
cat > "$d/commercial/commerce/migrations/900_mutant.up.sql" <<'SQL'
CREATE TABLE commerce.mutant (
    id        TEXT PRIMARY KEY,
    entity_id TEXT NOT NULL REFERENCES commerce.legal_entities(entity_id)
);
SQL
rc=0; output="$(bash "$SCRIPT" "$d" 2>&1)" || rc=$?
check "an undeclared NEW FK -> finding" 1 "$rc"
case "$output" in *mutant_entity_id_fkey*) check "and NAMES the row to add" 0 0 ;;
                  *) check "and NAMES the row to add" 0 1 ;; esac
rm -rf "$d"

# 3 · a declared entry that no migration creates
d="$(make_tree)"
python3 - "$d/commercial/commerce/cmd/commerce/main.go" <<'PY'
import sys,re
p=sys.argv[1]; s=open(p).read()
m=re.search(r"([^\S\n]*)\('grant_commands_entity_id_fkey'[^\n]*\n",s)
s=s.replace(m.group(0), m.group(0).rstrip('\n').rstrip()+",\n"+m.group(1)+"('phantom_entity_id_fkey', 'phantom', 'entity_id')\n")
open(p,'w').write(s)
PY
rc=0; output="$(bash "$SCRIPT" "$d" 2>&1)" || rc=$?
check "a declared PHANTOM entry -> finding" 1 "$rc"
case "$output" in *phantom*) check "and NAMES the extra row" 0 0 ;;
                  *) check "and NAMES the extra row" 0 1 ;; esac
rm -rf "$d"

# 4 · COULD NOT LOOK: without main.go
d="$(make_tree)"; rm -f "$d/commercial/commerce/cmd/commerce/main.go"
rc=0; bash "$SCRIPT" "$d" >/dev/null 2>&1 || rc=$?
check "missing main.go -> COULD NOT LOOK" 2 "$rc"
rm -rf "$d"

# 5 · COULD NOT LOOK: without migrations
d="$(make_tree)"; rm -f "$d/commercial/commerce/migrations/"*.up.sql
rc=0; bash "$SCRIPT" "$d" >/dev/null 2>&1 || rc=$?
check "missing migrations -> COULD NOT LOOK" 2 "$rc"
rm -rf "$d"

# 6 · COULD NOT LOOK: a shape the script does NOT know how to read
d="$(make_tree)"
cat > "$d/commercial/commerce/migrations/901_alter.up.sql" <<'SQL'
ALTER TABLE commerce.other
    ADD CONSTRAINT other_entity_id_fkey FOREIGN KEY (entity_id)
    REFERENCES commerce.legal_entities(entity_id);
SQL
rc=0; bash "$SCRIPT" "$d" >/dev/null 2>&1 || rc=$?
check "an ALTER ... ADD CONSTRAINT -> COULD NOT LOOK, does not guess" 2 "$rc"
rm -rf "$d"

# 7 · the unreadable list is also 2, not 0
d="$(make_tree)"
python3 - "$d/commercial/commerce/cmd/commerce/main.go" <<'PY'
import sys,re
p=sys.argv[1]; s=open(p).read()
s=s.replace('expected_entity_foreign_keys(','expected_entity_foreign_keys_RENAMED(')
open(p,'w').write(s)
PY
rc=0; bash "$SCRIPT" "$d" >/dev/null 2>&1 || rc=$?
check "unreadable list -> COULD NOT LOOK (not 'clean')" 2 "$rc"
rm -rf "$d"

echo
echo "commerce-entity-fks: $pass_count passed, $fail_count failed"
[ "$fail_count" = "0" ] || exit 1
