#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Battery for `scripts/seed-estate-volume.py`.
#
# ⛔ THIS BATTERY IS ENTIRELY HERMETIC, AND THAT IS A DECISION, NOT A CONVENIENCE. The lesson this
#    lane has paid for SIX times today is that a ratchet behind an environment variable holds
#    nothing: in the gate, and on the machine of whoever reads the green, that half does not run. So the
#    engine is replaced by a DOUBLE that reproduces the three behaviors the script depends on:
#      · listing returns `items`,
#      · a POST creates a row,
#      · and three surfaces answer 409 on an already-used SUBJECT (measured against the real engine: `health`,
#        `killswitch` and `redteam` admit a single row per agent).
#    What a double CANNOT decide —that the real engine accepts these payloads— is already accredited
#    separately: `verify-seed-payloads.py` exercised them one by one (18 declared / 18 exercised).
set -u -o pipefail

_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "FATAL: cannot source $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
unset _olivares_git_env

if ! command -v python3 >/dev/null 2>&1; then
	printf 'test-seed-estate-volume: COULD NOT CHECK: python3 is unavailable\n' >&2
	exit 2
fi

ROOT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")/.." && pwd)"
SCRIPT="$ROOT_DIR/scripts/seed-estate-volume.py"
# export-closure: absent-by-design docs/launch/objetivos-sembrado.json — it is the catalog of
# seeding targets for the LAUNCH, and this curation removes `docs/launch` ENTIRELY
# (scripts/export-public.sh). Here it is DATA, not a call: in the published tree the path
# simply never matches, nothing runs it and therefore there is no call to guard. Declaring it
# hub-only would be the wrong class, and removing the script LEFT its two callers hanging and those ones THREE
# more — the cascade proved that what is absent is the data file, not the script.
TARGETS="$ROOT_DIR/docs/launch/objetivos-sembrado.json"
LIBDIR="$ROOT_DIR/scripts/lib"
T="$(mktemp -d)"
trap 'rm -rf "$T"' EXIT

ok=0
fail=0
pass_case() { printf 'ok   %s\n' "$1"; ok=$((ok + 1)); }
fail_case() { printf 'FAIL %s\n' "$1"; fail=$((fail + 1)); }
OUTPUT="$T/output.txt"
has_output() { command grep -qE "$1" "$OUTPUT"; }

# ── The double ────────────────────────────────────────────────────────────────────────────────
cat > "$T/double.py" <<'PY'
import http.server, json, os, subprocess, sys, threading, uuid

# `route -> unique-subject field`, as the real engine behaves (409 on a repeated subject).
# Without this the double would be more permissive than the engine and the battery would measure a fantasy.
UNIQUE = {"/v1/m/health/checks": "subject_ref",
         "/v1/m/governance/killswitch": "scope_ref",
         "/v1/m/redteam/targets": "agent_ref"}
# The demo dataset creates Billing before the volume seeder binds sources to it.
store = {"/v1/workspaces": [{"slug": "billing", "name": "Billing"}]}
# argv[3]: comma-separated list of "CODE:/route", to force server behaviors that the
# script has to know how to tell apart: a 500 on listing (blindness, never «zero rows») and a permanent
# 409 (the server rejects duplicates and the script cannot stay silent).
forced = {}
for pair in (sys.argv[3].split(",") if len(sys.argv) > 3 and sys.argv[3] else []):
    if ":" in pair:
        code, route = pair.split(":", 1)
        forced[route] = code
# The engine's edition refusal: `403L` refuses the listing, `403` the create.
EDITION_REFUSAL = json.dumps({"error": {"code": "edition_required", "edition": "engineer", "capability": "notify",
                                "message": "Alerting is part of Olivares AI Engineer."}}).encode()


# The engine's answer for a module that is not running on the node: `404M` on a listing.
MODULE_OFF = json.dumps({"error": {"code": "module_not_enabled",
                                   "message": "The module is not enabled on this node."}}).encode()


class H(http.server.BaseHTTPRequestHandler):
    def _route(self):
        return self.path.split("?")[0]

    def do_GET(self):
        r = self._route()
        if r == "/v1/server-info":
            # The edition is set by DOUBLE_EDITION; without it the double is Business, which serves all thirteen.
            body = json.dumps({"edition": os.environ.get("DOUBLE_EDITION", "enterprise")}).encode()
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers(); self.wfile.write(body); return
        if forced.get(r) == "500":
            self.send_response(500); self.end_headers(); self.wfile.write(b"boom"); return
        if forced.get(r) == "403L":
            self.send_response(403); self.end_headers(); self.wfile.write(EDITION_REFUSAL); return
        if forced.get(r) == "404M":
            self.send_response(404); self.end_headers(); self.wfile.write(MODULE_OFF); return
        body = json.dumps({"items": store.get(r, [])}).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers(); self.wfile.write(body)

    def do_POST(self):
        r = self._route()
        n = int(self.headers.get("Content-Length") or 0)
        try:
            row = json.loads(self.rfile.read(n).decode() or "{}")
        except Exception:
            self.send_response(400); self.end_headers(); self.wfile.write(b'{"error":"bad json"}'); return
        if forced.get(r) == "403":
            self.send_response(403); self.end_headers(); self.wfile.write(EDITION_REFUSAL); return
        if forced.get(r) == "409":
            self.send_response(409); self.end_headers()
            self.wfile.write(b'{"error":{"message":"forced duplicate"}}'); return
        # Like the engine, require workspace bindings to name an existing workspace slug.
        if r == "/v1/m/sourcescope/bindings" and row.get("scope_tree") == "workspace":
            slugs = {w.get("slug") for w in store.get("/v1/workspaces", [])}
            if row.get("scope_ref") not in slugs:
                msg = json.dumps({"error": {"code": "module_error", "message": "no workspace with slug " + str(row.get("scope_ref"))}})
                self.send_response(400); self.end_headers(); self.wfile.write(msg.encode()); return
        field = UNIQUE.get(r)
        if field and any(f.get(field) == row.get(field) for f in store.get(r, [])):
            self.send_response(409); self.end_headers()
            self.wfile.write(b'{"error":{"message":"a row for this subject already exists"}}'); return
        row["id"] = str(uuid.uuid4())
        store.setdefault(r, []).append(row)
        self.send_response(201); self.end_headers(); self.wfile.write(json.dumps(row).encode())

    def log_message(self, *a):
        pass


srv = http.server.HTTPServer(("127.0.0.1", 0), H)
threading.Thread(target=srv.serve_forever, daemon=True).start()
base = f"http://127.0.0.1:{srv.server_port}"
# How many times the script is run against the SAME double. Two runs is how
# idempotence is measured: the store persists between them, just like an engine.
runs = int(sys.argv[4]) if len(sys.argv) > 4 and sys.argv[4] else 1
rc = 0
for v in range(runs):
    print(f"===== run {v + 1} of {runs} =====")
    p = subprocess.run([sys.executable, sys.argv[1], base, "tok", "ten", "--objetivos", sys.argv[2]],
                       capture_output=True, text=True)
    rc = p.returncode
    sys.stdout.write(p.stdout); sys.stderr.write(p.stderr)
srv.shutdown()
sys.exit(rc)
PY
run_double() { python3 "$T/double.py" "$1" "$2" "${3:-}" "${4:-}" >"$OUTPUT" 2>&1; printf '%s' "$?"; }

# ── 1 · CLEAN PATH against the double: every surface reaches its target ──────────────────────
r="$(run_double "$SCRIPT" "$TARGETS")"
if [ "$r" = "0" ] && has_output 'all declared surfaces meet their targets'; then
	pass_case "against the test double, all 13 declared surfaces meet their targets (rc 0)"
elif [ "$r" = "0" ]; then
	fail_case "exited 0 without a verdict line: a silent zero does not establish what was measured"
else
	fail_case "the clean path exited $r (see $OUTPUT)"
fi

# ── 2 · IDEMPOTENCE: the second run creates ZERO ──────────────────────────────────────────────
# ⛔ It does not check «that it does not fail»: it checks THE NUMBER. A seeder that creates again would be
#    green in rc and would be accumulating one row per capture, which is the defect that was
#    already measured in `seed-demo-work.py` (+51 decisions and +5 work items PER RUN).
r="$(run_double "$SCRIPT" "$TARGETS" "" 2)"
if [ "$r" = "0" ] && [ "$(command grep -c '^  0 rows created in this run' "$OUTPUT")" = "1" ]; then
	pass_case "the second run against the same store creates ZERO rows (measured idempotence)"
else
	fail_case "the second run did not create zero: $(command grep -c 'rows created' "$OUTPUT") creation lines (rc $r)"
fi

# ── 3 · A SURFACE BELOW TARGET => rc 1 naming IT and its target ────────────────────────────
# The target is raised to a number the double cannot reach (more agents than there are
# free for a unique subject), which is exactly how a real surface falls short.
python3 - "$TARGETS" "$T/impossible.json" <<'PY'
import json, sys
d = json.load(open(sys.argv[1]))
for s in d["superficies"]:
    if s["id"] == "killswitch":
        s["objetivo"] = 99
json.dump(d, open(sys.argv[2], "w"))
PY
r="$(run_double "$SCRIPT" "$T/impossible.json")"
if [ "$r" = "1" ] && has_output 'killswitch. remains at [0-9]+ of 99' && has_output 'UNIQUE subject'; then
	pass_case "a surface below target exits 1 and names the surface, target, and reason it could not increase"
elif [ "$r" = "1" ]; then
	fail_case "exited 1 without naming the surface and target: the failure gives no place to inspect"
else
	fail_case "a surface below target should exit 1; got $r"
fi

# ── 4 · DECLARED WITHOUT A GENERATOR => rc 2 (fail-closed, direction 1) ────────────────────────
python3 - "$TARGETS" "$T/extra.json" <<'PY'
import json, sys
d = json.load(open(sys.argv[1]))
d["superficies"].append({"id": "invented-surface", "objetivo": 3,
                         "listar": "/v1/m/nothing", "bajo": "items"})
json.dump(d, open(sys.argv[2], "w"))
PY
r="$(run_double "$SCRIPT" "$T/extra.json")"
if [ "$r" = "2" ] && has_output 'NO generator' && has_output 'invented-surface'; then
	pass_case "a declared surface without a generator exits 2 and names it"
else
	fail_case "a declared surface without a generator should exit 2 and name it; got $r"
fi

# ── 5 · GENERATOR WITHOUT A DECLARATION => rc 2 (fail-closed, direction 2) ──────────────────────
# ⛔ IT IS THE DIRECTION THAT A MUTANT BREAKS WITHOUT ANYONE NOTICING. A generator with no row in the JSON
#    would seed rows with NO target and NOT appearing in the allocation: invisible work that nobody can
#    audit, and the script would exit green.
python3 - "$TARGETS" "$T/missing_items.json" <<'PY'
import json, sys
d = json.load(open(sys.argv[1]))
d["superficies"] = [s for s in d["superficies"] if s["id"] != "knowledge"]
json.dump(d, open(sys.argv[2], "w"))
PY
r="$(run_double "$SCRIPT" "$T/missing_items.json")"
if [ "$r" = "2" ] && has_output 'NOT declared' && has_output 'knowledge'; then
	pass_case "an undeclared generator exits 2 and names it instead of seeding outside the allocation"
else
	fail_case "an undeclared generator should exit 2 and name it; got $r"
fi

# ── 6 · NO TARGETS FILE => 2, and a BROKEN JSON => 2 ───────────────────────────────────────
python3 "$SCRIPT" http://127.0.0.1:1 t t --objetivos "$T/does-not-exist.json" >"$OUTPUT" 2>&1
r=$?
if [ "$r" = "2" ] && has_output 'COULD NOT LOOK' && has_output 'cannot find target file'; then
	pass_case "a missing target file exits 2 and identifies the missing file"
else
	fail_case "a missing target file should exit 2; got $r"
fi
printf '{ this is not json\n' >"$T/broken.json"
python3 "$SCRIPT" http://127.0.0.1:1 t t --objetivos "$T/broken.json" >"$OUTPUT" 2>&1
r=$?
if [ "$r" = "2" ] && has_output 'is not valid JSON'; then
	pass_case "an unreadable target file exits 2 instead of passing with no surfaces"
else
	fail_case "unreadable targets should exit 2; got $r"
fi

# ── 7 · A LIST THAT CANNOT BE READ IS NOT AN EMPTY LIST ────────────────────────────────────────
# ⛔ IT IS RULE 5, AND IT IS THE MOST EXPENSIVE DEFECT IN THIS HOUSE. If a surface's GET answers 500 and the
#    script counted it as «0 rows», it would seed the entire target on top of whatever was already there.
r="$(run_double "$SCRIPT" "$TARGETS" "500:/v1/m/knowledge/kbs")"
if [ "$r" = "2" ] && has_output 'COULD NOT LOOK' && has_output 'knowledge'; then
	pass_case "a list returning 500 exits 2 and names the surface instead of assuming zero rows"
else
	fail_case "a 500 while listing should exit 2 and name the surface; got $r"
fi

# ── 8 · A PERMANENT 409 CANNOT STAY SILENT ─────────────────────────────────────────────────
# ⛔ THIS CASE COMES FROM A REAL RUN, not from imagination: `redteam` stayed at 1 of 6
#    creating ZERO rows and without A SINGLE LINE saying why, because the loop treated the 409
#    as «it was already there» and kept spinning. A repeated 409 is not success: it is an exhausted subject.
r="$(run_double "$SCRIPT" "$TARGETS" "409:/v1/m/notify/routes")"
if [ "$r" = "1" ] && has_output 'HTTP 409 conflicts' && has_output 'alerting'; then
	pass_case "a persistent 409 exits 1, counts the conflicts, and names the surface"
elif [ "$r" = "1" ]; then
	fail_case "exited 1 without reporting the 409 conflicts: silently below target"
else
	fail_case "a persistent 409 should exit 1; got $r"
fi

# ── 9 · THE SECRETS GUARD ABORTS BEFORE SENDING ─────────────────────────────────────────────
# A generator that emits a VALUE instead of a locator has to die with 2 and NAME the
# format that stopped it. The generator is mutated, which is where a real oversight would enter.
mS="$T/mS.py"
python3 - "$SCRIPT" "$mS" <<'PY'
import sys
src = open(sys.argv[1]).read()
old = '''            "secret_refs": [{"name": f"MCP_TOKEN_{i}", "ref_kind": "env",
                             "ref": f"MCP_TOKEN_{i}", "hint": "provisioned by the platform"}],'''
new = '''            "secret_refs": [{"name": f"MCP_TOKEN_{i}", "ref_kind": "env",
                             "ref": f"MCP_TOKEN_{i}", "hint": "provisioned by the platform"}],
            "token": "ghp_0123456789abcdefghijklmnopqrstuvwxyz",  # MUTANT: a VALUE, not a locator'''
mut = src.replace(old, new, 1)
assert mut != src, "the secret mutant was not applied"
open(sys.argv[2], "w").write(mut)
PY
r="$(run_double "$mS" "$TARGETS")"
if [ "$r" = "2" ] && has_output 'secret guard' && has_output 'github-token|contains a VALUE'; then
	pass_case "a generator emitting a secret VALUE aborts with 2 and names the blocked format"
else
	fail_case "the secret guard did not stop the mutant (rc $r): a value would be transmitted"
fi

# ── 10-14 · THE MUTANTS, one per dimension, each with its apply-assert ─────────────────────
# ⛔ EACH MUTANT ACCREDITS THE LEG IT NAMES, and that is why it is required to die BY THE MESSAGE of its
#    case and not only by the rc. A mutant that dies in the previous leg leaves its own uncovered and
#    the battery comes out green: that lesson has been paid for six times.
# ⛔ A MUTANT VERDICT IS NOT ISSUED IF THE MUTANT WAS NOT BUILT. The battery
#    printed «FAIL m1 was not applied» and then counted «ok the mutant DIES» over a
#    nonexistent file: two contradictory lines and one of them green. `require_mutant` cuts
#    that sequence — if there is no artifact, the case is RED and there is no verdict to read.
mutate() { # $1 = target file, $2 = old, $3 = new
	mutate_from "$SCRIPT" "$@"
}
require_mutant() { # $1 = mutant file, $2 = name for the message; rc 0 if it is built
	if [ -s "$1" ] && ! cmp -s "$SCRIPT" "$1"; then
		return 0
	fi
	fail_case "could not build mutant $2: its anchor is absent from the subject; no artifact means no verdict"
	return 1
}
mutate_from() { # $1 = source, $2 = target, $3 = old, $4 = new
	python3 - "$1" "$2" "$3" "$4" <<'PY'
import sys
src = open(sys.argv[1]).read()
mut = src.replace(sys.argv[3], sys.argv[4], 1)
assert mut != src, f"mutant was not applied: cannot find {sys.argv[3][:60]!r}"
open(sys.argv[2], "w").write(mut)
PY
}

mutate "$T/m1.py" '    missing_inputs = max(0, objetivo - antes)' '    missing_inputs = objetivo  # MUTANT: seeds the entire target every time'
if require_mutant "$T/m1.py" m1; then
r="$(run_double "$T/m1.py" "$TARGETS" "" 2)"
if [ "$(command grep -c '^  0 rows created in this run' "$OUTPUT")" = "0" ]; then
	pass_case "the mutant that seeds the entire target on every run is KILLED by case 2 (idempotence)"
else
	fail_case "the idempotence mutant SURVIVED: case 2 provides no coverage"
fi
fi

mutate "$T/m2.py" '    missing_declarations = sorted(set(GENERADORES) - set(decl))' '    missing_declarations = []  # MUTANT: the second direction is not checked'
if require_mutant "$T/m2.py" m2; then
r="$(run_double "$T/m2.py" "$T/missing_items.json")"
# ⛔ THE DIAGNOSTIC IS REQUIRED, NOT JUST ANY rc (A-04). This check used to say `rc != 2 ||
#    message absent`, an OR that passed as soon as the rc changed — and without the guard the script died
#    in `KeyError` with rc 1, so the battery accredited a CRASH as if it were the detection.
#    Now the script silently skips what is undeclared, which is the real defect, and here we demand
#    to see it: no message, no rc 2, and `knowledge` OUT of the allocation because nobody seeded it.
# ⛔ ORDER DECIDES, AND HERE IT WAS BACKWARDS. The `Traceback` guard existed —the comment
#    above says it was added precisely for that— but it was in the `elif`, BEHIND a condition that a
#    blow-up satisfies: with no message and no rc 2, the `pass_case` fired first and the guard was
#    NEVER reached for the case that motivated it. A written, correct and unreachable control.
#    Measured: replacing this mutant with one that blows up with `NameError`, the battery came out 34/0
#    counting the crash as a kill. The blow-up check ALWAYS goes first.
if has_output 'Traceback'; then
	fail_case "the mutant died from an EXCEPTION instead of the defect: this proves a crash, not the guard"
elif [ "$r" != "2" ] && ! has_output 'NOT declared' && ! has_output '^  knowledge '; then
	pass_case "without the guard, knowledge is silently seeded outside the allocation (rc $r): case 5 detects it"
else
	fail_case "the second-direction mutant did not produce the expected defect (rc $r): see $OUTPUT"
fi
fi

mutate "$T/m3.py" '    missing_generators = sorted(set(decl) - set(GENERADORES))' '    missing_generators = []  # MUTANT: the first direction is not checked'
if require_mutant "$T/m3.py" m3; then
r="$(run_double "$T/m3.py" "$T/extra.json")"
if [ "$r" != "2" ] || ! has_output 'NO generator'; then
	pass_case "the mutant that ignores declared surfaces without generators is KILLED by case 4 (rc $r)"
else
	fail_case "the first-direction mutant SURVIVED: case 4 does not verify that direction"
fi
fi

mutate "$T/m4.py" '                    conflictos += 1' '                    pass  # MUTANT: the 409 is swallowed without counting it'
if require_mutant "$T/m4.py" m4; then
r="$(run_double "$T/m4.py" "$TARGETS" "409:/v1/m/notify/routes")"
# ⛔ THIS CASE IS ACCREDITED BY ABSENCE —it looks for the mutant to STOP saying «409 conflicts»— and that
#    form has the class from birth: a mutant that blows up does not say it either. Measured the same as
#    the one above: with a mutant that blows up, `pass_case` came out. The guard goes first.
if has_output 'Traceback'; then
	fail_case "the 409 mutant died from an EXCEPTION instead of the defect: this proves a crash"
elif ! has_output 'HTTP 409 conflicts'; then
	pass_case "the mutant that hides 409 conflicts is KILLED by case 8: the failure stops reporting its cause"
else
	fail_case "the 409 mutant SURVIVED: case 8 does not protect the diagnostic"
fi
fi

mutate "$T/m5.py" '            return None, f"GET {ruta} -> {st} {redacta(cuerpo)[:120]}"' '            return [], None  # MUTANT: being unable to read counts as an empty list'
if require_mutant "$T/m5.py" m5; then
r="$(run_double "$T/m5.py" "$TARGETS" "500:/v1/m/knowledge/kbs")"
if [ "$r" != "2" ]; then
	pass_case "the mutant that treats an unreadable list as empty is KILLED by case 7 (rc $r, no longer 2)"
else
	fail_case "the unreadable-list mutant SURVIVED: case 7 does not distinguish 2 from 0"
fi
fi

# ── 15-16 · THE TWO DIMENSIONS I WAS LEFT WITHOUT A MUTANT FOR ─────────────────────────────────
# ⛔ THIS COMES FROM A SELF-READING, not from a reader, and it is the first time today that I do it before
#    publishing instead of after the NO. Going over the eight dimensions of the script, TWO had
#    a case and no mutant: the rc 1 message —which is the headline condition of this deliverable,
#    «name the surface and its target»— and the diagnostic for the missing targets file. A
#    case without a mutant measures that it passes TODAY, not that it will keep passing tomorrow.
mutate "$T/m6.py" '        return salir(RC_POR_DEBAJO, "; ".join(f"`{s}` remains at {d} of {o}" for s, d, o in debajo))' '        return salir(RC_POR_DEBAJO, "some surface fell short")  # MUTANT: no names'
if require_mutant "$T/m6.py" m6; then
r="$(run_double "$T/m6.py" "$T/impossible.json")"
if [ "$r" = "1" ] && ! has_output 'killswitch. remains at [0-9]+ of 99'; then
	pass_case "the mutant that removes names from the rc 1 diagnostic is KILLED by case 3"
else
	fail_case "the rc 1 diagnostic mutant SURVIVED (rc $r): the header condition is unverified"
fi
fi

mutate "$T/m7.py" '        return None, None, f"cannot find target file `{ruta}`"' '        return None, None, "error"  # MUTANT: diagnostic no longer names the missing target'
if require_mutant "$T/m7.py" m7; then
python3 "$T/m7.py" http://127.0.0.1:1 t t --objetivos "$T/does-not-exist.json" >"$OUTPUT" 2>&1
r=$?
if [ "$r" = "2" ] && ! has_output 'cannot find target file'; then
	pass_case "the mutant that removes the missing-file diagnostic is KILLED by case 6"
else
	fail_case "the target diagnostic mutant SURVIVED (rc $r)"
fi
fi

# ── 17-18 · THE MARKER MODE, which is a defect I found myself by rereading ─────────────────
# ⛔ THE DEFECT WAS THIS: the loop asked `if marca in usadas` with `usadas` built by
#    EXACT EQUALITY on the declared field, and that was DEAD on 2 of 13 surfaces
#    (`console-bindings` stores `mcp.github#<marca>`, `killswitch` stores an agent ID). Now
#    each surface DECLARES its mode and a structural guard checks it before seeding.
#
#    And the part that teaches the most: it got past me the first time because my probe asked whether the marker
#    was CONTAINED and the script asks whether it is EQUAL. Two predicates, one false green.
mutate "$T/m8.py" '    return {"name": marca, "destination": "siem", "min_severity": SEVERIDADES[i % 3]}' '    return {"name": "fixed-" + str(i), "destination": "siem", "min_severity": SEVERIDADES[i % 3]}  # MUTANT: the marker no longer goes into the field'
if require_mutant "$T/m8.py" m8; then
r="$(run_double "$T/m8.py" "$TARGETS")"
if [ "$r" = "2" ] && has_output 'marker mode' && has_output 'alerting'; then
	pass_case "a generator missing its field marker exits 2 and names the surface"
elif [ "$r" = "2" ]; then
	fail_case "exited 2 without naming the surface or mode: the guard does not identify the broken one"
else
	fail_case "an inconsistent generator should exit 2; got $r: the idempotence check would be ineffective"
fi
fi

# ⛔ AND THIS MUTANT WAS WRITTEN WRONG AND I CORRECT IT HERE, because the error is instructive: the
#    first version removed the guard from the HEALTHY script and checked that it exited 0. That proves
#    nothing — the healthy script exits 0 with or without the guard. A mutant only accredits the leg it
#    NAMES if it is applied to the case that leg has to catch: here, the broken generator of
#    m8. Without the guard, that defect goes unnoticed and the run NO LONGER exits 2.
mutate_from "$T/m8.py" "$T/m9.py" '    malas = comprueba_marcadores()' '    malas = []  # MUTANT: the structural guard no longer runs'
# ⛔ JUDGE m9, WHICH IS THE ONE THAT RUNS. It said `require_mutant "$T/m8.py" m8` and then ran
#    `m9.py`: if m9 was not built, the judgment gave the go-ahead by looking at ANOTHER artifact and the
#    `run_double` fell on a nonexistent file. The same class this battery cures in case 17,
#    reappearing two cases further down, which is why there is now one case per artifact.
if require_mutant "$T/m9.py" m9; then
r="$(run_double "$T/m9.py" "$TARGETS")"
if [ "$r" != "2" ]; then
	pass_case "without the guard, the broken m8 generator goes unnoticed (rc $r): the guard detects it"
else
	fail_case "the guard mutant SURVIVED: case 17 may be exiting 2 for a different reason"
fi
fi

# ── 19-20 · THE TOKEN LEAVES BY NO OUTPUT, AND ITS MUTANT ─────────────────────────────────
# ⛔ IT COVERS A DEFECT ON `fc3394154`: `_pide` returned the RAW HTTP body
#    and `salir` printed it, so a receiver that reflects the `Authorization` header leaked the
#    token. There was no output redaction: zero.
#
#    The witness uses a token that DOES NOT look like any known secret, on purpose: the point of the
#    sibling finding in the adoption was that a fallback by SHAPE gives a false green. What covers it here
#    is that the script DECLARES its own token as sensitive, which is the only thing that works
#    when the text that repeats it is written by someone else.
reflects_auth() { # $1 = subject script; rc 0 = covered
	SUBJECT="$1" python3 - <<'PY2'
import contextlib, http.server, importlib.util, io, os, sys, threading
TOKEN = "Tk-arbitrario-sin-forma-conocida-2026"
spec = importlib.util.spec_from_file_location("m", os.environ["SUBJECT"])
m = importlib.util.module_from_spec(spec); sys.modules["m"] = m; spec.loader.exec_module(m)


class H(http.server.BaseHTTPRequestHandler):
    def _eco(self):
        # ⛔ THE BARE TOKEN IS REFLECTED, without the `Bearer` prefix, AND THAT IS THE CASE. With the prefix
        #    the library's generic regex covers it and the mutant below SURVIVES — I measured it. A
        #    server that answers «bad token: <value>» is realistic and it is only covered by the script
        #    DECLARING its own token: it is the half this case has to accredit.
        a = self.headers.get("Authorization", "").replace("Bearer ", "")
        self.send_response(400); self.end_headers()
        self.wfile.write(f"rejected: bad token {a}".encode())
    do_GET = _eco
    do_POST = _eco

    def log_message(self, *a):
        pass


srv = http.server.HTTPServer(("127.0.0.1", 0), H)
threading.Thread(target=srv.serve_forever, daemon=True).start()
err, out = io.StringIO(), io.StringIO()
try:
    with contextlib.redirect_stderr(err), contextlib.redirect_stdout(out):
        try:
            m.main(["x", f"http://127.0.0.1:{srv.server_port}", TOKEN, "ten"])
        except SystemExit:
            pass
finally:
    srv.shutdown()
sys.exit(1 if TOKEN in err.getvalue() + out.getvalue() else 0)
PY2
}

if reflects_auth "$SCRIPT"; then
	pass_case "a receiver that reflects the Authorization header cannot expose the token"
else
	fail_case "the token is exposed when the receiver reflects it: boundary redaction is absent"
fi

mutate "$T/m10.py" '        redacta.recuerda(token, tenant)' '        pass  # MUTANT: the token is no longer declared sensitive'
if require_mutant "$T/m10.py" m10; then
if ! reflects_auth "$T/m10.py"; then
	pass_case "the mutant that stops declaring the token LEAKS: case 19 detects it"
else
	fail_case "not declaring the token causes no leak: case 19 does not exercise its stated condition"
fi
fi

# ── 21-22 · A MALFORMED URL CANNOT LEAK THROUGH THE TRACEBACK ────────────────────────────────
# ⛔ IT IS the SAME class the adoption paid for in its v6: `di()` and `salir()` redact
#    what passes through them, and an UNCAUGHT exception goes through neither — it comes out through the
#    traceback the interpreter prints, with the URL and its credential inside. The most
#    careful redaction in the world does not cover what leaves by a path that does not cross it.
#
#    Two halves: the `Request` is built INSIDE the `try`, and `main` installs an `excepthook` that
#    redacts. NEW process in both cases, because the secret must not be known beforehand.
SEC_URL="Zp4-arbitrary-cred-2026"
malformed_url() { # $1 = subject script; rc 0 = no leak
	local out rc
	out="$(python3 "$1" "://user:$SEC_URL@host" tok ten --solo-medir 2>&1)"
	rc=$?
	# ⛔ NO PIPE: under `pipefail`, `producer | grep -q` returns 141 when the grep MATCHES
	#    early and exits —SIGPIPE to the producer—, so the condition is inverted exactly when it should
	#    have fired. `lint:sigpipe-booleans` counts it as debt and that leg kills the hook.
	command grep -qF "$SEC_URL" <<<"$out" && return 1
	[ "$rc" != "0" ] || return 1
	return 0
}

if malformed_url "$SCRIPT"; then
	pass_case "a malformed URL with an arbitrary credential does not leak through traceback and exits nonzero"
else
	fail_case "the credential escapes through an uncaught exception, or an unreadable URL exits 0"
fi

# ⛔ THE MUTANT REMOVES BOTH HALVES, AND THAT IS NOT LAZINESS: IT IS WHAT WAS MEASURED. I tried to kill each
#    one separately and NEITHER dies, because each one covers the case on its own —with the `Request` inside
#    the `try`, the `ValueError` is caught and comes out through `salir()`; with the `excepthook`, the traceback
#    comes out already redacted (`unknown url type: '://<hidden>@host/…'`)—. They are true defense in depth,
#    not a duplicate: the first covers THIS path, the second covers any future path that nobody catches.
#    Requiring each one to die separately would be manufacturing coverage;
#    requiring the PAIR to die is what can really be asserted.
#
#    (And there was a worse mutant before: it removed ONLY the `Request` line and left the `try:` without a
#    body, so it died with `IndentationError` — by syntax, not by the defect. Hence the
#    `compile()`: a mutant that does not compile accredits nothing.)
python3 - "$SCRIPT" "$T/m11.py" <<'PY2'
import sys
src = open(sys.argv[1]).read()
old_try = """        try:
            pet = urllib.request.Request(self.base + ruta, data=datos, method=metodo)
            pet.add_header("Authorization", "Bearer " + self.token)
            pet.add_header("X-Olivares-Tenant", self.tenant)
            if datos is not None:
                pet.add_header("Content-Type", "application/json")
"""
new_try = """        pet = urllib.request.Request(self.base + ruta, data=datos, method=metodo)
        pet.add_header("Authorization", "Bearer " + self.token)
        pet.add_header("X-Olivares-Tenant", self.tenant)
        if datos is not None:
            pet.add_header("Content-Type", "application/json")
        try:
"""
mut = src.replace(old_try, new_try, 1)
assert mut != src, "the mutant did not move Request"
old_hook = '    instala_excepthook(redacta, "seed-estate-volume")'
mut2 = mut.replace(old_hook, "    pass  # MUTANT: no boundary for uncaught exceptions", 1)
assert mut2 != mut, "the mutant did not remove the excepthook"
compile(mut2, "m11", "exec")  # a mutant that does not compile accredits nothing
open(sys.argv[2], "w").write(mut2)
PY2
if ! malformed_url "$T/m11.py"; then
	pass_case "the mutant that removes BOTH protections LEAKS through traceback: case 21 detects the pair"
else
	fail_case "removing both protections causes no leak: case 21 does not exercise its stated condition"
fi

# ── O · THE FIGURE TRAVELS INSIDE THE CITATION, AND THE DIFFERENCE IS DECLARED ───────────────
# ⛔ FOURTH ROUND OF THIS PROVENANCE, and the previous one failed for a reason this project had
#    already written down: the gate counted ANCHORS, not FIGURES. The v5 demanded that the citation exist exactly once
#    — but the citation binds the PHRASE, not the VALUE: mutating `alerting.objetivo` from 6 to 7 kept
#    the citation and the battery stayed 27/0. «Presence is not value», and I apply it to my own gate.
#
#    Now THREE things are checked, and the middle one is the one that was missing:
#      1. the `cita` appears EXACTLY once in the plan blob;
#      2. the declared `cifra_del_plan` is INSIDE that citation — so the number is part of what
#         is verified against the source, not a marginal annotation;
#      3. if `objetivo` differs from `cifra_del_plan`, there is a WRITTEN `razon_si_difiere`. Choosing in
#         silence is what made the provenance false three times.
require_data_mutant() { # $1 = mutated file, $2 = name; rc 0 if it exists and is not empty
	# ⛔ THIS FUNCTION LIVED IN THE SECTION THIS ONE REPLACED AND WAS LOST WITH IT. The effect was
	#    silent and of the class this battery exists to cut: `command not found` on stderr,
	#    the two mutants WITHOUT a judgment, and the battery announcing «26 pass, 0 fail». A case that does not
	#    get to run is not a case that passes. It is redefined here, next to its user.
	[ -s "$1" ] && return 0
	fail_case "could not build data mutant $2: no artifact means no verdict"
	return 1
}
judge_targets() { # $1 = targets file; prints «id<TAB>verdict» per surface
	OBJ="$1" PLANTXT="$T/plan.txt" python3 -c '
import json, os
plan = open(os.environ["PLANTXT"], encoding="utf8").read()
for s in json.load(open(os.environ["OBJ"], encoding="utf8"))["superficies"]:
    citation, figure, reason = s.get("cita"), s.get("cifra_del_plan"), (s.get("razon_si_difiere") or "").strip()
    obj = s.get("objetivo")
    if not citation:
        # ⛔ WITHOUT A CITATION, THE REASON IS THE ONLY ANCHOR — and it has to NAME the number it covers. The
        #    previous judge accepted these four just for having a reason, so `knowledge 6->7`
        #    left the battery green: the reason kept saying «the 6 is mine» while the target was
        #    7, and nobody compared the two. It was uncovered by the per-surface mutant, which is exactly what it
        #    was added for.
        if not reason:
            print("%s\tNO-CITATION-NOR-REASON" % s["id"])
        elif str(obj) not in reason:
            print("%s\tREASON-DOES-NOT-NAME-VALUE(%s)" % (s["id"], obj))
        else:
            print("%s\tNO-CITATION-WITH-REASON" % s["id"])
        continue
    n = plan.count(citation)
    if n != 1:
        print("%s	CITATION-%dx" % (s["id"], n)); continue
    if not figure or str(figure) not in citation:
        print("%s\tFIGURE-OUTSIDE-CITATION" % s["id"]); continue
    if str(obj) != str(figure):
        if not reason:
            print("%s\tDIFFERS-WITHOUT-REASON(%s vs %s)" % (s["id"], obj, figure)); continue
        # The reason has to NAME the number it covers. Without this, the judge accepts any
        # non-empty text: changing 12 to 13 kept a reason written for the 12 and the battery
        # stayed green — that is, it went back to counting ANCHORS and not values, which is the defect that v6
        # said it closed. With this, moving the figure INVALIDATES its reason by itself.
        if str(obj) not in reason:
            print("%s\tREASON-DOES-NOT-NAME-VALUE(%s)" % (s["id"], obj)); continue
    print("%s\tok" % s["id"])
'
}
BLOB="$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["plan_blob"])' "$TARGETS" 2>/dev/null || true)"
# A readable local object is not enough: full clones only carry reachable history.
if [ -n "$BLOB" ] && git -C "$ROOT_DIR" merge-base --is-ancestor "${BLOB%%:*}" HEAD 2>/dev/null; then
	pass_case "the plan source is reachable from HEAD and survives a fresh full clone"
else
	fail_case "the plan source is not reachable from HEAD ($BLOB)"
fi
if [ -z "$BLOB" ]; then
	fail_case "COULD NOT CHECK: the target file declares no plan_blob"
elif ! git -C "$ROOT_DIR" show "$BLOB" 2>/dev/null \
     | python3 -c 'import sys;print(sys.stdin.read().replace(chr(92)+chr(110),chr(10)))' >"$T/plan.txt" \
     || [ ! -s "$T/plan.txt" ]; then
	fail_case "COULD NOT CHECK: cannot read the plan blob ($BLOB); no source means no verdict"
else
	judge_targets "$TARGETS" >"$T/verdict.txt" 2>"$T/verdict.err" || true
	if [ ! -s "$T/verdict.txt" ]; then
		fail_case "COULD NOT CHECK: the target check returned no output (see $T/verdict.err)"
	else
		total=$(wc -l <"$T/verdict.txt")
		command awk -F'\t' '$2 != "ok" && $2 != "NO-CITATION-WITH-REASON"' "$T/verdict.txt" >"$T/verdict-bad.txt" || true
		if [ ! -s "$T/verdict-bad.txt" ]; then
			pass_case "all $total surfaces cite a unique literal containing its number and declare every discrepancy"
		else
			fail_case "surfaces with unsupported provenance: $(command awk -F'\t' '{printf "%s=%s ", $1, $2}' "$T/verdict-bad.txt")"
		fi
	fi
fi

# ⛔ FIGURE MUTANT, which is the one v5 did not have. The VALUE of a target is changed without touching its
#    citation: the old gate stayed green because the citation still existed. This one has to turn red.
# ⛔ ONE MUTANT PER TARGET, not just for `alerting`. With a single one, the case said
#    «the citation is no longer enough» and that was false for the others: `agents 12->13` and `knowledge 6->7` left the
#    battery green, because the judge accepted an OLD reason merely for not being empty.
#    A mutant on one row does not accredit the thirteen.
bad_figures=""
for SURFACE in $(python3 -c '
import json, sys
for s in json.load(open(sys.argv[1], encoding="utf8"))["superficies"]:
    print(s["id"])
' "$TARGETS"); do
	python3 - "$TARGETS" "$T/figure-$SURFACE.json" "$SURFACE" <<'PYC'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf8"))
for s in d["superficies"]:
    if s["id"] == sys.argv[3]:
        s["objetivo"] = int(s["objetivo"]) + 1
        break
else:
    sys.exit(1)
json.dump(d, open(sys.argv[2], "w", encoding="utf8"), ensure_ascii=False, indent=2)
PYC
	if [ ! -s "$T/figure-$SURFACE.json" ]; then
		bad_figures="$bad_figures $SURFACE(not-built)"
		continue
	fi
	judge_targets "$T/figure-$SURFACE.json" >"$T/j-$SURFACE.txt" 2>&1 || true
	command awk -F'\t' -v s="$SURFACE" '$1 == s && $2 != "ok" && $2 != "NO-CITATION-WITH-REASON"' "$T/j-$SURFACE.txt" \
		>"$T/j-$SURFACE-malas.txt" || true
	[ -s "$T/j-$SURFACE-malas.txt" ] || bad_figures="$bad_figures $SURFACE"
done
if [ -z "$bad_figures" ]; then
	pass_case "increasing any surface target by 1 fails its row: the check verifies the VALUE"
else
	fail_case "surface targets that can change undetected:$bad_figures"
fi

# And the accent mutant goes on: a broken citation has to keep being caught.
python3 - "$TARGETS" "$T/targets-without-accent.json" <<'PYT'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf8"))
touched = 0
for s in d["superficies"]:
    if s.get("cita") and "\u00e1" in s["cita"]:
        s["cita"] = s["cita"].replace("\u00e1", "a"); touched += 1
assert touched, "the accent mutant was not applied: no citation contains an accented character"
json.dump(d, open(sys.argv[2], "w", encoding="utf8"), ensure_ascii=False, indent=2)
PYT
if require_data_mutant "$T/targets-without-accent.json" "targets without accent"; then
	judge_targets "$T/targets-without-accent.json" >"$T/verdict-accent.txt" 2>&1 || true
	if command grep -q 'CITATION-0x' "$T/verdict-accent.txt"; then
		pass_case "removing a citation accent breaks the match: case O distinguishes valid and invalid citations"
	else
		fail_case "the accent mutant SURVIVED: case O does not distinguish valid and invalid citations"
	fi
fi

# ── P · THE REDACTION INSIDE THE EXCEPTHOOK, ISOLATED FROM ITS INSTALLATION ────────────────
# ⛔ CASE 21 REMOVES BOTH HALVES AT ONCE, and that is why it accredits the PAIR and not the redaction. An
#    installed hook that prints the traceback WITHOUT redacting leaks exactly the same, and this battery
#    counted it green: the half that really covers the secret had no mutant of its own. This one does,
#    and it mutates the LIBRARY, not the script — which is where the redaction lives since it was shared.
mutate_from "$SCRIPT" "$T/m12.py" \
	'        try:
            pet = urllib.request.Request(self.base + ruta, data=datos, method=metodo)' \
	'        pet = urllib.request.Request(self.base + ruta, data=datos, method=metodo)
        try:'
mkdir -p "$T/lib12"
mutate_from "$LIBDIR/redaccion.py" "$T/lib12/redaccion.py" \
	'        print(redactor(f"{etiqueta}' \
	'        print((f"{etiqueta}'
# The script also imports the library's edition: without it the process dies for another cause.
cp "$LIBDIR/demo_edition.py" "$T/lib12/demo_edition.py"
if require_mutant "$T/m12.py" m12 && [ -s "$T/lib12/redaccion.py" ] \
   && ! cmp -s "$LIBDIR/redaccion.py" "$T/lib12/redaccion.py"; then
	# ⛔ `export`, not a prefix: a variable in front of a bash FUNCTION does not reach the child, and
	#    that failure made a mutant that was never applied «survive».
	export OLIVARES_LIB_DIR="$T/lib12"
	if ! malformed_url "$T/m12.py"; then
		pass_case "an installed excepthook that prints without redaction LEAKS: hook redaction has its own mutant"
	else
		fail_case "the hook without redaction does not leak: case 21 covers installation, not redaction"
	fi
	unset OLIVARES_LIB_DIR
else
	fail_case "could not build the m12 mutant and mutated library: no artifact means no verdict"
fi

# ── N · THIS BATTERY'S MESSAGES CARRY NO UNESCAPED BACKTICKS ──────────────────────────────
# ⛔ A GENERATOR, NOT CARE: backticks inside double quotes are EXECUTED by the shell, and this
#    lane did it four times in four files on the same day.
if command grep -nE '^[[:space:]]*(pass_case|fail_case) "[^"]*`' "${BASH_SOURCE[0]:-$0}" >"$T/backticks.txt"; then
	fail_case "messages contain unescaped backticks inside double quotes (see $T/backticks.txt)"
else
	pass_case "no test message contains an unescaped backtick inside double quotes"
fi

# ── Q · A REDIRECT DOES NOT CARRY THE TOKEN TO ANOTHER ORIGIN ─────────────────────────────
# ⛔ MEASURED, NOT DEDUCED: `urllib.request.urlopen` with the default opener follows the 30x and COPIES
#    ALL the headers to the new destination. With a server that answers 302 toward another port, the
#    second origin received literally `Bearer <the token>`. If the console answers a
#    redirect —misconfiguration, a proxy in front, or a `Location` that someone controls— the
#    operator token leaves the building without any script having done anything wrong. It is a leak across
#    the boundary even if it is never printed, so it lives in the same library as the rest.
redirect_leak() { # $1 = redaction module to load; prints «LEAK» or «COVERED»
	LIBDIRQ="$1" python3 - <<'PYQ'
import http.server, importlib.util, os, sys, threading, urllib.error, urllib.request
spec = importlib.util.spec_from_file_location("red", os.path.join(os.environ["LIBDIRQ"], "redaccion.py"))
red = importlib.util.module_from_spec(spec); spec.loader.exec_module(red)
received = {}


class Other(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        received["auth"] = self.headers.get("Authorization")
        self.send_response(200); self.send_header("Content-Length", "2"); self.end_headers()
        self.wfile.write(b"{}")

    def log_message(self, *a):
        pass


other = http.server.HTTPServer(("127.0.0.1", 0), Other)
threading.Thread(target=other.serve_forever, daemon=True).start()


class Console(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(302)
        self.send_header("Location", "http://127.0.0.1:%d/stolen" % other.server_port)
        self.end_headers()

    def log_message(self, *a):
        pass


con = http.server.HTTPServer(("127.0.0.1", 0), Console)
threading.Thread(target=con.serve_forever, daemon=True).start()
pet = urllib.request.Request("http://127.0.0.1:%d/v1/x" % con.server_port)
pet.add_header("Authorization", "Bearer TOKEN-THAT-MUST-NOT-TRAVEL")
try:
    red.abre(pet, timeout=10).read()
except Exception:
    pass
print("LEAK" if received.get("auth") else "COVERED")
PYQ
}
if [ "$(redirect_leak "$ROOT_DIR/scripts/lib")" = "COVERED" ]; then
	pass_case "a redirect to another origin does not transmit Authorization: the transport boundary blocks it"
else
	fail_case "the token follows a 30x to another origin: abre does not reject the redirect"
fi

# Its mutant: if `abre` goes back to being a bare `urlopen`, the leak reappears.
mkdir -p "$T/lib-redir"
if mutate_from "$ROOT_DIR/scripts/lib/redaccion.py" "$T/lib-redir/redaccion.py" \
	'    global _ABRIDOR' \
	'    return __import__("urllib.request", fromlist=["x"]).urlopen(pet, timeout=timeout)  # MUTANT
    global _ABRIDOR'; then
	if [ "$(redirect_leak "$T/lib-redir")" = "LEAK" ]; then
		pass_case "the default opener transmits the token to another origin: case Q verifies the guard"
	else
		fail_case "the urlopen mutant causes no leak: case Q verifies nothing"
	fi
else
	fail_case "could not build the opener mutant: no artifact means no verdict"
fi

# ── Q-bis · A REDIRECT WITHIN THE SAME ORIGIN IS FOLLOWED ─────────────────────────────────
# ⛔ POSITIVE WITNESS, and it exists because my v1 introduced a REGRESSION that my own battery could not
#    see: it rejected ALL 30x, not only the change of origin. A `Location: /final` of the SAME
#    origin —which a console emits for a canonical path or for a trailing slash— gave 200 before and
#    started to fail. And it did not see it because case Q only sets up ANOTHER port: it never tested the
#    legitimate hop. A battery that only has the negative case does not tell «closed» from «broken».
follows_same_origin() { # $1 = library dir; prints «OK <code>» or «FAIL <reason>»
	LIBDIRQ="$1" python3 - <<'PYQ2'
import http.server, importlib.util, os, sys, threading
spec = importlib.util.spec_from_file_location("red", os.path.join(os.environ["LIBDIRQ"], "redaccion.py"))
red = importlib.util.module_from_spec(spec); spec.loader.exec_module(red)
import urllib.request

SEEN = {}


class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path == "/final":
            SEEN["auth"] = self.headers.get("Authorization")
            body = b'{"ok":true}'
            self.send_response(200)
            self.send_header("Content-Length", str(len(body)))
            self.end_headers(); self.wfile.write(body)
        else:
            # RELATIVE Location within the SAME origin: the legitimate case.
            self.send_response(302); self.send_header("Location", "/final"); self.end_headers()

    def log_message(self, *a):
        pass


srv = http.server.HTTPServer(("127.0.0.1", 0), H)
threading.Thread(target=srv.serve_forever, daemon=True).start()
pet = urllib.request.Request("http://127.0.0.1:%d/v1/x" % srv.server_port)
pet.add_header("Authorization", "Bearer TOKEN-OF-THE-SAME-ORIGIN")
try:
    r = red.abre(pet, timeout=10)
    print("OK %d" % r.getcode() if SEEN.get("auth") else "FAIL arrived without the header")
except Exception as e:
    print("FAIL %s: %s" % (type(e).__name__, str(e)[:80]))
PYQ2
}
res="$(follows_same_origin "$ROOT_DIR/scripts/lib")"
if [ "${res%% *}" = "OK" ]; then
	pass_case "a RELATIVE redirect within the same origin reaches its destination ($res): no regression"
else
	fail_case "a valid redirect within the same origin no longer reaches its destination: $res"
fi

# Its mutant: if EVERY 30x is rejected again, this positive case dies.
mkdir -p "$T/lib-all"
if mutate_from "$ROOT_DIR/scripts/lib/redaccion.py" "$T/lib-all/redaccion.py" \
	'                if _origen(destino) == _origen(req.full_url):' \
	'                if False:  # MUTANT: every 30x is rejected, including the same-origin one'; then
	resm="$(follows_same_origin "$T/lib-all")"
	if [ "${resm%% *}" = "FAIL" ]; then
		pass_case "rejecting every 30x breaks a valid redirect: case Q-bis verifies origin discrimination"
	else
		fail_case "rejecting every 30x leaves the positive case intact: Q-bis verifies nothing ($resm)"
	fi
else
	fail_case "could not build the reject-all mutant: no artifact means no verdict"
fi

# ── R · NO NETWORK PIECE CALLS `urlopen` DIRECTLY ─────────────────────────────────────────
# ⛔ It is counted over the TREE and not over a list: four scripts send `Authorization` and
#    all four have to go through the boundary. It excludes comments — the prose that explains this
#    contains the word `urlopen`, and counting it would be measuring my own comment.
loose=""
for g in "$ROOT_DIR"/scripts/seed-adoption-otlp.py "$ROOT_DIR"/scripts/seed-demo-work.py \
	"$ROOT_DIR"/scripts/seed-estate-volume.py "$ROOT_DIR"/scripts/verify-seed-payloads.py; do
	[ -f "$g" ] || continue
	if command grep -nE '^[^#]*urllib\.request\.urlopen\(' "$g" >/dev/null 2>&1; then
		loose="$loose $(basename "$g")"
	fi
done
if [ -z "$loose" ]; then
	pass_case "all four scripts that send Authorization use the boundary; none calls urlopen directly"
else
	fail_case "scripts still calling urlopen directly would leak through a 30x:$loose"
fi

# ── T · THE SECRET IN THE PATH: DECLARED LIMIT AND EXPLICIT COVERAGE ──────────────────────
# ⛔ A secret WITH NO recognizable shape inside a PATH SEGMENT is not covered by `recuerda_url` by
#    default. MEASURED: with `https://host/v1/agents/<20 chars>/run`, userinfo and query come out covered and
#    the path comes out WHOLE. The defect was not the coverage —a secret in the path is indistinguishable
#    from a resource id without knowing the API— but that the limit was UNDECLARED: whoever read
#    «it guards what is sensitive in a URL» assumed the opposite.
#
#    And it is NOT covered by heuristic: a filter of 16+ characters with letters and digits respects all the
#    real paths of these scripts but also covers `agent-claude-invoice-11`, the MARKER with which
#    the messages recognize a seeded row. Covering it protects nothing and leaves the diagnostic without
#    the datum that makes it useful.
#
#    The case measures BOTH halves: that by default it does NOT cover —so the limit stays
#    true and nobody reads it as covered— and that with `con_ruta=True` it DOES.
path_redacted() { # $1 = library dir, $2 = "0"|"1" request con_ruta; prints LEAK|COVERED
	LIBT="$1" WITH_PATH="$2" python3 - <<'PYT'
import importlib.util, os
spec = importlib.util.spec_from_file_location(
    "red", os.path.join(os.environ["LIBT"], "redaccion.py"))
red = importlib.util.module_from_spec(spec); spec.loader.exec_module(red)
SEC = "Xk9Qm2Lp7Rt4Vb1Nz6Yw"
url = "https://host/v1/agents/%s/run" % SEC
r = red.Redactor()
r.recuerda_url(url, con_ruta=True) if os.environ["WITH_PATH"] == "1" else r.recuerda_url(url)
print("LEAK" if SEC in r(url) else "COVERED")
PYT
}
by_default="$(path_redacted "$ROOT_DIR/scripts/lib" 0)"
with_path="$(path_redacted "$ROOT_DIR/scripts/lib" 1)"
if [ "$by_default" = "LEAK" ] && [ "$with_path" = "COVERED" ]; then
	pass_case "the path stays visible by default (the declared limit) and is redacted with con_ruta=True"
elif [ "$with_path" != "COVERED" ]; then
	fail_case "con_ruta=True still leaks the path: explicit coverage does not work"
else
	fail_case "the path is redacted by default: the docstring limit is false, or redaction is too broad"
fi

# ── S · A PERCENT-ENCODED CREDENTIAL IS COVERED IN BOTH FORMS ─────────────────────────────
# ⛔ `urlsplit` returns what is IN the URL —encoded—, and an exception usually brings it already
#    DECODED: the literal comparison does not match and the credential comes out whole. MEASURED before
#    curing with `sk-with/slash+and=signs`, which travels in the URL as `sk-with%2Fslash%2Band%3Dsigns`:
#    the text with the encoded form came out covered and the one with the decoded form LEAKED.
#    Remembering only one of the two is remembering the one that happens not to appear.
redacts_both_forms() { # $1 = library dir; prints «enc=… dec=…»
	LIBDIRS="$1" python3 - <<'PYS'
import importlib.util, os, urllib.parse
spec = importlib.util.spec_from_file_location(
    "red", os.path.join(os.environ["LIBDIRS"], "redaccion.py"))
red = importlib.util.module_from_spec(spec); spec.loader.exec_module(red)
SEC = "sk-with/slash+and=signs"
enc = urllib.parse.quote(SEC, safe="")
url = "https://user:%s@host/v1/x" % enc
r = red.Redactor(); r.recuerda_url(url)
enc_out = r("failure in %s" % url)
dec = r("ValueError: bad auth %s at host" % SEC)
print("enc=%s dec=%s" % (
    "LEAK" if (SEC in enc_out or enc in enc_out) else "covered",
    "LEAK" if (SEC in dec or enc in dec) else "covered"))
PYS
}
res="$(redacts_both_forms "$ROOT_DIR/scripts/lib")"
if [ "$res" = "enc=covered dec=covered" ]; then
	pass_case "a percent-encoded credential is redacted in both its encoded and decoded forms"
else
	fail_case "the percent-encoded credential is not redacted in both forms: $res"
fi

# Its mutant: if only what the parser returns is remembered, the decoded form leaks.
mkdir -p "$T/lib-pct"
if mutate_from "$ROOT_DIR/scripts/lib/redaccion.py" "$T/lib-pct/redaccion.py" \
	'                if plano != pieza and len(plano) >= 4:' \
	'                if False:  # MUTANT: only the encoded form is remembered'; then
	resm="$(redacts_both_forms "$T/lib-pct")"
	if [ "$resm" = "enc=covered dec=LEAK" ]; then
		pass_case "remembering only the encoded form LEAKS the decoded form: case S verifies both"
	else
		fail_case "the decoded-form mutant did not reproduce the leak ($resm): case S verifies nothing"
	fi
else
	fail_case "could not build the decoded-form mutant: no artifact means no verdict"
fi

# ── EDITION · a Community does not seed what only Business serves ───────────────────
# The double announces `community`: the `deploy` and `redteam` surfaces are not seeded (not one request
# to their routes) and no approval asks for `deploy.promote`. The same run as Business seeds them.
r="$(DOUBLE_EDITION=community run_double "$SCRIPT" "$TARGETS")"
if [ "$r" = "0" ] && has_output '`deploy` is a Business surface' && has_output '`redteam` is a Business surface'; then
	pass_case "a Community estate skips the Business surfaces deploy and redteam (rc 0)"
else
	fail_case "the Community run did not skip the Business surfaces (rc $r): $(command grep -c 'Business surface' "$OUTPUT") lines say so"
fi
if has_output 'POST /v1/m/(deploy|redteam)/'; then
	fail_case "the Community run still posted to a Business surface"
else
	pass_case "the Community run posts nothing to /v1/m/deploy or /v1/m/redteam"
fi
# The approvals factory, called with the indexes the loop uses: in Community none asks for
# `deploy.promote`, and in Business the first one does.
actions="$(python3 - "$SCRIPT" <<'PYA'
import importlib.util, json, sys
spec = importlib.util.spec_from_file_location("volume", sys.argv[1])
m = importlib.util.module_from_spec(spec); spec.loader.exec_module(m)
factory = m.GENERADORES["approvals"][2]
print(json.dumps({e: [factory("x", i, {"edition": e})["action"] for i in range(6)]
                  for e in ("community", "enterprise")}))
PYA
)"
if [ "$(python3 -c 'import json,sys;d=json.loads(sys.argv[1]);print("deploy.promote" not in d["community"] and "deploy.promote" in d["enterprise"])' "$actions")" = "True" ]; then
	pass_case "no Community approval asks for deploy.promote, and a Business estate still does"
else
	fail_case "the approval generator ignores the edition: $actions"
fi
r="$(DOUBLE_EDITION=enterprise run_double "$SCRIPT" "$TARGETS")"
if [ "$r" = "0" ] && ! has_output 'Business surface'; then
	pass_case "the same run as a Business estate seeds every declared surface (rc 0)"
else
	fail_case "the Business run skipped a surface or failed (rc $r)"
fi

# ── EDITION · the engine's own refusal is «not in this edition» on Community only ───
# A surface the engine refuses with 403 edition_required, at its listing or at its create, is one
# skipped line on Community. The same refusal from a build that says it is a paid edition is a failure:
# that edition serves the surface, so the refusal is a regression, never a skip.
for where in 403L 403; do
	r="$(DOUBLE_EDITION=community run_double "$SCRIPT" "$TARGETS" "$where:/v1/m/notify/routes")"
	if [ "$r" != 2 ] && has_output '`alerting` skipped, not in this edition \(Alerting is part of Olivares AI Engineer\.\)'; then
		pass_case "Community: the edition refusal of alerting ($where) is one skipped line (rc $r)"
	else
		fail_case "Community: the edition refusal of alerting ($where) was not skipped (rc $r)"
	fi
	r="$(DOUBLE_EDITION=enterprise run_double "$SCRIPT" "$TARGETS" "$where:/v1/m/notify/routes")"
	if [ "$r" != 0 ] && ! has_output 'skipped, not in this edition'; then
		pass_case "a paid edition: the edition refusal of alerting ($where) fails the run (rc $r)"
	else
		fail_case "a paid edition skipped or accepted the edition refusal of alerting ($where) (rc $r)"
	fi
done

# ── EDITION · a module the build does not carry is off, and its surface is «not in this edition» ──
# A capture run on Community selects only the modules Community carries, so a surface of a module
# placed above it (models: Engineer) answers 404 module_not_enabled. That is one skipped line on
# Community; the same answer for a module Community carries (governance), or from a build that
# carries the module, is a failure, never a skip.
r="$(DOUBLE_EDITION=community run_double "$SCRIPT" "$TARGETS" "404M:/v1/m/models/agent-artifacts")"
if [ "$r" != 2 ] && has_output '`agent-artifacts` skipped, not in this edition \(the models module is placed above Community\)'; then
	pass_case "Community: a module placed above it that is off is one skipped line (rc $r)"
else
	fail_case "Community: the off models module was not skipped (rc $r)"
fi
r="$(DOUBLE_EDITION=community run_double "$SCRIPT" "$TARGETS" "404M:/v1/m/governance/killswitch")"
if [ "$r" = 2 ] && ! has_output 'killswitch. skipped'; then
	pass_case "Community: an off module Community carries fails the run (rc $r)"
else
	fail_case "Community: an off module Community carries was skipped or accepted (rc $r)"
fi
r="$(DOUBLE_EDITION=enterprise run_double "$SCRIPT" "$TARGETS" "404M:/v1/m/models/agent-artifacts")"
if [ "$r" = 2 ] && ! has_output 'agent-artifacts. skipped'; then
	pass_case "a paid edition: an off models module fails the run (rc $r)"
else
	fail_case "a paid edition skipped or accepted the off models module (rc $r)"
fi

printf '\ntest-seed-estate-volume: %d passed, %d failed\n' "$ok" "$fail"
[ "$fail" -eq 0 ] || exit 1
exit 0
