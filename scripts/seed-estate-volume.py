#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Populate declared demo surfaces to their target row counts through the public API.

Exit 0 when every declared surface meets its target, 1 when a surface is below its
named target, or 2 when targets, engine, permission, or generator declarations
cannot be verified. Repeated runs create only missing rows with stable markers.
Every request body passes the shared secret-value guard before it is sent.
Surfaces unavailable through the API are reported with their declared evidence.

# export-closure: absent-by-design docs/launch/objetivos-sembrado.json — the launch
# target catalogue is excluded from the public export. This path is input data,
# not an executable caller; a missing catalogue yields exit 2.
"""
from __future__ import annotations

import argparse
import json
import os
import re
import sys
import urllib.error
import urllib.parse
import urllib.request

# Redact at the shared boundary (the reviewer, A-05). `_pide` returned raw HTTP bodies and
# `salir` printed them, leaking tokens from a receiver reflecting Authorization.
# A local replacement already left two paths open in the other script. Route all
# output through the same scripts/lib/redaccion.py helper used for adoption.
# Find the library in three locations rather than assuming __file__'s directory:
# tests copy this script into temporary mutant trees. If absent, refuse with rc 2
# instead of running without the redaction needed to prevent token disclosure.
def _busca_lib():
    # ⛔ THE EXPLICIT OVERRIDE GOES FIRST. It used to be behind the script's directory, and that made
    #    `OLIVARES_LIB_DIR` INERT: the battery prepared a mutated library, exported it, and the
    #    script kept loading the real one — the mutant «survived» without ever having been applied. An
    #    override that does not win is not an override.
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
    print("seed-estate-volume: ⛔ COULD NOT LOOK: cannot find `scripts/lib/redaccion.py`. "
          "Without output redaction, execution is refused: an external HTTP body could repeat the token.",
          file=sys.stderr)
    sys.exit(2)
sys.path.insert(0, _lib)
from redaccion import Redactor, abre, instala_excepthook  # noqa: E402
from demo_edition import (edition_of, edition_refusal, keeps_action, keeps_surface,  # noqa: E402
                          module_above, module_placements)

redacta = Redactor()

RC_LIMPIO, RC_POR_DEBAJO, RC_UNAVAILABLE = 0, 1, 2


def di(*partes):
    """The ONLY stdout output. It redacts before printing, always."""
    print(redacta(" ".join(str(x) for x in partes)))

DEFAULT_TARGETS = "docs/launch/objetivos-sembrado.json"
DEFAULT_PREFIX = "demo-vol"

# ── Guardian de secretos ──────────────────────────────────────────────────────────────────────
# Same criterion as `verify-seed-payloads.py`, and for the same measured reason: the first version of
# that one compared `k.lower()` against a set that only had `apikey`, so `apiToken` passed
# clean. Keys are normalized to alphanumerics; the shapes are enumerated and NAMED, because a
# guard that does not say which shape cut it cannot be debugged.
SECRET_VALUE_KEYS = {
    "password", "passphrase", "secret", "clientsecret", "apikey", "apitoken", "token",
    "authtoken", "accesstoken", "refreshtoken", "bearer", "privatekey", "credential",
    "credentials", "sessionkey", "signingkey", "webhooksecret",
}
FORMAS_DE_CREDENCIAL = [
    ("aws-access-key", re.compile(r"\bAKIA[0-9A-Z]{16}\b")),
    ("webhook-secret", re.compile(r"\bwhsec_[A-Za-z0-9+/=_-]{16,}")),
    ("dodo-key", re.compile(r"\bdodo_(?:test|live)_[A-Za-z0-9+/=_-]{16,}")),
    ("stripe-like-key", re.compile(r"\bsk_(?:test_|live_)?[A-Za-z0-9]{20,}")),
    ("openai-like-key", re.compile(r"\bsk-[A-Za-z0-9_-]{20,}")),
    ("github-token", re.compile(r"\bgh[pousr]_[A-Za-z0-9]{20,}")),
    ("jwt", re.compile(r"\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}")),
    ("private-key-pem", re.compile(r"-----BEGIN [A-Z ]*PRIVATE KEY-----")),
]


def _clave_normalizada(k: str) -> str:
    return "".join(c for c in str(k).lower() if c.isalnum())


def smells_like_secret(nodo, ruta="cuerpo"):
    """Returns (reason, where) if the body carries a secret VALUE; otherwise (None, None).

    ⛔ The exception is narrow and named: `secret_refs[].ref` is the NAME of an environment
       variable, not its value, and that is precisely the pattern that we want to teach in the capture.
       The key `ref` is exempted when its sibling `ref_kind` says `env`, and NOTHING ELSE.
    """
    if isinstance(nodo, dict):
        exempt = "ref" if str(nodo.get("ref_kind", "")).lower() == "env" else None
        for k, v in nodo.items():
            if k == exempt:
                continue
            if isinstance(v, str) and _clave_normalizada(k) in SECRET_VALUE_KEYS:
                return (f"key `{k}` contains a VALUE, not a locator", f"{ruta}.{k}")
            m, d = smells_like_secret(v, f"{ruta}.{k}")
            if m:
                return m, d
    elif isinstance(nodo, list):
        for i, v in enumerate(nodo):
            m, d = smells_like_secret(v, f"{ruta}[{i}]")
            if m:
                return m, d
    elif isinstance(nodo, str):
        for nombre, rx in FORMAS_DE_CREDENCIAL:
            if rx.search(nodo):
                return (f"the text matches pattern `{nombre}`", ruta)
    return (None, None)


# ── El motor ──────────────────────────────────────────────────────────────────────────────────
class Motor:
    """Minimal client. Any response it cannot read is a 2, never a 0."""

    def __init__(self, base, token, tenant):
        self.base = base.rstrip("/")
        self.token = token
        self.tenant = tenant
        self.ultima = (0, "")
        # The script DOES know its token: declaring it is what covers a foreign body that reflects it,
        # without depending on the token having the shape of anything known.
        redacta.recuerda(token, tenant)
        redacta.recuerda_url(base)

    def _pide(self, ruta, cuerpo=None, metodo="GET"):
        # ⛔ THE `Request` IS BUILT INSIDE THE `try` (the reviewer, A-05), and it is the SAME class that
        #    the adoption seeder already paid for in its v6: outside, a `Request` over a malformed URL raises
        #    `ValueError: unknown url type: <the whole URL>` which NOBODY catches, comes out through the
        #    traceback and **bypasses the boundary** — `di`/`salir` redact what passes through them, and an
        #    uncaught exception passes through neither. The most careful redaction in the world does not cover
        #    what leaves through a path it does not cross.
        datos = json.dumps(cuerpo).encode() if cuerpo is not None else None
        self.ultima = (0, "")
        try:
            pet = urllib.request.Request(self.base + ruta, data=datos, method=metodo)
            pet.add_header("Authorization", "Bearer " + self.token)
            pet.add_header("X-Olivares-Tenant", self.tenant)
            if datos is not None:
                pet.add_header("Content-Type", "application/json")
            # `abre` instead of `urlopen`: it does not follow 30x. See the measured reason in the library.
            with abre(pet, timeout=60) as r:
                self.ultima = (r.status, "")
                return r.status, r.read().decode()
        except urllib.error.HTTPError as e:
            cuerpo = redacta(e.read().decode())[:300]
            # The last refusal, kept so a caller can tell «not in this edition» from a failure.
            self.ultima = (e.code, cuerpo)
            return e.code, cuerpo
        except Exception as e:  # network down, DNS, TLS: I could not look
            return 0, redacta(f"{type(e).__name__}: {e}")[:300]

    def listar(self, ruta, bajo):
        """(rows, None) or (None, reason). A list that cannot be read is NOT an empty list."""
        st, cuerpo = self._pide(ruta)
        if st != 200:
            return None, f"GET {ruta} -> {st} {redacta(cuerpo)[:120]}"
        try:
            d = json.loads(cuerpo)
        except Exception:
            return None, f"GET {ruta} -> 200 with a non-JSON body"
        rows = d.get(bajo)
        if not isinstance(rows, list):
            return None, f"GET {ruta} -> 200 but `{bajo}` is not a list (keys: {sorted(d)[:6]})"
        return rows, None

    def crear(self, ruta, cuerpo):
        motivo, donde = smells_like_secret(cuerpo)
        if motivo:
            raise Secreto(f"{ruta}: {motivo} at {donde}")
        st, resp = self._pide(ruta, cuerpo, "POST")
        return st, resp


class Secreto(Exception):
    """A secret value about to leave over the wire. It aborts the whole run with rc 2."""


# ── The generators ───────────────────────────────────────────────────────────────────────────
# Each surface declares the FIELD that carries its marker and a factory `(marker, i, ctx) -> body`.
# The knowledge of the payloads comes from `verify-seed-payloads.py`, which credited them ONE BY ONE
# against a live engine (18 declared / 18 exercised). Here they are only repeated with variety.
#
# ⛔ THE ORDER MATTERS AND IT IS NOT AESTHETIC: `health` and `killswitch` each hang from a different
#    SUBJECT — measured on 2026-08-30, a second check on the same agent gives 409 conflict — so
#    `agents` goes first and the two consume the agents that it left.
SUFFIXES = ["invoice auditor", "PR reviewer", "incident triage", "contract reader", "SOC analyst",
           "release notes", "data mapper", "cost watcher", "on-call summarizer", "docs linter",
           "schema migrator", "access reviewer", "log summarizer", "risk scorer"]
ENVIRONMENTS = ["production", "staging", "canary"]
SEVERIDADES = ["high", "critical", "medium"]


def _body_agents(marca, i, ctx):
    suffix = SUFFIXES[i % len(SUFFIXES)]
    return {"name": suffix[0].upper() + suffix[1:], "kind": "claude_code", "external_id": marca}


def _body_alerting(marca, i, ctx):
    return {"name": marca, "destination": "siem", "min_severity": SEVERIDADES[i % 3]}


def _body_guardian(marca, i, ctx):
    acciones = ["stop_agent", "quarantine_nhi", "stop_estate"]
    classes = ["prompt_injection", "secret_exfiltration", "tool_abuse"]
    return {"name": marca, "action": acciones[i % 3], "mode": "approval",
            "match_kinds": classes[i % 3], "min_severity": SEVERIDADES[i % 3],
            "note": f"Contain a {classes[i % 3].replace('_', ' ')} finding before it spreads."}


def _body_routine(marca, i, ctx):
    return {"name": marca, "scope_kind": "tenant", "max_cadence_seconds": 300 * (i + 1),
            "max_active_routines": 5 + i, "require_approval": bool(i % 2)}


def _body_artifacts(marca, i, ctx):
    # ⛔ A set CLOSED by the engine, and it is not the one I assumed: `prompt` and `tool` give 400. Measured
    #    on 2026-08-30: «artifact_class must be skill, mcpb_extension, mcp_app_template or agents_md».
    classes = ["skill", "mcpb_extension", "mcp_app_template", "agents_md"]
    return {"artifact_class": classes[i % 4], "name": marca, "version": f"1.{i}.0"}


def _body_bindings(marca, i, ctx):
    sources = ["mcp.github", "mcp.slack", "mcp.jira", "mcp.postgres", "mcp.s3", "mcp.gdrive",
               "mcp.confluence", "mcp.pagerduty"]
    return {"source_type": "mcp", "source_ref": f"{sources[i % len(sources)]}#{marca}",
            "scope_tree": "workspace", "scope_ref": ctx["workspace_slug"],
            # `forbid`, no `deny`: medido, «effect must be allow or forbid».
            "effect": "allow" if i % 3 else "forbid", "enabled": True,
            "note": "Reviewer reaches this source under the workspace scope."}


def _body_capabilities(marca, i, ctx):
    # ⛔ `secret_refs` travels with a LOCATOR (`ref_kind: env` + the NAME of the variable) and
    #    never with a value. It is precisely the pattern that the capture has to teach.
    return {"server_ref": marca, "transport": ["stdio", "http"][i % 2], "enabled": True,
            "secret_refs": [{"name": f"MCP_TOKEN_{i}", "ref_kind": "env",
                             "ref": f"MCP_TOKEN_{i}", "hint": "provisioned by the platform"}],
            "note": "Managed MCP server; the platform injects the credential at start."}


def _body_redteam(marca, i, ctx):
    # One target per AGENT: the engine gives 409 «a target for this agent_ref already exists».
    return {"agent_ref": ctx["libres"]["redteam"].pop(0), "name": marca}


def _body_knowledge(marca, i, ctx):
    classes = ["internal", "confidential", "public"]
    return {"name": marca, "classification": classes[i % 3], "residency_region": "global",
            "embed_policy": "auto"}


def _body_deploy(marca, i, ctx):
    # ⛔ `target` HAS A CAP OF 39 CHARACTERS and the engine rejects it saying something else: «target
    #    and source_ref must not contain a credential». Measured on 2026-08-30 with an exact boundary
    #    (39 passes, 40 cuts) and with a shape control: a single 39-character segment passes, and 17 segments
    #    of two characters that add up to 56 cut. It is not a credential heuristic, it is length.
    destino = f"k8s://{ENVIRONMENTS[i % 3][:4]}-euw1/agents"
    assert len(destino) < 40, destino
    return {"subject_kind": "agent", "subject_ref": ctx["agentes"][i % len(ctx["agentes"])],
            "name": marca, "environment": ENVIRONMENTS[i % 3], "target": destino,
            "spec": {"image": f"ghcr.io/larkspur-freight/agent:{1 + i}.0", "replicas": 1 + (i % 3)}}


def _body_approvals(marca, i, ctx):
    # A Community estate holds no approval for a Business action (scripts/lib/demo_edition.py).
    acciones = [a for a in ["deploy.promote", "policy.publish", "killswitch.release"]
                if keeps_action(ctx.get("edition"), a)]
    return {"subject_kind": "deployment", "subject_ref": marca, "action": acciones[i % len(acciones)],
            "reason": "Promote a governed path; needs a second pair of eyes."}


def _body_health(marca, i, ctx):
    # One check per SUBJECT: the engine gives 409 on an agent that already has one.
    # The Health page lists each check by its name, so it carries its agent's.
    subject = ctx["libres"]["health"].pop(0)
    return {"name": ctx.get("names", {}).get(subject, "Agent check"), "subject_kind": "agent",
            "subject_ref": subject, "expected_interval_seconds": 900 * (1 + i % 4)}


# ⛔ THE REASON VARIES BY INDEX, AND IT IS NOT DECORATION. There used to be ONE constant string here, so
#    /security came out with SIX identical «Kill switch ENGAGED» rows — word for word.
#    A capture like that does not teach that the product records WHY each agent was cut: it teaches
#    a loop (found in the review of the captures on 2026-08-31).
#    They are plausible governance reasons, distinct from each other; the number of subjects is set by the
#    caller, and the list cycles if it asks for more than there are.
_KILLSWITCH_REASONS = [
    "Suspected prompt-injection via an untrusted PR body.",
    "Egress to an unapproved model endpoint during a governed session.",
    "Budget ceiling exceeded three times inside the rolling window.",
    "Wrote to a resource outside its declared read/write map.",
    "Requirements file replaced while the session was live.",
    "MCP server added at runtime with no admission record.",
]


def _body_killswitch(marca, i, ctx):
    return {"scope_kind": "agent", "scope_ref": ctx["libres"]["killswitch"].pop(0),
            "reason": _KILLSWITCH_REASONS[i % len(_KILLSWITCH_REASONS)]}


def _body_agent_risk(marca, i, ctx):
    # The engine classifies the agent it is given from what it knows of it; the seeder states no tier.
    return {"agent_id": ctx["libres"]["agent-risk"].pop(0)}


# ⛔ THE FOURTH FIELD IS THE MARKER'S MODE, AND IT EXISTS BECAUSE OF A DEFECT THAT I FOUND MYSELF
#    rereading this. The previous version stored only `(field, path, factory)` and the loop
#    asked `if marker in used`, with `used` built by EXACT EQUALITY on that field.
#    Measured: that check was DEAD in 2 of 13 surfaces —`console-bindings` stores
#    `mcp.github#<marker>` and `killswitch` stores the ID OF AN AGENT in `scope_ref`—, so in
#    them it could never recognize its own row.
#
#    And the most useful part of the finding is how it slipped past me the first time: my probe asked whether the marker
#    was CONTAINED in the value and the script asks whether it is EQUAL. Two different predicates, one
#    false green. That is why the mode is DECLARED and a guard checks it: `igual` the marker is the
#    whole value; `contiene` goes inside a longer value; `sujeto` the row carries no marker
#    because its uniqueness comes from the subject, and there idempotency is the list of free subjects.
GENERADORES = {
    "agents":           ("external_id", "/v1/agents", _body_agents, "igual"),
    "alerting":         ("name", "/v1/m/notify/routes", _body_alerting, "igual"),
    "guardian-rules":   ("name", "/v1/m/governance/guardian/rules", _body_guardian, "igual"),
    "routine-policies": ("name", "/v1/m/governance/routine-policies", _body_routine, "igual"),
    "agent-artifacts":  ("name", "/v1/m/models/agent-artifacts", _body_artifacts, "igual"),
    "console-bindings": ("source_ref", "/v1/m/sourcescope/bindings", _body_bindings, "contiene"),
    "capabilities":     ("server_ref", "/v1/m/capabilities/configs", _body_capabilities, "igual"),
    "redteam":          ("name", "/v1/m/redteam/targets", _body_redteam, "igual"),
    "knowledge":        ("name", "/v1/m/knowledge/kbs", _body_knowledge, "igual"),
    "deploy":           ("name", "/v1/m/deploy/definitions", _body_deploy, "igual"),
    "approvals":        ("subject_ref", "/v1/m/governance/approvals", _body_approvals, "igual"),
    "health":           ("subject_ref", "/v1/m/health/checks", _body_health, "sujeto"),
    "killswitch":       ("scope_ref", "/v1/m/governance/killswitch", _body_killswitch, "sujeto"),
    "agent-risk":       ("agent_id", "/v1/m/governance/agent-risk-profiles/classify", _body_agent_risk, "sujeto"),
}
MODOS = ("igual", "contiene", "sujeto")


def marker_recognized(modo, marca, valores):
    """Does the script recognize one of its OWN rows among `valores`? An unknown mode says NO."""
    if modo == "igual":
        return marca in valores
    if modo == "contiene":
        return any(marca in v for v in valores)
    return False  # `sujeto`: la unicidad la da el sujeto, no la marca


def comprueba_marcadores():
    """Structural guard: each generator has to fulfil the mode that it DECLARES.

    It is what keeps the defect from coming back. A change in a generator that stops putting the marker
    in its field —or that wraps it— breaks here, by name, instead of leaving dead an idempotency
    check that nobody looks at.
    """
    witness = "MARCA-TESTIGO"
    ctx = {"workspace_slug": "ws", "agentes": [f"ag-{i}" for i in range(40)],
           "libres": {k: [f"ag-{i}" for i in range(40)] for k in SINGLE_SUBJECT}}
    malas = []
    for sid in ORDEN:
        campo, _ruta, fabrica, modo = GENERADORES[sid]
        if modo not in MODOS:
            malas.append(f"`{sid}` declares an unknown mode: {modo!r}")
            continue
        value = str(fabrica(witness, 0, ctx).get(campo, "<MISSING>"))
        if modo == "igual" and value != witness:
            malas.append(f"`{sid}` declares `igual` and its `{campo}` field contains {value[:40]!r}")
        elif modo == "contiene" and witness not in value:
            malas.append(f"`{sid}` declares `contiene` and its `{campo}` field contains {value[:40]!r}")
        elif modo == "sujeto" and witness in value:
            malas.append(f"`{sid}` declares `sujeto` but DOES contain the marker in `{campo}`")
    return malas
# The seeding order: those that fabricate subjects, before those that consume them.
ORDEN = ["agents", "alerting", "guardian-rules", "routine-policies", "agent-artifacts",
         "console-bindings", "capabilities", "knowledge", "approvals", "deploy", "redteam",
         "health", "killswitch", "agent-risk"]

# ⛔ FOUR SURFACES HANG FROM A SINGLE SUBJECT: a single row per agent (the engine enforces three of them with
#    409; a second classification of an agent updates its row). Each has a different field, so it is
#    declared here instead of being repeated in the loop. It was discovered by a REAL run: `redteam`
#    stayed at 1 of 6 creating ZERO and saying nothing about why, because the loop treated the 409 as
#    «it was already there» and kept spinning. A repeated 409 is not success: it is an exhausted subject.
SINGLE_SUBJECT = {"health": "subject_ref", "killswitch": "scope_ref", "redteam": "agent_ref",
                  "agent-risk": "agent_id"}


def salir(rc, msg):
    etiqueta = "⛔ COULD NOT LOOK" if rc == RC_UNAVAILABLE else "BELOW TARGET"
    print(redacta(f"seed-estate-volume: {etiqueta}: {msg}"), file=sys.stderr)
    return rc


def carga_objetivos(ruta):
    """(declared, not_seedable, None) or (None, None, reason). Fail-CLOSED in both directions."""
    try:
        with open(ruta, encoding="utf-8") as f:
            d = json.load(f)
    except FileNotFoundError:
        return None, None, f"cannot find target file `{ruta}`"
    except json.JSONDecodeError as e:
        return None, None, f"`{ruta}` is not valid JSON: {e}"
    sup = d.get("superficies")
    if not isinstance(sup, list) or not sup:
        return None, None, f"`{ruta}` contains no populated `superficies` list"
    decl = {}
    for s in sup:
        for campo in ("id", "objetivo", "listar", "bajo"):
            if campo not in s:
                return None, None, f"a surface in `{ruta}` does not declare `{campo}`: {s}"
        if not isinstance(s["objetivo"], int) or s["objetivo"] < 1:
            return None, None, f"`{s['id']}` declares a target that is not a positive integer"
        decl[s["id"]] = s
    # ⛔ BOTH DIRECTIONS, and the second is the one that a mutant breaks without it being noticed: a
    #    surface with a generator and NOT declared would be seeded with no target and without appearing in the
    #    breakdown — that is, invisible work that nobody could audit.
    missing_generators = sorted(set(decl) - set(GENERADORES))
    if missing_generators:
        return None, None, f"declared in `{ruta}` with NO generator in the script: {missing_generators}"
    missing_declarations = sorted(set(GENERADORES) - set(decl))
    if missing_declarations:
        return None, None, f"with a generator in the script but NOT declared in `{ruta}`: {missing_declarations}"
    return decl, d.get("no_sembrables_por_api", []), None


def main(argv):
    # ⛔ The boundary ALSO covers what comes out through an uncaught exception. It is installed here and not
    #    at import: a battery that imports this script as a module must not inherit the hook.
    instala_excepthook(redacta, "seed-estate-volume")
    p = argparse.ArgumentParser(description="Fill the demo estate to each surface target.")
    p.add_argument("base")
    p.add_argument("token", help="bearer token, or - to read OLIVARES_TOKEN")
    p.add_argument("tenant")
    p.add_argument("--workspace", default="billing")
    p.add_argument("--objetivos", default=DEFAULT_TARGETS)
    p.add_argument("--prefijo", default=DEFAULT_PREFIX)
    p.add_argument("--objetivo", action="append", default=[], metavar="SURFACE=N",
                   help="use N as this surface's target instead of the file's; repeatable")
    p.add_argument("--solo-medir", action="store_true",
                   help="count and distribute WITHOUT sending a POST (no side effects)")
    a = p.parse_args(argv[1:])
    if a.token == "-":
        a.token = os.environ.get("OLIVARES_TOKEN", "")
        if not a.token:
            p.error("OLIVARES_TOKEN is required when token is -")

    decl, not_seedable, motivo = carga_objetivos(a.objetivos)
    if motivo:
        return salir(RC_UNAVAILABLE, motivo)
    for override in a.objetivo:
        sid, _, n = override.partition("=")
        if sid not in decl or not n.isdigit() or int(n) < 1:
            return salir(RC_UNAVAILABLE, f"`--objetivo {override}` names no declared surface or no positive target")
        decl[sid] = dict(decl[sid], objetivo=int(n))
    malas = comprueba_marcadores()
    if malas:
        return salir(RC_UNAVAILABLE, "a generator violates its declared marker mode, "
                                       "so its idempotency check would be ineffective: "
                                       + "; ".join(malas))
    di(f"seed-estate-volume: targets from `{a.objetivos}` · {len(decl)} surfaces "
          f"declared · {len(not_seedable)} cannot be seeded through the API")

    m = Motor(a.base, a.token, a.tenant)
    info_status, info_body = m._pide("/v1/server-info")
    try:
        edicion = edition_of(info_status, json.loads(info_body) if info_status == 200 else None)
    except ValueError as e:
        return salir(RC_UNAVAILABLE, f"{e}: {redacta(info_body)[:120]}")
    di(f"seed-estate-volume: edition {edicion}")
    try:
        PLACEMENTS = module_placements(os.path.join(os.path.dirname(_lib), "..", "core", "modulespec", "modules.json"))
    except (OSError, ValueError, KeyError):
        PLACEMENTS = {}  # no placement file: nothing is skipped, a module that is off stays an error
    ctx = {"workspace_slug": a.workspace, "agentes": [], "libres": {}, "edition": edicion}

    rows, bad = m.listar("/v1/agents", "items")
    if bad:
        return salir(RC_UNAVAILABLE, f"cannot list agents, the basis of four other "
                                       f"surfaces: {bad}")

    breakdown, created_total, fallos = [], 0, []
    # ⛔ WE ITERATE OVER WHAT IS DECLARED, not over plain ORDEN, and this is the cure for A-04
    #    (the reviewer on `fc3394154`). Before, `decl[sid]` with an undeclared surface blew up
    #    with `KeyError` — and the battery took its mutant as good because it accepted ANY rc≠2. A
    #    mutant credited by the rc of a crash does not credit the guard: it credits that the script
    #    breaks. By skipping in silence, removing the guard produces the REAL defect —the surface
    #    is seeded outside the breakdown or is not seeded— and that CAN be demanded through its diagnostic.
    for sid in [x for x in ORDEN if x in decl]:
        s = decl[sid]
        if not keeps_surface(edicion, sid):
            di(f"seed-estate-volume: `{sid}` is a Business surface; this edition holds none")
            continue
        campo, ruta, fabrica, modo = GENERADORES[sid]
        rows, bad = m.listar(s["listar"], s["bajo"])
        # Only Community skips a refusal; a paid edition serves the surface, so its refusal stays an error.
        if bad and edicion == "community" and edition_refusal(*m.ultima):
            # The estate is the edition it runs on (scripts/lib/demo_edition.py): not in this edition.
            di(f"seed-estate-volume: `{sid}` skipped, not in this edition ({edition_refusal(*m.ultima)})")
            continue
        if bad and edicion == "community":
            off = module_above(edicion, s["listar"], *m.ultima, PLACEMENTS)
            if off:
                # The run selects only the modules its build carries: this one is placed above Community.
                di(f"seed-estate-volume: `{sid}` skipped, not in this edition (the {off} module is placed above Community)")
                continue
        if bad:
            return salir(RC_UNAVAILABLE, f"`{sid}`: {bad}")
        antes = len(rows)
        objetivo = s["objetivo"]
        missing_inputs = max(0, objetivo - antes)

        ags, bad_agent = m.listar("/v1/agents", "items")
        if bad_agent:
            return salir(RC_UNAVAILABLE, f"`{sid}` depends on agents, which cannot be listed: {bad_agent}")
        ctx["agentes"] = [x["id"] for x in ags]
        ctx["names"] = {x["id"]: x["name"] for x in ags if x.get("name")}
        if sid in SINGLE_SUBJECT:
            subject_field = SINGLE_SUBJECT[sid]
            used_set = {f.get(subject_field) for f in rows}
            free_subjects = [x for x in ctx["agentes"] if x not in used_set]
            ctx["libres"][sid] = list(free_subjects)
            if missing_inputs > len(free_subjects):
                fallos.append(f"`{sid}` depends on a UNIQUE subject (`{subject_field}`): target "
                              f"{objetivo}, currently {antes}, and only {len(free_subjects)} agents remain without "
                              f"one; seed more agents before increasing it")
                missing_inputs = len(free_subjects)
        elif sid == "deploy" and not ctx["agentes"]:
            return salir(RC_UNAVAILABLE, "`deploy` depends on an agent, but none exists")

        created, conflictos, last, fuera = 0, 0, "", None
        if not a.solo_medir:
            used = {str(f.get(campo, "")) for f in rows}
            i = 0
            while created < missing_inputs and i < missing_inputs + objetivo + 50:
                marca = f"{a.prefijo}-{sid}-{i:02d}"
                i += 1
                if marker_recognized(modo, marca, used):
                    continue  # I already seeded it in an earlier run: it is completed, not duplicated
                try:
                    st, resp = m.crear(ruta, fabrica(marca, created, ctx))
                except Secreto as e:
                    return salir(RC_UNAVAILABLE, f"secret guard: {e}")
                except IndexError:
                    fallos.append(f"`{sid}`: no free subjects remain at row {created + 1}")
                    break
                if st in (200, 201):
                    created += 1
                elif edicion == "community" and edition_refusal(st, resp):
                    fuera = edition_refusal(st, resp)
                    break
                elif st == 409:
                    # ⛔ It is NOT swallowed: it is counted and NAMED if in the end rows are missing. The first
                    #    version did a plain `continue` and a surface could stay at 1 of
                    #    6 creating zero WITHOUT A SINGLE LINE saying why.
                    conflictos += 1
                    last = redacta(resp)[:110]
                    continue
                else:
                    fallos.append(f"`{sid}`: POST {ruta} -> {st} {redacta(resp)[:110]}")
                    break
            if created < missing_inputs and conflictos and not any(f.startswith(f"`{sid}`") for f in fallos):
                fallos.append(f"`{sid}`: {conflictos} HTTP 409 conflicts and only {created} of {missing_inputs} "
                              f"rows created — the server rejects duplicates: {last}")

        if fuera:
            di(f"seed-estate-volume: `{sid}` skipped, not in this edition ({fuera})")
            continue
        after_rows, bad = m.listar(s["listar"], s["bajo"])
        if bad:
            return salir(RC_UNAVAILABLE, f"`{sid}`: could not reread after seeding: {bad}")
        after = len(after_rows)
        created_total += created
        breakdown.append((sid, antes, created, after, objetivo))

    di()
    di(f"  {'SURFACE':18s} {'BEFORE':>6s} {'CREATED':>8s} {'AFTER':>8s} {'TARGET':>9s}  VERDICT")
    debajo = []
    for sid, antes, created, after, objetivo in breakdown:
        v = "ok" if after >= objetivo else "⛔ BELOW TARGET"
        if after < objetivo:
            debajo.append((sid, after, objetivo))
        di(f"  {sid:18s} {antes:6d} {created:8d} {after:8d} {objetivo:9d}  {v}")
    di(f"\n  {created_total} rows created in this run"
       + ("  (--solo-medir mode: zero POSTs)" if a.solo_medir else ""))
    for f in fallos:
        di(f"  ⚠ {f}")
    for ns in not_seedable:
        di(f"  ⓘ `{ns.get('id')}` cannot be seeded through the API ({ns.get('ruta')}): {ns.get('evidencia', '')[:100]}")

    if debajo:
        return salir(RC_POR_DEBAJO, "; ".join(f"`{s}` remains at {d} of {o}" for s, d, o in debajo))
    di("  ⇒ all declared surfaces meet their targets.")
    return RC_LIMPIO


if __name__ == "__main__":
    sys.exit(main(sys.argv))
