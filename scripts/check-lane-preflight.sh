#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# check-lane-preflight.sh — what the ENVIRONMENT has to satisfy, checked in
# second 1 and not in minute 45.
#
# CENSUS-SUBJECT: external
#   Its subject is the environment of THIS worktree and of this box, not the repository: passing on an
#   empty tree is CORRECT, not a blind green.
#
# WHY THIS EXISTS, measured 2026-09-02 (a repository gate). Three deaths in a row of a push to `main`, and
# NONE was the tree:
#
#   1. 45 MINUTES of fast lane to die in the FIRST leg of the heavy gate:
#      `test:license-worker` answered **exit 3 = CANNOT LOOK** because the worktree was new and
#      `commercial/license-worker/node_modules` did not exist. The leg did the right thing —refused to
#      give a verdict without a tool—; what was wrong is WHEN it was known. The cure was `npm ci`:
#      THREE SECONDS. A sweep of the same tree: 6 of 8 directories with dependencies did not have them.
#
#   2. ZERO SECONDS, curing the above: when exporting `TMPDIR` INSIDE the worktree, the `lint:mid-operation`
#      battery fell 14/1 — its subject is «answer 2 outside a git repository», and
#      with the temp dir inside a repo the correct answer becomes 0. Outside: 15/0.
#
#   3. Y dos FALSOS ROJOS al pre-verificar: `lint:guide-docs` (rc 2, `/tmp` es noexec) y
#      `test:cloud:norace` (rc 1, no Postgres) run with `task -x` OUTSIDE the hook, which is
#      what mounts that environment. **The leg alone is not the hook's leg.**
#
# All three are the same class —lane environment, not the tree— and all three are visible in one second.
#
# Exits: 0 the environment works · 1 something is missing, with the exact command to fix it · 2 COULD NOT LOOK.
set -uo pipefail
PROBE=   # cleared before the trap: an exit before the assignment removes nothing of the caller's
trap 'rm -rf -- "${PROBE:-}"' EXIT   # every exit, success or not
LC_ALL=C
export LC_ALL

ROOT="$(git rev-parse --show-toplevel 2>/dev/null || true)"
[ -n "$ROOT" ] || {
	echo "check-lane-preflight: ⛔ COULD NOT CHECK: outside a Git repository" >&2
	exit 2
}
cd "$ROOT" || exit 2

rc=0

# ── 1 · TMPDIR: neither inside the repository, nor noexec ─────────────────────────────────────
T="${TMPDIR:-/tmp}"
[ -d "$T" ] || {
	echo "check-lane-preflight: ⛔ COULD NOT CHECK: TMPDIR=$T is missing" >&2
	exit 2
}

DENTRO="$(git -C "$T" rev-parse --show-toplevel 2>/dev/null || true)"
if [ -n "$DENTRO" ]; then
	cat >&2 <<NOTICE
check-lane-preflight: ⛔ TMPDIR is INSIDE a repository ($DENTRO).
    Tests that check whether a path is inside a repository fail with this configuration, and the
    failure appears to implicate the code: on 2026-09-02, lint:mid-operation failed 14/1 while
    the tree was clean.
    repair: export TMPDIR=/workspace/.olivares-tmptest
NOTICE
	rc=1
fi

# EXECUTE, do not assume: `/tmp` is noexec on this box and the engine extracts its plugins there.
PROBE="$(mktemp "$T/preflight.XXXXXX" 2>/dev/null)" || {
	echo "check-lane-preflight: ⛔ COULD NOT CHECK: mktemp failed in $T" >&2
	exit 2
}
printf '#!/bin/sh\nexit 0\n' >"$PROBE"
chmod +x "$PROBE" 2>/dev/null
if ! "$PROBE" 2>/dev/null; then
	cat >&2 <<NOTICE
check-lane-preflight: ⛔ TMPDIR=$T cannot EXECUTE binaries (noexec or missing permission).
    A script extracted there exits 126, causing an unrelated test leg to fail.
    repair: export TMPDIR=/workspace/.olivares-tmptest
NOTICE
	rc=1
fi
rm -f "$PROBE"

# ── 2 · node_modules ONLY where a HEAVY leg needs it ──────────────────────────────────────────
# ⛔ THE FIRST VERSION DEMANDED node_modules IN EVERY `package.json` WITH DEPENDENCIES, AND THAT WAS
#    TOO MUCH: it flagged SIX directories in a tree whose push was passing without five of them.
#    Over-blocking costs pushes just as under-blocking costs reds, so the list is DERIVED
#    from the hook —from the legs of the heavy gate and the directory each one passes to `private-leg.sh`—
#    instead of writing it by hand or sweeping the tree. Today it yields ONE: `commercial/license-worker`
#    (`cloud/control-plane` is a Go module and has no `package.json`). If another private leg
#    with npm dependencies comes in tomorrow, this list picks it up by itself.
HOOK="$ROOT/.githooks/pre-push"
[ -r "$HOOK" ] || {
	echo "check-lane-preflight: ⛔ COULD NOT CHECK: cannot read $HOOK" >&2
	exit 2
}

missing_dirs=""
while IFS= read -r t; do
	[ -n "$t" ] || continue
	d="$(python3 - "$t" <<'PY' 2>/dev/null
import re, sys, os
t = sys.argv[1]
try:
    tf = open("Taskfile.yml", encoding="utf-8").read()
except OSError:
    sys.exit()
m = re.search(r"^  " + re.escape(t) + r":\n(.*?)(?=^  [a-zA-Z0-9])", tf, re.S | re.M)
if not m:
    sys.exit()
mm = re.search(r"private-leg\.sh\s+\S+\s+(\S+)", m.group(1))
if mm and os.path.exists(os.path.join(mm.group(1), "package.json")):
    print(mm.group(1))
PY
)"
	[ -n "$d" ] || continue
	[ -d "$d/node_modules" ] && continue
	case "$missing_dirs" in *"$d"*) continue ;; esac
	missing_dirs="$missing_dirs$d
"
done <<LIST
$(sed -n '/running the FULL gate locally/,$p' "$HOOK" | grep -oE '^[[:space:]]*([A-Za-z_][A-Za-z0-9_]*=[^[:space:]]+[[:space:]]+)*task [a-z0-9:._-]+' | sed -E 's/.*task //')
LIST

if [ -n "$missing_dirs" ]; then
	echo "check-lane-preflight: ⛔ a heavy check requires dependencies missing from this worktree:" >&2
	printf '%s' "$missing_dirs" | sed 's/^/    /' >&2
	cat >&2 <<'NOTICE'
    That leg returns 3 (CANNOT LOOK), indicating no verdict, after the entire fast lane has run.
    On 2026-09-02, this cost 45 minutes; the repair took three seconds.
    `node_modules` belongs to each WORKTREE.
    repair, for each directory: npm --prefix <directory> ci
NOTICE
	rc=1
fi

# 3 · Postgres: a reachable cluster needs a UTF8 template for the test suite.
# Measured 2026-09-03 (a repository gate): a main push ran for four hours before modules/sessions
# failed with “current database's encoding is not supported with this provider”
# (SQLSTATE 0A000). The cluster used SQL_ASCII; two tests create ICU collations that
# require UTF8. Check that one-minute fact before spending 240 minutes.
#
# This is a test-suite precondition, not a product requirement. Production uses only
# built-in collations (Postgres pg_catalog."C", SQLite COLLATE BINARY), independent
# of encoding. Both `provider = icu` occurrences are in _test.go files. Do not force
# encoding in dbsetup.go and restrict customer schemas unnecessarily. This test
# precondition had zero mentions in README, CONTRIBUTING, runbooks, SQL or sqlstore
# comments. An unreachable server does not block: speak only when a reachable
# cluster has an unsuitable template.
PG_DSN="${OLIVARES_TEST_POSTGRES_SUPERUSER_DSN:-postgres://postgres:postgres@127.0.0.1:5432/postgres?sslmode=disable}"
if command -v psql >/dev/null 2>&1; then
	# `template1` is the template that a `CREATE DATABASE` without an explicit TEMPLATE inherits, which is
	# exactly what the bench does (core/internal/pgtest). THAT one is looked at, not the DSN's database.
	#
	# The seam below exists ONLY so the battery can point at a database with another
	# encoding: the query, the path to psql and the decision remain the production ones — the
	# only thing injected is WHOM it is asked. Without it, the only red case would require re-initializing
	# the box's cluster, and a guard that can only be tested in green is not tested.
	PG_TPL="${OLIVARES_PREFLIGHT_TEMPLATE_DB:-template1}"
	# Bound the probe three ways to keep this gate's one-second response contract.
	# Without -w, psql prompts on /dev/tty, beyond stderr suppression, and unattended
	# pushes can hang. connect_timeout bounds libpq's connection wait; timeout(1) also
	# bounds a connected server that stops responding. -X ignores .psqlrc changes to
	# the format required by -tA. `--` keeps a leading-dash duration from becoming an
	# option: timeout --help can otherwise return 0 without ever running psql.
	#
	# Provenance: (`lane-preflight-bounded-probe-0904`, f6d5fdd51), composed with
	# the protocol probe and skip correction. Neither version subsumed the other;
	# b2bc4be1c was retired because its DSN-by-name property existed in both.
	PG_SQL="select pg_encoding_to_char(encoding) from pg_database where datname='$PG_TPL'"
	if command -v timeout >/dev/null 2>&1; then
		PG_OUT="$(PGCONNECT_TIMEOUT=3 timeout -- 10 psql -X -q -w -tA \
			-v ON_ERROR_STOP=1 -d "$PG_DSN" -c "$PG_SQL" 2>/dev/null)"
	else
		PG_OUT="$(PGCONNECT_TIMEOUT=3 psql -X -q -w -tA \
			-v ON_ERROR_STOP=1 -d "$PG_DSN" -c "$PG_SQL" 2>/dev/null)"
	fi
	PG_RC=$?
	PG_ENC="$(printf '%s' "$PG_OUT" | tr -d '[:space:]')"
	# Distinguish an absent server from an unperformed check. psql's rc 2 means it
	# could not connect, a benign expected case. Read that code, not empty output:
	# timeout, hostile .psqlrc or a missing template can also produce silence.
	# From with the same provenance above.
	if [ "$PG_RC" -eq 2 ]; then
		PG_LOOKED=no
		if [ -n "${OLIVARES_TEST_POSTGRES_SUPERUSER_DSN:-}" ]; then
			# ⛔ «THEY SELF-SKIP» IS FALSE WITH A DSN SET. Measured on the bench, not deduced:
			#    core/internal/pgtest/pgtest.go:289-298, `classify` returns `gateRun` AS LONG AS
			#    `superDSN != ""` — it does not check that anyone answers. Saying «they self-skip» here
			#    claims the opposite of what the code does, and a green assertion of the battery
			#    hung from that sentence.
			echo "check-lane-preflight: PostgreSQL is unreachable, but a superuser DSN is set:" \
				"tests will not skip automatically (pgtest.classify decides based on the presence of the DSN," \
				"core/internal/pgtest/pgtest.go:289-298)."
		else
			echo "check-lane-preflight: PostgreSQL is unreachable and no superuser DSN is set; tests requiring it skip automatically."
		fi
	elif [ "$PG_RC" -ne 0 ]; then
		PG_LOOKED=no
		echo "check-lane-preflight: ⚠ could not check the PostgreSQL template (psql exited $PG_RC$([ "$PG_RC" -eq 124 ] && printf '%s' ", the timeout(1) deadline: the server accepts connections but does not respond")). The cluster may exist; this prerequisite remains unverified." >&2
	elif [ -z "$PG_ENC" ]; then
		PG_LOOKED=no
		echo "check-lane-preflight: ⚠ PostgreSQL responded, but template '$PG_TPL' has no row: this prerequisite remains unverified." >&2
	elif [ "$PG_ENC" != "UTF8" ]; then
		cat >&2 <<NOTICE
check-lane-preflight: ⛔ PostgreSQL template $PG_TPL uses $PG_ENC; the test suite requires UTF8.
    Two tests create \`provider = icu\` collations, which require UTF8 databases. This template
    causes SQLSTATE 0A000 failures inside the heavy gate. On 2026-09-03, discovering this
    took 240 minutes; this check can detect it in one second.
    Repair it without reinitializing the cluster or losing its databases. `TEMPLATE template0` is
    required: KERNEL measured this on 2026-09-03 with the preserved SQL_ASCII cluster.
    Without it, `ENCODING 'UTF8'` fails with "new encoding (UTF8) is incompatible with the encoding of
    the template database". `LC_COLLATE` and `LC_CTYPE` are explicit as a precaution: the template0
    locale might be incompatible with UTF8. Their necessity has not been measured here: this machine
    uses C/C.utf8 for template0, which is compatible with every encoding.
        psql "\$OLIVARES_TEST_POSTGRES_SUPERUSER_DSN" -c "UPDATE pg_database SET datistemplate=false WHERE datname='template1'"
        psql "\$OLIVARES_TEST_POSTGRES_SUPERUSER_DSN" -c "DROP DATABASE template1"
        psql "\$OLIVARES_TEST_POSTGRES_SUPERUSER_DSN" -c "CREATE DATABASE template1 TEMPLATE template0 ENCODING 'UTF8' LC_COLLATE 'C' LC_CTYPE 'C'"
        psql "\$OLIVARES_TEST_POSTGRES_SUPERUSER_DSN" -c "UPDATE pg_database SET datistemplate=true WHERE datname='template1'"
    (The DSN is shown by NAME intentionally: this heredoc expands variables, so printing
    \$PG_DSN would expose the superuser password in every push log where template1 is not UTF8.
    If that variable is unset, the gate used its 127.0.0.1 default.)
NOTICE
		rc=1
	fi
else
	# ⛔ WITHOUT `psql` COULD NOT LOOK, AND THAT IS NOT «CLEAN».
	#
	# The whole section above lives inside `command -v psql`, so on a box without a
	# PostgreSQL client this gate was SILENT altogether — and silence reads as «I looked and it was
	# fine». It is the third answer of the canon: 0 clean · 1 finding · «could not look», which
	# here exits with rc 0 because this is advisory and over-blocking costs more than warning, but
	# it is SAID, which is the half that was missing.
	#
	# The cost of not saying it was not theoretical: the battery demanded the «self-skip» line, which is only
	# printed with psql present, so `lint:lane-preflight:selftest` was RED on every
	# box without psql — and it goes bare in the hook under `set -euo pipefail`, so it killed
	# any push. The case came in from a box that did have it.
	# ⛔ AND THE CONDITION IS NOT «psql IS THERE»: IT IS «THE TESTS ARE GOING TO RUN». Corrected on 2026-09-04
	#    after the norm contrast of batch 7, which pointed at the rc 0 — but the cure is not rc 2
	#    always, which would kill every push on every box without a client.
	#
	#    The gate conditioned on `command -v psql` and the bench conditions on the DSN
	#    (`core/internal/pgtest.classify`: without a DSN it returns `gateSkip` and the leg does NOT run). They are
	#    DIFFERENT predicates, and their difference is a reachable hole: **without `psql` but WITH a
	#    DSN** —a server in another container or remote— the tests DO run, against a template
	#    that this gate could not look at, and the failure arrives four hours into the heavy
	#    gate. That is exactly what this file exists to avoid.
	#
	#    ⇒ without a DSN nothing is going to run: it is SAID and exits 0, which is the correct advisory.
	#      with a DSN it is going to run: it is «could not look» on a REAL subject, and exits 2.
	# ⛔ APP/ADMIN WITHOUT SUPERUSER IS NOT «COULD NOT LOOK»: IT IS A FINDING, AND A DETERMINISTIC ONE.
	#    `classify` (core/internal/pgtest/pgtest.go:289-298) returns `gateMisconfigured` for
	#    that exact case, and the bench treats it with `tb.Fatal` — so the legs DIE, for sure.
	#    Answering 2 there degrades an actionable finding to uncertainty and breaks the 0/1/2
	#    contract of the canon. Pointed out by the contrast (MEDIUM-01).
	if [ -z "${OLIVARES_TEST_POSTGRES_SUPERUSER_DSN:-}" ] &&
		{ [ -n "${OLIVARES_TEST_POSTGRES_DSN:-}" ] || [ -n "${OLIVARES_TEST_POSTGRES_ADMIN_DSN:-}" ]; }; then
		cat >&2 <<'NOTICE'
check-lane-preflight: ⛔ An application or admin DSN is configured, but no superuser DSN.
This is a known misconfiguration: `pgtest.classify` (core/internal/pgtest/pgtest.go:289-298) returns
`gateMisconfigured` deterministically, and the tests terminate with `tb.Fatal`. The PostgreSQL legs
will fail rather than skip.
Repair it using either option:
    export OLIVARES_TEST_POSTGRES_SUPERUSER_DSN
    or unset the other two DSNs if you did not intend to run that leg
NOTICE
		PG_LOOKED=no
		exit 1
	fi
	if [ -n "${OLIVARES_TEST_POSTGRES_SUPERUSER_DSN:-}" ]; then
		cat >&2 <<'NOTICE'
check-lane-preflight: ⛔ COULD NOT CHECK: a PostgreSQL DSN is configured but `psql` is unavailable
    on this machine. PostgreSQL tests will run against a server whose template could not be
    checked. If it uses SQL_ASCII, they fail with SQLSTATE 0A000 inside the heavy gate:
    on 2026-09-03, this cost 240 minutes.
    Repair it using either option:
        install the client (apt-get install -y postgresql-client)
        or unset the DSN if you did not intend to run that leg
NOTICE
		PG_LOOKED=no
		exit 2
	fi
	echo "check-lane-preflight: neither \`psql\` nor a DSN is available; PostgreSQL tests will not run" \
		"(pgtest.classify returns gateSkip), so there is no template to inspect."
	PG_LOOKED=no
fi

# ── 4 · IF A HEAVY LEG NEEDS POSTGRES, IS ANYTHING LISTENING? ─────────────────────────────────
# ⛔ WHY, measured on 2026-09-04 on the batch 7 gate on box 3: THREE legs came out
#    red in 0 s for lack of PostgreSQL, and this file —which exists to say that in second
#    1— said nothing. The section above looks at the template's ENCODING, which only matters if there is a
#    server; this one looks at whether there is one.
#
#    And the mechanism contradicts what this same file says further up, so it is written down:
#    «without a DSN nothing runs» is true OUTSIDE the hook and FALSE inside. The hook exports
#    `OLIVARES_PG_LOCAL_DEFAULTS=1`, and with that `pg-test-env.sh` SYNTHESIZES the three DSNs toward
#    127.0.0.1:5432. Without `psql` it cannot probe, so it exports them and exits 0 all the same; `pgtest` sees a
#    DSN, classifies `gateRun`, tries to connect and dies. `with-pg-env.sh` says so in its own text:
#    «refusing to run tests with an unknown Postgres posture».
#
# ⇒ The probe is a TCP connection to wherever the DSN that the hook would synthesize points. It does not need `psql` —which is
#   precisely the box where the failure occurs— and it asks the database nothing: it asks whether anything is
#   listening, which is the only condition that kills those legs.
#
# ⛔ THE CENSUS DID NOT SEE INDENTED LEGS NOR THOSE THAT CARRY AN ENVIRONMENT PREFIX. The regex was
#    `^task`, which on today's hook sees 259 of 264: five invisible, and one of them is the
#    indented call to `task test` — the general bench, which TOUCHES Postgres. Pointed out by the
#    contrast (HIGH-02) and measured here: `^task` 259 · with indentation and prefix 264.
#    It is the same blind spot that `CLAUDE.md` documents for counting the hook's legs, and for
#    the same reason: a regex anchored to column 0 measures the COLUMN, not the invocation.
#
# IT DOES NOT OVER-BLOCK: it only speaks if the hook calls a HEAVY leg wrapped in `with-pg-env.sh`.
PG_LEGS=""
while IFS= read -r t; do
	[ -n "$t" ] || continue
	if grep -q "with-pg-env.sh" <<<"$(awk -v T="  $t:" '
		$0==T {f=1; next}
		f && /^  [a-zA-Z0-9]/ {exit}
		f {print}' Taskfile.yml)"; then
		PG_LEGS="$PG_LEGS $t"
	fi
done <<LIST
$(sed -n '/running the FULL gate locally/,$p' "$HOOK" | grep -oE '^[[:space:]]*([A-Za-z_][A-Za-z0-9_]*=[^[:space:]]+[[:space:]]+)*task [a-z0-9:._-]+' | sed -E 's/.*task //')
LIST

if [ -n "$PG_LEGS" ]; then
	# ⛔ THE EFFECTIVE VALUE, NOT THE TEXT'S DEFAULT. The first version pulled out the `${VAR:-default}`
	#    with a `sed`, and that gives the DEFAULT — so with the DSN already set in the environment it read the
	#    wrong value, and when the helper changed shape it read nothing and kept quiet. Its output is evaluated
	#    in a subshell and the variable is read, which is exactly what the legs will see.
	# ⛔ CAPTURE, CHECK, AND ONLY THEN EVALUATE — never `eval "$(...)" || true`.
	#    The previous form lost the producer's status twice over: `eval` reports ITS own
	#    rc (so a helper that dies with 2 reaches the next command as 0, even
	#    under `set -e`), and the `|| true` finished off whatever was left. On top of that `2>/dev/null` erased the
	#    reason. Result: if `pg-test-env.sh` failed, the preflight printed «could not
	#    derive... not checking it» and ended in the COMPLETE OK — approving a posture that the
	#    hook REJECTS with the correct form (`.githooks/pre-push:2169-2172`, which exits 1).
	#
	#    Static, reachable witness, and the one the battery uses: `OLIVARES_PG_PROBE=bogus`.
	#    The helper rejects it with 2 (`scripts/pg-test-env.sh:79-86`) and the old form turned it
	#    into success. The repository already documents why that form loses the status
	#    (`scripts/pg-test-env.sh:66-69`, `scripts/with-pg-env.sh:9-17`): this only applies it here.
	PG_HELPER_RC=0
	PG_DSN_EFFECTIVE="$(OLIVARES_PG_LOCAL_DEFAULTS=1 bash -c '
		exports="$(bash "$1/scripts/pg-test-env.sh")" || exit $?
		# ⛔ AND THE `eval` DECIDES TOO. A helper can exit 0 and emit INVALID shell —an
		#    unclosed quote, an extra parenthesis—: then `eval` fails, the `printf` on the
		#    next line runs anyway and the subshell ends with the rc of `printf`, which is 0.
		#    Reproduced: rc 0 with the DSN EMPTY, that is, the preflight printing OK where the hook
		#    would die. It is the same class as the `|| true` this block has just removed —the
		#    status of the producer lost by the command that comes after—, one line further down.
		eval "$exports" || exit 3
		printf "%s" "${OLIVARES_TEST_POSTGRES_SUPERUSER_DSN:-}"' _ "$ROOT")" || PG_HELPER_RC=$?
	if [ "$PG_HELPER_RC" -ne 0 ]; then
		cat >&2 <<NOTICE
check-lane-preflight: ⛔ COULD NOT CHECK: \`scripts/pg-test-env.sh\` exited $PG_HELPER_RC, so
the PostgreSQL server used by these heavy test legs is unknown:$PG_LEGS
The check could not complete. For the same failure, the hook refuses to run the gate
(\`.githooks/pre-push:2169-2172\`). Allowing it here would leave this configuration unchecked
until minute 45.
NOTICE
		PG_LOOKED=no
		exit 2
	fi
	PG_HP="$(printf '%s' "$PG_DSN_EFFECTIVE" | sed -E 's#^[a-z]+://[^@]*@##; s#[/?].*##')"
	if [ -z "$PG_HP" ]; then
		echo "check-lane-preflight: could not derive the PostgreSQL host from the hook; not checked."
	# ⛔ A `connect` DOES NOT PROVE IT IS POSTGRES, and the first version accepted any listener.
	#    An SSH tunnel, a stale container or any process with 5432 open satisfied this
	#    gate; and `classify` (pgtest.go:289-298) makes the leg run on the mere PRESENCE of the DSN.
	#    Result: the preflight stayed quiet and the legs died at 45 minutes — the exact cost this
	#    file exists not to pay.
	#
	#    The listener is asked for the minimum that only Postgres answers: an SSLRequest (8 bytes,
	#    length 8 + code 80877103). A Postgres server answers ONE byte, 'S' or 'N'. Anything
	#    else —silence, close, or different bytes— does not speak Postgres. No credential is
	#    needed, so this does NOT check that the DSN authenticates or that the template is UTF8:
	#    that is looked at by the section above with `psql`, and its scope is declared there.
	# ⛔ A SINGLE BYTE IS NOT ENOUGH, and the contrast caught it with the exact example from the brief: the
	#    SSH banner is «SSH-2.0-…» and STARTS WITH 'S', one of the two valid answers to the SSLRequest,
	#    so an SSH tunnel passed for PostgreSQL. Reproduced before curing (rc 0 over a
	#    listener announcing SSH-2.0-OpenSSH). The battery's HTTP row did not cover it because HTTP
	#    starts with 'H': a probe got it right by the initial, not by the property.
	#
	#    What truly separates: PostgreSQL answers the SSLRequest EXACTLY ONE BYTE and then
	#    GOES QUIET, waiting for the StartupMessage; a banner server keeps sending. The
	#    silence afterwards is part of the signature, so it is checked.
	elif OLIVARES_PREFLIGHT_HP="$PG_HP" python3 -c '
import os, socket, struct, sys, time
hp = os.environ["OLIVARES_PREFLIGHT_HP"]
h, _, p = hp.rpartition(":")
# ⛔ A TIMEOUT IS NOT ABSENCE. `except OSError` gathered refusal, DNS, timeout and close into a
# single answer —«nobody is listening»— and a listener that accepts and goes quiet exited rc 1 with the
# wrong diagnosis. They are separated: refusal/DNS = nobody listens (1); timeout = something is there and does not
# answer (2). And there is a TOTAL DEADLINE, because an instrument that promises second 1 cannot
# keep waiting for the sum of its partial bounds. (Contrast, MEDIUM-04.)
DEADLINE = 6.0
t0 = time.monotonic()
def remaining():
    return max(0.2, DEADLINE - (time.monotonic() - t0))
try:
    s = socket.create_connection((h or "127.0.0.1", int(p or 5432)), timeout=min(2.0, remaining()))
except socket.timeout:
    sys.exit(2)                                       # something is there and does not complete the greeting
except (OSError, ValueError):
    sys.exit(1)                                       # nobody is listening (refusal, DNS, route)
try:
    s.settimeout(min(2.0, remaining()))
    s.sendall(struct.pack("!ii", 8, 80877103))        # SSLRequest
    r = s.recv(1)
    if r not in (b"S", b"N"):
        sys.exit(2)                                   # it answers something else: it is not Postgres
    s.settimeout(min(0.5, remaining()))
    try:
        extra = s.recv(1)
    except socket.timeout:
        extra = b""                                   # the silence IS the Postgres signature
    except OSError:
        sys.exit(2)
    sys.exit(2 if extra else 0)
except (OSError, ValueError):
    sys.exit(2)
finally:
    try: s.close()
    except OSError: pass
'; then
		:
	elif [ $? -eq 2 ]; then
		cat >&2 <<NOTICE
check-lane-preflight: ⛔ A listener on $PG_HP does not speak PostgreSQL (no SSLRequest response).
    The heavy gate invokes legs that REQUIRE PostgreSQL:$PG_LEGS
    They will not skip: \`pgtest.classify\` uses the presence of a DSN
    (core/internal/pgtest/pgtest.go:289-298), regardless of server availability. They will
    run against this listener and fail inside the heavy gate.
    Repair it using either option:
        start a PostgreSQL server at $PG_HP (the current listener is not PostgreSQL)
        or point OLIVARES_TEST_POSTGRES_SUPERUSER_DSN to an existing server
NOTICE
		rc=1
	else
		cat >&2 <<NOTICE
check-lane-preflight: ⛔ No listener on $PG_HP; the heavy gate invokes legs that REQUIRE
    PostgreSQL:$PG_LEGS
    They will not skip: \`with-pg-env.sh\` refuses an unknown configuration and exits 1.
    They fail immediately after the entire fast lane. On 2026-09-04, discovering this cost
    a complete gate run on machine 3 (three failures, 13/16).
    Repair it using either option:
        start a PostgreSQL server at $PG_HP
        or point OLIVARES_TEST_POSTGRES_SUPERUSER_DSN to an existing server
NOTICE
		rc=1
	fi
fi

# ⛔ THE FINAL LINE DOES NOT CLAIM MORE THAN WAS CHECKED. It said «OK — …» after a «could
#    not look», and a composite verdict that enumerates what it DID look at reads as complete.
if [ "$rc" -eq 0 ]; then
	# ⛔ A LEG THAT IS GOING TO RUN WITH THE POSTURE UNVERIFIED IS «COULD NOT LOOK», NOT A GREEN.
	#    Up to here the script could end in «OK as far as I could look» having (a) decided it
	#    could not check the template and (b) discovered AFTERWARDS that the hook DOES synthesize a
	#    DSN for a heavy leg. Both halves were true and together they give a green over what
	#    was not looked at: `pgtest.classify` makes the leg run on the PRESENCE of the DSN
	#    (core/internal/pgtest/pgtest.go:289-298) and an SQL_ASCII `template1` behind a
	#    sane listener costs the 240 minutes that this file quantifies in its header.
	#
	#    The condition is not a bare «could not look» —that remains advisory when nothing is going to
	#    run— but «could not look AND it is going to run».
	# ⛔ «IT IS WRAPPED» IS NOT «IT IS GOING TO RUN AGAINST POSTGRES», and the first version of this guard
	#    confused the two. The Codex contrast of this chain measured it and I REPRODUCED it before
	#    curing it: with a wrapped leg, `psql` present, no reachable server and no DSN, the
	#    base answers rc 0 and my subject answered rc 2 — an OVER-BLOCK, and this leg goes bare
	#    in the hook under `set -e`, so it would have killed pushes on that box.
	#
	#    In that state the helper emits no DSN, so `pgtest.classify` returns `gateSkip`
	#    and runs NOTHING against Postgres: there is nothing to protect. The right signal is not that the
	#    leg is wrapped, but that an EFFECTIVE DSN exists — the one the legs will see.
	#
	# ⚠ DECLARED GAP, not covered: the second term is still the ambient DSN, because the
	#    general bench (`task test`, .githooks/pre-push:2237-2243) touches Postgres without appearing in
	#    `PG_LEGS`; with a DSN set something is going to run even if there is no wrapped leg.
	if [ "${PG_LOOKED:-yes}" = "no" ] && { [ -n "${PG_DSN_EFFECTIVE:-}" ] || [ -n "${OLIVARES_TEST_POSTGRES_SUPERUSER_DSN:-}" ]; }; then
		cat >&2 <<NOTICE
check-lane-preflight: ⛔ COULD NOT CHECK the PostgreSQL configuration; the heavy gate invokes
legs that require it:${PG_LEGS:- (none wrapped, but a DSN is configured)}
An active listener does not establish a usable session: nonexistent databases, roles without login,
or incorrect passwords also accept connections (\`scripts/pg-test-env.sh:169-172\`). A SQL_ASCII
\`template1\` behind a healthy listener can terminate suites with SQLSTATE 0A000 after 240 minutes.
Repair it using either option:
    install the client to allow verification (apt-get install -y postgresql-client)
    or remove PostgreSQL legs from the hook if you did not intend to run them
NOTICE
		exit 2
	fi
	if [ "${PG_LOOKED:-yes}" = "no" ]; then
		echo "check-lane-preflight: OK for the checks completed — TMPDIR is outside the repository and" \
			"supports execution; no dependencies are missing. The PostgreSQL template was not checked." \
			"No heavy check needs it, so nothing will run against it."
	else
		echo "check-lane-preflight: OK — TMPDIR is outside the repository and supports execution; no dependencies missing."
	fi
fi
exit "$rc"
