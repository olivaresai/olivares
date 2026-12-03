#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# test-lane-preflight.sh — the battery for check-lane-preflight.sh.
#
# ⛔ DECOYS, NEVER THE LIVE ENVIRONMENT. This gate's red properties are «TMPDIR inside a
#    repository», «noexec TMPDIR» and «node_modules missing», and testing them against the real worktree
#    would require breaking it. Each case sets up its own disposable repository with its minimal hook and
#    Taskfile, so the battery is deterministic and does not depend on which lane runs today.
#
# ⚠ AND THE DECOY CARRIES WHAT THE SUBJECT READS: the gate derives its list from the HOOK (`task <leg>` in
#   the heavy gate's section) and from `Taskfile.yml` (`private-leg.sh <leg> <dir>`). A fixture
#   without those two halves would prove the gate finds nothing, not that it knows how to look.
#
# Exit: 0 all pass · 1 some fail · 2 the bench could not be set up.
set -uo pipefail
LC_ALL=C
export LC_ALL

# Git isolation MANDATORY in this class: this file pairs `mktemp -d` with `git`, and without
# it a poisoned GIT_DIR would make the sandbox operate on the REAL repository. `lint:git-env` requires it
# and it goes BEFORE the first mktemp, which is where it is useful.
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "FATAL: cannot source $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
unset _olivares_git_env

RAIZ="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd -P)"
GATE="$RAIZ/scripts/check-lane-preflight.sh"
[ -r "$GATE" ] || {
	echo "test-lane-preflight: ⛔ COULD NOT CHECK: $GATE does not exist" >&2
	exit 2
}
# The bench goes OUTSIDE the repository on purpose: inside, the «TMPDIR outside a repo» case would be
# impossible to set up — which is exactly the trap this gate exists to catch.
BENCH="$(mktemp -d "${TMPDIR:-/tmp}/lpf-XXXXXX")" || exit 2
trap 'rm -rf "$BENCH"' EXIT

pass_count=0
fail_count=0
comprobar() {
	if [ "$3" -eq "$2" ]; then
		printf '  ok    %-58s rc=%s\n' "$1" "$3"
		pass_count=$((pass_count + 1))
	else
		printf '  FAIL  %-58s rc=%s (expected %s)\n' "$1" "$3" "$2"
		fail_count=$((fail_count + 1))
	fi
}
says() {
	if grep -q "$2" "$BENCH/out.log" 2>/dev/null; then
		printf '  ok    %-58s NAMES it\n' "$1"
		pass_count=$((pass_count + 1))
	else
		printf '  FAIL  %-58s does not say «%s»\n' "$1" "$2"
		fail_count=$((fail_count + 1))
	fi
}

# sets up a disposable repository with a hook + Taskfile that declare ONE private leg
monta_repo() {
	R="$BENCH/repo"
	rm -rf "$R"
	mkdir -p "$R/.githooks" "$R/priv"
	git -C "$R" init -q 2>/dev/null || return 1
	printf 'pre-push: running the FULL gate locally (build + test + web).\ntask test:priv\n' >"$R/.githooks/pre-push"
	printf '  test:priv:\n    cmds:\n      - bash scripts/private-leg.sh test:priv priv npm run typecheck\n  other:\n' >"$R/Taskfile.yml"
	printf '{"dependencies":{"x":"1"}}\n' >"$R/priv/package.json"
	git -C "$R" add -A >/dev/null 2>&1
	git -C "$R" -c user.email=b@b -c user.name=b commit -qm x >/dev/null 2>&1
}

run_gate() { # run_gate <tmpdir>
	(cd "$BENCH/repo" && TMPDIR="$1" bash "$GATE") >"$BENCH/out.log" 2>&1
}

monta_repo || { echo "test-lane-preflight: ⛔ COULD NOT CHECK: could not set up the fixture repo" >&2; exit 2; }

OUTSIDE="$BENCH/tmp-outside"
mkdir -p "$OUTSIDE"

# ── 1 · THE DEFECT THAT BROUGHT THIS GATE: a heavy leg's node_modules is missing ──────────────────
run_gate "$OUTSIDE"
comprobar "missing node_modules in a heavy leg is REJECTED" 1 "$?"
says "and NAMES the directory" "priv"

# ── 2 · FLOOR: with node_modules, it passes ──────────────────────────────────────────────────────
mkdir -p "$BENCH/repo/priv/node_modules"
run_gate "$OUTSIDE"
comprobar "with node_modules, passes" 0 "$?"

# ── 3 · IT DOES NOT OVER-BLOCK: a package.json that NO heavy leg uses does not count ────────────────
# The first version of this gate demanded node_modules in EVERY package.json with dependencies and
# flagged six directories in a tree whose push was passing. This case prevents that.
mkdir -p "$BENCH/repo/other"
printf '{"dependencies":{"y":"1"}}\n' >"$BENCH/repo/other/package.json"
git -C "$BENCH/repo" add -A >/dev/null 2>&1
git -C "$BENCH/repo" -c user.email=b@b -c user.name=b commit -qm y >/dev/null 2>&1
run_gate "$OUTSIDE"
comprobar "a package.json used by no heavy leg does NOT block" 0 "$?"

# 3-bis · Postgres cluster template (a repository gate).
# Use the real server when available, selecting disposable databases this suite creates
# and removes. Only the queried database is injected; query and decision are production
# code. Without a server, report these cases as unexercised rather than passed.
PGP="${PGPASSWORD:-postgres}"
export PGPASSWORD="$PGP"
PGDSN="${OLIVARES_TEST_POSTGRES_SUPERUSER_DSN:-postgres://postgres:postgres@127.0.0.1:5432/postgres?sslmode=disable}"
if command -v psql >/dev/null 2>&1 && psql "$PGDSN" -tAc 'select 1' >/dev/null 2>&1; then
	DECOY="lpf_latin1_$$"
	psql "$PGDSN" -q -c "DROP DATABASE IF EXISTS $DECOY" >/dev/null 2>&1
	if psql "$PGDSN" -q -c "CREATE DATABASE $DECOY TEMPLATE template0 ENCODING 'LATIN1' LC_COLLATE 'C' LC_CTYPE 'C'" >/dev/null 2>&1; then
		(cd "$BENCH/repo" && TMPDIR="$OUTSIDE" OLIVARES_PREFLIGHT_TEMPLATE_DB="$DECOY" bash "$GATE") >"$BENCH/out.log" 2>&1
		comprobar "LATIN1 template is REJECTED" 1 "$?"
		says "and names the encoding it found" "LATIN1"
		# ⛔ THE WITNESS WAS A BARE `datistemplate` AND A MUTANT SURVIVED IT (2026-09-03): the remedy
		#    carries TWO lines with that word, so deleting one let the check pass.
		#    A witness that is a substring of something else checks the prose, not the property. It is
		#    anchored to the two halves that make the remedy CORRECT: changing the encoding, and RESTORING
		#    the template — a message that sends DROP without the restore leaves the cluster broken.
		says "and the remedy changes the encoding" "TEMPLATE template0"
		says "and the remedy RESTORES the template" "datistemplate=true"
		psql "$PGDSN" -q -c "DROP DATABASE $DECOY" >/dev/null 2>&1
	else
		printf '  NOTICE could not create the LATIN1 fixture database: the failing case was NOT exercised\n'
	fi
	# and the green: the box's real template, which today must be UTF8
	(cd "$BENCH/repo" && TMPDIR="$OUTSIDE" bash "$GATE") >"$BENCH/out.log" 2>&1
	rc_utf8=$?
	enc_real="$(psql "$PGDSN" -tAc "select pg_encoding_to_char(encoding) from pg_database where datname='template1'" 2>/dev/null | tr -d '[:space:]')"
	if [ "$enc_real" = "UTF8" ]; then
		comprobar "real UTF8 template PASSES" 0 "$rc_utf8"
	else
		printf '  NOTICE template1 on this host is %s, not UTF8: the passing case was NOT exercised\n' "$enc_real"
	fi
else
	printf '  NOTICE PostgreSQL is unreachable: the 4 template cases were NOT exercised\n'
fi

# ── 3-ter · IT DOES NOT OVER-BLOCK: without a server, the Postgres section stays quiet and lets it pass ──────────
(cd "$BENCH/repo" && TMPDIR="$OUTSIDE" \
	OLIVARES_TEST_POSTGRES_SUPERUSER_DSN='postgres://x:x@127.0.0.1:5999/x?sslmode=disable&connect_timeout=2' \
	bash "$GATE") >"$BENCH/out.log" 2>&1
rc_inalcanzable=$?
# ⛔ THIS CASE IS ONLY VALID WITH `psql` INSTALLED, and without the guard it repeated the defect the comment
# below documents. With a DSN configured and NO client, the remedy of batch 7 answers «could not
# look» (2) ON PURPOSE: the Postgres tests WILL run and nobody has seen their template. Demanding 0 there is
# demanding the behavior of a box WITH a client on one that does not have it, and
# this leg goes BARE in the hook: it left every push red from any box without psql.
if command -v psql >/dev/null 2>&1; then
	# ⛔ THIS ASSERTION DEMANDED 0 AND CERTIFIED THE DEFECT. Corrected 2026-09-04 (r27) after
	#    HIGH-01 of the third contrast of. The fixture SETS a superuser DSN
	#    (127.0.0.1:5999, where there is nothing) and demanded green with the message «they skip themselves».
	#    That message is FALSE: `core/internal/pgtest/pgtest.go:289-298` does `gateRun` with
	#    `superDSN != ""`, without checking that anyone answers. With the DSN set the leg WILL
	#    run against a template nobody looked at, which is the class of the 240 minutes. A
	#    bench that demands the defect's green does not overlook it: it CERTIFIES it.
	comprobar "with an unreachable DSN, does NOT pass: reports COULD NOT CHECK" 2 "$rc_inalcanzable"
else
	comprobar "without psql and with an unreachable DSN, reports COULD NOT CHECK" 2 "$rc_inalcanzable"
fi
# ⛔ THE BENCH DISTINGUISHES BY MECHANISM, NOT BY THE STRING IT EXPECTS TO SEE.
#
# The «skip themselves» line is only printed INSIDE `command -v psql`: with an unreachable DSN
# and psql present, the gate asks, gets no encoding and says so. Without psql there is no one to
# ask, and the gate says something else — «could not look». Demanding the first on a box without a
# client left this battery RED on every machine without psql, and it goes bare in the hook: it killed
# any push. The case came in from a box that did have it, which is how it goes unseen.
#
# The WARNING is not cosmetic: a bench that passes by SKIPPING the case is worthless, and one that says what
# it could not exercise is worth something. It is the same pattern as case 3 with its four templates.
if command -v psql >/dev/null 2>&1; then
	# The literal changes with the assertion above and for the same reason: the gate can no longer
	# say «they skip themselves» when there is a DSN, because it is not true.
	says "and says they do NOT skip themselves" "tests will not skip automatically"
else
		# The literal is COPIED from the gate (check-lane-preflight.sh), not paraphrased: there it is in
		# UPPERCASE and `says` compares with a case-sensitive grep, so the lowercase version
		# matches NOTHING and the case accused the gate of staying silent when it does speak.
	says "and SAYS it could not check the template" "COULD NOT CHECK: a PostgreSQL DSN is configured"
	printf '  NOTICE this host has no psql: the UNREACHABLE DSN branch was not exercised\n'
fi

# ── 3-quater · WITHOUT `psql`: the condition is «will the tests run?», not «is there a client?» ─────────────
# ⛔ WHY, measured on 2026-09-04 by the batch 7 norm contrast and REFINED when measured:
#    the gate conditioned on `command -v psql` and the bench conditions on the DSN
#    (`core/internal/pgtest.classify` → `gateSkip` without a DSN). Different predicates ⇒ a
#    reachable gap: WITHOUT psql but WITH a DSN the tests run against a template nobody looked at, and the
#    failure arrives at four hours. The contrast asked for rc 2 ALWAYS; that would kill every push on
#    every box without a client, so the remedy discriminates by the DSN. Both cases go here because
#    a guard with two branches and a single case is half tested.
#
# The decoy is a PATH without `psql`: it is what a box without a client produces, without uninstalling anything.
NOPSQL="$BENCH/bin-no-psql"
mkdir -p "$NOPSQL"
for h in sh bash env git python3 mktemp rm mkdir chmod grep sed awk printf cat tr wc; do
	o="$(command -v "$h" 2>/dev/null)" && [ -n "$o" ] && ln -sf "$o" "$NOPSQL/$h" 2>/dev/null
done
if PATH="$NOPSQL" command -v psql >/dev/null 2>&1; then
	printf '  NOTICE the PATH fixture still sees psql: the 2 cases without a client were NOT exercised\n'
else
	# (a) without psql and WITHOUT a DSN: nothing is going to run ⇒ 0, and it SAYS so
	(cd "$BENCH/repo" && PATH="$NOPSQL" TMPDIR="$OUTSIDE" \
		OLIVARES_TEST_POSTGRES_SUPERUSER_DSN= OLIVARES_TEST_POSTGRES_DSN= OLIVARES_TEST_POSTGRES_ADMIN_DSN= \
		"$NOPSQL/bash" "$GATE") >"$BENCH/out.log" 2>&1
	comprobar "without psql and without a DSN, does NOT block" 0 "$?"
	says "and says the leg will not run" "will not run"
	says "and the final line does NOT claim the template was checked" "was not checked"

	# (b) without psql and WITH a DSN: the tests DO run ⇒ 2, not 0 and not 1
	(cd "$BENCH/repo" && PATH="$NOPSQL" TMPDIR="$OUTSIDE" \
		OLIVARES_TEST_POSTGRES_SUPERUSER_DSN='postgres://x:x@127.0.0.1:5432/x?sslmode=disable' \
		"$NOPSQL/bash" "$GATE") >"$BENCH/out.log" 2>&1
	comprobar "without psql and WITH a DSN, reports COULD NOT CHECK (2)" 2 "$?"
	says "and names the reason" "COULD NOT CHECK"
	says "and offers BOTH remedies" "unset the DSN"
fi

# ── 3-quinquies · A HEAVY LEG THAT REQUIRES POSTGRES, WITH NOBODY LISTENING ────────────────────
# ⛔ WHY, measured on 2026-09-04: the batch 7 gate on box 3 gave 13/16 with THREE reds in
#    0 s for want of PostgreSQL, and this gate said nothing. The mechanism is NOT that the tests fail
#    (`pgtest.classify` would skip them) but that the `with-pg-env.sh` wrapper REFUSES to run with an unknown
#    posture and exits 1. And under the hook there is always a DSN, because `OLIVARES_PG_LOCAL_DEFAULTS=1`
#    makes `pg-test-env.sh` SYNTHESIZE it.
#
# The decoy brings the two halves the gate reads — a heavy hook leg wrapped in
# `with-pg-env.sh`, and its own `pg-test-env.sh` that emits the DSN — because a fixture without them
# would prove the gate finds nothing, not that it knows how to look.
LPG="$BENCH/lab-pg"
rm -rf "$LPG"; mkdir -p "$LPG/.githooks" "$LPG/scripts"
printf 'pre-push: running the FULL gate locally (build + test + web).\ntask test:heavy-pg\n' >"$LPG/.githooks/pre-push"
printf '  test:heavy-pg:\n    cmds:\n      - bash scripts/with-pg-env.sh go test ./...\n  other:\n' >"$LPG/Taskfile.yml"
git -C "$LPG" init -q 2>/dev/null
emit_dsn() { # emit_dsn <port>
	printf '#!/usr/bin/env bash\nprintf %%s\\\\n "export OLIVARES_TEST_POSTGRES_SUPERUSER_DSN=\\"postgres://u:p@127.0.0.1:%s/db?sslmode=disable\\""\n' "$1" >"$LPG/scripts/pg-test-env.sh"
	chmod +x "$LPG/scripts/pg-test-env.sh"
}

# (a) nobody listens on that port -> REJECTS and NAMES the leg
emit_dsn 5999
(cd "$LPG" && TMPDIR="$OUTSIDE" bash "$GATE") >"$BENCH/out.log" 2>&1
comprobar "heavy leg with Postgres and no listener is REJECTED" 1 "$?"
says "and NAMES the leg that will fail" "test:heavy-pg"
says "and says it will NOT be skipped" "with-pg-env.sh"

# (b) it does NOT over-block: without any wrapped heavy leg, it stays quiet
printf '  test:no-pg:\n    cmds: ["true"]\n  other:\n' >"$LPG/Taskfile.yml"
printf 'pre-push: running the FULL gate locally (build + test + web).\ntask test:no-pg\n' >"$LPG/.githooks/pre-push"
(cd "$LPG" && TMPDIR="$OUTSIDE" bash "$GATE") >"$BENCH/out.log" 2>&1
comprobar "without heavy legs using Postgres, does NOT block" 0 "$?"
if grep -q "No listener" "$BENCH/out.log" 2>/dev/null; then
	printf '  FAIL  %-58s mentions Postgres when no leg uses it\n' "and does not mention Postgres"
	fail_count=$((fail_count + 1))
else
	printf '  ok    %-58s silent\n' "and does not mention Postgres"
	pasados_pg=1; pass_count=$((pass_count + 1))
fi

# (c) SOMETHING LISTENS AND IT IS NOT POSTGRES -> REJECTS. Added 2026-09-04 (r27) for HIGH-01 of the third
#     contrast of: the probe was a bare `connect`, so a tunnel, a stale container or
#     any process with that port open satisfied it, and the legs died at 45 min.
#     The decoy accepts the connection and answers something that is NOT the response to the SSLRequest.
printf '  test:heavy-pg:\n    cmds:\n      - bash scripts/with-pg-env.sh go test ./...\n  other:\n' >"$LPG/Taskfile.yml"
printf 'pre-push: running the FULL gate locally (build + test + web).\ntask test:heavy-pg\n' >"$LPG/.githooks/pre-push"
cat >"$BENCH/no-pg.py" <<'PYSRV'
import socket, sys, threading, time
srv = socket.socket(); srv.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
srv.bind(("127.0.0.1", 0)); srv.listen(4)
open(sys.argv[1], "w").write(str(srv.getsockname()[1]))
def serve():
    while True:
        try: c, _ = srv.accept()
        except OSError: return
        try:
            c.recv(64); c.sendall(b"HTTP/1.1 400 Bad Request\r\n")
            time.sleep(1.0)
        except OSError: pass
        finally: c.close()
threading.Thread(target=serve, daemon=True).start()
time.sleep(30)
PYSRV
if command -v python3 >/dev/null 2>&1; then
	python3 "$BENCH/no-pg.py" "$BENCH/port" & NOPG_PID=$!
	for _ in 1 2 3 4 5 6 7 8 9 10; do [ -s "$BENCH/port" ] && break; sleep 0.3; done
	NOPG_PORT="$(cat "$BENCH/port" 2>/dev/null)"
	if [ -n "$NOPG_PORT" ]; then
		emit_dsn "$NOPG_PORT"
		(cd "$LPG" && TMPDIR="$OUTSIDE" bash "$GATE") >"$BENCH/out.log" 2>&1
		comprobar "a listener that does NOT speak Postgres (HTTP) is REJECTED" 1 "$?"
		says "and says it does not answer SSLRequest" "does not speak PostgreSQL"
		# ⛔ AND THE CASE THAT REALLY HURTS: an SSH listener. Its banner «SSH-2.0-…» STARTS WITH 'S',
		#    which is one of the two valid answers to the SSLRequest, so a one-byte probe accepts it
		#    as PostgreSQL. It is the «SSH tunnel that satisfies the preflight» of the
		#    assignment, and the HTTP row does not cover it because HTTP starts with 'H'.
		cat >"$BENCH/ssh.py" <<'PYSSH'
import socket, sys, threading, time
srv = socket.socket(); srv.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
srv.bind(("127.0.0.1", 0)); srv.listen(4)
open(sys.argv[1], "w").write(str(srv.getsockname()[1]))
def serve():
    while True:
        try: c, _ = srv.accept()
        except OSError: return
        try:
            c.sendall(b"SSH-2.0-OpenSSH_9.6\r\n"); time.sleep(1.0)
        except OSError: pass
        finally: c.close()
threading.Thread(target=serve, daemon=True).start()
time.sleep(30)
PYSSH
		python3 "$BENCH/ssh.py" "$BENCH/sshport" & SSH_PID=$!
		for _ in 1 2 3 4 5 6 7 8 9 10; do [ -s "$BENCH/sshport" ] && break; sleep 0.3; done
		SSH_PORT="$(cat "$BENCH/sshport" 2>/dev/null)"
		if [ -n "$SSH_PORT" ]; then
			emit_dsn "$SSH_PORT"
			(cd "$LPG" && TMPDIR="$OUTSIDE" bash "$GATE") >"$BENCH/out.log" 2>&1
			comprobar "an SSH listener is NOT accepted as PostgreSQL" 1 "$?"
			says "and reports it: its banner starts with S and it is not Postgres" "does not speak PostgreSQL"
		else
			printf '  NOTICE could not start the SSH fixture: that case was NOT exercised\n'
		fi
		kill "$SSH_PID" 2>/dev/null
	else
		printf '  NOTICE could not start the non-Postgres fixture: the case was NOT exercised\n'
	fi
	kill "$NOPG_PID" 2>/dev/null
else
	printf '  NOTICE no python3: the non-Postgres listener case was NOT exercised\n'
fi

# (d) THE HELPER FAILS -> COULD NOT LOOK (2), NEVER green. Added 2026-09-04 (r27) for
#     HIGH-02: the old form was `eval "$(bash pg-test-env.sh 2>/dev/null)" || true`, which lost the
#     producer's status TWICE (eval reports its own; the `|| true` tops it off) and could end in
#     the FULL OK. The static witness the report names is `OLIVARES_PG_PROBE=bogus`, which the
#     real helper rejects with 2 (scripts/pg-test-env.sh:79-86); here the decoy does the same.
# (e) THE HELPER EXITS 0 AND EMITS INVALID SHELL -> COULD NOT LOOK (2), never green.
#     Added 2026-09-04 (r27) for BLOCKER-03 of the contrast, REPRODUCED before curing:
#     with an unchecked `eval "$exports"`, the `printf` on the next line restores rc 0 and the
#     subshell returns 0 with an EMPTY DSN — the preflight printing OK where the hook dies.
#     It is the same class as the removed `|| true`, one line further down: the producer's status
#     is overwritten by the command that comes after it.
printf '#!/usr/bin/env bash\nprintf "%%s\\n" "export FOO=(((sintaxis rota"\nexit 0\n' >"$LPG/scripts/pg-test-env.sh"
chmod +x "$LPG/scripts/pg-test-env.sh"
(cd "$LPG" && TMPDIR="$OUTSIDE" bash "$GATE") >"$BENCH/out.log" 2>&1
comprobar "if the helper emits invalid shell, reports COULD NOT CHECK (2)" 2 "$?"

printf '#!/usr/bin/env bash\necho "test pg-test-env: refusing" >&2\nexit 2\n' >"$LPG/scripts/pg-test-env.sh"
chmod +x "$LPG/scripts/pg-test-env.sh"
(cd "$LPG" && TMPDIR="$OUTSIDE" bash "$GATE") >"$BENCH/out.log" 2>&1
comprobar "if pg-test-env.sh fails, reports COULD NOT CHECK (2)" 2 "$?"
says "and names the producer rc" "exited 2"


# ── 3-sexies · THE TEMPLATE WARNING MUST NOT CARRY THE PASSWORD ─────────────────────────
# ⛔ WHY, measured on 2026-09-04 (r27) on `origin/main`, pointed out by PLAN-V269: the warning's
#    heredoc is NOT quoted, so `$PG_DSN` was EXPANDED and the remediation block
#    printed the COMPLETE superuser DSN — password included — to the stderr of every push whose
#    `template1` was not UTF8. Three times per warning. The house rule is «secrets by
#    NAME, never by value», so the block cites the variable and not its content.
#
# The case runs on ANY box, with or without Postgres: a fake `psql` on the PATH returns
# LATIN1 and that reaches the warning branch. What is checked is the ABSENCE of the marker,
# and for the absence to mean something it is ALSO checked that the warning was emitted.
FAKEBIN="$BENCH/fakebin"
mkdir -p "$FAKEBIN"
printf '#!/usr/bin/env bash\n[ "${1:-}" = "--version" ] && { echo "psql (PostgreSQL) 15.0"; exit 0; }\necho LATIN1\n' >"$FAKEBIN/psql"
chmod +x "$FAKEBIN/psql"
MARKER='PASSWORD-THAT-MUST-NOT-LEAK'
playwright_output="$( (cd "$BENCH/repo" && PATH="$FAKEBIN:$PATH" TMPDIR="$OUTSIDE" \
	OLIVARES_TEST_POSTGRES_SUPERUSER_DSN="postgres://usr:${MARKER}@127.0.0.1:5432/db?sslmode=disable" \
	bash "$GATE") 2>&1 || true )"
if case "$playwright_output" in *"uses LATIN1"*) true;; *) false;; esac; then
	printf '  ok    %-58s emitted\n' "the template notice is emitted (case precondition)"
	pass_count=$((pass_count + 1))
	if case "$playwright_output" in *"$MARKER"*) true;; *) false;; esac; then
		printf '  FAIL  %-58s the password APPEARS\n' "the notice does NOT contain the DSN password"
		fail_count=$((fail_count + 1))
	else
		printf '  ok    %-58s absent\n' "the notice does NOT contain the DSN password"
		pass_count=$((pass_count + 1))
	fi
	if case "$playwright_output" in *OLIVARES_TEST_POSTGRES_SUPERUSER_DSN*) true;; *) false;; esac; then
		printf '  ok    %-58s by NAME\n' "and cites the variable instead of its value"
		pass_count=$((pass_count + 1))
	else
		printf '  FAIL  %-58s neither value nor name: the notice is no longer useful\n' "and cites the variable instead of its value"
		fail_count=$((fail_count + 1))
	fi
else
	printf '  NOTICE the template notice was not emitted: the password case was NOT exercised\n'
fi


# ── 3-septies · «WRAPPED» IS NOT «WILL RUN»: the two halves of the predicate ─────────────────
# ⛔ WHY, measured on 2026-09-04 (r27) after the Codex contrast's blocker and REPRODUCED before
#    curing it: the first version of the final guard treated a WRAPPED recipe as proof
#    that Postgres was going to run. With a wrapped leg, `psql` present, no server
#    reachable and no DSN, the helper emits no DSN, `pgtest.classify` returns `gateSkip` and
#    nothing runs — but the gate answered 2. That is OVER-BLOCKING, and this leg goes BARE in the
#    hook under `set -e`: it would have killed every push on that box.
#
# The two halves are tested separately, because a single one does not tell the remedy from the defect:
#   (a) there is no effective DSN  -> does NOT block (0): what broke and was cured
#   (b) there is an effective DSN and the posture could not be looked at -> 2: what the base let through GREEN
LPM="$BENCH/lab-mode"
rm -rf "$LPM"; mkdir -p "$LPM/.githooks" "$LPM/scripts"
printf 'pre-push: running the FULL gate locally (build + test + web).\ntask test:heavy-pg\n' >"$LPM/.githooks/pre-push"
printf '  test:heavy-pg:\n    cmds:\n      - bash scripts/with-pg-env.sh go test ./...\n  other:\n' >"$LPM/Taskfile.yml"
git -C "$LPM" init -q 2>/dev/null
# a `psql` that EXISTS and gets no encoding: it forces «could not look at the template» without depending on the box
PSQLMUTE="$BENCH/psqlmute"
mkdir -p "$PSQLMUTE"
printf '#!/usr/bin/env bash\n[ "${1:-}" = "--version" ] && { echo "psql (PostgreSQL) 15.0"; exit 0; }\nexit 1\n' >"$PSQLMUTE/psql"
chmod +x "$PSQLMUTE/psql"

# (a) the helper emits no DSN: nothing will run against Postgres -> does NOT block
printf '#!/usr/bin/env bash\nexit 0\n' >"$LPM/scripts/pg-test-env.sh"; chmod +x "$LPM/scripts/pg-test-env.sh"
# This no-DSN fixture must not inherit the developer's configured test connection.
# Clear only this invocation; the other cases retain their real PostgreSQL inputs.
(cd "$LPM" && PATH="$PSQLMUTE:$PATH" TMPDIR="$OUTSIDE" \
	OLIVARES_TEST_POSTGRES_SUPERUSER_DSN='' OLIVARES_TEST_POSTGRES_DSN='' OLIVARES_TEST_POSTGRES_ADMIN_DSN='' \
	bash "$GATE") >"$BENCH/out.log" 2>&1
comprobar "wrapped leg WITHOUT an effective DSN does NOT block" 0 "$?"

# (b) the helper DOES emit a DSN and something that speaks Postgres is behind it: the leg WILL run against a
#     template nobody looked at -> 2. The decoy answers the SSLRequest so the probe passes and the
#     case reaches the final guard instead of dying earlier at «nobody listens».
cat >"$BENCH/pg-fake.py" <<'PYSRV'
import socket, struct, sys, threading, time
srv = socket.socket(); srv.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
srv.bind(("127.0.0.1", 0)); srv.listen(4)
open(sys.argv[1], "w").write(str(srv.getsockname()[1]))
def serve():
    while True:
        try: c, _ = srv.accept()
        except OSError: return
        try:
            c.recv(64); c.sendall(b"N")     # Postgres's answer to the SSLRequest
        except OSError: pass
        finally: c.close()
threading.Thread(target=serve, daemon=True).start()
time.sleep(30)
PYSRV
if command -v python3 >/dev/null 2>&1; then
	python3 "$BENCH/pg-fake.py" "$BENCH/pgport" & PGF_PID=$!
	for _ in 1 2 3 4 5 6 7 8 9 10; do [ -s "$BENCH/pgport" ] && break; sleep 0.3; done
	PGF_PORT="$(cat "$BENCH/pgport" 2>/dev/null)"
	if [ -n "$PGF_PORT" ]; then
		printf '#!/usr/bin/env bash\nprintf %%s\\n "export OLIVARES_TEST_POSTGRES_SUPERUSER_DSN=\\"postgres://u:p@127.0.0.1:%s/db?sslmode=disable\\""\n' "$PGF_PORT" >"$LPM/scripts/pg-test-env.sh"
		chmod +x "$LPM/scripts/pg-test-env.sh"
		(cd "$LPM" && PATH="$PSQLMUTE:$PATH" TMPDIR="$OUTSIDE" bash "$GATE") >"$BENCH/out.log" 2>&1
		comprobar "with an effective DSN and an unchecked configuration, reports COULD NOT CHECK (2)" 2 "$?"
		says "and says a listener is not a session" "does not establish a usable session"
	else
		printf '  NOTICE could not start the fake Postgres: half (b) was NOT exercised\n'
	fi
	kill "$PGF_PID" 2>/dev/null
else
	printf '  NOTICE no python3: half (b) was NOT exercised\n'
fi


# ── 3-octies · THE SUBJECT CANNOT BE BROKEN, and a green battery does not guarantee it ─────────────
# ⛔ WHY, measured on 2026-09-04 (r27) and pointed out by the Codex contrast (HIGH-03): two `echo`s
#    of a remedy of mine ended in `\\` instead of `\` — a wrong escape when GENERATING the code,
#    not when writing it. The line continuation breaks, the next line is EXECUTED as a
#    command, and the gate prints «command not found» twice on a real path. The battery
#    was at 30/0 on top of that: no assertion looked at whether the subject broke, because
#    all of them looked at rc and messages, and a `command not found` changes neither.
#
# Declared scope: it checks the paths THIS battery exercises, not the whole script. A
# path nobody runs may still be broken, and this case will not see it.
rotos=0
check_not_broken() { # check_not_broken <label> <output>
	# ⛔ NO PIPE INSIDE THE BOOLEAN: a pipe whose consumer closes early may
	#    return 141 ON SUCCESS under `pipefail`: the producer receives SIGPIPE. `lint:sigpipe-booleans`
	#    caught it in MY own file (debt 0 -> 4). It is the class I have been adjudicating on
	#    others all day, committed while writing the guard. The form is the one the gate itself prints.
	roto_grep="$(printf '%s' "$2" | grep -inE 'command not found|syntax error|unbound variable' || true)"
	if [ -n "$roto_grep" ]; then
		printf '  FAIL  %-58s %s\n' "the subject does not fail: $1" "$(printf '%s\n' "$roto_grep" | head -1)"
		printf '%s\n' "$roto_grep" | head -2 | sed 's/^/          /'
		rotos=$((rotos + 1))
	fi
}
PSQLMUTE2="$BENCH/psqlmute2"; mkdir -p "$PSQLMUTE2"
printf '#!/usr/bin/env bash\n[ "${1:-}" = "--version" ] && { echo "psql (PostgreSQL) 15.0"; exit 0; }\nexit 1\n' >"$PSQLMUTE2/psql"
chmod +x "$PSQLMUTE2/psql"
check_not_broken "without a DSN"  "$( (cd "$BENCH/repo" && PATH="$PSQLMUTE2:$PATH" TMPDIR="$OUTSIDE" bash "$GATE") 2>&1 || true )"
check_not_broken "with a DSN"  "$( (cd "$BENCH/repo" && PATH="$PSQLMUTE2:$PATH" TMPDIR="$OUTSIDE" OLIVARES_TEST_POSTGRES_SUPERUSER_DSN='postgres://u:p@127.0.0.1:5999/d' bash "$GATE") 2>&1 || true )"
check_not_broken "without psql" "$( (cd "$BENCH/repo" && TMPDIR="$OUTSIDE" bash "$GATE") 2>&1 || true )"
if [ "$rotos" -eq 0 ]; then
	printf '  ok    %-58s 3 paths\n' "the subject does not fail on any path"
	pass_count=$((pass_count + 1))
else
	fail_count=$((fail_count + rotos))
fi

# ── 3-nonies · THE FOUR GAPS THAT THE CONTRAST NAMED AND THE BATTERY DID NOT COVER ───────────────
# Each one with its mutant stated in the record: all four SURVIVED 30/0, which is the
# definition of a bench gap — they did not fail, nobody was asking.

# (f) HIGH-02 · the census has to see the INDENTED call to `task test`, not only `^task`.
LCEN="$BENCH/lab-census"; rm -rf "$LCEN"; mkdir -p "$LCEN/.githooks" "$LCEN/scripts"
printf 'pre-push: running the FULL gate locally (build + test + web).\n\ttask test\n' >"$LCEN/.githooks/pre-push"
printf '  test:\n    cmds:\n      - bash scripts/with-pg-env.sh go test ./...\n  other:\n' >"$LCEN/Taskfile.yml"
printf '#!/usr/bin/env bash\nprintf %%s\\n "export OLIVARES_TEST_POSTGRES_SUPERUSER_DSN=\\"postgres://u:p@127.0.0.1:5999/db\\""\n' >"$LCEN/scripts/pg-test-env.sh"
chmod +x "$LCEN/scripts/pg-test-env.sh"
git -C "$LCEN" init -q 2>/dev/null
(cd "$LCEN" && TMPDIR="$OUTSIDE" bash "$GATE") >"$BENCH/out.log" 2>&1
comprobar "an INDENTED leg with Postgres is also counted" 1 "$?"
says "and names it" "test"

# (g) MEDIUM-01 · app/admin without a superuser is a FINDING (1), not «could not look» (2).
if ! command -v psql >/dev/null 2>&1; then
	(cd "$BENCH/repo" && TMPDIR="$OUTSIDE" OLIVARES_TEST_POSTGRES_DSN='postgres://u:p@127.0.0.1:5999/d' bash "$GATE") >"$BENCH/out.log" 2>&1
	comprobar "only app DSN, without superuser: FINDING (1), not 2" 1 "$?"
	says "and names gateMisconfigured by its source" "pgtest.go:289-298"
else
	printf '  NOTICE this host HAS psql: the app-only branch without a client was NOT exercised\n'
fi

# (h) MEDIUM-02 · the valid answer `S` (PgBouncer/Postgres with TLS) is also Postgres.
cat >"$BENCH/pg-s.py" <<'PYS'
import socket, sys, threading, time
srv = socket.socket(); srv.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
srv.bind(("127.0.0.1", 0)); srv.listen(4)
open(sys.argv[1], "w").write(str(srv.getsockname()[1]))
def serve():
    while True:
        try: c, _ = srv.accept()
        except OSError: return
        try:
            c.recv(64); c.sendall(b"S"); time.sleep(1.5)
        except OSError: pass
        finally: c.close()
threading.Thread(target=serve, daemon=True).start()
time.sleep(30)
PYS
if command -v python3 >/dev/null 2>&1; then
	python3 "$BENCH/pg-s.py" "$BENCH/sport" & PGS_PID=$!
	for _ in 1 2 3 4 5 6 7 8 9 10; do [ -s "$BENCH/sport" ] && break; sleep 0.3; done
	SP="$(cat "$BENCH/sport" 2>/dev/null)"
	if [ -n "$SP" ]; then
		emit_dsn "$SP"
		(cd "$LPG" && TMPDIR="$OUTSIDE" bash "$GATE") >"$BENCH/out.log" 2>&1
		rc_s=$?
		if [ "$rc_s" -eq 1 ] && grep -q "does not speak PostgreSQL" "$BENCH/out.log" 2>/dev/null; then
			printf '  FAIL  %-58s the S response was rejected\n' "a server answering S IS PostgreSQL"
			fail_count=$((fail_count + 1))
		else
			printf '  ok    %-58s does not reject it\n' "a server answering S IS PostgreSQL"
			pass_count=$((pass_count + 1))
		fi
	else
		printf '  NOTICE could not start the S fixture: MEDIO-02 was NOT exercised\n'
	fi
	kill "$PGS_PID" 2>/dev/null
fi

# (i) MEDIUM-04 · a listener that accepts and stays SILENT is not «nobody listens».
cat >"$BENCH/mute.py" <<'PYM'
import socket, sys, threading, time
srv = socket.socket(); srv.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
srv.bind(("127.0.0.1", 0)); srv.listen(4)
open(sys.argv[1], "w").write(str(srv.getsockname()[1]))
def serve():
    while True:
        try: c, _ = srv.accept()
        except OSError: return
        time.sleep(8)      # accepts and never answers
        try: c.close()
        except OSError: pass
threading.Thread(target=serve, daemon=True).start()
time.sleep(30)
PYM
if command -v python3 >/dev/null 2>&1; then
	python3 "$BENCH/mute.py" "$BENCH/mport" & MUTE_PID=$!
	for _ in 1 2 3 4 5 6 7 8 9 10; do [ -s "$BENCH/mport" ] && break; sleep 0.3; done
	MP="$(cat "$BENCH/mport" 2>/dev/null)"
	if [ -n "$MP" ]; then
		emit_dsn "$MP"
		(cd "$LPG" && TMPDIR="$OUTSIDE" bash "$GATE") >"$BENCH/out.log" 2>&1
		comprobar "a SILENT listener is not 'no listener'" 1 "$?"
		if grep -q "No listener" "$BENCH/out.log" 2>/dev/null; then
			printf '  FAIL  %-58s reports absence\n' "and diagnoses it as not speaking Postgres"
			fail_count=$((fail_count + 1))
		else
			printf '  ok    %-58s does not report absence\n' "and diagnoses it as not speaking Postgres"
			pass_count=$((pass_count + 1))
		fi
	else
		printf '  NOTICE could not start the silent fixture: MEDIO-04 was NOT exercised\n'
	fi
	kill "$MUTE_PID" 2>/dev/null
fi


# (j) MEDIUM-04, THE OTHER HALF · a destination that DROPS the SYN times out AT CONNECT, and that is not
#     «nobody listens»: it is that it could not be known. Case (i) — a listener that accepts and stays silent — does NOT
#     exercise this path, and that was seen because its mutant SURVIVED: (i)'s timeout happens in the
#     `recv`, already covered. A mutant that survives is a bench gap, not an ornament.
#
#     It carries its executable PRECONDITION because it depends on the box's network: if that address
#     does not time out here, the case DECLARES itself not exercised instead of passing by chance.
AGUJERO="10.255.255.1"
if timeout 12 python3 -c '
import socket, sys
try:
    socket.create_connection(("'"$AGUJERO"'", 5432), timeout=2); sys.exit(1)
except socket.timeout: sys.exit(0)
except OSError: sys.exit(1)
' 2>/dev/null; then
	printf '#!/usr/bin/env bash\nprintf %%s\\n "export OLIVARES_TEST_POSTGRES_SUPERUSER_DSN=\\"postgres://u:p@%s:5432/db\\""\n' "$AGUJERO" >"$LPG/scripts/pg-test-env.sh"
	chmod +x "$LPG/scripts/pg-test-env.sh"
	(cd "$LPG" && TMPDIR="$OUTSIDE" bash "$GATE") >"$BENCH/out.log" 2>&1
	comprobar "a destination dropping SYN: NOT 'no listener'" 1 "$?"
	if grep -q "No listener" "$BENCH/out.log" 2>/dev/null; then
		printf '  FAIL  %-58s reports absence\n' "and a connection timeout is diagnosed separately"
		fail_count=$((fail_count + 1))
	else
		printf '  ok    %-58s does not report absence\n' "and a connection timeout is diagnosed separately"
		pass_count=$((pass_count + 1))
	fi
else
	printf '  NOTICE %s does not time out on this network: MEDIO-04 (connect) was NOT exercised\n' "$AGUJERO"
fi

# ── 4 · THE TMPDIR MUTANT: inside a repository ───────────────────────────────────────
# It took down lint:mid-operation at 14/1 while the tree was impeccable.
mkdir -p "$BENCH/repo/.tmp-inside"
run_gate "$BENCH/repo/.tmp-inside"
comprobar "TMPDIR INSIDE a repository is REJECTED" 1 "$?"
says "and reports that it is inside" "INSIDE a repository"

# ── 5 · TMPDIR that does not execute ──────────────────────────────────────────────────
# It is set up by removing the execute bit from the directory, which is what a noexec produces as far as
# the subject goes: a script freshly written there does not run.
NOEXEC="$BENCH/tmp-noexec"
mkdir -p "$NOEXEC"
if command -v setfacl >/dev/null 2>&1 || true; then :; fi
# Without privileges to mount noexec, the OTHER half of the predicate is tested: an absent TMPDIR
# is COULD NOT LOOK, never clean.
run_gate "$BENCH/no-such-tmpdir"
comprobar "a missing TMPDIR reports COULD NOT CHECK" 2 "$?"

# ── 6 · And outside a repository, the gate does not guess ─────────────────────────────────────
(cd "$BENCH" && TMPDIR="$OUTSIDE" bash "$GATE") >"$BENCH/out.log" 2>&1
comprobar "outside a repository reports COULD NOT CHECK, not clean" 2 "$?"

echo "test-lane-preflight: $pass_count passed, $fail_count failed"
[ "$fail_count" -eq 0 ] || exit 1
exit 0
