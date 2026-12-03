#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# check-commerce-entity-fks.sh — the allowlist of foreign keys toward
# commerce.legal_entities lives TYPED INSIDE an embedded SQL in
# commercial/commerce/cmd/commerce/main.go, and nothing derived it from the migrations that
# create them. On 2026-08-20 migration 010 added commerce.legal_entity_decisions with an FK
# toward legal_entities; the list was not touched since 08-13. Measured consequence: the startup
# postflight classified it as an UNEXPECTED FK and the service REFUSED to serve
# —eight race-rest tests red two days in a row with «run exited before serving»—, and
# the commerce service would not have started against a database migrated to 010.
#
# THREE ANSWERS, like every gate in this tree:
#   0  clean    — the two lists match exactly
#   1  finding  — some entry is extra or missing
#   2  COULD NOT LOOK — I cannot find the files, or a migration uses a form that this
#                     script does not know how to read. It does not guess: an FK that I cannot name is a 2.
set -euo pipefail

ROOT="${1:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"
MAIN="$ROOT/commercial/commerce/cmd/commerce/main.go"
MIGRATIONS_DIR="$ROOT/commercial/commerce/migrations"

if [ ! -r "$MAIN" ]; then
	echo "check-commerce-entity-fks: COULD NOT CHECK — cannot read $MAIN" >&2; exit 2
fi
if [ ! -d "$MIGRATIONS_DIR" ]; then
	echo "check-commerce-entity-fks: COULD NOT CHECK — missing directory $MIGRATIONS_DIR" >&2; exit 2
fi

tmp="$(mktemp -d "${TMPDIR:-/tmp}/commfk.XXXXXX")"
trap 'rm -rf "$tmp"' EXIT

# --- 1. what is DECLARED: the allowlist in the embedded SQL -----------------------------
# One line per entry, format "<table> <column>".
awk '
	/expected_entity_foreign_keys\(/ { inside=1; next }
	inside && /^[[:space:]]*\)/      { inside=0 }
	inside && /^[[:space:]]*\(/ {
		line=$0
		gsub(/[()]/,"",line); gsub(/'"'"'/,"",line); gsub(/,[[:space:]]*$/,"",line)
		n=split(line,c,/,[[:space:]]*/)
		if (n>=3) { gsub(/^[[:space:]]+|[[:space:]]+$/,"",c[2]); gsub(/^[[:space:]]+|[[:space:]]+$/,"",c[3]); print c[2], c[3] }
	}
' "$MAIN" | sort -u > "$tmp/declared"

if [ ! -s "$tmp/declared" ]; then
	echo "check-commerce-entity-fks: COULD NOT CHECK — cannot read expected_entity_foreign_keys in $MAIN" >&2
	exit 2
fi

# --- 2. what is REAL: the FKs that the migrations create ---------------------------------
# The table is the current CREATE TABLE and the column the first field of the REFERENCES line.
# ⛔ AND IT TRACKS WHETHER WE ARE INSIDE THE BLOCK: a REFERENCES to legal_entities that appears
# OUTSIDE a CREATE TABLE (an ALTER TABLE ... ADD CONSTRAINT, for example) cannot be
# attributed to a table by reading backward — the previous version of this script hung it on the
# last CREATE TABLE seen and answered 1 with an INVENTED list where it should have answered 2.
# Its own battery caught it with a three-line fixture. An FK that I cannot attribute is a 2.
awk '
	BEGIN { IGNORECASE=1; inside=0; orphan=0 }
	/^[[:space:]]*CREATE[[:space:]]+TABLE/ {
		line=$0
		sub(/.*CREATE[[:space:]]+TABLE[[:space:]]+(IF[[:space:]]+NOT[[:space:]]+EXISTS[[:space:]]+)?/,"",line)
		sub(/^commerce\./,"",line)
		sub(/[[:space:](].*/,"",line)
		table=line; inside=1
	}
	/REFERENCES[[:space:]]+commerce\.legal_entities/ {
		if (inside && table != "" && $1 != "") print table, $1
		else orphan=1
	}
	/^[[:space:]]*\)[[:space:]]*;/ { inside=0; table="" }
	END { if (orphan) print "__ORPHAN__ __ORPHAN__" }
' "$MIGRATIONS_DIR"/*.up.sql | sort -u > "$tmp/real"

if command grep -q '^__ORPHAN__' "$tmp/real"; then
	echo "check-commerce-entity-fks: COULD NOT CHECK — a REFERENCES to commerce.legal_entities appears" >&2
	echo "  outside a CREATE TABLE (ALTER TABLE ... ADD CONSTRAINT, or a form this script cannot" >&2
	echo "  associate with its table). Refusing to approve an incomplete list." >&2
	exit 2
fi

if [ ! -s "$tmp/real" ]; then
	echo "check-commerce-entity-fks: COULD NOT CHECK — no foreign keys to legal_entities found in $MIGRATIONS_DIR" >&2
	exit 2
fi

# --- 3. comparison ------------------------------------------------------------------------
missing="$(comm -13 "$tmp/declared" "$tmp/real" || true)"
extra="$(comm -23 "$tmp/declared" "$tmp/real" || true)"
n_dec="$(command grep -c . "$tmp/declared" || true)"
n_real="$(command grep -c . "$tmp/real" || true)"

if [ -z "$missing" ] && [ -z "$extra" ]; then
	echo "check-commerce-entity-fks: CLEAN — the $n_real foreign keys to legal_entities created by migrations"
	echo "  exactly match the $n_dec declared by expected_entity_foreign_keys."
	exit 0
fi

echo "check-commerce-entity-fks: FINDING — the postflight allowlist and migrations disagree." >&2
if [ -n "$missing" ]; then
	echo "  IN MIGRATIONS BUT NOT IN THE LIST (the service will refuse to start):" >&2
	printf '%s\n' "$missing" | while read -r t c; do
		[ -n "$t" ] || continue
		echo "    ('${t}_${c}_fkey', '${t}', '${c}')" >&2
	done
fi
if [ -n "$extra" ]; then
	echo "  IN THE LIST BUT NOT IN MIGRATIONS (declares something that no longer exists):" >&2
	printf '%s\n' "$extra" | sed 's/^/    /' >&2
fi
echo "  fix: add or remove these rows in expected_entity_foreign_keys in" >&2
echo "  commercial/commerce/cmd/commerce/main.go. Declared=$n_dec actual=$n_real." >&2
exit 1
