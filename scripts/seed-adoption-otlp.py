#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
# Seed demo adoption metrics through a Claude OTLP source and check telemetry APIs. Exit
# 0: verified; 1: rejected; 2: unable to verify.
# 1. Register a Claude source with http_addr=127.0.0.1:14318 and
# resource_labels=team,project,cost_center; supply the tenant, actor and reason to
# olivares sources set.
# 2. Reload or restart the engine. Reconfiguring a source that binds the same port
# requires another port or a restart.
# Use the telemetry lens for seeded metrics. The same prefix and anchor produce the same
# envelope; a different anchor changes it.
# Use a unique session prefix for concurrent runs: team labels do not distinguish
# natural metric keys. A deduplication verdict also requires a declared
# --sla-persistencia bound.
import argparse
import json
import os
import re
import random
import sys
import time
import urllib.error
import urllib.request

RC_LIMPIO, RC_RECHAZADO, RC_UNAVAILABLE = 0, 1, 2

# Emit the session metrics and dimensions recognized by the adoption contract.
# active_users belongs to the organization analytics API, so this OTLP generator
# excludes it. Use the receiver's tool_name attribute for the stored tool dimension.
MODELS = ("claude-opus-5", "claude-sonnet-5", "claude-haiku-4-5")
TOOLS = ("Edit", "Write", "NotebookEdit")

METRICAS = [
    # Each generator returns dimension/value pairs, one datapoint per dimension
    # combination.
    ("claude_code.session.count", lambda r: [({}, 1)]),
    ("claude_code.commit.count", lambda r: [({}, r.randint(1, 6))]),
    ("claude_code.pull_request.count", lambda r: [({}, r.randint(0, 3))]),
    ("claude_code.lines_of_code.count", lambda r: [
        ({"type": "added"}, r.randint(40, 900)),
        ({"type": "removed"}, r.randint(5, 320)),
    ]),
    ("claude_code.token.usage", lambda r: [
        ({"type": t, "model": m}, r.randint(*bounds))
        for m in MODELS
        for t, bounds in (("input", (4_000, 30_000)), ("output", (900, 9_000)),
                         ("cacheRead", (0, 40_000)), ("cacheCreation", (0, 6_000)))
    ]),
    ("claude_code.code_edit_tool.decision", lambda r: [
        ({"tool_name": h, "decision": d}, r.randint(*bounds))
        for h in TOOLS
        for d, bounds in (("accept", (3, 40)), ("reject", (0, 7)))
    ]),
    # Send active time in seconds; the receiver converts it to stored milliseconds.
    ("claude_code.active_time.total", lambda r: [
        ({"type": "user"}, r.randint(600, 9_000)),      # 10 minutes to 2.5 hours per session
        ({"type": "cli"}, r.randint(60, 1_800)),
    ]),
]


# The Community export withholds Claude adoption: there the contract is absent, this reader
# returns its reason, and test-seed-adoption-otlp.sh skips the comparison where the module is absent.
# export-closure: absent-by-design modules/claudeadoption/contract.go — read when present, never executed
# export-closure: absent-by-design modules/claudeadoption/ingest.go — cited in a docstring, never read or executed
def contrato_del_motor(raiz="."):
    """The OTLP-plane metrics that the ENGINE recognizes, read from its contract.

    Returns `(names, reason_if_I_could_not)`. It does not guess: if it cannot read the contract it says so, and
    the caller decides — the seeder warns and carries on; its battery treats it as a failure.
    """
    import os
    ruta = os.path.join(raiz, "modules/claudeadoption/contract.go")
    try:
        src = open(ruta, encoding="utf-8").read()
    except OSError as e:
        return set(), f"could not read {ruta} ({type(e).__name__})"
    block = re.search(r"^const \($(.*?)^\)$", src, re.S | re.M)
    if not block:
        return set(), f"cannot find the first `const (` block in {ruta}"
    names = set(re.findall(r'"(claude_code\.[a-z_.]+)"', block.group(1)))
    if not names:
        return set(), f"the `const (` block in {ruta} contains no `claude_code.*` names"
    # The contract excludes active_users from the OTLP session metrics.
    return names - {"claude_code.active_users"}, ""

EQUIPOS = ["platform", "billing", "growth", "sre", "data", "mobile"]


def sobre_otlp(equipos, por_equipo, dias, prefijo, ancla_ns):
    """Builds a metrics OTLP/JSON. TWO RUNS WITH THE SAME ARGUMENTS PRODUCE THE SAME
    ENVELOPE, byte for byte — and that was NOT true before.

    ⛔ HERE WAS THE DEFECT THAT I RETRACTED HAVING PUBLISHED (the reviewer, A-02). The previous version
       did `now = time.time_ns()` when building, so two runs repeated the
       `session.id` and **changed the timestamps**: the envelopes were NOT identical, the receiver
       answers 200 and the store ADDS the delta
       (`modules/claudeadoption/ingest.go:24-31,87-94`) ⇒ **the re-run DUPLICATES**. Measured:
       356 -> 366 -> 376 with the same prefix and the same ids.

       I had published the opposite twice, and my own control did not refute it because it
       sent the SAME envelope in memory twice — that is a REDELIVERY, not two runs.

    ⇒ Now everything random is derived from a STABLE seed per `session.id`, and the clock enters
      through an explicit ANCHOR instead of `time.time_ns()`. The idempotency this gives is the one that
      can be sustained, stated plainly: **for the same (prefix, anchor) the envelope is identical and
      the re-run adds nothing; with another anchor it is ANOTHER envelope and DOES add.** The default anchor is
      UTC midnight of today, so the harness is idempotent within the day and changes from day to
      day — which is exactly what a daily capture wants.
    """
    dia = 86_400_000_000_000
    rms = []
    for equipo in equipos:
        for i in range(por_equipo):
            sid = f"{prefijo}-{equipo}-{i:02d}"
            # Seed randomness by session ID so values and offsets do not depend on
            # generation order.
            r = random.Random(sid)
            ts = ancla_ns - r.randint(0, max(dias - 1, 0)) * dia
            rms.append({
                "resource": {"attributes": [
                    {"key": "session.id", "value": {"stringValue": sid}},
                    {"key": "organization.id", "value": {"stringValue": "larkspur-freight"}},
                    {"key": "team", "value": {"stringValue": equipo}},
                    {"key": "project", "value": {"stringValue": "freight-platform"}},
                ]},
                "scopeMetrics": [{"scope": {"name": "com.anthropic.claude_code"}, "metrics": [
                    {"name": nombre, "sum": {
                        # Emit one datapoint per dimension combination.
                        "dataPoints": [
                            {"asInt": str(value),
                             "attributes": [{"key": k, "value": {"stringValue": dims[k]}}
                                            for k in sorted(dims)],
                             "startTimeUnixNano": str(ts - 3_600_000_000_000),
                             "timeUnixNano": str(ts)}
                            for dims, value in generate(r)],
                        "aggregationTemporality": 1, "isMonotonic": True}}
                    for nombre, generate in METRICAS]}],
            })
    return {"resourceMetrics": rms}


# Which subagents the session of each team delegates to: the Orchestration page draws them.
DELEGATES = {
    "platform": ("code-reviewer", "test-runner"),
    "billing": ("code-reviewer", "schema-checker"),
    "growth": ("copy-editor",),
    "sre": ("log-reader", "test-runner"),
    "data": ("schema-checker",),
    "mobile": ("test-runner",),
}


def delegation_envelope(equipos, por_equipo, metrics):
    """The logs OTLP/JSON of the same sessions: one Agent tool result per subagent that a session
    delegated to, at the time of the session's metrics, so no session is added or moved."""
    rls = []
    for n, rm in enumerate(metrics["resourceMetrics"]):
        equipo = equipos[n // por_equipo]
        ts = rm["scopeMetrics"][0]["metrics"][0]["sum"]["dataPoints"][0]["timeUnixNano"]
        delegates = DELEGATES[equipo]
        rls.append({
            "resource": rm["resource"],
            "scopeLogs": [{"scope": {"name": "com.anthropic.claude_code"}, "logRecords": [
                {"timeUnixNano": ts, "eventName": "claude_code.tool_result", "attributes": [
                    {"key": "tool_name", "value": {"stringValue": "Agent"}},
                    {"key": "tool_use_id", "value": {"stringValue": f"toolu_{equipo}_{n:02d}_{i}"}},
                    {"key": "success", "value": {"stringValue": "true"}},
                    {"key": "tool_input", "value": {"stringValue": json.dumps(
                        {"subagent_type": delegate})}},
                ]}
                # A second session of a team delegates to its first subagent only.
                for i, delegate in enumerate(delegates if n % por_equipo == 0 else delegates[:1])]}],
        })
    return {"resourceLogs": rls}


def ancla_de(texto):
    """Converts `YYYY-MM-DD` (or empty = today) into the nanosecond of its UTC midnight."""
    import datetime as _dt
    if texto:
        try:
            d = _dt.datetime.strptime(texto, "%Y-%m-%d").replace(tzinfo=_dt.timezone.utc)
        except ValueError:
            raise SystemExit(salir(RC_UNAVAILABLE, f"--ancla {texto!r} is not YYYY-MM-DD"))
    else:
        today = _dt.datetime.now(_dt.timezone.utc)
        d = today.replace(hour=0, minute=0, second=0, microsecond=0)
    return int(d.timestamp()) * 1_000_000_000


# Load the shared redactor before any request. Register known sensitive values and
# redact all output; abort if the library is unavailable.
def _busca_lib():
    # An explicit OLIVARES_LIB_DIR takes precedence over discovered library paths.
    candidates = [os.environ.get("OLIVARES_LIB_DIR", ""),
                  os.path.join(os.path.dirname(os.path.abspath(__file__)), "lib")]
    raiz = os.getcwd()
    for _ in range(6):
        candidates.append(os.path.join(raiz, "scripts", "lib"))
        raiz = os.path.dirname(raiz) or "/"
    for c in candidates:
        if c and os.path.isfile(os.path.join(c, "redaccion.py")):
            return c
    return None


_lib = _busca_lib()
if _lib is None:
    print("seed-adoption-otlp: ⛔ COULD NOT LOOK: cannot find `scripts/lib/redaccion.py`. "
          "Without output redaction, execution is refused.", file=sys.stderr)
    sys.exit(2)
sys.path.insert(0, _lib)
from redaccion import Redactor, abre  # noqa: E402
from demo_edition import edition_of, edition_refusal  # noqa: E402

_RED = Redactor()


def remember_sensitive(url):
    """Declares what is sensitive in a URL. The shared library does the work."""
    _RED.recuerda_url(url)


def remember_secret(*piezas):
    """Declares secrets that the script KNOWS —its token, its tenant— so as to cover them even when the text that
    repeats them comes from outside. It is what closes the case of a header reflected by the receiver."""
    _RED.recuerda(*piezas)


def redacta(texto, url=""):
    """Covers credentials in already composed text. ⛔ IT IS APPLIED AT THE BOUNDARY, NOT AT EACH CALL:
    stating the principle well and applying it at two call sites is exactly how it leaked the
    first time."""
    if url:
        _RED.recuerda_url(url)
    return _RED(texto)


def di(*partes):
    """The ONLY stdout output of this script. It redacts before printing, always."""
    print(redacta(" ".join(str(x) for x in partes)))


def sanea(url):
    """⛔ THE URL IS NOT PRINTED WHOLE (the reviewer, A-01). A credential embedded in the userinfo or in the
    query reappeared in stderr as is. Scheme, host and port are kept; the rest is covered."""
    try:
        from urllib.parse import urlsplit
        u = urlsplit(url)
        host = u.hostname or "?"
        port_part = f":{u.port}" if u.port else ""
        cred = "<hidden-credential>@" if u.username or u.password else ""
        tail = " (+hidden path/query)" if (u.query or (u.path or "/") != "/") else ""
        return f"{u.scheme}://{cred}{host}{port_part}{tail}"
    except Exception:
        return "<unreadable-url>"


def postear(url, cuerpo):
    # Construct the request inside try so malformed URLs pass through redacted error
    # handling.
    remember_sensitive(url)
    try:
        req = urllib.request.Request(url, data=json.dumps(cuerpo).encode(), method="POST")
        req.add_header("Content-Type", "application/json")
        # The shared opener rejects redirects.
        with abre(req, timeout=60) as r:
            return r.status, redacta(r.read().decode())[:200]
    except urllib.error.HTTPError as e:
        # Redact response bodies before returning them to a caller, and before cutting them: a
        # token the cut splits no longer equals the remembered secret.
        return e.code, redacta(e.read().decode())[:200]
    except Exception as e:
        # Capture the error text here; raise the replacement exception outside the
        # handler.
        motivo = f"{type(e).__name__}: {e}"
    # Raising outside the handler avoids retaining sensitive text in an exception
    # context.
    raise SystemExit(salir(RC_UNAVAILABLE, redacta(
        f"cannot reach the OTLP receiver at {sanea(url)}: {motivo}\n"
        "  Register the source and send SIGHUP to the engine (preconditions 1 and 2).", url)))


def engine_edition(base, token, tenant):
    """The edition the engine names (GET /v1/server-info), asked when a read meets an edition refusal: only
    a Community build skips it. An answer that names none is not Community."""
    try:
        req = urllib.request.Request(base.rstrip("/") + "/v1/server-info")
        req.add_header("Authorization", "Bearer " + token)
        req.add_header("X-Olivares-Tenant", tenant)
        with abre(req, timeout=30) as r:
            return edition_of(r.status, json.loads(r.read().decode()))
    except Exception:
        return None


def leer(base, ruta, token, tenant, intentos=3):
    """Reads a console path. ONE transient jam is not blindness; three in a row are.

    ⛔ MEASURED, AND I ALMOST READ IT BACKWARDS: the same `summary` that a `curl` returned in **10 ms** made
       this reader time out at 30 s twice in a row — with nine other jobs on the box and load1 at
       10.6. Raising the deadline blindly would have covered a real jam; treating it as «I cannot look» at
       the first one turns somebody else's load into a verdict of mine. It is retried, and if all three fail
       THEN it is rc 2, which is what it truly means: I could not look.
    """
    # Register the token and tenant so reflected values are redacted even without a
    # known format.
    remember_secret(token, tenant)

    remember_sensitive(base)
    last_error = None
    for attempt in range(intentos):
        try:
            # Construct the request inside try so malformed URLs are handled and redacted.
            req = urllib.request.Request(base.rstrip("/") + ruta)
            req.add_header("Authorization", "Bearer " + token)
            req.add_header("X-Olivares-Tenant", tenant)
            with abre(req, timeout=30) as r:
                return json.loads(r.read().decode())
        except urllib.error.HTTPError as e:
            cuerpo = e.read().decode(errors="replace")
            if edition_refusal(e.code, cuerpo) and engine_edition(base, token, tenant) == "community":
                # The estate is the edition it runs on (scripts/lib/demo_edition.py): on Community adoption
                # is not in this edition, so there is nothing to seed. One line, and the harness goes on. A
                # paid edition serves adoption: its refusal is retried and ends as «could not look».
                di(f"seed-adoption-otlp: skipped, not in this edition ({edition_refusal(e.code, cuerpo)})")
                raise SystemExit(RC_LIMPIO)
            last_error = e
            if attempt + 1 < intentos:
                time.sleep(2 * (attempt + 1))
        except Exception as e:
            last_error = e
            if attempt + 1 < intentos:
                time.sleep(2 * (attempt + 1))
    raise SystemExit(salir(RC_UNAVAILABLE, redacta(
        f"cannot read {ruta} after {intentos} attempts: "
        f"{type(last_error).__name__}: {last_error}", base)))


def sesiones_de(d, ruta="/v1/m/adoption/summary"):
    """Extracts `telemetry.totals.sessions` DISTINGUISHING missing from zero.

    ⛔ `d.get("sessions", 0)` turns «the engine no longer returns that field» into «there are no sessions», and
       from there the script accuses the SEEDING of what is a response change — the same
       family that the readers found for me in the sibling (A-03: blaming a cause that has not been
       measured). A missing field is «I could not look»; a field at zero is a verdict.
    """
    tot = (d.get("telemetry") or {}).get("totals")
    if not isinstance(tot, dict):
        raise SystemExit(salir(RC_UNAVAILABLE,
                               f"{ruta} contains no `telemetry.totals`: the response format "
                               "changed, so the session count cannot be determined"))
    if "sessions" not in tot:
        raise SystemExit(salir(RC_UNAVAILABLE,
                               f"{ruta} contains `telemetry.totals` WITHOUT `sessions`: missing does not mean zero"))
    return tot["sessions"]


def sesiones_de_fila(t, ruta="/v1/m/adoption/teams"):
    """Sessions of ONE team row, distinguishing missing from zero.

    ⛔ THREE PLACES IN THIS FILE DID `(t.get("totals") or {}).get("sessions") or 0`, which is
       EXACTLY what the docstring of `sesiones_de` condemns twenty lines above: it turns
       «the engine no longer returns that field» into «there are no sessions». And the exception that `mias()` declares
       —«missing here IS zero»— covers the ROW not existing, not an existing row lacking
       the field: the latter is a contract change, and reading it as zero makes the script accuse the
       SEEDING of something it has not measured. In `thin` it also turns into an rc 1.
    """
    tot = t.get("totals")
    if not isinstance(tot, dict):
        raise SystemExit(salir(RC_UNAVAILABLE,
                               f"{ruta}: team row {t.get('team')!r} contains no `totals`: "
                               "the response format changed, so its session count cannot be determined"))
    if "sessions" not in tot:
        raise SystemExit(salir(RC_UNAVAILABLE,
                               f"{ruta}: team row {t.get('team')!r} contains `totals` WITHOUT "
                               "`sessions`: missing does not mean zero"))
    return tot["sessions"]


def equipos_de(d, ruta="/v1/m/adoption/teams"):
    """The same for the list of teams: `or []` would turn a missing key into «there are no teams»,
    and the script would blame `resource_labels` for a contract change."""
    if "teams" not in d:
        raise SystemExit(salir(RC_UNAVAILABLE,
                               f"{ruta} contains no `teams` key: missing does not mean an empty list"))
    if not isinstance(d["teams"], list):
        raise SystemExit(salir(RC_UNAVAILABLE, f"{ruta}: `teams` is not a list"))
    return d["teams"]


def salir(rc, msg):
    """The ONLY stderr output. It ALWAYS redacts — whoever calls does not have to remember."""
    etiqueta = "⛔ COULD NOT LOOK" if rc == RC_UNAVAILABLE else "FAIL"
    print(redacta(f"seed-adoption-otlp: {etiqueta}: {msg}"), file=sys.stderr)
    return rc


def control_dedup(a):
    """Tests idempotency by REPRODUCING TWO RUNS, not a redelivery.

    ⛔ THE PREVIOUS VERSION MEASURED SOMETHING ELSE AND THAT IS WHY IT SHIELDED A FALSE CLAIM. It sent **the same
       envelope in memory twice**: that is a REDELIVERY, and an identical redelivery indeed does not
       double. But two RUNS did not produce identical envelopes —the generator called
       `time.time_ns()`— so in real life the re-run DUPLICATED, and I had published the
       opposite leaning on this control. Measured afterwards: 356 -> 366 -> 376.

    Now the control builds the envelope **twice, separately**, and the FIRST thing it demands is that
    they be identical: if the generator comes to depend on the clock again, this half turns red by itself. Then it
    sends, measures, builds again and sends again, and demands that the figure not move.

    The three assertions, and each one plugs a different hole:
      1 · two separate builds -> IDENTICAL envelopes        (otherwise no idempotency is possible)
      2 · the first delivery RAISES the figure by its size  (otherwise the receiver is not ingesting
                                                             and the remaining results would be meaningless)
      3 · the second RUN does not move it                   (idempotency proper)
    """
    ancla = ancla_de(a.ancla)
    # A unique team and session prefix isolate this probe's counts from concurrent
    # producers.
    import uuid as _uuid
    marca = f"{a.prefijo}-ctl-{_uuid.uuid4().hex[:8]}"
    equipos, por_equipo = [marca], 10
    first_envelope = sobre_otlp(equipos, por_equipo, a.dias, marca, ancla)
    second_envelope = sobre_otlp(equipos, por_equipo, a.dias, marca, ancla)
    if json.dumps(first_envelope, sort_keys=True) != json.dumps(second_envelope, sort_keys=True):
        return salir(RC_RECHAZADO,
                     "two builds of the SAME envelope differ: the generator once again "
                     "depends on the clock, making idempotency impossible")

    def mias():
        """Sessions of MY team. Zero if it does not exist yet: missing here IS zero, because the row
        is created by this control and before creating it there is no reason for it to be there."""
        eq = equipos_de(leer(a.base_url, "/v1/m/adoption/teams", a.token, a.tenant))
        for t in eq:
            if (t.get("team") or "") == marca:
                # An existing row with a missing field is a response-contract error.
                return sesiones_de_fila(t)
        return 0

    # Compare consecutive post-wait readings; a pre-delivery reading cannot establish
    # stability.
    def settled(presupuesto=30, minimo=0):
        """Returns (value, seconds) when TWO post-wait readings match; (None, s) otherwise.

        It is seeded with `None`, not with a previous reading: that way the first later reading can never
        satisfy the condition by itself.

        ⛔ `minimo` IS A FLOOR AND `presupuesto` A CEILING, and confusing them cost me a MEASURED
           false green: my first cure passed the floor as `presupuesto`, which is the MAXIMUM of rounds,
           so the function kept returning as soon as two readings matched —at 2 s—
           before the duplicate landed at 3. Against a receiver that does NOT deduplicate, the
           control said «0 -> 10 -> 10, idempotent» while the store ended up with 20 rows. A
           ceiling does not force waiting; only a floor does.
        """
        v, t = None, 0
        for _ in range(presupuesto):
            time.sleep(1)
            t += 1
            n = mias()
            if v is not None and n == v and t >= minimo:
                return n, t
            v = n
        return None, t

    def wait_for_movement(desde, presupuesto=30):
        """Waits to SEE the figure move from `desde`. Returns (value, seconds) or (None, s).

        ⛔ It is the half that was missing. Without it, «the receiver has not ingested anything yet» and «the
           receiver does not ingest» are indistinguishable, and the script chose the harshest verdict (rc 1,
           REJECTED) against a healthy engine. What cannot be distinguished is declared rc 2.
        """
        t = 0
        for _ in range(presupuesto):
            time.sleep(1)
            t += 1
            n = mias()
            if n != desde:
                return n, t
        return None, t

    antes, _ = settled()
    if antes is None:
        return salir(RC_UNAVAILABLE, "the rows from this run did not stabilize before the control")
    if antes != 0:
        return salir(RC_UNAVAILABLE, f"team {marca} already had {antes} sessions before "
                                       "starting: the nonce collided, so results cannot be attributed")
    # Both deliveries must be accepted before their counts can support a deduplication
    # verdict.
    code1, body1 = postear(a.otlp, first_envelope)
    if not (200 <= code1 < 300):
        return salir(RC_RECHAZADO,
                     f"the receiver rejected the first control delivery: HTTP {code1} {body1}")
    # Observe the first delivery before testing the second; a timeout does not
    # distinguish delay from loss.
    seen, t_first = wait_for_movement(antes)
    if seen is None:
        return salir(RC_UNAVAILABLE,
                     f"the receiver acknowledged the first envelope, but no rows appeared in {t_first}s "
                     f"for team {marca}: lack of ingestion cannot be distinguished from delay; "
                     "implicating the engine would invent a cause")
    uno, t_settled = settled()
    cod2, body2 = postear(a.otlp, second_envelope)
    if not (200 <= cod2 < 300):
        return salir(RC_RECHAZADO,
                     f"the receiver rejected the second control delivery: HTTP {cod2} {body2}. Cannot "
                     "declare idempotency for a duplicate that never arrived: no change "
                     "and rejection produce the same symptom")
    # The duplicate wait covers the observed first-delivery delay, a five-second minimum
    # and the declared persistence bound. Without that bound, unchanged counts cannot
    # prove deduplication.
    floor_s = max(5, (t_first + t_settled) * 2, int(getattr(a, "sla_persistencia", 0) or 0))
    dos, _ = settled(presupuesto=floor_s + 30, minimo=floor_s)
    if uno is None or dos is None:
        return salir(RC_UNAVAILABLE, "the rows from this run did not stabilize during the control")
    di(f"control-dedup: rows from THIS RUN for team {marca}: {antes} -> {uno} (first run of "
          f"{por_equipo}) -> {dos} (second run)")
    if uno != por_equipo:
        return salir(RC_RECHAZADO, f"the first run left {uno} rows from this run; expected "
                                   f"{por_equipo}: the receiver is not ingesting this run, so "
                                   "the remaining results would be meaningless")
    if dos != uno:
        return salir(RC_RECHAZADO, f"the second RUN changed this run's rows from {uno} to {dos}: seeding "
                                   "is NOT idempotent, and a harness run for every capture would accumulate rows")
    sla = int(getattr(a, "sla_persistencia", 0) or 0)
    if sla <= 0:
        return salir(RC_UNAVAILABLE,
                     f"the second run did not change this run's rows in {floor_s}s, which does NOT prove "
                     "idempotency: waiting longer does not prove nothing will arrive. With "
                     "`--sla-persistencia N` — the receiver GUARANTEED persistence bound — "
                     "this observation establishes a verdict. Without it, no verdict is given.")
    di(f"control-dedup: ok — two identical builds; the count increases once, and the second run does not "
       f"change it in {floor_s}s, covering the declared persistence SLA ({sla}s)")
    return RC_LIMPIO


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("base_url", help="the console/engine, e.g. http://127.0.0.1:18789")
    ap.add_argument("token", help="bearer token, or - to read OLIVARES_TOKEN")
    ap.add_argument("tenant")
    ap.add_argument("--otlp", default="http://127.0.0.1:14318/v1/metrics",
                    help="the connector receiver (precondition 1)")
    ap.add_argument("--equipos", type=int, default=6)
    ap.add_argument("--por-equipo", type=int, default=8)
    ap.add_argument("--dias", type=int, default=30)
    ap.add_argument("--sla-persistencia", type=int, default=0,
                    help="seconds the receiver GUARANTEES for persisting acknowledged data. Without this "
                         "bound, `--control-dedup` CANNOT declare idempotency: no observed change "
                         "does not mean no future change, and waiting longer does not prove absence.")
    ap.add_argument("--control-dedup", action="store_true",
                    help="test idempotency with TWO RUNS and exit: two identical "
                         "builds, an increase in the first run, and no change in the second")
    ap.add_argument("--ancla", default="",
                    help="UTC date (YYYY-MM-DD) anchoring timestamps; empty = today. The envelope "
                         "is identical for the same (prefix, anchor), so rerunning adds nothing")
    ap.add_argument("--prefijo", default="demo",
                    help="session.id prefix — STABLE between runs, which makes "
                         "the envelope identical between runs — idempotency depends on THIS, "
                         "rather than receiver deduplication, which is unavailable)")
    ap.add_argument("--delegations", action="store_true",
                    help="report only the subagents that the sessions of an earlier run with the same "
                         "arguments delegated to, through the logs path of the same receiver, and exit")
    a = ap.parse_args()
    if a.token == "-":
        a.token = os.environ.get("OLIVARES_TOKEN", "")
        if not a.token:
            ap.error("OLIVARES_TOKEN is required when token is -")

    # Register the token before requests so unstructured echoes are redacted.
    _RED.recuerda(a.token)

    if a.control_dedup:
        return control_dedup(a)

    equipos = EQUIPOS[:max(1, min(a.equipos, len(EQUIPOS)))]
    expected = len(equipos) * a.por_equipo

    if a.delegations:
        metrics = sobre_otlp(equipos, a.por_equipo, a.dias, a.prefijo, ancla_de(a.ancla))
        status_code, cuerpo = postear(re.sub(r"/v1/metrics$", "/v1/logs", a.otlp),
                                      delegation_envelope(equipos, a.por_equipo, metrics))
        if not (200 <= status_code < 300):
            return salir(RC_RECHAZADO, f"the receiver rejected the delegations: HTTP {status_code} {cuerpo}")
        di(f"seed-adoption-otlp: the subagents of {expected} sessions reported -> HTTP {status_code}")
        return RC_LIMPIO

    antes = leer(a.base_url, "/v1/m/adoption/summary", a.token, a.tenant)
    telemetry_before = sesiones_de(antes)

    sobre = sobre_otlp(equipos, a.por_equipo, a.dias, a.prefijo, ancla_de(a.ancla))
    status_code, cuerpo = postear(a.otlp, sobre)
    if not (200 <= status_code < 300):
        return salir(RC_RECHAZADO, f"the receiver rejected the envelope: HTTP {status_code} {cuerpo}")

    # Acknowledgement can precede persistence. Require two matching post-delivery
    # readings and record whether the count moved.
    telemetry, stable, moved = None, False, False
    for _ in range(30):
        time.sleep(1)
        d = leer(a.base_url, "/v1/m/adoption/summary", a.token, a.tenant)
        nuevo = sesiones_de(d)
        if nuevo != telemetry_before:
            moved = True
        if telemetry is not None and nuevo == telemetry:
            stable = True
            break
        telemetry = nuevo
    if not stable:
        return salir(RC_UNAVAILABLE,
                     f"the session count kept changing after 30 s (latest {telemetry}): "
                     "ingestion did not stabilize, so no verdict can be given")

    teams_seen = equipos_de(leer(a.base_url, "/v1/m/adoption/teams", a.token, a.tenant))
    named = [t for t in teams_seen if (t.get("team") or "").strip()]
    # Judge only the teams generated here. Report unrelated small teams without
    # attributing them to this envelope.
    mios = {e for e in equipos}
    thin = [t.get("team") for t in named
              if t.get("team") in mios and sesiones_de_fila(t) < a.por_equipo]
    other_thin = [t.get("team") for t in named
                     if t.get("team") not in mios and sesiones_de_fila(t) < a.por_equipo]
    # Request the telemetry lens explicitly. A missing days field is a response-contract
    # error.
    _trend = leer(a.base_url, "/v1/m/adoption/trend?lens=telemetry", a.token, a.tenant)
    if "days" not in _trend:
        return salir(RC_UNAVAILABLE,
                     "/v1/m/adoption/trend?lens=telemetry contains no `days` key: missing does not mean "
                     "zero days; the response format changed")
    telemetry_days = len(_trend["days"] or [])
    delta = telemetry - telemetry_before

    di(f"seed-adoption-otlp: receiver {sanea(a.otlp)} -> HTTP {status_code}")
    di(f"  sessions (telemetry lens) {telemetry_before} -> {telemetry}   (delta {delta:+d}; this envelope contains "
          f"{expected} with prefix {a.prefijo!r})")
    di(f"  named teams               {len(named)} of {len(teams_seen)} rows; "
          f"{len(thin)} from THIS RUN below {a.por_equipo} sessions")
    if other_thin:
        di(f"  ⓘ and {len(other_thin)} OTHER team(s) below that threshold "
              f"({', '.join(sorted(x for x in other_thin if x)[:4])}): appear in the capture but are NOT "
              "from this seeding run, so they do not determine its verdict.")
    di(f"  trend days                 {telemetry_days}  (with ?lens=telemetry; without it, the default "
          "lens is `analytics`, which shows 0)")
    di("  ⛔ FOR CAPTURES: the console opens with the `analytics` lens, which remains zero by "
          "design (Admin Analytics API). Select `telemetry` to avoid an empty capture.")
    if delta == 0:
        # A zero delta can mean a repeated envelope or absent persistence; report the
        # observation without choosing a cause.
        if not moved:
            di(f"  ⓘ ZERO delta and the count NEVER changed during the window: two causes produce "
                  f"this symptom and CANNOT be distinguished here — (a) rerunning an envelope with prefix "
                  f"{a.prefijo!r}, byte-for-byte identical to an earlier delivery, as expected; or (b) the "
                  "receiver acknowledged 200 without persisting anything. The check below answers the "
                  "relevant capture question: whether the SCREEN contains data.")
        else:
            di(f"  ⓘ ZERO delta, but the count DID change during the window and returned to "
                  f"{telemetry}: ingestion occurred and something offset it. No cause is attributed here.")
    elif delta > expected:
        # An excess delta cannot be attributed to this envelope without the isolated
        # deduplication probe.
        di(f"  ⚠ delta {delta:+d} for an envelope of {expected}: attribution is UNVERIFIED. It could be "
              "older ingestion completing or duplication; they cannot be distinguished here. "
              "For an idempotency verdict, use `--control-dedup`, which reproduces TWO RUNS.")

    # These aggregate checks establish visible data, not attribution of existing rows to
    # this envelope.
    if telemetry < expected:
        return salir(RC_RECHAZADO,
                     f"the engine acknowledged the envelope, but only {telemetry} of {expected} sessions are visible")
    if not named:
        return salir(RC_RECHAZADO,
                     "sessions exist but there are NO named teams: `resource_labels` is missing from the "
                     "source, or reload returned `rejected=1` because of a port collision (see the header)")
    if len(named) < len(equipos):
        return salir(RC_RECHAZADO,
                     f"only {len(named)} named teams out of {len(equipos)} in the envelope")
    if thin:
        return salir(RC_RECHAZADO,
                     f"teams below {a.por_equipo} sessions: {thin}")
    if telemetry_days == 0:
        return salir(RC_RECHAZADO, "sessions and teams exist, but the trend shows 0 days")
    return RC_LIMPIO


if __name__ == "__main__":
    sys.exit(main())
