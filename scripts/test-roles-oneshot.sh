#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Bench of `cloud/control-plane/deploy/roles-oneshot.sh`, the entrypoint of the image
# `cloud-roles`.
#
# ⛔ IT RUNS WITHOUT DOCKER AND WITHOUT POSTGRES, and that is the reason it exists here and not as an
# integration test: what this entrypoint has to guarantee is that it **does NOT invoke psql when
# a credential is missing** and that it **checks the result when it does invoke it**. Both are
# properties of the control flow, not of the database, so they are tested with a simulated
# `psql` that records its arguments — and testing them against a real Postgres would make them
# slower and no more true.
#
# ⛔⛔ CORRECTED ON 2026-09-02: it said here that the SQL «WARNS AND EXITS WITH CODE 0», and that is
# FALSE in this tree. It was cured on 2026-08-17 (`280326b45`) and today its ten guards run
# `SELECT 1/0` under `ON_ERROR_STOP`, so it fails with a non-zero code. It was raised by the
# `sol max` contrast (F-10); I had read the SQL's COMMENT —which explains why the cure
# exists— as if it described the current behavior.
#
# **What this bench tests is still the same, and that is why the cases do not change:** that the
# launcher stops BEFORE connecting and naming what is missing, instead of connecting as
# superuser to receive a division-by-zero error; that it matches each role with its URL; and that it
# checks the result afterwards. None of the three can be done by the SQL.

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." || exit 2; pwd)"
SUT="$ROOT/cloud/control-plane/deploy/roles-oneshot.sh"
SQL="$ROOT/cloud/control-plane/deploy/cloud-control-roles.sql"
[ -r "$SUT" ] || { echo "roles-oneshot selftest: COULD NOT LOOK — missing $SUT" >&2; exit 2; }
[ -r "$SQL" ] || { echo "roles-oneshot selftest: COULD NOT LOOK — missing $SQL" >&2; exit 2; }

_tmp_base="${TMPDIR:-/workspace/.olivares-tmptest}"
mkdir -p "$_tmp_base"
TMP="$(mktemp -d "$_tmp_base/roles-oneshot.XXXXXX")"
trap 'rm -rf "$TMP"' EXIT

pass=0; fail=0
ok()  { printf 'ok   %s\n' "$1"; pass=$((pass + 1)); }
bad() { printf 'FAIL %s\n' "$1" >&2; fail=$((fail + 1)); }

# ── The simulated `psql` ─────────────────────────────────────────────────
# It records EVERY invocation with its arguments, and answers the `pg_roles` count with whatever
# `FAKE_ROLE_COUNT` says. That way the count case can be forced without a database.
# ⛔ IT RETURNS NAMES, NOT A COUNT. The subject used to compare cardinalities and now compares the
# SET of names —an expected role that was missing used to be offset by any other with the same
# prefix, for example a stale one (`sol max` contrast, F-03)—, so the simulation has to
# speak the same language. `FAKE_ROLE_NAMES` lets a case remove one or add an extra one.
#
# ⚠ AND IT RECORDS `"$@"` WITH A SEPARATOR, not `"$*"`: with `$*` the arguments are glued with spaces and
# a password that CONTAINS a space reads the same as two arguments — which is exactly the
# F-02 defect this bench has to be able to see. A record that erases the boundary between
# arguments cannot testify about it.
# ⛔ AND INSIDE IT USES ${VAR-def}, NOT ${VAR:-def}: with the colon an EMPTY variable also falls back
# to the default value, so the case «psql returns zero roles» received all eleven and did not
# fire. Without it, a defined empty string is an empty string.
#
# The fixture body is a quoted heredoc: comments and shell expressions remain data when
# it is generated. Only its two per-case inputs are emitted as Bash-quoted assignments.
mkpsql() { # mkpsql <role-names-separated-by-space>
  mkdir -p "$TMP/bin"
  {
    printf '#!/usr/bin/env bash\nfixture_calls=%q\nfixture_roles=%q\n' "$TMP/psql-calls" "$1"
    cat <<'PSQL'
{ printf 'CALL'; for a in "$@"; do printf ' <%s>' "$a"; done; printf '\n'; } >> "$fixture_calls"
# The LOGIN probe is told apart from the census one by its query, and the role is taken from the URL
# that the probe itself passes: since the subject connects with the ORIGINAL URL —so as not to
# rebuild the credential with the same function that installed it— there is no `PGUSER` to look at any more.
#
# ⛔ AND THAT DETAIL COST SEVEN CASES: the earlier version did
# `case " ${FAKE_LOGIN_FAIL-} " in *" ${PGUSER-} "*)`, and with BOTH variables empty the pattern
# `*"  "*` matches the string `"  "` — so it rejected ALL the logins and the happy path
# came out red. A wildcard over an absent value matches everything.
for a in "$@"; do
  if [ "$a" = "SELECT 1" ]; then
    _who=""
    for b in "$@"; do
      case "$b" in postgres://*) _who="${b#postgres://}"; _who="${_who%%:*}" ;; esac
    done
    # `FAKE_ALL_DOWN` drops EVERY connection, the master's included: it is how an
    # unavailability is tested against a bad credential.
    [ -n "${FAKE_ALL_DOWN-}" ] && exit 2
    if [ -n "${FAKE_LOGIN_FAIL-}" ] && [ -n "$_who" ]; then
      case " ${FAKE_LOGIN_FAIL} " in *" ${_who} "*) exit 2 ;; esac
    fi
    printf '1\n'; exit 0
  fi
done
for a in "$@"; do
  if [ "$a" = "-tAq" ]; then
    for r in ${FAKE_ROLE_NAMES-$fixture_roles}; do printf '%s\n' "$r"; done
    exit 0
  fi
done
exit 0
PSQL
  } > "$TMP/bin/psql"
  chmod +x "$TMP/bin/psql"
}

# The names the SQL creates, derived from it and not typed.
created_roles() {
  sed -n 's/^[[:space:]]*CREATE ROLE \([a-z_][a-z0-9_]*\).*/\1/p' "$SQL" | sort -u | tr '\n' ' '
}

# The ten URLs that a correctly set `cloud-cp-databases` produces, derived from the SQL ITSELF so
# this bench does not carry a list that expires — the same principle as the subject.
roles_from_sql() {
  # The same normalization as the subject —`\n` and `\t` to space, and then squeeze— on purpose: if
  # this helper derived nine where the subject derives ten, C-00 would say it out loud, but
  # diverging here would be a riddle for whoever reads the bench three months from now.
  tr '\n\t' '  ' < "$SQL" | tr -s ' ' | sed -n "s/ALTER ROLE /\n&/gp" \
    | sed -n "s/^ALTER ROLE \([a-z_][a-z0-9_]*\) WITH LOGIN PASSWORD :'\([a-z_][a-z0-9_]*\)'.*/\1 \2/p"
}

# Environment variable name for a role: DATABASE_<SOMETHING>_URL. The specific name does not matter —
# the subject matches by the URL's USER, not by the variable's name, and this bench
# takes advantage of that to test exactly that.
env_for() { printf 'DATABASE_%s_URL' "$(printf '%s' "$1" | tr 'a-z' 'A-Z')"; }

# Prepares the complete and correct environment in a file that each case can modify.
base_env() {
  : > "$TMP/env.sh"
  {
    echo "PGMASTER_USER=olivares_admin"
    echo "PGMASTER_PASSWORD=masterpw"
  } >> "$TMP/env.sh"
  while IFS=' ' read -r role _var; do
    [ -n "$role" ] || continue
    printf '%s=postgres://%s:pw-%s@db.internal:5432/cloudcp\n' "$(env_for "$role")" "$role" "$role" >> "$TMP/env.sh"
  done < <(roles_from_sql)
}

run() { # run  → leaves rc in $TMP/rc, stderr+stdout in $TMP/out
  : > "$TMP/psql-calls"
  local rc=0
  ( set -a; . "$TMP/env.sh" || exit 99; set +a
    PATH="$TMP/bin:$PATH" OLIVARES_ROLES_SQL="$SQL" sh "$SUT" ) > "$TMP/out" 2>&1 || rc=$?
  printf '%s\n' "$rc" > "$TMP/rc"
}

expect() { # expect <rc> <phrase-fragment|""> <label>
  local want="$1" needle="$2" label="$3" got
  run
  got="$(cat "$TMP/rc")"
  if [ "$got" != "$want" ]; then
    bad "$label — rc=$got, want $want ($(head -c 300 "$TMP/out"))"
    return
  fi
  if [ -n "$needle" ] && ! command grep -qF -- "$needle" "$TMP/out"; then
    bad "$label — rc=$want but the message does not name its guard; output: $(head -c 300 "$TMP/out")"
    return
  fi
  ok "$label"
}

N_ROLES="$(roles_from_sql | wc -l | tr -d ' ')"
ALL_ROLES="$(created_roles)"

# ── C-00 · The happy path, and what the invocation has to carry ──────────
mkpsql "$ALL_ROLES"; base_env
expect 0 "OK" "the happy path provisions and verifies"

# ⛔ AND THE rc IS NOT ENOUGH: it has to be seen that the invocation carried ONE `-v` per role. Without this, an
# entrypoint that called psql with NINE credentials would fail on the tenth —the SQL fails— and
# the message would come from the server, not from here: the rc would be the same and the diagnosis, worse.
if [ "$(command grep -c -- '<-f>' "$TMP/psql-calls" || true)" -ge 1 ]; then
  _vs="$(command grep -- '<-f>' "$TMP/psql-calls" | command grep -o -- '<cloud_cp_[a-z_]*_password=' | sort -u | wc -l | tr -d ' ')"
  if [ "$_vs" = "$N_ROLES" ]; then
    ok "the psql invocation carries all $N_ROLES role credentials"
  else
    bad "the psql invocation carries $_vs credentials; SQL requires $N_ROLES"
  fi
else
  bad "the happy path did not invoke psql with -f"
fi

# ⛔ AND THE IRREGULAR PAIR, which is the one a hand-written map swallows: the role
# `cloud_cp_sweeper_ro` gets its password in `cloud_cp_sweeper_password`, WITHOUT the `_ro`,
# while `cloud_cp_admin_ro` gets it in `cloud_cp_admin_ro_password`, WITH it.
if command grep -q -- '<cloud_cp_sweeper_password=' "$TMP/psql-calls" \
   && command grep -q -- '<cloud_cp_admin_ro_password=' "$TMP/psql-calls"; then
  ok "the IRREGULAR role↔variable mapping is preserved (sweeper_ro→sweeper, admin_ro→admin_ro)"
else
  bad "the irregular mapping is not preserved: $(command grep -o -- '<cloud_cp_[a-z_]*=' "$TMP/psql-calls" | tr '\n' ' ')"
fi

# ── C-01 · ONE credential short. It is the whole defect, in its minimal form ─
mkpsql "$ALL_ROLES"; base_env
sed -i "/^$(env_for cloud_cp_billing)=/d" "$TMP/env.sh"
expected_message='no DATABASE_*_URL carries that'
expect 1 "$expected_message" "one missing credential blocks BEFORE invoking psql"
if [ -s "$TMP/psql-calls" ]; then
  bad "with one missing credential, psql must NOT be invoked, but was"
else
  ok "with one missing credential, psql is not invoked"
fi

# ── C-02 · No credential: the case the defect was born with ──────────
mkpsql "$ALL_ROLES"; base_env
sed -i '/^DATABASE_/d' "$TMP/env.sh"
expected_message='no DATABASE_*_URL arrives'
expect 1 "$expected_message" "without any URL, blocks and reports it"

# ── C-03 · A URL that matches no role of the SQL ────────────────────────
mkpsql "$ALL_ROLES"; base_env
echo 'DATABASE_GHOST_URL=postgres://cloud_cp_ghost:pw@db.internal:5432/cloudcp' >> "$TMP/env.sh"
expect 1 "declares no role with that" "a URL claimed by no role is a finding"

# ── C-04 · The URLs describe TWO different databases ───────────────────────────
mkpsql "$ALL_ROLES"; base_env
sed -i "s|^\($(env_for cloud_cp_billing)=postgres://[^@]*@\)db.internal:5432/cloudcp|\1other.internal:5432/cloudcp|" "$TMP/env.sh"
expect 1 "must describe a single database" "URLs pointing to two databases are a finding"

# ── C-05 · Without the master's credential ─────────────────────────────────────
mkpsql "$ALL_ROLES"; base_env
sed -i '/^PGMASTER_USER=/d' "$TMP/env.sh"
expected_message='PGMASTER_USER is missing'
expect 1 "$expected_message" "without the master credential, blocks before connecting"

# ── C-06 · A URL without a password ───────────────────────────────────────────
mkpsql "$ALL_ROLES"; base_env
sed -i "s|^\($(env_for cloud_cp_tenant)=postgres://cloud_cp_tenant\):[^@]*@|\1:@|" "$TMP/env.sh"
expect 1 "carries no password" "a URL without a password is a finding"

# ── C-07 · ⛔ THE FOLLOW-UP COUNT, which is what separates this from a bare psql.
#           psql exits 0 —the SQL always exits 0— and the roles are NOT there.
mkpsql "$ALL_ROLES"; base_env
echo "FAKE_ROLE_NAMES=" >> "$TMP/env.sh"
expect 1 "these roles are NOT present" "psql success with zero created roles is a finding"

# ── C-08 · And its NON-firing direction: the correct count does not fire ────────────
mkpsql "$ALL_ROLES"; base_env
echo "FAKE_ROLE_NAMES=\"$ALL_ROLES\"" >> "$TMP/env.sh"
expect 0 "OK" "the correct count does NOT trigger (no-trigger direction)"

# ── C-09 · Password with `%XX` and with `@`, which is where a naive parser falls ─
mkpsql "$ALL_ROLES"; base_env
sed -i "s|^\($(env_for cloud_cp_billing)=postgres://cloud_cp_billing\):[^@]*@|\1:p%40ss%3Aword@|" "$TMP/env.sh"
run
if [ "$(cat "$TMP/rc")" = 0 ] && command grep -qF -- '<cloud_cp_billing_password=p@ss:word>' "$TMP/psql-calls"; then
  ok "a password containing %XX is decoded before passing it to psql"
else
  bad "the password containing %XX was not decoded: $(command grep -o -- '<cloud_cp_billing_password=[^>]*>' "$TMP/psql-calls" || echo '(absent)')"
fi

# ── C-12 · ⛔ A PASSWORD WITH A SPACE, which is the contrast's F-02 defect and a false green
#           PRESENT until today. `%20` is valid encoding in a PostgreSQL URI; with the
#           unquoted `psql … $ARGS` of the first version, `alpha%20cloudcp` arrived as
#           `…=alpha` PLUS a loose argument `cloudcp`, which psql takes as the DATABASE NAME. The
#           password was left truncated and the connection could go to another database. No password
#           of this bench carried a space, and that is why it did not see it.
mkpsql "$ALL_ROLES"; base_env
sed -i "s|^\($(env_for cloud_cp_billing)=postgres://cloud_cp_billing\):[^@]*@|\1:alpha%20cloudcp@|" "$TMP/env.sh"
run
if [ "$(cat "$TMP/rc")" = 0 ] \
   && command grep -qF -- '<cloud_cp_billing_password=alpha cloudcp>' "$TMP/psql-calls"; then
  ok "a password containing a space travels as ONE argument (F-02)"
else
  bad "the password containing a space was split: $(command grep -o -- '<cloud_cp_billing_password=[^>]*>' "$TMP/psql-calls" || echo '(absent)')"
fi

# ── C-13 · And a glob, which would have expanded against the directory by the same route.
mkpsql "$ALL_ROLES"; base_env
sed -i "s|^\($(env_for cloud_cp_tenant)=postgres://cloud_cp_tenant\):[^@]*@|\1:a%2Ab@|" "$TMP/env.sh"
run
if command grep -qF -- '<cloud_cp_tenant_password=a*b>' "$TMP/psql-calls"; then
  ok "a password containing a glob travels literally without expansion"
else
  bad "the glob was expanded or lost: $(command grep -o -- '<cloud_cp_tenant_password=[^>]*>' "$TMP/psql-calls" || echo '(absent)')"
fi

# ── C-14 · ⛔ THE SET, NOT THE COUNT (F-03). An expected role that is missing, OFFSET by another
#           with the same prefix: the cardinality adds up and the role is not there. The version that
#           counted came out green right here.
mkpsql "$ALL_ROLES"; base_env
_swapped="$(printf '%s' "$ALL_ROLES" | sed 's/cloud_cp_billing /cloud_cp_ranciodeotrointento /')"
echo "FAKE_ROLE_NAMES=\"$_swapped\"" >> "$TMP/env.sh"
expect 1 "these roles are NOT present: cloud_cp_billing" \
  "a missing role offset by another with the same prefix is a finding (count alone is insufficient)"

# ── C-15 · ⛔ A PARAMETER THAT CHANGES THE DESTINATION. `?host=` is honored by the runtime's client
#           (pgx), and the first version of this script threw the whole query away silently: one
#           server was provisioned and the runtime started against another, with this step saying
#           OK. It is the worst possible symptom of a false green (`sol max` contrast).
mkpsql "$ALL_ROLES"; base_env
sed -i "s|^\($(env_for cloud_cp_billing)=.*cloudcp\)$|\1?host=another.internal|" "$TMP/env.sh"
expect 1 "can change the server or the database" \
  "a query parameter that can change the destination is a finding"

# ── C-16 · And the NON-firing direction: `sslmode` does not move the destination and must not be rejected.
#           Without this case, the whitelist could be narrowed until it broke legitimate URLs.
mkpsql "$ALL_ROLES"; base_env
sed -i "s|^\($(env_for cloud_cp_billing)=.*cloudcp\)$|\1?sslmode=require|" "$TMP/env.sh"
expect 0 "OK" "sslmode is NOT rejected (allowlist no-trigger direction)"

# ── C-17 · Multi-host: libpq picks one and this step cannot know which.
mkpsql "$ALL_ROLES"; base_env
sed -i "s|@db.internal:5432/cloudcp|@db.internal,replica.internal:5432/cloudcp|" "$TMP/env.sh"
expect 1 "declares several hosts" \
  "a URL with multiple hosts is a finding"

# ── C-18 · A `%` that does not open a valid octet: libpq rejects it and the earlier version
#           let it through as is, changing the password silently.
mkpsql "$ALL_ROLES"; base_env
sed -i "s|^\($(env_for cloud_cp_tenant)=postgres://cloud_cp_tenant\):[^@]*@|\1:100%pura@|" "$TMP/env.sh"
expect 1 "does not open a valid octet" \
  "malformed percent encoding is a finding"

# ── C-19 · ⛔ «EXISTS» IS NOT «WORKS» (F-05, the long half). A role that is created, present in the census
#           and without LOGIN —or with the wrong password, or without CONNECT to that database— leaves the control
#           plane unable to start EXACTLY the same as if it did not exist. And the password is
#           also the only real proof that the `-v`s arrived intact: the F-03 defect
#           installed a TRUNCATED one and everything else came out fine.
mkpsql "$ALL_ROLES"; base_env
echo 'FAKE_LOGIN_FAIL="cloud_cp_billing"' >> "$TMP/env.sh"
expect 1 "does NOT connect" \
  "an existing role unable to connect with its password is a finding"

# ── C-20 · And that the probe is REALLY made, one per login role: if it were not invoked, the case
#           above would pass for not having asked.
mkpsql "$ALL_ROLES"; base_env
run
_probes="$(command grep -c -- '<SELECT 1>' "$TMP/psql-calls" || true)"
if [ "$_probes" = "$N_ROLES" ]; then
  ok "login is tested for all $N_ROLES roles, one by one"
else
  bad "$_probes login probes ran for $N_ROLES login roles"
fi

# ── C-21 · ⛔⛔ THE FALSE GREEN THAT THE PROBE WAS MEANT TO EXCLUDE AND CONFIRMED. Measured by the
#           `sol max` contrast on this same bench: a password ending in `%0A` was installed
#           TRUNCATED —POSIX command substitution eats the TRAILING newlines— and the probe,
#           which rebuilt the credential with the SAME function, sent the same truncated value
#           and vouched for itself. The runtime parses the whole URL and uses `alpha\n`. rc=0, «the 10
#           login roles connect», and the role with another password.
#
#           Two cures, and this case covers both: what the shell cannot
#           carry is REJECTED, and the probe connects with the ORIGINAL URL instead of rebuilding it.
mkpsql "$ALL_ROLES"; base_env
sed -i "s|^\($(env_for cloud_cp_billing)=postgres://cloud_cp_billing\):[^@]*@|\1:alpha%0A@|" "$TMP/env.sh"
expect 1 "carries a newline" \
  "a password containing a newline is rejected rather than installed truncated"

# ── C-22 · And the malformed percent that the validation did not see because it looked at the ALREADY
#           DECODED value: `good%25abc%zz` decodes to `good%abc%zz`, whose `%ab` satisfied the
#           check while the `%zz` of the original URL is still broken — and it is that URL that the runtime
#           parses.
mkpsql "$ALL_ROLES"; base_env
sed -i "s|^\($(env_for cloud_cp_billing)=postgres://cloud_cp_billing\):[^@]*@|\1:good%25abc%zz@|" "$TMP/env.sh"
expect 1 "does not open a valid octet" \
  "a malformed % after a valid one is a finding (validates the URL, not the decoded value)"

# ── C-23 · ⛔ AND THE PROBE HAS TO USE THE URL, not a reconstruction: it is the only thing that stops
#           two identical errors from coinciding. It is checked in the invocation.
mkpsql "$ALL_ROLES"; base_env
run
if command grep -q -- '<postgres://cloud_cp_billing:' "$TMP/psql-calls" \
   && command grep -q -- '<SELECT 1>' "$TMP/psql-calls"; then
  ok "the login probe connects with the ORIGINAL URL, not a reconstruction"
else
  bad "the probe does not carry the original URL: $(command grep -o -- '<postgres://[^>]*>' "$TMP/psql-calls" | head -1 || echo '(none)')"
fi

# ── C-24 · ⛔ A DROP IS NOT A FINDING. A connection failure can be the credential —which is
#           what this step answers— or the NETWORK, the DNS, the TLS or a server that went away.
#           Returning 1 in both cases turns an unavailability into a defect of the
#           job (`sol max` contrast, B-05). The discriminator: if the MASTER cannot get in either,
#           what changed was the path and not the role.
mkpsql "$ALL_ROLES"; base_env
echo 'FAKE_ALL_DOWN=1' >> "$TMP/env.sh"
expect 2 "could not check the login of" \
  "if nothing connects, the response is 2 «cannot inspect», not 1"

# ── C-25 · And the opposite direction, which is what gives the one above its value: if the master DOES
#           get in and the role does not, the role is the problem and that is still 1.
mkpsql "$ALL_ROLES"; base_env
echo 'FAKE_LOGIN_FAIL="cloud_cp_tenant"' >> "$TMP/env.sh"
expect 1 "and the master DOES" \
  "if the master connects but the role does not, still a finding (1, not 2)"

# ── C-10 · Without psql: it is «could not look», not a finding ────────────────
#
# ⛔ DELETING THE SIMULATION IS NOT ENOUGH: this box ships a REAL `psql` (18.4 in /usr/bin), so
# the subject found it, tried to connect to `db.internal` and the case came out 1 instead of 2 —
# testing the network failure, not the absence of the tool. A minimal PATH is built with
# links ONLY to what the subject needs, and psql is not among them.
mkdir -p "$TMP/nopsql"
for _t in sh sed tr awk grep wc cut sort env printf cat; do
  _p="$(command -v "$_t" || true)"
  [ -n "$_p" ] && ln -sf "$_p" "$TMP/nopsql/$_t"
done
if [ -x "$TMP/nopsql/sed" ] && [ ! -e "$TMP/nopsql/psql" ]; then
  base_env
  _rc=0
  ( set -a; . "$TMP/env.sh" || exit 99; set +a
    PATH="$TMP/nopsql" OLIVARES_ROLES_SQL="$SQL" sh "$SUT" ) > "$TMP/out" 2>&1 || _rc=$?
  if [ "$_rc" = 2 ] && command grep -qF "psql is not in this image" "$TMP/out"; then
    ok "without psql, the response is 2, not 1 or 0"
  else
    bad "without psql, the response was $_rc: $(head -c 300 "$TMP/out")"
  fi
else
  bad "could not construct PATH without psql"
fi

# ── C-11 · ⛔ THE GUARD MY OWN FAILURE WROTE: if the ALTER ROLE pattern
#           stops matching and loses a pair, this stops. Without it, provisioning
#           too little would have come out green — and I lost one out of ten writing this.
mkpsql "$ALL_ROLES"; base_env
# ⛔ THE MUTANT HAD TO CHANGE, AND THAT IS PART OF THE CASE. It started as double spacing, and
# stopped biting as soon as the extraction learned to normalize spaces and tabs — a
# mutant that the subject already resists does not test the guard, it decorates it. SQL is case-insensitive,
# so a lowercase `alter role` is a REAL drift that the pattern does not match,
# and it is the one used now.
sed "s/^ALTER ROLE cloud_cp_billing WITH LOGIN/alter role cloud_cp_billing with login/" "$SQL" > "$TMP/mutant.sql"
if command grep -q '^alter role cloud_cp_billing' "$TMP/mutant.sql"; then
  rc=0
  ( set -a; . "$TMP/env.sh" || exit 99; set +a
    PATH="$TMP/bin:$PATH" OLIVARES_ROLES_SQL="$TMP/mutant.sql" sh "$SUT" ) > "$TMP/out" 2>&1 || rc=$?
  # The mutated SQL still has its `\if` guard, so the lost pair is detected.
  if [ "$rc" = 2 ] && command grep -qF "does not cover the guard" "$TMP/out"; then
    ok "extraction losing a pair blocks with «cannot inspect»"
  else
    bad "incomplete extraction did not block — rc=$rc: $(head -c 300 "$TMP/out")"
  fi
else
  bad "the spacing mutant was not applied to SQL"
fi

printf 'roles-oneshot selftest: %d passed, %d failed\n' "$pass" "$fail"
[ "$fail" -eq 0 ]
